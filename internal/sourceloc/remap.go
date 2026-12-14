// Package sourceloc maps parsed Markdown back to positions in the original
// file: it re-aims parser-reported source blocks after the ingestion pipeline
// rewrites the text, aligns parser output to the structure of office files,
// and derives the per-chunk locators that citations open.
package sourceloc

import (
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// Remapper translates rune offsets in one version of a text to the matching
// offsets in a rewritten version.
//
// Ingestion rewrites parser output before chunking (line endings, HTML
// tables, image references). Every rewrite is local, so the two texts share
// most of their lines: the remapper pairs identical lines, maps offsets
// inside a paired line directly, and spreads offsets proportionally across
// the unpaired stretches between pairs. That keeps it correct for any
// future rewrite step without each step having to report its edits.
type Remapper struct {
	oldStarts []int // rune offset of each old line
	newStarts []int
	oldLen    int
	newLen    int
	pair      []int // pair[i] = new line index matched to old line i, or -1
}

// NewRemapper prepares a best-effort offset mapping.
// Deprecated: source positions must use RemapBlocks, which verifies full text.
func NewRemapper(oldText, newText string) *Remapper {
	oldKeys, oldStarts, oldLen := splitLines(oldText)
	newKeys, newStarts, newLen := splitLines(newText)
	return &Remapper{
		oldStarts: oldStarts,
		newStarts: newStarts,
		oldLen:    oldLen,
		newLen:    newLen,
		pair:      matchLines(oldKeys, newKeys),
	}
}

// Map returns the offset in the new text corresponding to pos in the old one.
func (r *Remapper) Map(pos int) int {
	if pos <= 0 {
		return 0
	}
	if pos >= r.oldLen {
		return r.newLen
	}
	i := sort.SearchInts(r.oldStarts, pos+1) - 1
	if j := r.pair[i]; j >= 0 {
		lineLen := r.lineLen(r.newStarts, r.newLen, j)
		return r.newStarts[j] + min(pos-r.oldStarts[i], lineLen)
	}
	// Unpaired line: find the unpaired stretch around it.
	lo := i
	for lo > 0 && r.pair[lo-1] < 0 {
		lo--
	}
	hi := i
	for hi+1 < len(r.pair) && r.pair[hi+1] < 0 {
		hi++
	}
	// A stretch rewritten line for line (image references given new URLs)
	// has as many lines on both sides: map each line onto its counterpart,
	// so the drift of a whole-document interpolation cannot accumulate.
	newLo, newHi := 0, len(r.newStarts)-1
	if lo > 0 {
		newLo = r.pair[lo-1] + 1
	}
	if hi+1 < len(r.pair) {
		newHi = r.pair[hi+1] - 1
	}
	if newHi-newLo == hi-lo {
		j := newLo + (i - lo)
		oldLine := r.lineLen(r.oldStarts, r.oldLen, i)
		newLine := r.lineLen(r.newStarts, r.newLen, j)
		within := pos - r.oldStarts[i]
		if within >= oldLine {
			return r.newStarts[j] + newLine
		}
		return r.newStarts[j] + within*newLine/oldLine
	}
	// Otherwise interpolate across the stretch.
	oldA := r.oldStarts[lo]
	oldB := r.oldLen
	if hi+1 < len(r.oldStarts) {
		oldB = r.oldStarts[hi+1]
	}
	newA := 0
	if lo > 0 {
		prev := r.pair[lo-1]
		newA = r.newStarts[prev] + r.lineLen(r.newStarts, r.newLen, prev) + 1
	}
	newB := r.newLen
	if hi+1 < len(r.pair) {
		newB = r.newStarts[r.pair[hi+1]]
	}
	newA = min(newA, newB)
	if oldB <= oldA {
		return newA
	}
	return newA + (pos-oldA)*(newB-newA)/(oldB-oldA)
}

// lineLen is the rune length of line j excluding its trailing newline.
func (r *Remapper) lineLen(starts []int, total, j int) int {
	end := total
	if j+1 < len(starts) {
		end = starts[j+1] - 1
	}
	return max(end-starts[j], 0)
}

// RemapBlocks re-aims blocks recorded against oldText at newText. Blocks
// whose lines survived unchanged are mapped directly only when the exact text
// (ignoring carriage-return differences) matches byte-for-byte; blocks that
// touch rewritten lines (image URL rewrites, HTML-to-Markdown tables) are
// re-aligned strictly within the bounded window between their nearest paired
// anchor lines so a local rewrite or repeated header can never hijack the
// alignment cursor across pages. Proportional interpolation is never used.
func RemapBlocks(blocks []types.SourceBlock, oldText, newText string) []types.SourceBlock {
	if len(blocks) == 0 || oldText == newText {
		return blocks
	}
	oldRunes := []rune(oldText)
	newRunes := []rune(newText)
	oldKeys, oldStarts, oldLen := splitLines(oldText)
	newKeys, newStarts, newLen := splitLines(newText)
	pair := matchLines(oldKeys, newKeys)

	// Fast exact-line remapping for blocks on contiguous paired lines, and
	// bounded-window Align fallback for blocks touching rewritten lines.
	type windowKey struct{ start, end int }
	type pendingBlock struct {
		win  windowKey
		unit Unit
	}

	out := make([]types.SourceBlock, 0, len(blocks))
	var pending []pendingBlock

	flushPending := func() {
		if len(pending) == 0 {
			return
		}
		win := pending[0].win
		if win.end > win.start {
			units := make([]Unit, len(pending))
			for i, p := range pending {
				units[i] = p.unit
			}
			winText := string(newRunes[win.start:win.end])
			for _, b := range Align(winText, units) {
				b.Start += win.start
				b.End += win.start
				out = append(out, b)
			}
		}
		pending = pending[:0]
	}

	lineOf := func(pos int) int {
		i := sort.SearchInts(oldStarts, pos+1) - 1
		if i < 0 {
			return 0
		}
		if i >= len(oldStarts) {
			return len(oldStarts) - 1
		}
		return i
	}

	lineContentLen := func(starts []int, keys []string, idx int) int {
		return runeCount(keys[idx])
	}

	// Precompute nearest paired anchor line at-or-before and at-or-after each old line.
	prevPair := make([]int, len(pair))
	lastPaired := -1
	for i, j := range pair {
		if j >= 0 {
			lastPaired = j
		}
		prevPair[i] = lastPaired
	}
	nextPair := make([]int, len(pair))
	nextPaired := -1
	for i := len(pair) - 1; i >= 0; i-- {
		if pair[i] >= 0 {
			nextPaired = pair[i]
		}
		nextPair[i] = nextPaired
	}

	for _, b := range blocks {
		if b.Start < 0 || b.End > len(oldRunes) || b.End <= b.Start {
			continue
		}
		lo := lineOf(b.Start)
		hi := lineOf(b.End - 1)

		// Try exact contiguous paired-line mapping first.
		contiguous := pair[lo] >= 0
		if contiguous {
			for k := lo + 1; k <= hi; k++ {
				if pair[k] != pair[lo]+(k-lo) {
					contiguous = false
					break
				}
			}
		}
		if contiguous {
			nLo, nHi := pair[lo], pair[hi]
			relStart := b.Start - oldStarts[lo]
			if nLoLen := lineContentLen(newStarts, newKeys, nLo); relStart > nLoLen {
				relStart = nLoLen
			}
			newStart := newStarts[nLo] + relStart

			oldHiContent := lineContentLen(oldStarts, oldKeys, hi)
			newHiContent := lineContentLen(newStarts, newKeys, nHi)
			relEnd := b.End - oldStarts[hi]
			var newEnd int
			if relEnd <= oldHiContent {
				newEnd = newStarts[nHi] + min(relEnd, newHiContent)
			} else {
				// Block end included line terminator (\r and/or \n).
				newEnd = newStarts[nHi] + newHiContent
				if oldRunes[b.End-1] == '\n' && newEnd < newLen && newRunes[newEnd] == '\n' {
					newEnd++
				} else if newEnd < newLen && newRunes[newEnd] == '\r' && newEnd+1 < newLen && newRunes[newEnd+1] == '\n' && oldRunes[b.End-1] == '\n' {
					newEnd += 2
				}
			}
			if newStart >= 0 && newEnd > newStart && newEnd <= len(newRunes) {
				oldSlice := strings.ReplaceAll(string(oldRunes[b.Start:b.End]), "\r", "")
				newSlice := strings.ReplaceAll(string(newRunes[newStart:newEnd]), "\r", "")
				if oldSlice == newSlice {
					flushPending()
					out = append(out, types.SourceBlock{Start: newStart, End: newEnd, Locator: b.Locator})
					continue
				}
			}
		}

		// Bounded local Align fallback for rewritten lines.
		winStart := 0
		if lo > 0 && prevPair[lo-1] >= 0 {
			pj := prevPair[lo-1]
			winStart = newStarts[pj] + lineContentLen(newStarts, newKeys, pj)
			if winStart < newLen && newRunes[winStart] == '\r' {
				winStart++
			}
			if winStart < newLen && newRunes[winStart] == '\n' {
				winStart++
			}
		}
		winEnd := newLen
		if hi+1 < len(oldStarts) && nextPair[hi+1] >= 0 {
			winEnd = newStarts[nextPair[hi+1]]
		}
		if winEnd < winStart {
			winStart, winEnd = 0, newLen
		}
		win := windowKey{start: winStart, end: winEnd}
		if len(pending) > 0 && pending[0].win != win {
			flushPending()
		}
		text := normalizeMarkdown(string(oldRunes[b.Start:b.End])).text
		pending = append(pending, pendingBlock{
			win:  win,
			unit: Unit{Text: text, Locator: b.Locator},
		})
	}
	flushPending()
	if len(out) > 1 {
		SortBlocks(out)
	}
	_ = oldLen
	return out
}

// splitLines returns each line's comparison key (without its line break or a
// trailing carriage return), the rune offset where it starts, and the total
// rune length.
func splitLines(text string) (keys []string, starts []int, total int) {
	pos := 0
	for {
		idx := strings.IndexByte(text, '\n')
		line := text
		if idx >= 0 {
			line = text[:idx]
		}
		keys = append(keys, strings.TrimSuffix(line, "\r"))
		starts = append(starts, pos)
		pos += runeCount(line)
		if idx < 0 {
			break
		}
		pos++ // the newline
		text = text[idx+1:]
	}
	return keys, starts, pos
}

// matchLines pairs equal lines of a and b in order. Lines unique to both
// texts anchor the pairing (longest increasing run of anchors), and the
// stretches between anchors are extended greedily from both ends.
func matchLines(a, b []string) []int {
	pair := make([]int, len(a))
	for i := range pair {
		pair[i] = -1
	}
	countA := make(map[string]int, len(a))
	for _, k := range a {
		countA[k]++
	}
	countB := make(map[string]int, len(b))
	indexB := make(map[string]int, len(b))
	for j, k := range b {
		countB[k]++
		indexB[k] = j
	}
	var candA, candB []int
	for i, k := range a {
		if countA[k] == 1 && countB[k] == 1 {
			candA = append(candA, i)
			candB = append(candB, indexB[k])
		}
	}
	anchors := longestIncreasing(candB)
	prevA, prevB := 0, 0
	for _, idx := range anchors {
		ai, bj := candA[idx], candB[idx]
		fillGap(a, b, pair, prevA, ai, prevB, bj)
		pair[ai] = bj
		prevA, prevB = ai+1, bj+1
	}
	fillGap(a, b, pair, prevA, len(a), prevB, len(b))
	return pair
}

// fillGap pairs equal lines of a[a0:a1] and b[b0:b1] from the front and the
// back until the first mismatch on each side.
func fillGap(a, b []string, pair []int, a0, a1, b0, b1 int) {
	for a0 < a1 && b0 < b1 && a[a0] == b[b0] {
		pair[a0] = b0
		a0++
		b0++
	}
	for a0 < a1 && b0 < b1 && a[a1-1] == b[b1-1] {
		pair[a1-1] = b1 - 1
		a1--
		b1--
	}
}

// longestIncreasing returns the indices of a longest strictly increasing
// subsequence of seq.
func longestIncreasing(seq []int) []int {
	if len(seq) == 0 {
		return nil
	}
	tails := make([]int, 0, len(seq)) // index into seq of the tail of each length
	prev := make([]int, len(seq))
	for i, v := range seq {
		k := sort.Search(len(tails), func(t int) bool { return seq[tails[t]] >= v })
		if k > 0 {
			prev[i] = tails[k-1]
		} else {
			prev[i] = -1
		}
		if k == len(tails) {
			tails = append(tails, i)
		} else {
			tails[k] = i
		}
	}
	out := make([]int, len(tails))
	for i, k := len(tails)-1, tails[len(tails)-1]; i >= 0; i-- {
		out[i] = k
		k = prev[k]
	}
	return out
}

func runeCount(s string) int {
	n := 0
	for range s {
		n++
	}
	return n
}
