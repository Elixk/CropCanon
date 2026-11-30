// SPDX-License-Identifier: MIT
package verifier

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/cropcanon/taxonomy"
)

// DefaultAbstentionAnswer is emitted when EvidenceGate short-circuits an
// ungrounded or out-of-scope query. It strictly refuses to infer undisclosed
// metrics as 0.
const DefaultAbstentionAnswer = "当前检索到的农学文献证据不足以回答该问题（未披露目标作物/指标或超出知识库收录范围，记为 N/A），严格禁止将未披露数值推算或默认记为 0，不予生成无依据结论。"

// EvidenceGateStats summarizes pre-generation evidence coverage diagnostics.
type EvidenceGateStats struct {
	InputCount          int      `json:"input_count"`
	DirectMatchCount    int      `json:"direct_match_count"`
	QueryTermCount      int      `json:"query_term_count"`
	MatchedTermCount    int      `json:"matched_term_count"`
	CoverageRatio       float64  `json:"coverage_ratio"`
	TargetCrops         []string `json:"target_crops,omitempty"`
	MatchedCrops        []string `json:"matched_crops,omitempty"`
	MissingTargetCrops  []string `json:"missing_target_crops,omitempty"`
	MissingKeyAnchors   []string `json:"missing_key_anchors,omitempty"`
	OutOfScope          bool     `json:"out_of_scope,omitempty"`
	UndisclosedZeroRisk bool     `json:"undisclosed_zero_risk,omitempty"`
}

// GateOptions tunes pre-generation evidence gating.
type GateOptions struct {
	MinCoverageRatio float64
	Catalog          *taxonomy.Catalog
}

// GateDecision is the outcome of EvaluateEvidenceGate.
type GateDecision struct {
	Abstain          bool              `json:"abstain"`
	Reason           string            `json:"reason,omitempty"`
	AbstentionAnswer string            `json:"abstention_answer,omitempty"`
	KeptEntries      []*EvidenceEntry  `json:"-"`
	Stats            EvidenceGateStats `json:"stats"`
}

var (
	numericFactAskPattern = regexp.MustCompile(
		`(?i)(多少|几|产值|产量|面积|单产|锤度|糖分|含量|比例|百分比|增长率|发病率|千粒重|粒长|株高|\bhow\s+much\b|\bhow\s+many\b|\byield\b|\bcontent\b|\brate\b|\bpercentage\b|\bbrix\b)`,
	)
	outOfScopeDomainPattern = regexp.MustCompile(
		`(?i)(股票|股价|比特币|加密货币|足球|世界杯|NBA|电影票房|星座运势|量子引力|加密货币|\bbitcoin\b|\bstock\s+price\b|\bnba\b|\bhoroscope\b)`,
	)
	gateStopwords = map[string]struct{}{
		"什么": {}, "如何": {}, "怎么": {}, "怎样": {}, "为什么": {}, "请问": {}, "多少": {},
		"哪些": {}, "哪个": {}, "是否": {}, "有没有": {}, "关于": {}, "研究": {}, "分析": {},
		"情况": {}, "影响": {}, "作用": {}, "方法": {}, "技术": {}, "防治": {}, "标准": {},
		"对比": {}, "比较": {}, "相比": {}, "异同": {}, "差异": {}, "区别": {},
		"what": {}, "how": {}, "why": {}, "when": {}, "where": {}, "which": {}, "is": {},
		"are": {}, "the": {}, "of": {}, "in": {}, "for": {}, "to": {}, "and": {}, "or": {},
		"vs": {}, "versus": {}, "compare": {}, "comparison": {}, "between": {}, "with": {},
	}
	yearAnchorPattern = regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
)

// EvaluateEvidenceGate checks whether retrieved chunks cover the query's target
// crop, core entities, and requested factual attributes BEFORE invoking the LLM.
// When evidence is absent, off-topic, or out-of-scope, it triggers deterministic
// abstention so the pipeline clears citations and never fabricates or infers 0.
func EvaluateEvidenceGate(query string, entries []*EvidenceEntry, opts GateOptions) GateDecision {
	trimmedQuery := strings.TrimSpace(query)
	cat := opts.Catalog
	if cat == nil {
		cat = taxonomy.DefaultCatalog()
	}
	minCov := opts.MinCoverageRatio
	if minCov <= 0 {
		minCov = 0.25
	}

	nonEmpty := make([]*EvidenceEntry, 0, len(entries))
	for _, e := range entries {
		if e != nil && strings.TrimSpace(e.Content) != "" {
			if e.NormalizedContent == "" {
				e.NormalizedContent = NormalizeVerificationText(e.Content)
			}
			nonEmpty = append(nonEmpty, e)
		}
	}

	stats := EvidenceGateStats{
		InputCount:          len(nonEmpty),
		UndisclosedZeroRisk: numericFactAskPattern.MatchString(trimmedQuery),
	}

	// 1. Empty evidence pool -> immediate abstention.
	if len(nonEmpty) == 0 {
		return GateDecision{
			Abstain:          true,
			Reason:           "empty_evidence: zero retrieved chunks available",
			AbstentionAnswer: DefaultAbstentionAnswer,
			Stats:            stats,
		}
	}

	// 2. Explicit non-agronomic out-of-scope topic guard.
	if outOfScopeDomainPattern.MatchString(trimmedQuery) {
		stats.OutOfScope = true
		return GateDecision{
			Abstain:          true,
			Reason:           "out_of_scope_domain: query targets non-agronomic domain",
			AbstentionAnswer: DefaultAbstentionAnswer,
			Stats:            stats,
		}
	}

	// 3. Target crop coverage check: if the query explicitly asks about specific
	// crop(s) (e.g. blueberry, coffee, or sugarcane), at least one chunk must
	// mention the target crop (via any Latin/CN/EN/cultivar surface form).
	qDet := cat.DetectCrops(trimmedQuery)
	stats.TargetCrops = qDet.AllCrops
	if len(qDet.AllCrops) > 0 {
		evidenceCropSet := make(map[string]struct{})
		for _, e := range nonEmpty {
			cDet := cat.DetectCrops(e.Title + " " + e.Content)
			for _, c := range cDet.AllCrops {
				evidenceCropSet[c] = struct{}{}
			}
		}
		for _, tc := range qDet.AllCrops {
			if _, ok := evidenceCropSet[tc]; ok {
				stats.MatchedCrops = append(stats.MatchedCrops, tc)
			} else {
				stats.MissingTargetCrops = append(stats.MissingTargetCrops, tc)
			}
		}
		if len(stats.MatchedCrops) == 0 {
			stats.OutOfScope = true
			return GateDecision{
				Abstain: true,
				Reason: fmt.Sprintf(
					"crop_mismatch: query targets %v but retrieved evidence contains none of those crops",
					stats.TargetCrops,
				),
				AbstentionAnswer: DefaultAbstentionAnswer,
				Stats:            stats,
			}
		}
	}

	// 4. Core entity / attribute / year anchor coverage check (synonym-aware).
	termGroups := buildQueryConceptGroups(trimmedQuery, cat)
	stats.QueryTermCount = len(termGroups)
	if len(termGroups) == 0 {
		stats.CoverageRatio = 1.0
		stats.DirectMatchCount = len(nonEmpty)
		return GateDecision{
			Abstain:     false,
			KeptEntries: nonEmpty,
			Stats:       stats,
		}
	}

	matchedGroupIdx := make(map[int]bool, len(termGroups))
	var kept []*EvidenceEntry
	for _, e := range nonEmpty {
		haystack := strings.ToLower(e.Title + " " + e.NormalizedContent)
		chunkHits := 0
		for idx, group := range termGroups {
			if groupMatchesText(group, haystack) {
				matchedGroupIdx[idx] = true
				chunkHits++
			}
		}
		if chunkHits > 0 {
			stats.DirectMatchCount++
			kept = append(kept, e)
		}
	}

	stats.MatchedTermCount = len(matchedGroupIdx)
	stats.CoverageRatio = float64(stats.MatchedTermCount) / float64(stats.QueryTermCount)
	for idx, group := range termGroups {
		if !matchedGroupIdx[idx] && len(group) > 0 {
			stats.MissingKeyAnchors = append(stats.MissingKeyAnchors, group[0])
		}
	}

	// Check explicit calendar year anchor when numeric fact is requested:
	// e.g. asking "2029年广西甘蔗糖分是多少" when corpus only has 2020-2023 must abstain
	// rather than guessing or returning 0!
	queryYears := yearAnchorPattern.FindAllString(trimmedQuery, -1)
	if len(queryYears) > 0 && stats.UndisclosedZeroRisk {
		yearMatched := false
		for _, y := range queryYears {
			for _, e := range nonEmpty {
				if strings.Contains(e.Content, y) || strings.Contains(e.Title, y) {
					yearMatched = true
					break
				}
			}
		}
		if !yearMatched {
			return GateDecision{
				Abstain: true,
				Reason: fmt.Sprintf(
					"missing_year_evidence: requested year(s) %v absent from retrieved evidence",
					queryYears,
				),
				AbstentionAnswer: DefaultAbstentionAnswer,
				Stats:            stats,
			}
		}
	}

	// If zero query concepts matched OR a multi-concept query only matched the
	// crop name itself while missing every requested attribute/entity (e.g.
	// asking "甘蔗咖啡因含量是多少" where "甘蔗" matches but "咖啡因" is 100% absent),
	// abstain cleanly!
	nonCropTotal := 0
	nonCropMatched := 0
	cropSurfaceSet := buildCropSurfaceSet(qDet.AllCrops, cat)
	for idx, group := range termGroups {
		if isPureCropGroup(group, cropSurfaceSet) {
			continue
		}
		nonCropTotal++
		if matchedGroupIdx[idx] {
			nonCropMatched++
		}
	}

	if stats.MatchedTermCount == 0 ||
		stats.CoverageRatio < minCov ||
		(nonCropTotal > 0 && nonCropMatched == 0) {
		return GateDecision{
			Abstain: true,
			Reason: fmt.Sprintf(
				"insufficient_attribute_coverage: matched %d/%d concepts (non-crop %d/%d), missing=%v",
				stats.MatchedTermCount, stats.QueryTermCount, nonCropMatched, nonCropTotal, stats.MissingKeyAnchors,
			),
			AbstentionAnswer: DefaultAbstentionAnswer,
			Stats:            stats,
		}
	}

	if len(kept) == 0 {
		kept = nonEmpty
	}
	return GateDecision{
		Abstain:     false,
		KeptEntries: kept,
		Stats:       stats,
	}
}

func buildQueryConceptGroups(query string, cat *taxonomy.Catalog) [][]string {
	var groups [][]string
	usedLower := make(map[string]bool)

	// 1. Ontology-backed concepts (each matched entry expands to all its bilingual synonyms).
	entries, hits := cat.MatchText(query)
	for i, e := range entries {
		forms := e.AllSurfaceForms()
		if len(forms) == 0 {
			continue
		}
		groups = append(groups, forms)
		usedLower[strings.ToLower(hits[i])] = true
		for _, f := range forms {
			usedLower[strings.ToLower(f)] = true
		}
	}

	// 2. Remaining salient lexical tokens (ASCII words >= 2 chars, CJK bigrams/chunks).
	tokens := extractSalientQueryTerms(query)
	for _, tok := range tokens {
		lt := strings.ToLower(tok)
		if usedLower[lt] {
			continue
		}
		// Skip if already substring of a matched ontology surface in query.
		alreadyCovered := false
		for covered := range usedLower {
			if len(covered) >= len(lt) && strings.Contains(covered, lt) {
				alreadyCovered = true
				break
			}
		}
		if alreadyCovered {
			continue
		}
		usedLower[lt] = true
		groups = append(groups, []string{tok})
	}
	return groups
}

func extractSalientQueryTerms(query string) []string {
	var out []string
	var cur strings.Builder
	curHan := false

	flush := func() {
		if cur.Len() == 0 {
			return
		}
		raw := strings.TrimSpace(cur.String())
		cur.Reset()
		if raw == "" {
			return
		}
		if !curHan {
			low := strings.ToLower(raw)
			if _, stop := gateStopwords[low]; !stop && len(low) >= 2 {
				out = append(out, raw)
			}
			return
		}
		// Strip common Chinese question/glue characters and split into salient segments.
		cleaned := trimChineseQuestionGlue(raw)
		for _, seg := range cleaned {
			if _, stop := gateStopwords[seg]; stop {
				continue
			}
			if utf8.RuneCountInString(seg) >= 2 {
				out = append(out, seg)
			}
		}
	}

	for _, r := range query {
		switch {
		case unicode.Is(unicode.Han, r):
			if cur.Len() > 0 && !curHan {
				flush()
			}
			curHan = true
			cur.WriteRune(r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '/':
			if cur.Len() > 0 && curHan {
				flush()
			}
			curHan = false
			cur.WriteRune(r)
		default:
			flush()
		}
	}
	flush()
	return out
}

var chineseGlueSplitRe = regexp.MustCompile(`(什么是|是什么|是多少|多少|如何|怎么|怎样|为什么|有哪些|哪些|哪个|的|与|和|及|在|中|对|与否|是否|吗|呢|了)`)

func trimChineseQuestionGlue(s string) []string {
	parts := chineseGlueSplitRe.Split(s, -1)
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if utf8.RuneCountInString(p) < 2 {
			continue
		}
		// Further split overly long continuous CJK spans (>4 runes) into overlapping
		// 2-3 rune windows only if needed, otherwise keep concise domain noun phrase.
		runes := []rune(p)
		if len(runes) <= 5 {
			out = append(out, p)
			continue
		}
		for i := 0; i+2 <= len(runes); i += 2 {
			end := min(len(runes), i+3)
			seg := string(runes[i:end])
			if _, stop := gateStopwords[seg]; !stop {
				out = append(out, seg)
			}
		}
	}
	return out
}

func groupMatchesText(group []string, lowerHaystack string) bool {
	for _, form := range group {
		nf := NormalizeVerificationText(form)
		if nf != "" && strings.Contains(lowerHaystack, nf) {
			return true
		}
	}
	return false
}

func buildCropSurfaceSet(crops []string, cat *taxonomy.Catalog) map[string]struct{} {
	set := make(map[string]struct{})
	if len(crops) == 0 {
		return set
	}
	cropLookup := make(map[string]struct{}, len(crops))
	for _, c := range crops {
		cropLookup[c] = struct{}{}
	}
	for _, e := range cat.Entries() {
		if e.Category != taxonomy.CategoryCrop {
			continue
		}
		if _, ok := cropLookup[e.Crop]; ok {
			for _, f := range e.AllSurfaceForms() {
				set[strings.ToLower(f)] = struct{}{}
			}
		}
	}
	return set
}

func isPureCropGroup(group []string, cropSurfaces map[string]struct{}) bool {
	if len(group) == 0 || len(cropSurfaces) == 0 {
		return false
	}
	for _, g := range group {
		if _, ok := cropSurfaces[strings.ToLower(strings.TrimSpace(g))]; ok {
			return true
		}
	}
	return false
}
