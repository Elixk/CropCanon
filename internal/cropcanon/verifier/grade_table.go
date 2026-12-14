package verifier

import (
	"regexp"
	"strings"
)

// Grade thresholds are exact, not measurements subject to relative tolerance.
// Keep the caption citation local to the immediately following Markdown table.
type gradeTable struct {
	metric string
	ids    []string
}

var (
	gradeListPrefix = regexp.MustCompile(`^\*\*[1-9][0-9]?\.\s+(按(?:校正后的?干旱存活率|伸长期抗旱指数)划分\*\*)$`)
	thresholdPair   = regexp.MustCompile(`抗旱系数[≥≤><=]+[0-9]+(?:\.[0-9]+)?%?(?:或者|或|且|并且|和)抗旱指数[≥≤><=]+[0-9]+(?:\.[0-9]+)?%?(?:的|，|。|；|$)`)
	gradeHeading    = regexp.MustCompile(`^\|\s*级别\s*\|\s*(校正后的?干旱存活率(?:[（(][%％][)）]|/[%％])|抗旱指数)\s*\|\s*抗旱性\s*\|$`)
	gradeDivider    = regexp.MustCompile(`^\|(?:\s*:?-{3,}:?\s*\|){3}$`)
	gradeRow        = regexp.MustCompile(`^\|\s*([1-5])\s*\|\s*([≥≤]\d+(?:\.\d+)?|\d+(?:\.\d+)?～\d+(?:\.\d+)?)\s*\|\s*(极强|强|中等|弱|极弱)\s*\|$`)
	gradeSource     = regexp.MustCompile(`级别 (校正后的干旱存活率 [%％]|抗旱指数(?: [%％])?) 抗旱性 ((?:[1-5] (?:[≥≤]\d+(?:\.\d+)?|\d+(?:\.\d+)?～\d+(?:\.\d+)?) (?:极强|强|中等|弱|极弱)(?: |$))+)`)
)

func thresholdPairs(s string) []string {
	s = strings.ReplaceAll(strings.Join(strings.Fields(s), ""), "％", "%")
	pairs := thresholdPair.FindAllString(s, -1)
	for i := range pairs {
		pairs[i] = strings.TrimRight(pairs[i], "的，。；")
	}
	return pairs
}

// Do not assemble a definition from isolated numbers or different citations.
func matchesThresholdPair(claim string, entries []*EvidenceEntry, ids []string, sv *SentenceVerification) bool {
	if !strings.Contains(claim, "抗旱系数") || !strings.Contains(claim, "抗旱指数") {
		return false
	}
	pairs := thresholdPairs(claim)
	if len(pairs) != 1 {
		return false
	}
	if len(ids) > 0 && singleProvince(claim) == "" && measuredCultivar(claim) == "" {
		for _, e := range entries {
			for _, p := range thresholdPairs(e.Content) {
				if p == pairs[0] {
					sv.MatchedCitation = e.CitationID
					return true
				}
			}
		}
	}
	sv.Conflicts = append(sv.Conflicts, ConflictItem{SentenceIndex: sv.Index, Type: ConflictNumericMismatch, CitationIDs: ids, Detail: "compound threshold not present in one cited source"})
	return false
}

func (g *gradeTable) check(lines []string, i int, clean string, ids []string, byID map[string]*EvidenceEntry) (SentenceVerification, bool) {
	if gradeDivider.MatchString(clean) && i > 0 {
		*g = gradeTable{}
		h := gradeHeading.FindStringSubmatch(strings.TrimSpace(modelHandleStripRe.ReplaceAllString(lines[i-1], " ")))
		if h != nil {
			g.metric = "抗旱指数"
			if strings.HasPrefix(h[1], "校正后") {
				g.metric = "校正后的干旱存活率"
			}
			g.ids = extractCitedIDs(lines[i-1])
			if len(g.ids) == 0 && i >= 2 {
				g.ids = extractCitedIDs(lines[i-2])
			}
		}
		return SentenceVerification{}, false
	}
	if g.metric == "" || !strings.HasPrefix(clean, "|") {
		*g = gradeTable{}
		return SentenceVerification{}, false
	}
	if len(ids) == 0 {
		ids = g.ids
	}
	sv := SentenceVerification{Index: i, Sentence: clean, CitedIDs: ids}
	entries := resolveSentenceEvidence(ids, byID, nil)
	if len(entries) == 0 {
		sv.Conflicts = []ConflictItem{{SentenceIndex: i, Type: ConflictMissingEvidence, CitationIDs: ids, Detail: "grade row lacks a valid table or row citation"}}
		return sv, true
	}
	if m := gradeRow.FindStringSubmatch(clean); m != nil {
		want := " " + strings.Join(m[1:], " ") + " "
		for _, e := range entries {
			for _, table := range gradeSource.FindAllStringSubmatch(strings.Join(strings.Fields(e.Content), " "), -1) {
				if strings.HasPrefix(table[1], g.metric) && strings.Contains(" "+table[2]+" ", want) {
					sv.Supported = true
					sv.MatchedCitation = e.CitationID
					sv.OverlapScore = 1
					return sv, true
				}
			}
		}
	}
	sv.Conflicts = []ConflictItem{{SentenceIndex: i, Type: ConflictNumericMismatch, CitationIDs: ids, Detail: "grade, interval and label do not match one row under the cited metric"}}
	return sv, true
}
