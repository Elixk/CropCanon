// SPDX-License-Identifier: MIT
package verifier

import (
	"context"
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// VerificationStatus enumerates CropCanon's canonical tri-state verification outcomes.
type VerificationStatus string

const (
	StatusSupported   VerificationStatus = "supported"
	StatusUnsupported VerificationStatus = "unsupported"
	StatusAbstained   VerificationStatus = "abstained"
)

// ConflictType categorizes a concrete post-generation verification failure.
type ConflictType string

const (
	ConflictQuoteMismatch   ConflictType = "quote_mismatch"
	ConflictNumericMismatch ConflictType = "numeric_mismatch"
	ConflictMagnitudeError  ConflictType = "magnitude_error"
	ConflictAnchorMismatch  ConflictType = "anchor_mismatch"
	ConflictNegationFlip    ConflictType = "negation_flip"
	ConflictUndisclosedZero ConflictType = "undisclosed_as_zero"
	ConflictMissingEvidence ConflictType = "missing_evidence"
	ConflictLettuceSpan     ConflictType = "lettucedetect_span"
)

// ConflictItem records an auditable discrepancy between an answer claim and evidence.
type ConflictItem struct {
	SentenceIndex int          `json:"sentence_index"`
	Type          ConflictType `json:"type"`
	ClaimValue    string       `json:"claim_value,omitempty"`
	EvidenceValue string       `json:"evidence_value,omitempty"`
	CitationIDs   []string     `json:"citation_ids,omitempty"`
	Detail        string       `json:"detail"`
}

// SentenceVerification captures per-sentence verification diagnostics.
type SentenceVerification struct {
	Index           int            `json:"index"`
	Sentence        string         `json:"sentence"`
	Supported       bool           `json:"supported"`
	CitedIDs        []string       `json:"cited_ids,omitempty"`
	MatchedCitation string         `json:"matched_citation,omitempty"`
	OverlapScore    float64        `json:"overlap_score"`
	QuoteVerified   bool           `json:"quote_verified,omitempty"`
	Conflicts       []ConflictItem `json:"conflicts,omitempty"`
}

// VerificationResult is the structured payload emitted over SSE response_type="verification".
type VerificationResult struct {
	Status            VerificationStatus     `json:"status"`
	Abstained         bool                   `json:"abstained"`
	Summary           string                 `json:"summary"`
	SentenceChecks    []SentenceVerification `json:"sentence_checks,omitempty"`
	Conflicts         []ConflictItem         `json:"conflicts,omitempty"`
	VerifiedCitations []string               `json:"verified_citations"`
	CitationsCleared  bool                   `json:"citations_cleared"`
	EvidenceGateStats *EvidenceGateStats     `json:"evidence_gate_stats,omitempty"`
	LettuceDetectUsed bool                   `json:"lettucedetect_used"`
	Warnings          []string               `json:"warnings,omitempty"`
}

// VerifyOptions configures post-generation answer verification.
type VerifyOptions struct {
	RelativeTolerance float64 // defaults to 0.01 (1%)
	LettuceClient     *LettuceDetectClient
	GateStats         *EvidenceGateStats
}

var (
	inlineCitationRe   = regexp.MustCompile(`\[(S\d+)\]`)
	kbTagRe            = regexp.MustCompile(`(?i)<kb\b[^>]*/?>`)
	kbChunkIDAttrRe    = regexp.MustCompile(`(?i)\bchunk_id\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	nonKBModelTagRe    = regexp.MustCompile(`(?i)<(?:ref|web)\b[^>]*/?>`)
	modelHandleStripRe = regexp.MustCompile(`(?i)(<(?:ref|kb|web)\b[^>]*/?>|\[S\d+\]|chunk://\d+|doc://\d+|kb://\d+)`)
	verbatimQuoteRe    = regexp.MustCompile(`[“"「『]([^”"」』]{12,})[”"」』]`)
	listItemPrefixRe   = regexp.MustCompile(`(?m)^\s*(?:[-*•]\s*)?(?:\d{1,2}[.、)）]|[(（]\d{1,2}[)）])\s+`)
	pageOrdinalRe      = regexp.MustCompile(`(?i)(?:第\s*\d+\s*页|\bpages?\s*\d+\b)`)
	numberTokenRe      = regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(-?\d[\d,]*(?:\.\d+)?)\s*(%|‰|t/ha|kg/ha|kg/mu|kg/亩|吨/公顷|公斤/亩|万亩|万吨|亿元|mg/L|mg/kg|g/kg|thousand|million|billion|cm|mm|kt|Mt|Gt|m|千|万|百万|亿|十亿)?`)
	codeAnchorRe       = regexp.MustCompile(`\b(?:[A-Z]{2,}[0-9]{1,4}(?:-[0-9]+)?|(?:NY|GB|DB)[/T\s-]*[0-9]{3,6}(?:-[0-9]{4})?|CO_[0-9]{3}(?::[0-9]+)?|TO:[0-9]{4,7})\b`)
	undisclosedMarker  = regexp.MustCompile(`(?i)(未披露|未测定|未见报道|未检出数据|暂缺|不详|\bn/?a\b|\bnot\s+reported\b|\bundisclosed\b|\bnot\s+available\b)`)
	abstentionPhraseRe = regexp.MustCompile(`(?i)(无法回答|不予作答|未披露目标|证据不足以回答|资料不足|超出知识库收录范围|未找到相关证据|无法判定|应当弃权|应弃权|暂不作出支持性结论|无法支持该主张|无法评估的原因|\bunable\s+to\s+answer\b|\binsufficient\s+evidence\b|\bcannot\s+be\s+determined\s+from\s+the\s+provided\b|\babstain(?:ed|ing)?\b)`)
)

type parsedNumber struct {
	Raw        string
	Value      float64
	Unit       string
	IsPercent  bool
	IsYear     bool
	ScaledBase float64 // normalized value when Chinese/English multiplier word attached
	start, end int     // byte offsets in the original sentence
}

// VerifyQuote70 checks whether a normalized up-to-70-character prefix/probe of
// quote exists verbatim in at least one evidence entry (clean-room port of
// enterprise-rag-challenge verify_quote).
func VerifyQuote70(quote string, entries []*EvidenceEntry) (bool, string, string) {
	cleanQuote := NormalizeVerificationText(modelHandleStripRe.ReplaceAllString(quote, " "))
	if utf8.RuneCountInString(cleanQuote) < 8 {
		return false, "", "quote missing or too short"
	}
	probe := truncateRunes(cleanQuote, 70)
	for _, e := range entries {
		if e == nil {
			continue
		}
		normEv := e.NormalizedContent
		if normEv == "" {
			normEv = NormalizeVerificationText(e.Content)
		}
		if probe != "" && strings.Contains(normEv, probe) {
			return true, e.CitationID, fmt.Sprintf("verified 70-char quote in %s", e.Label)
		}
	}
	return false, "", "70-char normalized quote probe not found in cited evidence"
}

// VerifyAnswer performs sentence-by-sentence post-generation verification over
// answer against entries, enforcing 70-char quote checks, 1/1e3/1e6/1e9 scale
// 1%-tolerance numeric checks, exact code/year anchors, negation polarity flip
// detection, undisclosed-as-zero protection, and optional LettuceDetect hook.
func VerifyAnswer(
	ctx context.Context,
	query string,
	answer string,
	entries []*EvidenceEntry,
	opts VerifyOptions,
) VerificationResult {
	tol := opts.RelativeTolerance
	if tol <= 0 {
		tol = 0.01
	}

	trimmed := strings.TrimSpace(answer)
	if trimmed == "" || isAbstentionText(trimmed) {
		return VerificationResult{
			Status:            StatusAbstained,
			Abstained:         true,
			Summary:           "Answer abstained due to insufficient or out-of-scope evidence; citations cleared.",
			VerifiedCitations: []string{},
			CitationsCleared:  true,
			EvidenceGateStats: opts.GateStats,
		}
	}

	nonEmptyEntries := make([]*EvidenceEntry, 0, len(entries))
	byID := make(map[string]*EvidenceEntry, len(entries))
	byChunkID := make(map[string]*EvidenceEntry, len(entries)*2)
	for _, e := range entries {
		if e == nil || strings.TrimSpace(e.Content) == "" {
			continue
		}
		if e.NormalizedContent == "" {
			e.NormalizedContent = NormalizeVerificationText(e.Content)
		}
		nonEmptyEntries = append(nonEmptyEntries, e)
		if e.CitationID != "" {
			byID[strings.ToUpper(e.CitationID)] = e
		}
		if cidKey := strings.TrimSpace(e.ChunkID); cidKey != "" {
			byChunkID[cidKey] = e
			byChunkID[strings.ToLower(cidKey)] = e
		}
	}

	if len(nonEmptyEntries) == 0 {
		return VerificationResult{
			Status:            StatusUnsupported,
			Summary:           "Answer makes factual claims without any available evidence chunks.",
			Conflicts:         []ConflictItem{{SentenceIndex: 0, Type: ConflictMissingEvidence, Detail: "zero evidence chunks available for factual answer"}},
			VerifiedCitations: []string{},
			EvidenceGateStats: opts.GateStats,
		}
	}

	// Normalize expanded modelcontext <kb ... chunk_id="..." /> tags into [Sn] handles
	// and strip <web .../> / <ref .../> tags BEFORE sentence splitting so periods inside
	// document titles or URLs never split a citation tag across sentences or leak UUID digits.
	normalizedText := rewriteExpandedCitationTags(trimmed, byChunkID)

	sentences := splitClaimSentences(normalizedText)
	if len(sentences) == 0 {
		sentences = []string{normalizedText}
	}

	var checks []SentenceVerification
	var allConflicts []ConflictItem
	verifiedSet := make(map[string]struct{})
	var verifiedList []string

	recordCitation := func(cid string) {
		if cid == "" {
			return
		}
		if _, ok := verifiedSet[cid]; !ok {
			verifiedSet[cid] = struct{}{}
			verifiedList = append(verifiedList, cid)
		}
	}

	var grades gradeTable
	for idx, sent := range sentences {
		citedIDs := extractCitedIDs(sent)
		scopedEntries := resolveSentenceEvidence(citedIDs, byID, nonEmptyEntries)
		cleanSent := strings.TrimSpace(modelHandleStripRe.ReplaceAllString(sent, " "))
		if idx+2 < len(sentences) && gradeHeading.MatchString(strings.TrimSpace(sentences[idx+1])) &&
			gradeDivider.MatchString(strings.TrimSpace(sentences[idx+2])) {
			cleanSent = gradeListPrefix.ReplaceAllString(cleanSent, "$1")
		}
		if cleanSent == "" {
			continue
		}

		sv, row := grades.check(sentences, idx, cleanSent, citedIDs, byID)
		if !row {
			sv = verifySingleSentence(idx, cleanSent, citedIDs, scopedEntries, tol)
		}
		checks = append(checks, sv)
		if sv.Supported && sv.MatchedCitation != "" {
			recordCitation(sv.MatchedCitation)
			for _, cid := range sv.CitedIDs {
				if _, exists := byID[cid]; exists {
					recordCitation(cid)
				}
			}
		}
		allConflicts = append(allConflicts, sv.Conflicts...)
	}

	res := VerificationResult{
		Status:            StatusSupported,
		SentenceChecks:    checks,
		Conflicts:         allConflicts,
		VerifiedCitations: verifiedList,
		EvidenceGateStats: opts.GateStats,
	}
	if res.VerifiedCitations == nil {
		res.VerifiedCitations = []string{}
	}

	// Optional pluggable LettuceDetect HTTP Hook (fail-open on error).
	if opts.LettuceClient != nil && opts.LettuceClient.Enabled() {
		contexts := make([]string, 0, len(nonEmptyEntries))
		for _, e := range nonEmptyEntries {
			contexts = append(contexts, e.Content)
		}
		cleanFullAnswer := strings.TrimSpace(modelHandleStripRe.ReplaceAllString(normalizedText, " "))
		if cleanFullAnswer == "" {
			cleanFullAnswer = trimmed
		}
		spans, err := opts.LettuceClient.Check(ctx, query, contexts, cleanFullAnswer)
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("lettucedetect_fail_open: %v", err))
		} else {
			res.LettuceDetectUsed = true
			for _, sp := range spans {
				res.Conflicts = append(res.Conflicts, ConflictItem{
					SentenceIndex: 0,
					Type:          ConflictLettuceSpan,
					ClaimValue:    sp.Text,
					Detail:        fmt.Sprintf("LettuceDetect flagged hallucinated span %q (confidence=%.2f)", sp.Text, sp.Confidence),
				})
			}
		}
	}

	if len(res.Conflicts) > 0 {
		res.Status = StatusUnsupported
		res.Summary = fmt.Sprintf("Detected %d verification conflict(s) across %d claim sentence(s).", len(res.Conflicts), len(checks))
	} else {
		res.Status = StatusSupported
		res.Summary = fmt.Sprintf("All %d claim sentence(s) verified against cited agronomic evidence.", len(checks))
	}
	return res
}

func verifySingleSentence(
	idx int,
	cleanSent string,
	citedIDs []string,
	candidates []*EvidenceEntry,
	tol float64,
) SentenceVerification {
	sv := SentenceVerification{
		Index:    idx,
		Sentence: cleanSent,
		CitedIDs: citedIDs,
	}
	if len(candidates) == 0 {
		sv.Conflicts = append(sv.Conflicts, ConflictItem{
			SentenceIndex: idx,
			Type:          ConflictMissingEvidence,
			CitationIDs:   citedIDs,
			Detail:        "referenced citation handle does not exist in evidence registry",
		})
		return sv
	}

	normSent := NormalizeVerificationText(cleanSent)

	// Pick best-matching evidence chunk by 70-char window / token overlap.
	bestEntry, bestOverlap, directQuoteOK := selectBestEvidenceForSentence(cleanSent, normSent, candidates)
	sv.OverlapScore = math.Round(bestOverlap*1000) / 1000
	sv.QuoteVerified = directQuoteOK
	if bestEntry != nil {
		sv.MatchedCitation = bestEntry.CitationID
	}

	// 1. Explicit verbatim quote check (>= 12 chars inside quotes must match 70-char normalized probe).
	quotes := verbatimQuoteRe.FindAllStringSubmatch(cleanSent, -1)
	for _, qm := range quotes {
		if len(qm) < 2 {
			continue
		}
		ok, matchedCID, detail := VerifyQuote70(qm[1], candidates)
		if !ok {
			sv.Conflicts = append(sv.Conflicts, ConflictItem{
				SentenceIndex: idx,
				Type:          ConflictQuoteMismatch,
				ClaimValue:    truncateRunes(qm[1], 70),
				CitationIDs:   citedIDs,
				Detail:        detail,
			})
		} else {
			sv.QuoteVerified = true
			if sv.MatchedCitation == "" {
				sv.MatchedCitation = matchedCID
			}
		}
	}

	// Combine candidate evidence text for anchor & numeric verification.
	var combinedRaw strings.Builder
	for _, e := range candidates {
		combinedRaw.WriteString(e.Title)
		combinedRaw.WriteByte('\n')
		combinedRaw.WriteString(e.Content)
		combinedRaw.WriteByte('\n')
	}
	allEvRaw := combinedRaw.String()
	// Bind a numeric assertion to one evidence sentence/row with its year and
	// named codes. Pooling numbers across unrelated rows accepts swapped years.
	numericEvidence := boundNumericEvidence(cleanSent, candidates)
	evNumbers := extractNumbers(numericEvidence)

	// 2. Alphanumeric cultivar / standard / ontology code anchor verification.
	for _, id := range missingIdentifiers(cleanSent, candidates, nil) {
		sv.Conflicts = append(sv.Conflicts, ConflictItem{SentenceIndex: idx, Type: ConflictAnchorMismatch,
			ClaimValue: id, CitationIDs: citedIDs, Detail: "identifier absent from cited evidence: " + id})
	}
	claimCodes := codeAnchorRe.FindAllString(maskIDs(cleanSent, measurementIDs), -1)
	upperEv := strings.ToUpper(allEvRaw)
	for _, code := range claimCodes {
		normCode := strings.ToUpper(strings.TrimSpace(code))
		if regexp.MustCompile(`^S\d+$`).MatchString(normCode) {
			continue
		}
		if !strings.Contains(upperEv, normCode) {
			sv.Conflicts = append(sv.Conflicts, ConflictItem{
				SentenceIndex: idx,
				Type:          ConflictAnchorMismatch,
				ClaimValue:    code,
				CitationIDs:   citedIDs,
				Detail:        fmt.Sprintf("code/cultivar/standard anchor %q not present in cited evidence", code),
			})
		}
	}

	// 3. Numeric, Calendar Year, Magnitude (1/1e3/1e6/1e9), and Undisclosed-as-Zero checks.
	claimNumbers := extractNumbers(cleanSent)
	if len(claimNumbers) == 2 && matchesThresholdPair(cleanSent, candidates, citedIDs, &sv) {
		// Both operands were checked together, including units and logical connector.
		claimNumbers = nil
	}
	for _, cn := range claimNumbers {
		// 3a. 4-digit calendar year must match exactly.
		if cn.IsYear {
			yearFound := false
			for _, en := range evNumbers {
				if en.Raw == cn.Raw || math.Abs(en.Value-cn.Value) < 1e-6 {
					yearFound = true
					break
				}
			}
			if !yearFound && !strings.Contains(allEvRaw, cn.Raw) {
				sv.Conflicts = append(sv.Conflicts, ConflictItem{
					SentenceIndex: idx,
					Type:          ConflictAnchorMismatch,
					ClaimValue:    cn.Raw,
					CitationIDs:   citedIDs,
					Detail:        fmt.Sprintf("year anchor %s not found in cited evidence", cn.Raw),
				})
			}
			continue
		}
		comparable, bound := bindComparableNumbers(cleanSent, numericEvidence, cn, claimNumbers, evNumbers)
		if !bound {
			sv.Conflicts = append(sv.Conflicts, ConflictItem{
				SentenceIndex: idx, Type: ConflictNumericMismatch, ClaimValue: strings.TrimSpace(cn.Raw + " " + cn.Unit),
				CitationIDs: citedIDs, Detail: "same-dimension values cannot be bound to a unique local label in the cited evidence",
			})
			continue
		}

		// 3b. Undisclosed-as-zero guard: claiming 0 when evidence never discloses an
		// explicit non-undisclosed 0 value.
		if math.Abs(cn.Value) < 1e-12 {
			hasDisclosedZero := false
			if !undisclosedMarker.MatchString(numericEvidence) {
				for _, en := range comparable {
					if math.Abs(en.Value) < 1e-12 {
						hasDisclosedZero = true
						break
					}
				}
			}
			if !hasDisclosedZero {
				sv.Conflicts = append(sv.Conflicts, ConflictItem{
					SentenceIndex: idx,
					Type:          ConflictUndisclosedZero,
					ClaimValue:    cn.Raw,
					CitationIDs:   citedIDs,
					Detail:        "claim reports 0 for a metric whose value is undisclosed/absent in evidence",
				})
			}
			continue
		}

		// 3c. Scale-aware numeric match (1, 1e3, 1e6, 1e9) with strict 1% relative tolerance,
		// explicitly distinguishing 10x/0.1x/100x magnitude errors from numeric tampering.
		matched, magErr, closestEv := matchNumberAgainstEvidence(cn, comparable, tol)
		if !matched {
			cType := ConflictNumericMismatch
			detail := fmt.Sprintf("claim number %s%s not supported by evidence (closest=%s)", cn.Raw, cn.Unit, closestEv)
			if magErr {
				cType = ConflictMagnitudeError
				detail = fmt.Sprintf("magnitude error on %s%s vs evidence %s (not a valid 1/1e3/1e6/1e9 unit conversion)", cn.Raw, cn.Unit, closestEv)
			}
			sv.Conflicts = append(sv.Conflicts, ConflictItem{
				SentenceIndex: idx,
				Type:          cType,
				ClaimValue:    strings.TrimSpace(cn.Raw + " " + cn.Unit),
				EvidenceValue: closestEv,
				CitationIDs:   citedIDs,
				Detail:        detail,
			})
		}
	}

	// 4. Negation polarity flip check against best-matching clause in evidence.
	if negConflict := detectNegationFlip(idx, cleanSent, citedIDs, candidates); negConflict != nil {
		sv.Conflicts = append(sv.Conflicts, *negConflict)
	}

	// 5. Minimum lexical grounding check when sentence carries neither numbers nor quotes.
	// When translating across CJK/Latin scripts, raw token overlap over CJK bigrams
	// against English prose is naturally near zero; verify via passed numeric assertions,
	// shared Latin/code anchors, or bilingual agronomy anchor concepts instead.
	if len(sv.Conflicts) == 0 && !sv.QuoteVerified && bestOverlap < 0.20 {
		crossScriptGrounded := bestEntry != nil &&
			isCrossScriptPair(cleanSent, bestEntry.Content) &&
			hasCrossScriptGrounding(cleanSent, bestEntry, claimNumbers)
		if !crossScriptGrounded {
			sv.Conflicts = append(sv.Conflicts, ConflictItem{
				SentenceIndex: idx,
				Type:          ConflictQuoteMismatch,
				ClaimValue:    truncateRunes(cleanSent, 70),
				CitationIDs:   citedIDs,
				Detail:        fmt.Sprintf("insufficient lexical/span grounding in cited evidence (overlap=%.2f)", bestOverlap),
			})
		}
	}

	sv.Supported = len(sv.Conflicts) == 0
	return sv
}

var crossScriptAgronomyPairs = [][2]string{
	{"甘蔗", "sugarcane"}, {"甘蔗", "saccharum"}, {"蔗糖", "sucrose"}, {"蔗糖", "sugar"},
	{"玉米", "maize"}, {"玉米", "corn"}, {"玉米", "zea"}, {"水稻", "rice"}, {"水稻", "oryza"},
	{"小麦", "wheat"}, {"大豆", "soybean"}, {"产量", "yield"}, {"单产", "yield"},
	{"抗性", "resistance"}, {"抗病", "resistant"}, {"感病", "susceptible"}, {"病害", "disease"},
	{"叶枯", "leaf blight"}, {"黑穗", "smut"}, {"花叶", "mosaic"}, {"基因", "gene"},
	{"基因组", "genome"}, {"转录组", "transcriptome"}, {"表型", "phenotyp"}, {"变异", "variation"},
	{"遗传", "genetic"}, {"育种", "breeding"}, {"品种", "cultivar"}, {"品种", "variety"},
	{"杂交", "cross"}, {"亲本", "parent"}, {"群体", "population"}, {"标记", "marker"},
	{"类胡萝卜素", "carotenoid"}, {"生物合成", "biosynthe"}, {"蛋白", "protein"}, {"胁迫", "stress"},
	{"乙醇", "ethanol"}, {"技术经济", "techno-economic"}, {"过程", "process"}, {"演化", "evolution"},
	{"进化", "evolution"}, {"分化", "divergence"}, {"功能", "functional"}, {"表达", "expression"},
	{"材料", "material"}, {"试验", "experiment"}, {"试验", "trial"}, {"定位", "mapping"},
	{"文献", "study"}, {"文献", "paper"}, {"研究", "study"}, {"研究", "research"},
	{"结论", "conclusion"}, {"结果", "result"},
}

func hasCrossScriptGrounding(cleanSent string, bestEntry *EvidenceEntry, claimNumbers []parsedNumber) bool {
	if bestEntry == nil {
		return false
	}
	// If the sentence carried numeric measurements and all passed check #3 with 0 conflicts,
	// those measurements already ground the cross-script translation.
	for _, n := range claimNumbers {
		if !n.IsYear {
			return true
		}
	}
	normEv := bestEntry.NormalizedContent
	if normEv == "" {
		normEv = NormalizeVerificationText(bestEntry.Content)
	}
	// Check for any shared Latin/alphanumeric technical token (len >= 2).
	for _, u := range lexicalUnits(NormalizeVerificationText(cleanSent)) {
		if len(u) >= 2 && containsLatin(u) && strings.Contains(normEv, u) {
			return true
		}
	}
	// Check bilingual agronomy concept bridge so genuine qualitative translations pass
	// while unrelated off-topic fabrications still fail closed.
	lowClaim := strings.ToLower(cleanSent)
	lowEv := strings.ToLower(bestEntry.Title + " " + bestEntry.Content)
	for _, pair := range crossScriptAgronomyPairs {
		if (strings.Contains(lowClaim, pair[0]) && strings.Contains(lowEv, pair[1])) ||
			(strings.Contains(lowClaim, pair[1]) && strings.Contains(lowEv, pair[0])) {
			return true
		}
	}
	return false
}

func containsHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func containsLatin(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Latin, r) {
			return true
		}
	}
	return false
}

func isCrossScriptPair(claim, evidence string) bool {
	cHan, eHan := containsHan(claim), containsHan(evidence)
	if cHan == eHan {
		return false
	}
	if cHan {
		return containsLatin(evidence)
	}
	return containsLatin(claim)
}

// A row containing multiple measurements in the same dimension is not a bag
// of interchangeable values. Narrow an ambiguous dimension to the unique
// number with the same local wording, independent of its value and unit scale.
// When the claim translates evidence across CJK/Latin scripts, exact literal
// wording cannot match, so fall back to anchor-scoped same-dimension values
// while keeping strict 1% numeric and magnitude verification downstream.
func bindComparableNumbers(claim, evidence string, target parsedNumber, claimNumbers, evNumbers []parsedNumber) ([]parsedNumber, bool) {
	family, _ := unitFamilyAndFactor(target.Unit)
	inFamily := func(n parsedNumber) bool {
		f, _ := unitFamilyAndFactor(n.Unit)
		return !n.IsYear && f == family
	}
	var eligible []parsedNumber
	for _, n := range evNumbers {
		if inFamily(n) {
			eligible = append(eligible, n)
		}
	}
	claimCount := 0
	for _, n := range claimNumbers {
		if inFamily(n) {
			claimCount++
		}
	}
	if code := SucroseCultivar(claim); code != "" && target.Unit == "%" && claimCount == 1 {
		values := cultivarPercentages(evidence, code, eligible)
		return values, len(values) == 1
	}
	if len(eligible) <= 1 && claimCount <= 1 {
		return eligible, true
	}
	left, right := numberLocalLabel(claim, target, claimNumbers)
	if strings.IndexFunc(left+right, unicode.IsLetter) < 0 {
		if len(eligible) > 0 && isCrossScriptPair(claim, evidence) {
			return eligible, true
		}
		return nil, false
	}
	var bound []parsedNumber
	for _, n := range eligible {
		evLeft, evRight := numberLocalLabel(evidence, n, evNumbers)
		if strings.HasSuffix(evLeft, left) && strings.HasPrefix(evRight, right) {
			bound = append(bound, n)
		}
	}
	if len(bound) == 1 {
		return bound, true
	}
	if len(bound) == 0 && len(eligible) > 0 && isCrossScriptPair(claim, evidence) {
		localCodes := codeAnchorRe.FindAllString(left+" "+right, -1)
		if len(localCodes) > 0 {
			var anchored []parsedNumber
			for _, n := range eligible {
				evLeft, evRight := numberLocalLabel(evidence, n, evNumbers)
				evLocalUpper := strings.ToUpper(evLeft + " " + evRight)
				matchedCode := false
				for _, code := range localCodes {
					if strings.Contains(evLocalUpper, strings.ToUpper(code)) {
						matchedCode = true
						break
					}
				}
				if matchedCode {
					anchored = append(anchored, n)
				}
			}
			if len(anchored) > 0 {
				return anchored, true
			}
		}
		return eligible, true
	}
	return bound, len(bound) == 1
}

func numberLocalLabel(text string, n parsedNumber, all []parsedNumber) (string, string) {
	// Exclude adjacent measurement values; preserve named codes and years in
	// the wording. Commas inside numbers are already inside a matched span.
	start, end := 0, len(text)
	for _, other := range all {
		if other.IsYear {
			continue
		}
		if other.end <= n.start {
			start = max(start, other.end)
		}
		if other.start >= n.end {
			end = min(end, other.start)
		}
	}
	left, right := text[start:n.start], text[n.end:end]
	const separators = ",，、;；|\n"
	if i := strings.LastIndexAny(left, separators); i >= 0 {
		_, width := utf8.DecodeRuneInString(left[i:])
		left = left[i+width:]
	}
	if i := strings.IndexAny(right, separators); i >= 0 {
		right = right[:i]
	}
	normalize := func(s string) string {
		return strings.TrimFunc(NormalizeVerificationText(modelHandleStripRe.ReplaceAllString(s, " ")), func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsPunct(r)
		})
	}
	return normalize(left), normalize(right)
}

func singleProvince(text string) string {
	var region string
	for _, name := range provinceAnchor.FindAllString(strings.ToLower(text), -1) {
		if region != "" && !mentionsRegion(name, region) {
			return ""
		}
		region = name
	}
	return region
}

func boundNumericEvidence(claim string, candidates []*EvidenceEntry) string {
	claimNums := extractNumbers(claim)
	var years []string
	var nonYearClaimNums []parsedNumber
	for _, number := range claimNums {
		if number.IsYear {
			years = append(years, number.Raw)
		} else {
			nonYearClaimNums = append(nonYearClaimNums, number)
		}
	}
	codes := codeAnchorRe.FindAllString(claim, -1)
	// A single-province measurement must bind to a row for that province.
	// Keep multi-province comparisons on the existing local-label path.
	var region, cultivar string
	var standard evidenceID
	if len(nonYearClaimNums) > 0 {
		region = singleProvince(claim)
		cultivar = measuredCultivar(claim)
		if ids := standards(identifierText(claim)); len(ids) == 1 {
			standard = ids[0]
			codes = codeAnchorRe.FindAllString(maskIDs(claim, standardID), -1)
		}
	}
	probe := NormalizeVerificationText(numberTokenRe.ReplaceAllString(claim, " "))
	countMatchedNums := func(text string) int {
		if len(nonYearClaimNums) == 0 {
			return 0
		}
		evNums := extractNumbers(text)
		hits := 0
		for _, cn := range nonYearClaimNums {
			if ok, _, _ := matchNumberAgainstEvidence(cn, evNums, 0.01); ok {
				hits++
			}
		}
		return hits
	}

	bestScore := -1.0
	best := ""
	for _, candidate := range candidates {
		for _, row := range splitClaimSentences(candidate.Content) {
			if standard.key != "" && !standardRowMatches(standard, candidate.Title, row) {
				continue
			}
			if cultivar != "" && !mentionsCultivar(row, cultivar) {
				continue
			}
			if region != "" {
				location := strings.ToLower(row)
				if !provinceAnchor.MatchString(location) {
					location = singleProvince(candidate.Title)
				}
				if !mentionsRegion(location, region) {
					continue
				}
			}
			bound := true
			for _, year := range years {
				if !strings.Contains(row, year) {
					bound = false
				}
			}
			for _, code := range codes {
				if !strings.Contains(strings.ToUpper(row), strings.ToUpper(code)) {
					bound = false
				}
			}
			if !bound {
				continue
			}
			score := tokenCoverage(lexicalUnits(probe), NormalizeVerificationText(numberTokenRe.ReplaceAllString(row, " ")))
			if isCrossScriptPair(claim, row) && len(nonYearClaimNums) > 0 {
				score += float64(countMatchedNums(row))
			}
			if score > bestScore {
				bestScore, best = score, row
			}
		}
	}
	if region != "" || cultivar != "" || standard.key != "" {
		// Neither the chunk nor cross-script fallback may borrow a number
		// from a different province, cultivar or standard.
		return best
	}
	if best != "" {
		// Same-script claims and any claim with calendar years remain strictly sentence-bound.
		if len(years) > 0 || !isCrossScriptPair(claim, best) {
			return best
		}
		if len(nonYearClaimNums) == 0 || countMatchedNums(best) >= len(nonYearClaimNums) {
			return best
		}
	}
	// Fallback: when a claim summarizes multiple adjacent sentences within the
	// same chunk (e.g. combining several cultivar/QTL codes), match at single-chunk
	// granularity only if that single chunk satisfies all year and code anchors.
	bestChunkScore := -1.0
	bestChunkHits := 0
	bestChunk := ""
	for _, candidate := range candidates {
		content := candidate.Content
		bound := true
		for _, year := range years {
			if !strings.Contains(content, year) {
				bound = false
				break
			}
		}
		if !bound {
			continue
		}
		upperContent := strings.ToUpper(content)
		for _, code := range codes {
			if !strings.Contains(upperContent, strings.ToUpper(code)) {
				bound = false
				break
			}
		}
		if !bound {
			continue
		}
		hits := 0
		score := tokenCoverage(lexicalUnits(probe), NormalizeVerificationText(numberTokenRe.ReplaceAllString(content, " ")))
		if isCrossScriptPair(claim, content) && len(nonYearClaimNums) > 0 {
			hits = countMatchedNums(content)
			score += float64(hits)
		}
		if score > bestChunkScore {
			bestChunkScore, bestChunkHits, bestChunk = score, hits, content
		}
	}
	if bestChunk != "" && (len(years) > 0 || !isCrossScriptPair(claim, bestChunk) || bestChunkHits >= len(nonYearClaimNums)) {
		return bestChunk
	}
	// Cross-script multi-chunk synthesis fallback (only when no calendar years are
	// present and the claim explicitly or narrowly scopes <= 4 cross-script chunks
	// that together cover all code anchors).
	if len(years) == 0 && len(candidates) > 1 && len(candidates) <= 4 && len(nonYearClaimNums) > 0 {
		allCross := true
		var combined strings.Builder
		for _, candidate := range candidates {
			if candidate == nil || strings.TrimSpace(candidate.Content) == "" {
				continue
			}
			if !isCrossScriptPair(claim, candidate.Content) {
				allCross = false
				break
			}
			combined.WriteString(candidate.Content)
			combined.WriteByte('\n')
		}
		if allCross && combined.Len() > 0 {
			joined := combined.String()
			upperJoined := strings.ToUpper(joined)
			codesOK := true
			for _, code := range codes {
				if !strings.Contains(upperJoined, strings.ToUpper(code)) {
					codesOK = false
					break
				}
			}
			if codesOK && countMatchedNums(joined) > bestChunkHits {
				return joined
			}
		}
	}
	if bestChunk != "" {
		return bestChunk
	}
	return best
}

func selectBestEvidenceForSentence(
	cleanSent string,
	normSent string,
	candidates []*EvidenceEntry,
) (*EvidenceEntry, float64, bool) {
	probe70 := truncateRunes(normSent, 70)
	sentTokens := lexicalUnits(normSent)

	var best *EvidenceEntry
	bestScore := -1.0
	directQuote := false

	for _, e := range candidates {
		normEv := e.NormalizedContent
		if normEv == "" {
			normEv = NormalizeVerificationText(e.Content)
		}
		if utf8.RuneCountInString(probe70) >= 12 && strings.Contains(normEv, probe70) {
			return e, 1.0, true
		}
		score := tokenCoverage(sentTokens, normEv)
		if score > bestScore {
			bestScore = score
			best = e
		}
	}
	if bestScore < 0 {
		bestScore = 0
	}
	return best, bestScore, directQuote
}

// Compare only identical dimensions after explicit conversion. A missing unit
// never licenses arbitrary powers of ten or a change of physical dimension.
func matchNumberAgainstEvidence(cn parsedNumber, evNumbers []parsedNumber, tol float64) (matched bool, magErr bool, closest string) {
	family, factor := unitFamilyAndFactor(cn.Unit)
	target := cn.ScaledBase * factor
	best := math.Inf(1)
	for _, en := range evNumbers {
		if en.IsYear {
			continue
		}
		ef, scale := unitFamilyAndFactor(en.Unit)
		if ef != family {
			continue
		}
		actual := en.ScaledBase * scale
		if math.Signbit(target) != math.Signbit(actual) {
			continue
		}
		diff := math.Abs(actual-target) / math.Max(math.Abs(actual), 1e-9)
		if diff < best {
			best, closest = diff, strings.TrimSpace(en.Raw+" "+en.Unit)
		}
		if diff <= tol {
			return true, false, closest
		}
		if actual != 0 && target != 0 {
			ratio := math.Abs(target / actual)
			power := math.Round(math.Log10(ratio))
			if math.Abs(power) >= 1 && math.Abs(ratio-math.Pow(10, power))/math.Pow(10, power) <= 0.05 {
				magErr = true
			}
		}
	}
	return false, magErr, closest
}

func canonicalUnit(u string) string {
	u = strings.ToLower(strings.TrimSpace(u))
	switch u {
	case "吨/公顷", "t/ha":
		return "t/ha"
	case "公斤/亩", "kg/亩", "kg/mu":
		return "kg/mu"
	default:
		return u
	}
}

func unitFamilyAndFactor(u string) (string, float64) {
	switch canonicalUnit(u) {
	case "t/ha":
		return "yield_area", 1e3
	case "kg/ha":
		return "yield_area", 1
	case "kg/mu":
		return "yield_area", 15
	case "gt":
		return "mass_t", 1e9
	case "mt":
		return "mass_t", 1e6
	case "kt":
		return "mass_t", 1e3
	case "万吨":
		return "mass_t", 1e4
	case "g/kg":
		return "mass_concentration", 1e3
	case "mg/kg":
		return "mass_concentration", 1
	case "mg/l":
		return "volume_concentration", 1
	case "%":
		return "ratio", 0.01
	case "‰":
		return "ratio", 0.001
	case "m":
		return "length", 1
	case "cm":
		return "length", 0.01
	case "mm":
		return "length", 0.001
	default:
		return "exact:" + canonicalUnit(u), 1
	}
}

func extractNumbers(text string) []parsedNumber {
	cleaned := modelHandleStripRe.ReplaceAllStringFunc(text, func(m string) string { return strings.Repeat(" ", len(m)) })
	// Strip leading Markdown/Chinese list-item ordinals (e.g. "1. ", "2）", "(3) ")
	// and page references (e.g. "第 1 页", "Page 1") so document navigation
	// ordinals are not misread as scientific measurements.
	cleaned = listItemPrefixRe.ReplaceAllStringFunc(cleaned, func(m string) string { return strings.Repeat(" ", len(m)) })
	cleaned = pageOrdinalRe.ReplaceAllStringFunc(cleaned, func(m string) string { return strings.Repeat(" ", len(m)) })
	// Strip code anchors like ROC22, GT42, NY/T 1234-2020 cultivar/standard IDs first
	// so "ROC22" does not emit "22" as a standalone measurement!
	cleaned = codeAnchorRe.ReplaceAllStringFunc(maskIDs(cleaned, measurementIDs), func(m string) string {
		return strings.Repeat(" ", len(m))
	})

	matches := numberTokenRe.FindAllStringSubmatchIndex(cleaned, -1)
	var out []parsedNumber
	for _, m := range matches {
		rawNum := strings.ReplaceAll(cleaned[m[2]:m[3]], ",", "")
		val, err := strconv.ParseFloat(rawNum, 64)
		if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
			continue
		}
		unit := ""
		end := m[3]
		if m[4] >= 0 {
			candUnit := cleaned[m[4]:m[5]]
			// Prevent ASCII units like "m" from latching onto the leading letter
			// of an English word (e.g. "11 markers" != "11 m").
			isWordPrefix := false
			if len(candUnit) > 0 {
				lastByte := candUnit[len(candUnit)-1]
				if (lastByte >= 'a' && lastByte <= 'z') || (lastByte >= 'A' && lastByte <= 'Z') {
					if m[5] < len(cleaned) {
						nextByte := cleaned[m[5]]
						if (nextByte >= 'a' && nextByte <= 'z') || (nextByte >= 'A' && nextByte <= 'Z') {
							isWordPrefix = true
						}
					}
				}
			}
			if !isWordPrefix {
				unit = candUnit
				end = m[5]
			}
		}
		isPct := unit == "%" || unit == "‰"
		isYear := unit == "" && !strings.Contains(rawNum, ".") && val >= 1900 && val <= 2100 && len(rawNum) == 4

		scaledBase := val
		switch strings.ToLower(unit) {
		case "千", "thousand":
			scaledBase = val * 1e3
			unit = ""
		case "万":
			scaledBase = val * 1e4
			unit = ""
		case "百万", "million":
			scaledBase = val * 1e6
			unit = ""
		case "亿":
			scaledBase = val * 1e8
			unit = ""
		case "十亿", "billion":
			scaledBase = val * 1e9
			unit = ""
		}

		out = append(out, parsedNumber{
			Raw:        rawNum,
			Value:      val,
			Unit:       unit,
			IsPercent:  isPct,
			IsYear:     isYear,
			ScaledBase: scaledBase,
			start:      m[2],
			end:        end,
		})
	}
	return out
}

var (
	doubleNegNeutralRe = regexp.MustCompile(`(?i)(并非不|不是不|不可或缺|不低于|不少于|不小于|不亚于|\bnot\s+only\b|\bnot\s+less\s+than\b|\bno\s+less\s+than\b)`)
	cnNegationMarkers  = []string{
		"并未", "未能", "未见", "未显著", "无显著", "不显著", "没有", "并非", "不能", "不可",
		"不会", "不宜", "禁止", "切勿", "不抗", "不耐", "不具备", "无明显", "未发现",
		"不", "未", "无", "非",
	}
	enNegationRe = regexp.MustCompile(`(?i)\b(not|no|never|cannot|can't|without|neither|nor|none|insignificant|susceptible|intolerant|ineffective|failed\s+to)\b`)
)

func detectNegationFlip(
	sentIdx int,
	claimSent string,
	citedIDs []string,
	candidates []*EvidenceEntry,
) *ConflictItem {
	claimTokens := contentPredicateTokens(claimSent)
	if len(claimTokens) == 0 {
		return nil
	}
	claimNeg, claimMarker := hasNegativePolarity(claimSent)

	// Find the single most relevant sentence/clause across cited evidence chunks
	// that shares the predicate/subject with claimSent.
	var bestClause string
	bestClauseOverlap := 0.0
	for _, e := range candidates {
		for _, clause := range splitClaimSentences(e.Content) {
			ov := tokenCoverage(claimTokens, NormalizeVerificationText(clause))
			if ov > bestClauseOverlap {
				bestClauseOverlap = ov
				bestClause = clause
			}
		}
	}
	if bestClause == "" || bestClauseOverlap < 0.35 {
		return nil
	}

	evNeg, evMarker := hasNegativePolarity(bestClause)
	// Also catch antonymic agronomic resistance/significance flips ("高抗/抗病" vs "感病/高感", "resistant" vs "susceptible").
	antonymFlip, antDetail := hasAgronomicAntonymFlip(claimSent, bestClause)
	if antonymFlip {
		return &ConflictItem{
			SentenceIndex: sentIdx,
			Type:          ConflictNegationFlip,
			ClaimValue:    truncateRunes(claimSent, 80),
			EvidenceValue: truncateRunes(bestClause, 80),
			CitationIDs:   citedIDs,
			Detail:        antDetail,
		}
	}

	if claimNeg != evNeg {
		markerDesc := claimMarker
		if markerDesc == "" {
			markerDesc = evMarker
		}
		return &ConflictItem{
			SentenceIndex: sentIdx,
			Type:          ConflictNegationFlip,
			ClaimValue:    truncateRunes(claimSent, 80),
			EvidenceValue: truncateRunes(bestClause, 80),
			CitationIDs:   citedIDs,
			Detail:        fmt.Sprintf("negation polarity flip on marker %q between claim (neg=%t) and evidence (neg=%t)", markerDesc, claimNeg, evNeg),
		}
	}
	return nil
}

func hasNegativePolarity(s string) (bool, string) {
	cleaned := doubleNegNeutralRe.ReplaceAllString(s, " ")
	if m := enNegationRe.FindString(cleaned); m != "" {
		return true, m
	}
	for _, marker := range cnNegationMarkers {
		if strings.Contains(cleaned, marker) {
			return true, marker
		}
	}
	return false, ""
}

func hasAgronomicAntonymFlip(claim, evidence string) (bool, string) {
	lc := strings.ToLower(claim)
	le := strings.ToLower(evidence)
	pairs := [][2]string{
		{"高抗", "高感"},
		{"抗病", "感病"},
		{"显著提高", "显著降低"},
		{"显著增加", "显著减少"},
		{"resistant", "susceptible"},
		{"tolerant", "intolerant"},
		{"increased", "decreased"},
	}
	for _, p := range pairs {
		a, b := p[0], p[1]
		// When both poles appear together on either side (e.g. "susceptible x resistant"
		// parental cross description), it is a comparative contrast rather than a polarity flip.
		if (strings.Contains(lc, a) && strings.Contains(lc, b)) ||
			(strings.Contains(le, a) && strings.Contains(le, b)) {
			continue
		}
		// Ensure neither side already negated a (handled by negation marker check).
		if (strings.Contains(lc, a) && !strings.Contains(lc, "不"+a) && !strings.Contains(lc, "not "+a) && strings.Contains(le, b)) ||
			(strings.Contains(lc, b) && strings.Contains(le, a) && !strings.Contains(le, "不"+a) && !strings.Contains(le, "not "+a)) {
			return true, fmt.Sprintf("agronomic polarity antonym flip (%q vs %q)", a, b)
		}
	}
	return false, ""
}

func contentPredicateTokens(s string) []string {
	cleaned := doubleNegNeutralRe.ReplaceAllString(s, " ")
	cleaned = enNegationRe.ReplaceAllString(cleaned, " ")
	for _, m := range []string{"并未", "未能", "未见", "没有", "并非", "不能", "不会", "禁止", "不", "未", "无"} {
		cleaned = strings.ReplaceAll(cleaned, m, " ")
	}
	return lexicalUnits(NormalizeVerificationText(cleaned))
}

func lexicalUnits(norm string) []string {
	var units []string
	seen := make(map[string]struct{})
	add := func(u string) {
		if u == "" {
			return
		}
		if _, stop := gateStopwords[u]; stop {
			return
		}
		if _, ok := seen[u]; !ok {
			seen[u] = struct{}{}
			units = append(units, u)
		}
	}

	var cur strings.Builder
	curHan := false
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		raw := cur.String()
		cur.Reset()
		if !curHan {
			if len(raw) >= 2 {
				add(raw)
			}
			return
		}
		runes := []rune(raw)
		if len(runes) == 2 || len(runes) == 3 {
			add(raw)
			return
		}
		for i := 0; i+2 <= len(runes); i++ {
			add(string(runes[i : i+2]))
		}
	}

	for _, r := range norm {
		switch {
		case unicode.Is(unicode.Han, r):
			if cur.Len() > 0 && !curHan {
				flush()
			}
			curHan = true
			cur.WriteRune(r)
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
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
	return units
}

func tokenCoverage(units []string, normEvidence string) float64 {
	if len(units) == 0 {
		return 1.0
	}
	hits := 0
	for _, u := range units {
		if strings.Contains(normEvidence, u) {
			hits++
		}
	}
	return float64(hits) / float64(len(units))
}

func rewriteExpandedCitationTags(text string, byChunkID map[string]*EvidenceEntry) string {
	if text == "" {
		return ""
	}
	rewritten := kbTagRe.ReplaceAllStringFunc(text, func(tag string) string {
		m := kbChunkIDAttrRe.FindStringSubmatch(tag)
		if len(m) < 3 {
			return " "
		}
		rawChunkID := m[1]
		if rawChunkID == "" {
			rawChunkID = m[2]
		}
		chunkID := strings.TrimSpace(html.UnescapeString(rawChunkID))
		if chunkID == "" {
			return " "
		}
		if entry, ok := byChunkID[chunkID]; ok && entry != nil && entry.CitationID != "" {
			return " [" + entry.CitationID + "] "
		}
		if entry, ok := byChunkID[strings.ToLower(chunkID)]; ok && entry != nil && entry.CitationID != "" {
			return " [" + entry.CitationID + "] "
		}
		// Unmapped chunk_id maps to non-existent S0 so resolveSentenceEvidence
		// fails closed with ConflictMissingEvidence instead of degrading to all chunks.
		return " [S0] "
	})
	return nonKBModelTagRe.ReplaceAllString(rewritten, " ")
}

func extractCitedIDs(sentence string) []string {
	matches := inlineCitationRe.FindAllStringSubmatch(sentence, -1)
	var out []string
	seen := make(map[string]struct{})
	for _, m := range matches {
		if len(m) >= 2 {
			cid := strings.ToUpper(m[1])
			if _, ok := seen[cid]; !ok {
				seen[cid] = struct{}{}
				out = append(out, cid)
			}
		}
	}
	return out
}

func resolveSentenceEvidence(
	citedIDs []string,
	byID map[string]*EvidenceEntry,
	all []*EvidenceEntry,
) []*EvidenceEntry {
	if len(citedIDs) == 0 {
		return all
	}
	var resolved []*EvidenceEntry
	for _, cid := range citedIDs {
		if e, ok := byID[cid]; ok {
			resolved = append(resolved, e)
		} else {
			return nil
		}
	}
	return resolved
}

var (
	tableColumnLabel = regexp.MustCompile(`^(?:途径|类型|方法|项目|指标|内容|特征|说明|来源|依据|引用|单位|作物|品种|地区|年份|产量|比较项|是否经过愈伤组织)$`)
	tableAlignment   = regexp.MustCompile(`^:?-{3,}:?$`)
)

// Only omit a label row with a matching Markdown alignment row. Data rows,
// numeric headers and prose styled as a table must still be verified.
func isLabelHeader(line, rule string) bool {
	cells := func(s string) []string {
		return strings.Split(strings.Trim(strings.TrimSpace(s), "|"), "|")
	}
	labels, align := cells(line), cells(rule)
	if len(labels) < 2 || len(labels) != len(align) {
		return false
	}
	for i, label := range labels {
		if !tableColumnLabel.MatchString(strings.TrimSpace(label)) ||
			!tableAlignment.MatchString(strings.TrimSpace(align[i])) {
			return false
		}
	}
	return true
}

func splitClaimSentences(text string) []string {
	if strings.Contains(text, "|") {
		lines := strings.Split(text, "\n")
		for i := 0; i+2 < len(lines); i++ {
			if strings.Contains(lines[i+2], "|") && isLabelHeader(lines[i], lines[i+1]) {
				lines[i], lines[i+1] = "", ""
				i++
			}
		}
		text = strings.Join(lines, "\n")
	}
	runes := []rune(strings.TrimSpace(text))
	if len(runes) == 0 {
		return nil
	}
	var out []string
	start := 0
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		isBreak := false
		switch r {
		case '。', '！', '？', '；', '\n':
			isBreak = true
		case '!', '?', ';':
			isBreak = true
		case '.':
			// Do not split decimal numbers (14.5) or taxonomic abbreviations (spp., f., sp., cv., var.).
			prevDigit := i > 0 && unicode.IsDigit(runes[i-1])
			nextDigit := i+1 < len(runes) && unicode.IsDigit(runes[i+1])
			if !prevDigit && !nextDigit && !endsWithTaxonAbbrev(runes[start:i]) {
				if i+1 == len(runes) || unicode.IsSpace(runes[i+1]) {
					isBreak = true
				}
			}
		}
		if isBreak {
			endIdx := i + 1
			if r != '\n' {
				for endIdx < len(runes) {
					j := endIdx
					for j < len(runes) && (runes[j] == ' ' || runes[j] == '\t') {
						j++
					}
					if j+3 < len(runes) && runes[j] == '[' && (runes[j+1] == 'S' || runes[j+1] == 's') && unicode.IsDigit(runes[j+2]) {
						k := j + 2
						for k < len(runes) && unicode.IsDigit(runes[k]) {
							k++
						}
						if k < len(runes) && runes[k] == ']' {
							endIdx = k + 1
							continue
						}
					}
					break
				}
				i = endIdx - 1
			}
			seg := strings.TrimSpace(string(runes[start:endIdx]))
			if isSubstantiveSentence(seg) {
				out = append(out, seg)
			}
			start = endIdx
		}
	}
	if start < len(runes) {
		if tail := strings.TrimSpace(string(runes[start:])); isSubstantiveSentence(tail) {
			out = append(out, tail)
		}
	}
	return out
}

func endsWithTaxonAbbrev(prefix []rune) bool {
	s := strings.ToLower(string(prefix))
	for _, abbr := range []string{"spp", "subsp", "sp", "var", "cv", "f", "al", "fig", "no", "vs"} {
		if s == abbr || strings.HasSuffix(s, " "+abbr) {
			return true
		}
	}
	return false
}

func isSubstantiveSentence(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "```") || strings.HasPrefix(s, "#") {
		return false
	}
	clean := strings.TrimSpace(modelHandleStripRe.ReplaceAllString(s, ""))
	return utf8.RuneCountInString(clean) >= 4
}

func isAbstentionText(s string) bool {
	return abstentionPhraseRe.MatchString(s)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

// NormalizeStoredCitations uses persisted chunk-to-citation identities, never
// the position of a citation in a reordered retrieval result.
func NormalizeStoredCitations(text string, byChunk map[string]string) (string, error) {
	entries := make(map[string]*EvidenceEntry, len(byChunk))
	allowed := make(map[string]bool, len(byChunk))
	for chunk, citation := range byChunk {
		entries[chunk] = &EvidenceEntry{CitationID: citation}
		allowed[citation] = true
	}
	normalized := rewriteExpandedCitationTags(text, entries)
	if strings.Contains(normalized, "[S0]") {
		return "", fmt.Errorf("answer contains an unmapped citation")
	}
	code := regexp.MustCompile("(?s)```.*?(?:```|$)|`[^`\\n]*`")
	prose := code.ReplaceAllString(normalized, " ")
	brackets := regexp.MustCompile(`\[\s*S?\d+(?:[\s,，、;；]+S?\d+)*\s*\]`)
	digits := regexp.MustCompile(`\d+`)
	for _, bracket := range brackets.FindAllString(prose, -1) {
		for _, number := range digits.FindAllString(bracket, -1) {
			if !allowed["S"+number] {
				return "", fmt.Errorf("answer references an unverified citation S%s", number)
			}
		}
	}
	return normalized, nil
}
