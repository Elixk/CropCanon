// SPDX-License-Identifier: MIT
package verifier

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/cropcanon/taxonomy"
	"golang.org/x/text/width"
)

// Keep the publisher, recommendation marker, part and edition distinct.
// Archive names such as DB45T+2335 and DB45T1819-2018FDIS omit the slash.
var (
	standardID     = regexp.MustCompile(`\b(DB[ ]*[0-9]{2,4}|GB|NY)[ ]*(?:/?[ ]*(T))?[ +]*([0-9]{2,6}(?:\.[0-9]+)?)(?:[ ]*-[ ]*((?:19|20)[0-9]{2})(?:FDIS)?)?\b`)
	cultivarCue    = regexp.MustCompile(`品种|品系|蔗种|\b(?:CULTIVARS?|VARIET(?:Y|IES)|GENOTYPES?)\b`)
	cultivarID     = regexp.MustCompile(`\b([A-Z]{2,10})([ -]?)([0-9]{1,8}(?:-[0-9]+)?)\b`)
	namedCultivar  = regexp.MustCompile(`(新台糖|桂糖|粤糖|柳城|\bGUITANG|\bLIUCHENG|\bYUETANG) *([0-9]+(?:-[0-9]+)?)\b号?`)
	measurementIDs = regexp.MustCompile(standardID.String() + "|" + namedCultivar.String() + `|\b(?:ROC|GT|LC|YT)[ -]?[0-9]{1,8}(?:-[0-9]+)?\b`)
	digit          = regexp.MustCompile(`[0-9]`)
	idDashes       = strings.NewReplacer("—", "-", "–", "-", "－", "-", "‑", "-", "−", "-")
)

type evidenceID struct{ key, edition string }

func standards(normalized string) []evidenceID {
	var out []evidenceID
	for _, m := range standardID.FindAllStringSubmatch(normalized, -1) {
		out = append(out, evidenceID{strings.ReplaceAll(m[1], " ", "") + m[2] + ":" + m[3], m[4]})
	}
	return out
}

// An explicit row label overrides the enclosing document's filename.
func standardRowMatches(id evidenceID, title, row string) bool {
	labels := standards(identifierText(row))
	if len(labels) == 0 {
		labels = standards(identifierText(title))
	}
	return slices.ContainsFunc(labels, func(label evidenceID) bool {
		return label.key == id.key && (id.edition == "" || label.edition == id.edition)
	})
}

func identifierText(s string) string {
	return strings.ToUpper(idDashes.Replace(width.Narrow.String(s)))
}

// IDs are checked by missingIdentifiers, including the part and edition.
// Preserve byte offsets into the original sentence for numberLocalLabel.
func maskIDs(text string, pattern *regexp.Regexp) string {
	normalized := identifierText(text)
	spans := pattern.FindAllStringIndex(normalized, -1)
	if len(spans) == 0 {
		return text
	}
	// Width, dash and case normalization map one rune to one rune, but a
	// full-width digit or an em dash occupies more bytes than its ASCII form.
	out := []byte(text)
	pos := 0
	for i := range text {
		if pos == spans[0][1] {
			spans = spans[1:]
			if len(spans) == 0 {
				break
			}
		}
		if pos >= spans[0][0] {
			_, n := utf8.DecodeRuneInString(text[i:])
			for j := range n {
				out[i+j] = ' '
			}
		}
		_, size := utf8.DecodeRuneInString(normalized[pos:])
		pos += size
	}
	return string(out)
}

func explicitIDs(text string, cat *taxonomy.Catalog, allowUnknown bool) []evidenceID {
	s := identifierText(text)
	if !digit.MatchString(s) {
		return nil
	}
	var ids []evidenceID
	add := func(id evidenceID) {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	for _, id := range standards(s) {
		add(id)
	}
	// Avoid treating a standard prefix (DB45) or an ordinary word followed
	// by a year as a cultivar. Unregistered codes require cultivar context.
	s = standardID.ReplaceAllString(s, " ")
	cue := allowUnknown || cultivarCue.MatchString(s)
	for _, m := range cultivarID.FindAllStringSubmatch(s, -1) {
		switch m[1] {
		case "ROC", "GT", "LC", "YT":
		case "DB", "GB", "NY", "GBT", "NYT", "DBT", "GUITANG", "LIUCHENG", "YUETANG":
			continue
		default:
			// Spaced unknown prefixes must be explicitly introduced as a
			// cultivar, otherwise words like "in 2024" are not identifiers.
			if !cue || (m[2] == " " && !allowUnknown && !(strings.Contains(text, m[0]) && explicitCultivarPrefix(s, m[0]))) {
				continue
			}
		}
		add(evidenceID{key: m[1] + m[3]})
	}
	// Use only curated aliases; never infer that two numeric suffixes identify
	// the same cultivar. Do not let ROC22 match the stem of ROC22-1.
	for _, m := range namedCultivar.FindAllStringSubmatch(s, -1) {
		name := m[1] + m[2]
		for _, e := range cat.Entries() {
			if e.Category != taxonomy.CategoryCultivar {
				continue
			}
			for _, form := range e.AllSurfaceForms() {
				if strings.TrimSuffix(strings.ReplaceAll(identifierText(form), " ", ""), "号") == name {
					name = strings.ToUpper(e.Canonical)
					break
				}
			}
		}
		add(evidenceID{key: name})
	}
	return ids
}

// A single cultivar's measurement cannot be borrowed from another row.
// Leave multi-cultivar comparisons to the existing local-label checks.
func measuredCultivar(claim string) string {
	ids := explicitIDs(claim, taxonomy.DefaultCatalog(), false)
	if len(ids) == 1 && !strings.Contains(ids[0].key, ":") {
		return ids[0].key
	}
	return ""
}

// SucroseCultivar identifies a single cultivar in an explicit sucrose-content
// question. Other traits (notably Brix) are not interchangeable.
func SucroseCultivar(query string) string {
	if !sucroseTrait.MatchString(query) {
		return ""
	}
	return measuredCultivar(query)
}

const sucroseLabel = `(?:蔗糖分|\bsucrose\s+content\b|\bpol\s+percent\s+cane\b)`

var (
	sucroseTrait  = regexp.MustCompile(`(?i)` + sucroseLabel)
	sucroseBefore = regexp.MustCompile(`(?i)` + sucroseLabel + `[\s:：=]*(?:为|是|达到|约为|平均为|was|of|is|averaged)?\s*$`)
	sucroseAfter  = regexp.MustCompile(`(?i)^\s*` + sucroseLabel)
)

// HasSucroseMeasurement is a retrieval signal only. The answer verifier still
// checks the specific value, unit and citation against the original text.
func HasSucroseMeasurement(code, body string) bool {
	if code == "" || !sucroseTrait.MatchString(body) {
		return false
	}
	for _, row := range splitClaimSentences(body) {
		if !sucroseTrait.MatchString(row) || !mentionsCultivar(row, code) {
			continue
		}
		if len(cultivarPercentages(row, code, extractNumbers(row))) > 0 {
			return true
		}
	}
	return false
}

// In "ROC22 (15% sucrose content) and GT42 (6% sucrose content)" the
// second percentage must not inherit the first cultivar's identifier.
func cultivarPercentages(row, code string, numbers []parsedNumber) []parsedNumber {
	var matches []parsedNumber
	start := 0
	for _, n := range numbers {
		if n.Unit != "%" {
			continue
		}
		label := row[start:n.start]
		if i := strings.LastIndexAny(label, ";；|"); i >= 0 {
			label = label[i:]
		}
		if measuredCultivar(label) == code && (sucroseBefore.MatchString(label) || sucroseAfter.MatchString(row[n.end:])) {
			matches = append(matches, n)
		}
		start = n.end
	}
	return matches
}

func mentionsCultivar(row, code string) bool {
	return slices.Contains(explicitIDs(row, taxonomy.DefaultCatalog(), true), evidenceID{key: code})
}

func explicitCultivarPrefix(text, code string) bool {
	for _, loc := range cultivarCue.FindAllStringIndex(text, -1) {
		if strings.HasPrefix(strings.TrimLeft(text[loc[1]:], " :："), code) {
			return true
		}
	}
	return false
}

func missingIdentifiers(text string, entries []*EvidenceEntry, cat *taxonomy.Catalog) []string {
	if cat == nil {
		cat = taxonomy.DefaultCatalog()
	}
	requested := explicitIDs(text, cat, false)
	if len(requested) == 0 {
		return nil
	}
	present := make(map[evidenceID]bool)
	for _, e := range entries {
		for _, field := range []string{e.Title, e.Content} {
			for _, id := range explicitIDs(field, cat, true) {
				present[id] = true
				// An unversioned request can use a versioned document, not vice versa.
				present[evidenceID{key: id.key}] = true
			}
		}
	}
	var missing []string
	for _, id := range requested {
		if !present[id] {
			label := id.key
			if id.edition != "" {
				label += "-" + id.edition
			}
			missing = append(missing, label)
		}
	}
	return missing
}
