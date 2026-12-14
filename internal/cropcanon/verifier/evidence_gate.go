// SPDX-License-Identifier: MIT
package verifier

import (
	"fmt"
	"regexp"
	"slices"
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
	provinceNames     = map[string]string{
		"北京": "beijing", "天津": "tianjin", "河北": "hebei", "山西": "shanxi", "内蒙古": "inner mongolia",
		"辽宁": "liaoning", "吉林": "jilin", "黑龙江": "heilongjiang", "上海": "shanghai", "江苏": "jiangsu",
		"浙江": "zhejiang", "安徽": "anhui", "福建": "fujian", "江西": "jiangxi", "山东": "shandong",
		"河南": "henan", "湖北": "hubei", "湖南": "hunan", "广东": "guangdong", "广西": "guangxi",
		"海南": "hainan", "重庆": "chongqing", "四川": "sichuan", "贵州": "guizhou", "云南": "yunnan",
		"西藏": "tibet", "陕西": "shaanxi", "甘肃": "gansu", "青海": "qinghai", "宁夏": "ningxia",
		"新疆": "xinjiang", "台湾": "taiwan", "香港": "hong kong", "澳门": "macao",
	}
	provinceAnchor = func() *regexp.Regexp {
		var names []string
		for cn, en := range provinceNames {
			names = append(names, cn, `\b`+en+`\b`)
		}
		return regexp.MustCompile(strings.Join(names, "|"))
	}()
	regionalMetrics = [][]string{
		{"产量", "production", "output"}, {"面积", "area"}, {"单产", "单位面积产量", "yield"},
		{"产值", "production value"}, {"糖分", "含糖量", "sucrose content"},
	}
	// Only entire, content-free answer instructions qualify. A qualifier such
	// as "请列出云南的产量" must still contribute its region and metric.
	presentationClause = regexp.MustCompile(`^请?(?:` +
		`(?:依据|根据)(?:书籍或论文|论文或书籍|文献|资料)(?:列出|注明|给出)证据(?:和|及)页码|` +
		`(?:列出|列举)[一二两三四五六七八九十0-9]+[项条点个](?:并(?:标明|注明|标注|给出)(?:出处|来源))?|` +
		`(?:标明|注明|标注|给出|附上)(?:引用)?(?:出处|来源)|(?:用表格|以表格形式|分点)(?:回答|列出|展示)|` +
		`用[一二两三四五六七八九十1-9]句话?回答|每句附(?:英文)?原文短引(?:和|及)对应来源|` +
		`(?:只|仅)回答(?:材料|资料|文献|证据)支持的内容|(?:限|不超过|控制在)\s*[0-9]+\s*字(?:以内|内)?` +
		`)$`)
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

	// Identifiers cannot be replaced by broad topical similarity.
	if missing := missingIdentifiers(trimmedQuery, nonEmpty, cat); len(missing) > 0 {
		stats.MissingKeyAnchors = missing
		return GateDecision{Abstain: true, Reason: "missing_identifier: " + strings.Join(missing, ", "),
			AbstentionAnswer: DefaultAbstentionAnswer, Stats: stats}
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
	culture := make(map[int]*regexp.Regexp)
	for i, group := range termGroups {
		for _, c := range cultureConcepts {
			if len(group) > 0 && group[0] == c.zh {
				culture[i] = c.pattern
				break
			}
		}
	}
	var kept []*EvidenceEntry
	for _, e := range nonEmpty {
		haystack := strings.ToLower(e.Title + " " + e.NormalizedContent)
		if len(culture) > 0 && len(stats.TargetCrops) == 1 {
			crops := cat.DetectCrops(haystack).AllCrops
			if len(crops) > 0 && !slices.Contains(crops, stats.TargetCrops[0]) {
				continue
			}
		}
		chunkHits := 0
		for idx, group := range termGroups {
			var matches bool
			if pattern := culture[idx]; pattern != nil {
				matches = pattern.MatchString(haystack)
			} else {
				matches = groupMatchesText(group, haystack)
			}
			if matches {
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

	if stats.UndisclosedZeroRisk {
		for _, region := range provinceAnchor.FindAllString(strings.ToLower(trimmedQuery), -1) {
			if !hasRegionalEvidence(region, trimmedQuery, queryYears, stats.TargetCrops, nonEmpty, cat) {
				return GateDecision{Abstain: true, Reason: "missing_regional_evidence: " + region,
					AbstentionAnswer: DefaultAbstentionAnswer, Stats: stats}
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

	// A broad tissue-culture heading cannot stand in for either process.
	// When both processes are named, the umbrella term need not be repeated.
	if len(culture) > 0 {
		for i, group := range termGroups {
			if matchedGroupIdx[i] || isPureCropGroup(group, cropSurfaceSet) {
				continue
			}
			// A topic match cannot stand in for a missing requested measurement.
			if (culture[i] != nil && (group[0] != "组织培养" || len(culture) == 1)) || stats.UndisclosedZeroRisk {
				return GateDecision{Abstain: true, Reason: "missing_culture_evidence: " + group[0],
					AbstentionAnswer: DefaultAbstentionAnswer, Stats: stats}
			}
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

func mentionsRegion(text, region string) bool {
	for _, name := range provinceAnchor.FindAllString(text, -1) {
		if name == region || provinceNames[name] == region || provinceNames[region] == name {
			return true
		}
	}
	return false
}

// A regional fact cannot borrow its year, crop or metric from another province.
// Multi-year and multi-crop comparisons may cite several independent entries.
func hasRegionalEvidence(region, query string, years, crops []string, entries []*EvidenceEntry, cat *taxonomy.Catalog) bool {
	var metrics [][]string
	query = strings.ReplaceAll(query, "单位面积产量", "单产")
	for _, forms := range regionalMetrics {
		if groupMatchesText(forms, strings.ToLower(query)) {
			metrics = append(metrics, forms)
		}
	}
	for _, e := range entries {
		text := strings.ToLower(e.Title + " " + e.Content)
		// A multi-province report title must not relabel a row explicitly
		// identifying another province. Use the title only for unlabelled rows.
		location := strings.ToLower(e.Content)
		if !provinceAnchor.MatchString(location) {
			location = strings.ToLower(e.Title)
		}
		if !mentionsRegion(location, region) || (len(years) == 1 && !strings.Contains(text, years[0])) {
			continue
		}
		if len(crops) == 1 && !slices.Contains(cat.DetectCrops(text).AllCrops, crops[0]) {
			continue
		}
		if len(metrics) == 1 && !groupMatchesText(metrics[0], text) {
			continue
		}
		return true
	}
	return false
}

// Match complete bilingual terms before splitting CJK runs into windows.
// These are retrieval anchors, not assertions about cause or necessity.
var cultureConcepts = []struct {
	zh, en  string
	pattern *regexp.Regexp
}{
	{"组织培养", "tissue culture", regexp.MustCompile(`(?i)组织培养|\btissue[\s-]+cultures?\b`)},
	{"体细胞胚胎发生", "somatic embryogenesis", regexp.MustCompile(`(?i)体细胞胚胎?发生|\bsomatic[\s-]+embryogenesis\b`)},
	{"愈伤组织诱导", "callus induction", regexp.MustCompile(`(?i)愈伤组织诱导|诱导(?:胚性)?愈伤组织|\b(?:callus\s+induction|induction\s+of\s+(?:embryogenic\s+)?callus)\b`)},
}

// CultureSearchTerms returns the named concepts once each in stable search order.
func CultureSearchTerms(query string) []string {
	var terms []string
	for _, c := range cultureConcepts {
		if c.pattern.MatchString(query) {
			terms = append(terms, c.en)
		}
	}
	return terms
}

// MatchesCultureTerm checks a single bilingual concept against evidence text.
func MatchesCultureTerm(term, body string) bool {
	term = strings.TrimSpace(term)
	if term == "" {
		return false
	}
	for _, c := range cultureConcepts {
		if c.pattern.FindString(term) == term {
			return c.pattern.MatchString(body)
		}
	}
	return false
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
	remaining := withoutPresentationClauses(query)
	for _, c := range cultureConcepts {
		if c.pattern.MatchString(remaining) {
			groups = append(groups, []string{c.zh})
			usedLower[c.zh] = true
			remaining = c.pattern.ReplaceAllString(remaining, " ")
		}
	}
	tokens := extractSalientQueryTerms(remaining)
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

// Keep the original query for ontology, crop, year and safety checks. Filter
// formatting only before the lexical tokenizer breaks phrases into windows.
func withoutPresentationClauses(query string) string {
	clauses := strings.FieldsFunc(query, func(r rune) bool {
		return strings.ContainsRune("，,。！？!?；;\n", r)
	})
	kept := clauses[:0]
	for _, clause := range clauses {
		if !presentationClause.MatchString(strings.TrimSpace(clause)) {
			kept = append(kept, clause)
		}
	}
	if len(kept) == 0 || len(kept) == len(clauses) {
		return query
	}
	return strings.Join(kept, " ")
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

var chineseGlueSplitRe = regexp.MustCompile(`(有什么关系|有何关系|是什么关系|什么是|是什么|是多少|多少|如何|怎么|怎样|为什么|有哪些|哪些|哪个|的|与|和|及|在|中|对|与否|是否|吗|呢|了)`)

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
