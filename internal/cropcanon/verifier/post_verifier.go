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
	numberTokenRe      = regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(-?\d[\d,]*(?:\.\d+)?)\s*(%|‰|t/ha|kg/ha|kg/mu|kg/亩|吨/公顷|公斤/亩|万亩|万吨|亿元|mg/L|mg/kg|g/kg|cm|mm|m|kt|Mt|Gt|thousand|million|billion|千|万|百万|亿|十亿)?`)
	codeAnchorRe       = regexp.MustCompile(`\b(?:[A-Z]{2,}[0-9]{1,4}(?:-[0-9]+)?|(?:NY|GB|DB)[/T\s-]*[0-9]{3,6}(?:-[0-9]{4})?|CO_[0-9]{3}(?::[0-9]+)?|TO:[0-9]{4,7})\b`)
	undisclosedMarker  = regexp.MustCompile(`(?i)(未披露|未测定|未见报道|未检出数据|暂缺|不详|\bn/?a\b|\bnot\s+reported\b|\bundisclosed\b|\bnot\s+available\b)`)
	abstentionPhraseRe = regexp.MustCompile(`(?i)(无法回答|不予作答|未披露目标|证据不足以回答|资料不足|超出知识库收录范围|未找到相关证据|\bunable\s+to\s+answer\b|\binsufficient\s+evidence\b|\bcannot\s+be\s+determined\s+from\s+the\s+provided\b)`)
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

	for idx, sent := range sentences {
		citedIDs := extractCitedIDs(sent)
		scopedEntries := resolveSentenceEvidence(citedIDs, byID, nonEmptyEntries)
		cleanSent := strings.TrimSpace(modelHandleStripRe.ReplaceAllString(sent, " "))
		if cleanSent == "" {
			continue
		}

		sv := verifySingleSentence(idx, cleanSent, citedIDs, scopedEntries, tol)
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
	claimCodes := codeAnchorRe.FindAllString(cleanSent, -1)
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
	if len(sv.Conflicts) == 0 && !sv.QuoteVerified && bestOverlap < 0.20 {
		sv.Conflicts = append(sv.Conflicts, ConflictItem{
			SentenceIndex: idx,
			Type:          ConflictQuoteMismatch,
			ClaimValue:    truncateRunes(cleanSent, 70),
			CitationIDs:   citedIDs,
			Detail:        fmt.Sprintf("insufficient lexical/span grounding in cited evidence (overlap=%.2f)", bestOverlap),
		})
	}

	sv.Supported = len(sv.Conflicts) == 0
	return sv
}

// A row containing multiple measurements in the same dimension is not a bag
// of interchangeable values. Narrow an ambiguous dimension to the unique
// number with the same local wording, independent of its value and unit scale.
// If names are paraphrased and cannot be aligned, leave the claim unverified.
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
	if len(eligible) <= 1 && claimCount <= 1 {
		return eligible, true
	}
	left, right := numberLocalLabel(claim, target, claimNumbers)
	if strings.IndexFunc(left+right, unicode.IsLetter) < 0 {
		return nil, false
	}
	var bound []parsedNumber
	for _, n := range eligible {
		evLeft, evRight := numberLocalLabel(evidence, n, evNumbers)
		if strings.HasSuffix(evLeft, left) && strings.HasPrefix(evRight, right) {
			bound = append(bound, n)
		}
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

func boundNumericEvidence(claim string, candidates []*EvidenceEntry) string {
	var years []string
	for _, number := range extractNumbers(claim) {
		if number.IsYear {
			years = append(years, number.Raw)
		}
	}
	codes := codeAnchorRe.FindAllString(claim, -1)
	probe := NormalizeVerificationText(numberTokenRe.ReplaceAllString(claim, " "))
	bestScore := -1.0
	best := ""
	for _, candidate := range candidates {
		for _, row := range splitClaimSentences(candidate.Content) {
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
			if score > bestScore {
				bestScore, best = score, row
			}
		}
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
	// Strip code anchors like ROC22, GT42, NY/T 1234-2020 cultivar/standard IDs first
	// so "ROC22" does not emit "22" as a standalone measurement!
	cleaned = codeAnchorRe.ReplaceAllStringFunc(cleaned, func(m string) string {
		// Preserve trailing 4-digit standard year if hyphenated, otherwise blank out code.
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
			unit = cleaned[m[4]:m[5]]
			end = m[5]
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

func splitClaimSentences(text string) []string {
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
			seg := strings.TrimSpace(string(runes[start : i+1]))
			if isSubstantiveSentence(seg) {
				out = append(out, seg)
			}
			start = i + 1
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
