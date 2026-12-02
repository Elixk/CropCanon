package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// linkRef is a single (slug, matchText) candidate for cross-link injection.
type linkRef struct {
	slug      string
	matchText string
}

// span is a half-open byte range [start, end) inside the content that must not
// be touched by linkification. It covers fenced code blocks, inline code,
// existing [[...]] wiki links, markdown links [text](url), and image
// ![alt](url) forms.
type span struct {
	start int
	end   int
}

// linkifyContent injects [[slug|matchText]] cross-links into content for each
// ref, skipping occurrences that fall inside code or existing links and
// requiring word boundaries for ASCII-letter matchTexts.
//
// For every ref, at most the FIRST eligible occurrence is wrapped. Refs that
// are already linked to their slug (either [[slug]] or [[slug|...]]) are
// skipped entirely. Refs pointing at selfSlug are skipped.
//
// Returns the possibly-updated content and a bool indicating whether any
// change was made. The input ref slice is not mutated.
func linkifyContent(content string, refs []linkRef, selfSlug string) (string, bool) {
	if content == "" || len(refs) == 0 {
		return content, false
	}
	specs := make([]WikiLinkPatchSpec, 0, len(refs))
	for _, r := range refs {
		if r.slug == "" || r.matchText == "" {
			continue
		}
		specs = append(specs, WikiLinkPatchSpec{
			Term:       r.matchText,
			TargetSlug: r.slug,
		})
	}
	patched, edits := PatchLinkify(content, specs, selfSlug)
	if len(edits) == 0 {
		return content, false
	}
	if err := VerifyPatchLinkifyZeroByteCorruption(content, patched, edits); err != nil {
		return content, false
	}
	return patched, true
}

// collectPatchLinkSpecs builds non-destructive PatchLinkify specs from all
// non-system wiki pages (titles and aliases with at least 2 runes, skipping
// single-character ASCII/CJK terms that lack unambiguous prose boundaries).
func collectPatchLinkSpecs(pages []*types.WikiPage) []WikiLinkPatchSpec {
	refs := collectLinkRefs(pages)
	specs := make([]WikiLinkPatchSpec, 0, len(refs))
	for _, r := range refs {
		term := strings.TrimSpace(r.matchText)
		if utf8.RuneCountInString(term) < 2 {
			continue
		}
		specs = append(specs, WikiLinkPatchSpec{
			Term:       term,
			TargetSlug: r.slug,
		})
	}
	return specs
}

// findFirstSafeMatch returns the byte offset of the first occurrence of needle
// in haystack that (a) doesn't fall inside any forbidden span and (b) for
// ASCII-letter needles is not adjacent to other word characters.
// Returns -1 if no such occurrence exists.
func findFirstSafeMatch(haystack, needle string, forbidden []span) int {
	if needle == "" {
		return -1
	}
	needsBoundary := hasASCIILetterEdge(needle)

	start := 0
	for start <= len(haystack)-len(needle) {
		rel := strings.Index(haystack[start:], needle)
		if rel < 0 {
			return -1
		}
		pos := start + rel
		end := pos + len(needle)

		if spanContains(forbidden, pos, end) {
			start = pos + 1
			continue
		}
		if needsBoundary && !hasWordBoundary(haystack, pos, end) {
			start = pos + 1
			continue
		}
		return pos
	}
	return -1
}

// hasASCIILetterEdge reports whether the needle starts or ends with an ASCII
// letter/digit. Only such needles need word-boundary checks — pure CJK or
// punctuation-led matchText doesn't have a word-boundary concept.
func hasASCIILetterEdge(s string) bool {
	if s == "" {
		return false
	}
	first, _ := utf8.DecodeRuneInString(s)
	last, _ := utf8.DecodeLastRuneInString(s)
	return isASCIIWordRune(first) || isASCIIWordRune(last)
}

// isSingleHanRune reports whether s consists of exactly one Han character.
func isSingleHanRune(s string) bool {
	if s == "" {
		return false
	}
	r, size := utf8.DecodeRuneInString(s)
	return size == len(s) && unicode.Is(unicode.Han, r)
}

func isASCIIWordRune(r rune) bool {
	if r > unicode.MaxASCII {
		return false
	}
	return r == '_' || (r >= '0' && r <= '9') ||
		(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

// hasWordBoundary checks that the characters immediately before pos and at end
// are not ASCII word runes (letters/digits/underscore). Non-ASCII runes (e.g.
// CJK) are treated as boundaries so "北京" embedded in "北京邮电大学" still
// matches — length-descending ordering handles that conflict separately.
func hasWordBoundary(s string, pos, end int) bool {
	if pos > 0 {
		r, _ := utf8.DecodeLastRuneInString(s[:pos])
		if isASCIIWordRune(r) {
			return false
		}
	}
	if end < len(s) {
		r, _ := utf8.DecodeRuneInString(s[end:])
		if isASCIIWordRune(r) {
			return false
		}
	}
	return true
}

// spanContains reports whether any span overlaps [pos, end).
func spanContains(spans []span, pos, end int) bool {
	for _, sp := range spans {
		if pos < sp.end && end > sp.start {
			return true
		}
	}
	return false
}

func shiftSpansAfter(spans []span, pivot, delta int) []span {
	if delta == 0 {
		return spans
	}
	out := make([]span, len(spans))
	for i, sp := range spans {
		if sp.start >= pivot {
			sp.start += delta
			sp.end += delta
		}
		out[i] = sp
	}
	return out
}

func sortSpans(spans []span) {
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end < spans[j].end
	})
}

// computeForbiddenSpans returns byte ranges in s that must be left untouched
// by cross-link injection, plus the set of wiki-link slugs already referenced
// in content so callers can skip already-linked refs without a second scan.
//
// Covered forbidden regions:
//   - fenced code blocks delimited by ``` or ~~~
//   - CommonMark 4-space / tab indented code blocks
//   - Markdown ATX headings (# ... ###### ...)
//   - inline code delimited by matching ` runs
//   - existing [[slug|...]] / [[slug]] wiki links
//   - inline markdown links [text](url) and images ![alt](url)
//   - full reference-style links [text][label]
//   - reference link definitions: lines of the form [label]: url ...
//   - autolinks <url> and HTML tags / comments / inline anchor-code elements
func computeForbiddenSpans(s string) ([]span, map[string]struct{}) {
	spans := make([]span, 0, 12)
	used := make(map[string]struct{})
	i := 0
	n := len(s)

	// Pass 1: line-structural regions (reference definitions and ATX headings).
	// Recording ATX headings here keeps headings protected from link injection
	// while allowing the main loop below to still collect any pre-existing [[slug]]
	// inside a heading into `used`.
	for _, sp := range scanReferenceDefinitions(s) {
		spans = append(spans, sp)
	}
	for _, sp := range scanATXHeadings(s) {
		spans = append(spans, sp)
	}

	prevLineBlank := true
	inIndentedCode := false

	for i < n {
		// Fenced code block: line starts with ``` or ~~~
		if isFenceStart(s, i) {
			fenceLen, fenceCh := fenceRun(s, i)
			end := findFenceEnd(s, i+fenceLen, fenceCh, fenceLen)
			spans = append(spans, span{start: i, end: end})
			i = end
			prevLineBlank = false
			inIndentedCode = false
			continue
		}

		// Indented code block: at start of line, 4+ spaces or leading tab
		// following a blank line (or continuing an indented code block).
		if i == 0 || s[i-1] == '\n' {
			lineEnd := lineEndOffset(s, i)
			line := s[i:lineEnd]
			if isBlankMarkdownLine(line) {
				prevLineBlank = true
				i = lineEnd
				continue
			}
			if (prevLineBlank || inIndentedCode) && hasIndentedCodePrefix(line) {
				spans = append(spans, span{start: i, end: lineEnd})
				inIndentedCode = true
				prevLineBlank = false
				i = lineEnd
				continue
			}
			inIndentedCode = false
			prevLineBlank = false
		}

		c := s[i]
		switch c {
		case '`':
			// inline code: count backticks, find matching closing run of same length
			run := 1
			for i+run < n && s[i+run] == '`' {
				run++
			}
			closeIdx := findInlineCodeClose(s, i+run, run)
			if closeIdx < 0 {
				i += run
				continue
			}
			spans = append(spans, span{start: i, end: closeIdx + run})
			i = closeIdx + run
		case '[':
			// [[slug...]] wiki link — record the slug in `used`
			if i+1 < n && s[i+1] == '[' {
				if close := strings.Index(s[i+2:], "]]"); close >= 0 {
					end := i + 2 + close + 2
					inner := s[i+2 : i+2+close]
					if slug := extractWikiSlug(inner); slug != "" {
						used[slug] = struct{}{}
					}
					spans = append(spans, span{start: i, end: end})
					i = end
					continue
				}
			}
			// [text](url) inline markdown link
			if end, ok := matchMarkdownLink(s, i); ok {
				spans = append(spans, span{start: i, end: end})
				i = end
				continue
			}
			// [text][label] reference-style link
			if end, ok := matchReferenceStyleLink(s, i); ok {
				spans = append(spans, span{start: i, end: end})
				i = end
				continue
			}
			i++
		case '!':
			// ![alt](url) image
			if i+1 < n && s[i+1] == '[' {
				if end, ok := matchMarkdownLink(s, i+1); ok {
					spans = append(spans, span{start: i, end: end})
					i = end
					continue
				}
				if end, ok := matchReferenceStyleLink(s, i+1); ok {
					spans = append(spans, span{start: i, end: end})
					i = end
					continue
				}
			}
			i++
		case '<':
			if end, ok := matchAutolink(s, i); ok {
				spans = append(spans, span{start: i, end: end})
				i = end
				continue
			}
			if end, ok := matchHTMLSpan(s, i); ok {
				spans = append(spans, span{start: i, end: end})
				i = end
				continue
			}
			i++
		default:
			i++
		}
	}

	sortSpans(spans)
	return spans, used
}

func lineEndOffset(s string, lineStart int) int {
	nl := strings.IndexByte(s[lineStart:], '\n')
	if nl < 0 {
		return len(s)
	}
	return lineStart + nl + 1
}

func isBlankMarkdownLine(line string) bool {
	return strings.Trim(line, " \t\r\n") == ""
}

func hasIndentedCodePrefix(line string) bool {
	if len(line) == 0 {
		return false
	}
	if line[0] == '\t' {
		return true
	}
	return len(line) >= 4 && line[0] == ' ' && line[1] == ' ' && line[2] == ' ' && line[3] == ' '
}

func scanATXHeadings(s string) []span {
	var out []span
	lineStart := 0
	for lineStart < len(s) {
		lineEnd := lineEndOffset(s, lineStart)
		// Skip fenced code blocks so `# comment` inside ```python is handled by fence logic.
		if isFenceStart(s, lineStart) {
			fenceLen, fenceCh := fenceRun(s, lineStart)
			lineStart = findFenceEnd(s, lineStart+fenceLen, fenceCh, fenceLen)
			continue
		}
		indent := 0
		for indent < 3 && lineStart+indent < lineEnd && s[lineStart+indent] == ' ' {
			indent++
		}
		pos := lineStart + indent
		hashes := 0
		for pos+hashes < lineEnd && s[pos+hashes] == '#' {
			hashes++
		}
		if hashes >= 1 && hashes <= 6 {
			after := pos + hashes
			if after == lineEnd || s[after] == ' ' || s[after] == '\t' || s[after] == '\r' || s[after] == '\n' {
				out = append(out, span{start: lineStart, end: lineEnd})
			}
		}
		lineStart = lineEnd
	}
	return out
}

func matchHTMLSpan(s string, i int) (int, bool) {
	if i+2 >= len(s) || s[i] != '<' {
		return 0, false
	}
	// HTML comment <!-- ... -->
	if strings.HasPrefix(s[i:], "<!--") {
		if closeIdx := strings.Index(s[i+4:], "-->"); closeIdx >= 0 {
			return i + 4 + closeIdx + 3, true
		}
		return 0, false
	}
	pos := i + 1
	closing := false
	if s[pos] == '/' {
		closing = true
		pos++
	}
	if pos >= len(s) || !isASCIIHTMLTagStart(s[pos]) {
		return 0, false
	}
	nameStart := pos
	for pos < len(s) && isASCIIHTMLTagChar(s[pos]) {
		pos++
	}
	tagName := strings.ToLower(s[nameStart:pos])
	if pos < len(s) && s[pos] != '>' && s[pos] != '/' && s[pos] != ' ' && s[pos] != '\t' && s[pos] != '\r' && s[pos] != '\n' {
		return 0, false
	}
	tagCloseRel := strings.IndexByte(s[pos:], '>')
	if tagCloseRel < 0 {
		return 0, false
	}
	if strings.ContainsRune(s[pos:pos+tagCloseRel], '\n') {
		return 0, false
	}
	tagEnd := pos + tagCloseRel + 1
	// For inline anchor/code/pre/script/style elements, protect the full element up to </tag> on the same block.
	if !closing && !strings.HasSuffix(strings.TrimSpace(s[pos:pos+tagCloseRel]), "/") {
		switch tagName {
		case "a", "code", "pre", "script", "style":
			closeNeedle := "</" + tagName + ">"
			if endRel := strings.Index(strings.ToLower(s[tagEnd:]), closeNeedle); endRel >= 0 {
				return tagEnd + endRel + len(closeNeedle), true
			}
		}
	}
	return tagEnd, true
}

func isASCIIHTMLTagStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIHTMLTagChar(b byte) bool {
	return isASCIIHTMLTagStart(b) || (b >= '0' && b <= '9') || b == '-'
}

// extractWikiSlug parses the inner text of [[...]] and returns the slug part.
// For [[slug|display]] returns "slug"; for [[slug]] returns the whole inner
// text (trimmed). Returns "" if the inner text contains whitespace that would
// make it an unlikely real slug.
func extractWikiSlug(inner string) string {
	if pipe := strings.IndexByte(inner, '|'); pipe >= 0 {
		inner = inner[:pipe]
	}
	inner = strings.TrimSpace(inner)
	if inner == "" {
		return ""
	}
	return inner
}

// matchReferenceStyleLink matches `[text][label]` starting at `[` and returns
// the byte offset just past the closing `]`. The text and label portions must
// not span multiple lines and must both be bracket-balanced.
func matchReferenceStyleLink(s string, i int) (int, bool) {
	if i >= len(s) || s[i] != '[' {
		return 0, false
	}
	// First `[text]`
	textEnd, ok := findClosingBracket(s, i)
	if !ok {
		return 0, false
	}
	if textEnd+1 >= len(s) || s[textEnd+1] != '[' {
		return 0, false
	}
	// Second `[label]`
	labelEnd, ok := findClosingBracket(s, textEnd+1)
	if !ok {
		return 0, false
	}
	return labelEnd + 1, true
}

// findClosingBracket returns the byte offset of the matching `]` for the `[`
// at position i, honoring `\[` / `\]` escapes and giving up on newlines.
func findClosingBracket(s string, i int) (int, bool) {
	if i >= len(s) || s[i] != '[' {
		return 0, false
	}
	depth := 1
	j := i + 1
	for j < len(s) {
		switch s[j] {
		case '\\':
			if j+1 < len(s) {
				j += 2
				continue
			}
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return j, true
			}
		case '\n':
			return 0, false
		}
		j++
	}
	return 0, false
}

// scanReferenceDefinitions finds all `[label]: url ...` definition lines and
// returns their byte ranges (including the trailing newline if present).
// Only lines whose first non-space character is `[` are considered, matching
// CommonMark's rule that definitions may be indented up to 3 spaces.
func scanReferenceDefinitions(s string) []span {
	var out []span
	lineStart := 0
	for lineStart < len(s) {
		nl := strings.IndexByte(s[lineStart:], '\n')
		var lineEnd int
		if nl < 0 {
			lineEnd = len(s)
		} else {
			lineEnd = lineStart + nl + 1 // include trailing \n
		}

		// Measure leading indent (up to 3 spaces per CommonMark)
		indent := 0
		for indent < 3 && lineStart+indent < lineEnd && s[lineStart+indent] == ' ' {
			indent++
		}
		start := lineStart + indent

		if start < lineEnd && s[start] == '[' {
			labelEnd, ok := findClosingBracket(s, start)
			if ok && labelEnd+1 < lineEnd && s[labelEnd+1] == ':' {
				// It's a reference definition; guard region covers the whole line.
				out = append(out, span{start: lineStart, end: lineEnd})
			}
		}

		lineStart = lineEnd
	}
	return out
}

// isFenceStart reports whether index i is at the start of a line and begins a
// fence run (``` or ~~~, three or more).
func isFenceStart(s string, i int) bool {
	if i > 0 && s[i-1] != '\n' {
		return false
	}
	if i+2 >= len(s) {
		return false
	}
	c := s[i]
	if c != '`' && c != '~' {
		return false
	}
	return s[i+1] == c && s[i+2] == c
}

func fenceRun(s string, i int) (int, byte) {
	c := s[i]
	j := i
	for j < len(s) && s[j] == c {
		j++
	}
	return j - i, c
}

// findFenceEnd returns the byte offset just past the closing fence, or len(s)
// if no close is found.
func findFenceEnd(s string, start int, ch byte, minLen int) int {
	// Advance to next line
	nl := strings.IndexByte(s[start:], '\n')
	if nl < 0 {
		return len(s)
	}
	pos := start + nl + 1
	for pos < len(s) {
		if s[pos] == ch {
			runLen, _ := fenceRun(s, pos)
			if runLen >= minLen {
				// Close must be at start of line (we're past a newline already).
				// Skip trailing chars to end of line.
				endLine := strings.IndexByte(s[pos:], '\n')
				if endLine < 0 {
					return len(s)
				}
				return pos + endLine + 1
			}
		}
		nl := strings.IndexByte(s[pos:], '\n')
		if nl < 0 {
			return len(s)
		}
		pos += nl + 1
	}
	return len(s)
}

// findInlineCodeClose returns the byte offset of the start of a closing
// backtick run of exactly runLen, or -1 if none.
func findInlineCodeClose(s string, start, runLen int) int {
	i := start
	for i < len(s) {
		// newlines do not terminate inline code in CommonMark, but we stop at
		// a double newline (paragraph break) to avoid runaway spans.
		if i+1 < len(s) && s[i] == '\n' && s[i+1] == '\n' {
			return -1
		}
		if s[i] == '`' {
			j := i
			for j < len(s) && s[j] == '`' {
				j++
			}
			if j-i == runLen {
				return i
			}
			i = j
			continue
		}
		i++
	}
	return -1
}

// matchMarkdownLink matches [text](url) starting at i where s[i] == '['.
// Returns the byte offset just past the closing ')' and true on match.
func matchMarkdownLink(s string, i int) (int, bool) {
	if i >= len(s) || s[i] != '[' {
		return 0, false
	}
	// Find ']' respecting balanced [[ ]] inside (rare)
	depth := 1
	j := i + 1
	for j < len(s) && depth > 0 {
		switch s[j] {
		case '\\':
			if j+1 < len(s) {
				j += 2
				continue
			}
		case '[':
			depth++
		case ']':
			depth--
			// depth==0 is handled by the post-switch check below, which breaks
			// out of the for loop (switch-local break would only exit the switch)
		case '\n':
			// markdown link text can't span many newlines; give up to avoid
			// runaway spans
			return 0, false
		}
		if depth == 0 {
			break
		}
		j++
	}
	if j >= len(s) || s[j] != ']' {
		return 0, false
	}
	if j+1 >= len(s) || s[j+1] != '(' {
		return 0, false
	}
	// Find matching ')' with shallow paren nesting.
	k := j + 2
	parenDepth := 1
	for k < len(s) && parenDepth > 0 {
		switch s[k] {
		case '\\':
			if k+1 < len(s) {
				k += 2
				continue
			}
		case '(':
			parenDepth++
		case ')':
			parenDepth--
			if parenDepth == 0 {
				return k + 1, true
			}
		case '\n':
			return 0, false
		}
		k++
	}
	return 0, false
}

// matchAutolink matches <scheme://...> starting at i where s[i] == '<'.
func matchAutolink(s string, i int) (int, bool) {
	if i >= len(s) || s[i] != '<' {
		return 0, false
	}
	close := strings.IndexByte(s[i+1:], '>')
	if close < 0 {
		return 0, false
	}
	inner := s[i+1 : i+1+close]
	if len(inner) == 0 || strings.ContainsAny(inner, " \t\n") {
		return 0, false
	}
	// Require scheme://host or mailto: style
	if !strings.Contains(inner, "://") && !strings.HasPrefix(inner, "mailto:") {
		return 0, false
	}
	return i + 1 + close + 1, true
}

// WikiLinkPatchSpec represents a targeted (term -> target_slug) patch entry
// for non-destructive wikilink injection.
type WikiLinkPatchSpec struct {
	Term       string `json:"term"`
	TargetSlug string `json:"target_slug"`
}

// WikiLinkSpanEdit describes an exact byte-offset replacement applied to the
// original page body without rewriting surrounding prose.
type WikiLinkSpanEdit struct {
	StartByte   int    `json:"start_byte"`
	EndByte     int    `json:"end_byte"`
	Term        string `json:"term"`
	TargetSlug  string `json:"target_slug"`
	Replacement string `json:"replacement"`
}

// ComputePatchLinkifyEdits plans non-overlapping byte-offset wikilink patches
// on the original content while protecting fenced code blocks, inline code,
// LaTeX math spans ($$...$$ and $...$), and existing links.
func ComputePatchLinkifyEdits(content string, specs []WikiLinkPatchSpec, selfSlug string) []WikiLinkSpanEdit {
	if content == "" || len(specs) == 0 {
		return nil
	}

	sorted := make([]WikiLinkPatchSpec, 0, len(specs))
	for _, sp := range specs {
		term := strings.TrimSpace(sp.Term)
		slug := strings.TrimSpace(sp.TargetSlug)
		if term == "" || slug == "" || slug == selfSlug {
			continue
		}
		if isSingleHanRune(term) {
			continue
		}
		sorted = append(sorted, WikiLinkPatchSpec{Term: term, TargetSlug: slug})
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		return utf8.RuneCountInString(sorted[i].Term) > utf8.RuneCountInString(sorted[j].Term)
	})

	forbidden, used := computeForbiddenSpans(content)
	latexSpans := scanLaTeXMathSpans(content, forbidden)
	if len(latexSpans) > 0 {
		forbidden = append(forbidden, latexSpans...)
		sortSpans(forbidden)
	}

	var edits []WikiLinkSpanEdit
	for _, spec := range sorted {
		if _, alreadyLinked := used[spec.TargetSlug]; alreadyLinked {
			continue
		}
		pos := findFirstSafeMatch(content, spec.Term, forbidden)
		if pos < 0 {
			continue
		}
		end := pos + len(spec.Term)
		if content[pos:end] != spec.Term {
			continue
		}
		repl := "[[" + spec.TargetSlug + "|" + spec.Term + "]]"
		edits = append(edits, WikiLinkSpanEdit{
			StartByte:   pos,
			EndByte:     end,
			Term:        spec.Term,
			TargetSlug:  spec.TargetSlug,
			Replacement: repl,
		})
		forbidden = append(forbidden, span{start: pos, end: end})
		sortSpans(forbidden)
		used[spec.TargetSlug] = struct{}{}
	}

	sort.Slice(edits, func(i, j int) bool {
		return edits[i].StartByte < edits[j].StartByte
	})
	return edits
}

// PatchLinkify applies non-destructive byte-span wikilink patches to content,
// guaranteeing zero byte corruption of all non-link body text.
func PatchLinkify(content string, specs []WikiLinkPatchSpec, selfSlug string) (string, []WikiLinkSpanEdit) {
	edits := ComputePatchLinkifyEdits(content, specs, selfSlug)
	if len(edits) == 0 {
		return content, nil
	}
	var out strings.Builder
	delta := 0
	for _, e := range edits {
		delta += len(e.Replacement) - (e.EndByte - e.StartByte)
	}
	out.Grow(len(content) + delta)

	cursor := 0
	for _, e := range edits {
		if e.StartByte < cursor || e.EndByte > len(content) {
			continue
		}
		out.WriteString(content[cursor:e.StartByte])
		out.WriteString(e.Replacement)
		cursor = e.EndByte
	}
	out.WriteString(content[cursor:])
	return out.String(), edits
}

// VerifyPatchLinkifyZeroByteCorruption verifies that every non-link byte range
// outside the planned span edits in patched is byte-for-byte identical to original.
func VerifyPatchLinkifyZeroByteCorruption(original, patched string, edits []WikiLinkSpanEdit) error {
	origCursor := 0
	patchCursor := 0
	for idx, e := range edits {
		if e.StartByte < origCursor || e.EndByte > len(original) {
			return fmt.Errorf("edit %d has invalid byte range [%d, %d)", idx, e.StartByte, e.EndByte)
		}
		unchangedLen := e.StartByte - origCursor
		if patchCursor+unchangedLen > len(patched) {
			return fmt.Errorf("patched content truncated before edit %d", idx)
		}
		if original[origCursor:e.StartByte] != patched[patchCursor:patchCursor+unchangedLen] {
			return fmt.Errorf("non-link byte corruption detected before edit %d at byte %d", idx, origCursor)
		}
		patchCursor += unchangedLen
		if !strings.HasPrefix(patched[patchCursor:], e.Replacement) {
			return fmt.Errorf("missing expected replacement %q at edit %d", e.Replacement, idx)
		}
		if original[e.StartByte:e.EndByte] != e.Term {
			return fmt.Errorf("original span [%d,%d) does not match term %q", e.StartByte, e.EndByte, e.Term)
		}
		patchCursor += len(e.Replacement)
		origCursor = e.EndByte
	}
	if original[origCursor:] != patched[patchCursor:] {
		return fmt.Errorf("non-link trailing byte corruption detected at offset %d", origCursor)
	}
	return nil
}

func scanLaTeXMathSpans(s string, existingForbidden []span) []span {
	var out []span
	i := 0
	n := len(s)
	for i < n {
		if spanContains(existingForbidden, i, i+1) {
			i++
			continue
		}
		if s[i] != '$' {
			i++
			continue
		}
		if i > 0 && s[i-1] == '\\' {
			i++
			continue
		}
		// Display math $$...$$
		if i+1 < n && s[i+1] == '$' {
			closeIdx := strings.Index(s[i+2:], "$$")
			if closeIdx >= 0 {
				end := i + 2 + closeIdx + 2
				out = append(out, span{start: i, end: end})
				i = end
				continue
			}
		}
		// Inline math $...$ (single line)
		j := i + 1
		found := -1
		for j < n && s[j] != '\n' {
			if s[j] == '\\' && j+1 < n {
				j += 2
				continue
			}
			if s[j] == '$' {
				found = j
				break
			}
			j++
		}
		if found > i+1 {
			out = append(out, span{start: i, end: found + 1})
			i = found + 1
			continue
		}
		i++
	}
	return out
}

// WikiPromoteQASource represents one evidence source cited by a verified QA turn.
type WikiPromoteQASource struct {
	Label       string `json:"label,omitempty"`
	Title       string `json:"title"`
	KnowledgeID string `json:"knowledge_id,omitempty"`
	ChunkID     string `json:"chunk_id,omitempty"`
	DOI         string `json:"doi,omitempty"`
	URL         string `json:"url,omitempty"`
	Snippet     string `json:"snippet,omitempty"`
}

// WikiPromoteQARequest is the payload for POST /api/v1/wiki/promote-qa.
type WikiPromoteQARequest struct {
	SessionID          string                `json:"session_id"`
	MessageID          string                `json:"message_id"`
	KnowledgeBaseID    string                `json:"knowledge_base_id"`
	Question           string                `json:"question"`
	Title              string                `json:"title,omitempty"`
	Slug               string                `json:"slug,omitempty"`
	PageType           string                `json:"page_type,omitempty"`
	Summary            string                `json:"summary,omitempty"`
	Answer             string                `json:"answer"`
	Sources            []WikiPromoteQASource `json:"sources"`
	CategoryPath       []string              `json:"category_path,omitempty"`
	Verified           bool                  `json:"verified"`
	Abstained          bool                  `json:"abstained"`
	VerificationStatus string                `json:"verification_status,omitempty"`
}

// WikiPromoteQAResponse wraps the promoted WikiPage together with the ordered
// renumbered citations kept in the bibliography.
type WikiPromoteQAResponse struct {
	Page             *types.WikiPage       `json:"page"`
	RenumberedAnswer string                `json:"renumbered_answer"`
	KeptSources      []WikiPromoteQASource `json:"kept_sources"`
	CitationMapping  map[string]int        `json:"citation_mapping"`
}

var (
	qaCitationBracketRe = regexp.MustCompile(`\[((?:S?\d+)(?:\s*[,，;]\s*S?\d+)*)\]`)
	qaCitationTokenRe   = regexp.MustCompile(`S?(\d+)`)
	qaCodeMaskRe        = regexp.MustCompile("(?s)```.*?(?:```|$)|`[^`\\n]*`")
)

// RenumberWikiCitations rewrites inline citations ([S1], [S2, S1], [3], [1, 3])
// in answer by order of first appearance, preserving code spans and markdown
// links, and returns the rewritten prose, the kept sources in new [1..K] order,
// and the oldIndex(1-based)->newIndex(1-based) map.
func RenumberWikiCitations(answer string, sources []WikiPromoteQASource) (string, []WikiPromoteQASource, map[string]int) {
	if answer == "" || len(sources) == 0 {
		return answer, nil, map[string]int{}
	}

	var protected []span
	for _, m := range qaCodeMaskRe.FindAllStringIndex(answer, -1) {
		protected = append(protected, span{start: m[0], end: m[1]})
	}
	inCode := func(at int) bool {
		for _, sp := range protected {
			if at >= sp.start && at < sp.end {
				return true
			}
		}
		return false
	}

	// Build optional label -> 0-based index lookup (e.g. "S1" -> 0, "1" -> 0).
	labelToIdx := make(map[string]int, len(sources)*2)
	for i, src := range sources {
		lbl := strings.ToUpper(strings.TrimSpace(src.Label))
		lbl = strings.TrimPrefix(lbl, "[")
		lbl = strings.TrimSuffix(lbl, "]")
		if lbl != "" {
			labelToIdx[lbl] = i
			if strings.HasPrefix(lbl, "S") {
				labelToIdx[strings.TrimPrefix(lbl, "S")] = i
			}
			continue // Explicit identities must never acquire positional aliases.
		}
		numStr := strconv.Itoa(i + 1)
		if _, exists := labelToIdx[numStr]; !exists {
			labelToIdx[numStr] = i
		}
		if _, exists := labelToIdx["S"+numStr]; !exists {
			labelToIdx["S"+numStr] = i
		}
	}

	var order []int
	oldToNew := make(map[string]int)
	var out strings.Builder
	out.Grow(len(answer))
	last := 0

	matches := qaCitationBracketRe.FindAllStringSubmatchIndex(answer, -1)
	for _, m := range matches {
		wholeStart, wholeEnd := m[0], m[1]
		innerStart, innerEnd := m[2], m[3]
		if inCode(wholeStart) {
			continue
		}
		// Skip markdown links [1](http...) or reference definitions [1]:
		if wholeEnd < len(answer) && (answer[wholeEnd] == '(' || answer[wholeEnd] == ':') {
			continue
		}

		inner := answer[innerStart:innerEnd]
		tokenMatches := qaCitationTokenRe.FindAllStringSubmatch(inner, -1)
		var newLabels []int
		for _, tm := range tokenMatches {
			rawNum := tm[1]
			n, err := strconv.Atoi(rawNum)
			if err != nil || n <= 0 {
				continue
			}
			srcIdx, ok := labelToIdx["S"+rawNum]
			if !ok {
				srcIdx, ok = labelToIdx[rawNum]
			}
			if !ok {
				if n <= len(sources) && strings.TrimSpace(sources[n-1].Label) == "" {
					srcIdx = n - 1
					ok = true
				}
			}
			if !ok || srcIdx < 0 || srcIdx >= len(sources) {
				continue
			}

			pos := -1
			for idx, existing := range order {
				if existing == srcIdx {
					pos = idx
					break
				}
			}
			if pos < 0 {
				order = append(order, srcIdx)
				pos = len(order) - 1
			}
			newNum := pos + 1
			oldToNew[fmt.Sprintf("S%d", srcIdx+1)] = newNum
			oldToNew[strconv.Itoa(srcIdx+1)] = newNum

			dup := false
			for _, l := range newLabels {
				if l == newNum {
					dup = true
					break
				}
			}
			if !dup {
				newLabels = append(newLabels, newNum)
			}
		}

		if len(newLabels) == 0 {
			continue
		}
		out.WriteString(answer[last:wholeStart])
		for _, lbl := range newLabels {
			out.WriteByte('[')
			out.WriteString(strconv.Itoa(lbl))
			out.WriteByte(']')
		}
		last = wholeEnd
	}
	out.WriteString(answer[last:])

	kept := make([]WikiPromoteQASource, 0, len(order))
	for _, idx := range order {
		kept = append(kept, sources[idx])
	}
	return out.String(), kept, oldToNew
}

// PromoteQAToWikiPage validates a verified QA turn, renumbers its citations
// deterministically by order of first use, builds a structured agronomic topic
// Wiki page with a source bibliography, and persists it into the knowledge base.
func PromoteQAToWikiPage(
	ctx context.Context,
	wikiSvc interfaces.WikiPageService,
	tenantID uint64,
	req *WikiPromoteQARequest,
) (*WikiPromoteQAResponse, error) {
	if req == nil {
		return nil, errors.New("request cannot be nil")
	}
	if strings.TrimSpace(req.KnowledgeBaseID) == "" {
		return nil, errors.New("knowledge_base_id is required")
	}
	if strings.TrimSpace(req.Answer) == "" {
		return nil, errors.New("answer is required")
	}
	status := strings.ToLower(strings.TrimSpace(req.VerificationStatus))
	if req.Abstained || status == "abstained" || status == "unsupported" || status == "rejected" || status == "failed" {
		return nil, errors.New("cannot promote an abstained, unsupported, or failed verification QA response to Wiki")
	}
	if !req.Verified {
		return nil, fmt.Errorf("cannot promote unverified QA response (verified=false, verification_status=%q)", req.VerificationStatus)
	}
	if status != "supported" && status != "verified" && status != "passed" {
		return nil, fmt.Errorf("cannot promote QA response with non-canonical verification_status=%q (expected \"supported\")", req.VerificationStatus)
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = strings.TrimSpace(req.Question)
	}
	if title == "" {
		return nil, errors.New("title or question is required")
	}

	pageType := strings.TrimSpace(req.PageType)
	if pageType == "" {
		pageType = types.WikiPageTypeConcept
	}
	slug := strings.TrimSpace(req.Slug)
	if slug == "" {
		slug = derivePromotedWikiSlug(pageType, title)
	}

	renumbered, keptSources, mapping := RenumberWikiCitations(req.Answer, req.Sources)

	var body strings.Builder
	if q := strings.TrimSpace(req.Question); q != "" && q != title {
		body.WriteString("> **Research Question**: ")
		body.WriteString(q)
		body.WriteString("\n\n")
	}
	body.WriteString(strings.TrimSpace(renumbered))

	var sourceRefs types.StringArray
	var chunkRefs types.StringArray
	seenSourceRef := make(map[string]struct{})
	seenChunkRef := make(map[string]struct{})

	if len(keptSources) > 0 {
		body.WriteString("\n\n## 参考文献与证据溯源\n")
		for i, src := range keptSources {
			num := i + 1
			srcTitle := strings.TrimSpace(src.Title)
			if srcTitle == "" {
				srcTitle = fmt.Sprintf("Evidence Source %d", num)
			}
			fmt.Fprintf(&body, "\n%d. **[%d] %s**", num, num, srcTitle)
			var metaParts []string
			if kid := strings.TrimSpace(src.KnowledgeID); kid != "" {
				metaParts = append(metaParts, "knowledge_id="+kid)
				if _, ok := seenSourceRef[kid]; !ok {
					seenSourceRef[kid] = struct{}{}
					sourceRefs = append(sourceRefs, kid)
				}
			}
			if cid := strings.TrimSpace(src.ChunkID); cid != "" {
				metaParts = append(metaParts, "chunk_id="+cid)
				if _, ok := seenChunkRef[cid]; !ok {
					seenChunkRef[cid] = struct{}{}
					chunkRefs = append(chunkRefs, cid)
				}
			}
			if doi := strings.TrimSpace(src.DOI); doi != "" {
				metaParts = append(metaParts, "doi:"+doi)
			}
			if u := strings.TrimSpace(src.URL); u != "" {
				metaParts = append(metaParts, u)
			}
			if len(metaParts) > 0 {
				fmt.Fprintf(&body, " (%s)", strings.Join(metaParts, "; "))
			}
			if snip := strings.TrimSpace(src.Snippet); snip != "" {
				fmt.Fprintf(&body, "\n   > %s", snip)
			}
		}
	}

	summary := strings.TrimSpace(req.Summary)
	if summary == "" {
		summary = previewText(renumbered, 140)
	}

	catPath := req.CategoryPath
	if len(catPath) == 0 {
		if anchored, ok := ClassifyAgronomicWikiTaxonomyPath(title, summary, "zh-CN"); ok {
			catPath = anchored
		}
	}

	page := &types.WikiPage{
		KnowledgeBaseID: req.KnowledgeBaseID,
		TenantID:        tenantID,
		Slug:            slug,
		Title:           title,
		PageType:        pageType,
		Summary:         summary,
		Content:         body.String(),
		SourceRefs:      sourceRefs,
		ChunkRefs:       chunkRefs,
		CategoryPath:    types.StringArray(types.CleanWikiCategoryPath(catPath)),
		Status:          types.WikiPageStatusPublished,
	}

	var saved *types.WikiPage
	if wikiSvc != nil {
		if len(page.CategoryPath) > 0 && page.FolderID == "" {
			if fid, cleanPath, ferr := wikiSvc.FindOrCreateFolderPath(ctx, req.KnowledgeBaseID, tenantID, page.CategoryPath); ferr == nil && fid != "" {
				page.FolderID = fid
				page.CategoryPath = types.StringArray(cleanPath)
			}
		}
		existing, getErr := wikiSvc.GetPageBySlug(ctx, req.KnowledgeBaseID, slug)
		if getErr == nil && existing != nil {
			page.ID = existing.ID
			page.Version = existing.Version
			saved, getErr = wikiSvc.UpdatePage(ctx, page)
		} else {
			saved, getErr = wikiSvc.CreatePage(ctx, page)
		}
		if getErr != nil {
			return nil, getErr
		}
	} else {
		saved = page
	}

	return &WikiPromoteQAResponse{
		Page:             saved,
		RenumberedAnswer: renumbered,
		KeptSources:      keptSources,
		CitationMapping:  mapping,
	}, nil
}

func derivePromotedWikiSlug(pageType, title string) string {
	prefix := "concept"
	if pageType == types.WikiPageTypeEntity {
		prefix = "entity"
	}
	var b strings.Builder
	lastHyphen := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || unicode.Is(unicode.Han, r) {
			b.WriteRune(r)
			lastHyphen = false
		} else if !lastHyphen && b.Len() > 0 {
			b.WriteByte('-')
			lastHyphen = true
		}
	}
	slugBody := strings.Trim(b.String(), "-")
	if slugBody == "" {
		slugBody = "promoted-qa"
	}
	return prefix + "/" + slugBody
}
