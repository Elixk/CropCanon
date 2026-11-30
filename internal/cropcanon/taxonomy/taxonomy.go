// SPDX-License-Identifier: MIT
// Package taxonomy provides CropCanon's agronomic species, cultivar, disease,
// and trait ontology catalog with non-invasive weighted query expansion.
//
// Ontology terms are compiled cleanly from Planteome (CC-BY-4.0: TO Plant Trait
// Ontology, CO_320 Rice, CO_321 Wheat, CO_331 Sweetpotato, trait-mappings)
// together with CropCanon's curated sugarcane (Saccharum officinarum / Saccharum spp.)
// vocabulary.
package taxonomy

import (
	"encoding/json"
	"math"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Category classifies an agronomic ontology entry.
type Category string

const (
	CategoryCrop     Category = "crop"
	CategoryTrait    Category = "trait"
	CategoryDisease  Category = "disease"
	CategoryCultivar Category = "cultivar"
	CategoryGeneQTL  Category = "gene_qtl"
)

const (
	// ExactQueryWeight is reserved exclusively for the user's original query.
	// Expanded variants strictly receive weights in (0, MaxExpansionWeight] so
	// synonym expansion never overwrites or outranks exact lexical matches.
	ExactQueryWeight   = 1.0
	MaxExpansionWeight = 0.90
	DefaultSynWeight   = 0.76
	DefaultAliasWeight = 0.64
)

// Entry represents one curated agronomic concept with bilingual, scientific,
// and abbreviation surface forms.
type Entry struct {
	OntologyID      string   `json:"ontology_id"`
	Category        Category `json:"category"`
	Crop            string   `json:"crop,omitempty"` // canonical crop key, e.g. "sugarcane", "rice", "" for general
	Canonical       string   `json:"canonical"`
	ScientificNames []string `json:"scientific_names,omitempty"`
	Abbreviations   []string `json:"abbreviations,omitempty"`
	ChineseTerms    []string `json:"chinese_terms,omitempty"`
	EnglishTerms    []string `json:"english_terms,omitempty"`
	Weight          float64  `json:"weight,omitempty"` // strictly < 1.0
}

// AllSurfaceForms returns every non-empty surface string of the entry in
// priority order (scientific -> Chinese -> English -> abbreviations -> canonical).
func (e Entry) AllSurfaceForms() []string {
	var raw []string
	raw = append(raw, e.Canonical)
	raw = append(raw, e.ScientificNames...)
	raw = append(raw, e.ChineseTerms...)
	raw = append(raw, e.EnglishTerms...)
	raw = append(raw, e.Abbreviations...)
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

// EffectiveWeight returns a clamped additive weight strictly below ExactQueryWeight (1.0).
func (e Entry) EffectiveWeight() float64 {
	w := e.Weight
	if w <= 0 || math.IsNaN(w) || math.IsInf(w, 0) {
		w = DefaultSynWeight
	}
	if w >= ExactQueryWeight {
		w = MaxExpansionWeight
	}
	if w > MaxExpansionWeight {
		w = MaxExpansionWeight
	}
	return w
}

// WeightedQuery represents one query string paired with its retrieval score weight.
type WeightedQuery struct {
	Query            string  `json:"query"`
	Weight           float64 `json:"weight"`
	IsExact          bool    `json:"is_exact"`
	SourceOntologyID string  `json:"source_ontology_id,omitempty"`
	MatchedTerm      string  `json:"matched_term,omitempty"`
	ExpandedTerm     string  `json:"expanded_term,omitempty"`
}

// CropDetection reports crops mentioned directly (species/common name) or
// inferred unambiguously via crop-specific diseases/cultivars/traits.
type CropDetection struct {
	DirectCrops   []string `json:"direct_crops"`
	InferredCrops []string `json:"inferred_crops"`
	AllCrops      []string `json:"all_crops"`
	MatchedTerms  []string `json:"matched_terms"`
}

// ExpansionPlan is the structured result of non-invasive weighted expansion.
type ExpansionPlan struct {
	OriginalQuery    string          `json:"original_query"`
	OriginalWeight   float64         `json:"original_weight"`
	DetectedCrops    CropDetection   `json:"detected_crops"`
	MatchedEntries   []Entry         `json:"matched_entries,omitempty"`
	WeightedVariants []WeightedQuery `json:"weighted_variants,omitempty"`
}

// AllQueriesWithOriginal returns [OriginalQuery (1.0), ...WeightedVariants (<1.0)].
func (p ExpansionPlan) AllQueriesWithOriginal() []WeightedQuery {
	out := make([]WeightedQuery, 0, 1+len(p.WeightedVariants))
	if strings.TrimSpace(p.OriginalQuery) != "" {
		out = append(out, WeightedQuery{
			Query:   p.OriginalQuery,
			Weight:  ExactQueryWeight,
			IsExact: true,
		})
	}
	out = append(out, p.WeightedVariants...)
	return out
}

// Catalog indexes agronomic ontology entries for fast entity detection and
// non-invasive synonym expansion.
type Catalog struct {
	mu      sync.RWMutex
	entries []Entry
}

var (
	defaultCatalogOnce sync.Once
	defaultCatalogInst *Catalog
)

// DefaultCatalog returns the process-wide seeded agronomic taxonomy catalog.
func DefaultCatalog() *Catalog {
	defaultCatalogOnce.Do(func() {
		defaultCatalogInst = NewCatalog(seededEntries())
	})
	return defaultCatalogInst
}

// NewCatalog builds a Catalog from the provided entries.
func NewCatalog(entries []Entry) *Catalog {
	cloned := make([]Entry, len(entries))
	copy(cloned, entries)
	return &Catalog{entries: cloned}
}

// Entries returns a snapshot of all entries in the catalog.
func (c *Catalog) Entries() []Entry {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Entry, len(c.entries))
	copy(out, c.entries)
	return out
}

// LoadCustomJSON merges additional entries (e.g. exported AGROVOC / custom JSON)
// into the catalog at runtime without mutating existing exact query behavior.
func (c *Catalog) LoadCustomJSON(raw []byte) error {
	var extra []Entry
	if err := json.Unmarshal(raw, &extra); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = append(c.entries, extra...)
	return nil
}

// MatchText scans text and returns matched ontology entries along with the
// exact surface form that triggered each match.
func (c *Catalog) MatchText(text string) ([]Entry, []string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, nil
	}
	normText := normalizeForMatch(trimmed)
	asciiTokens := tokenizeASCII(trimmed)

	c.mu.RLock()
	entries := c.entries
	c.mu.RUnlock()

	var matchedEntries []Entry
	var matchedSurface []string
	seenOntology := make(map[string]struct{})

	for _, entry := range entries {
		hitForm := findMatchingForm(normText, asciiTokens, entry)
		if hitForm == "" {
			continue
		}
		key := entry.OntologyID + "|" + entry.Canonical
		if _, ok := seenOntology[key]; ok {
			continue
		}
		seenOntology[key] = struct{}{}
		matchedEntries = append(matchedEntries, entry)
		matchedSurface = append(matchedSurface, hitForm)
	}
	return matchedEntries, matchedSurface
}

// DetectCrops identifies canonical crop IDs mentioned in text.
// DirectCrops come from explicit crop names (Chinese, English, Latin scientific name).
// InferredCrops come from crop-specific cultivars, diseases, or crop-scoped traits
// (e.g. ROC22 -> sugarcane, CO_320 GrLng -> rice).
func (c *Catalog) DetectCrops(text string) CropDetection {
	entries, surfaces := c.MatchText(text)
	directSet := make(map[string]struct{})
	inferredSet := make(map[string]struct{})
	var direct, inferred, all []string

	for _, e := range entries {
		crop := strings.TrimSpace(strings.ToLower(e.Crop))
		if crop == "" {
			continue
		}
		if e.Category == CategoryCrop {
			if _, ok := directSet[crop]; !ok {
				directSet[crop] = struct{}{}
				direct = append(direct, crop)
			}
		} else {
			if _, ok := inferredSet[crop]; !ok {
				inferredSet[crop] = struct{}{}
				inferred = append(inferred, crop)
			}
		}
	}

	seenAll := make(map[string]struct{}, len(direct)+len(inferred))
	for _, crop := range direct {
		seenAll[crop] = struct{}{}
		all = append(all, crop)
	}
	for _, crop := range inferred {
		if _, ok := seenAll[crop]; !ok {
			seenAll[crop] = struct{}{}
			all = append(all, crop)
		}
	}

	return CropDetection{
		DirectCrops:   direct,
		InferredCrops: inferred,
		AllCrops:      all,
		MatchedTerms:  surfaces,
	}
}

// ExpandQuery performs non-invasive weighted synonym expansion over query.
// The original query always retains Weight=1.0; expanded variants receive
// strictly lower weights (< 1.0) ordered deterministically by weight descending.
func (c *Catalog) ExpandQuery(query string, maxVariants int) ExpansionPlan {
	trimmed := strings.TrimSpace(query)
	plan := ExpansionPlan{
		OriginalQuery:  trimmed,
		OriginalWeight: ExactQueryWeight,
	}
	if trimmed == "" {
		return plan
	}
	if maxVariants <= 0 {
		maxVariants = 6
	}

	plan.DetectedCrops = c.DetectCrops(trimmed)
	entries, hitForms := c.MatchText(trimmed)
	plan.MatchedEntries = entries
	if len(entries) == 0 {
		return plan
	}

	seenQueries := map[string]struct{}{
		strings.ToLower(trimmed): {},
	}
	var candidates []WeightedQuery

	addVariant := func(q string, weight float64, ontologyID, matched, expanded string) {
		q = strings.TrimSpace(q)
		if q == "" {
			return
		}
		key := strings.ToLower(q)
		if _, exists := seenQueries[key]; exists {
			return
		}
		seenQueries[key] = struct{}{}
		if weight >= ExactQueryWeight {
			weight = MaxExpansionWeight
		}
		if weight <= 0 {
			weight = DefaultAliasWeight
		}
		candidates = append(candidates, WeightedQuery{
			Query:            q,
			Weight:           math.Round(weight*1000) / 1000,
			IsExact:          false,
			SourceOntologyID: ontologyID,
			MatchedTerm:      matched,
			ExpandedTerm:     expanded,
		})
	}

	for idx, entry := range entries {
		matchedForm := hitForms[idx]
		baseWeight := entry.EffectiveWeight()
		replacements := prioritizedReplacements(entry, matchedForm)
		for rank, repl := range replacements {
			decay := math.Max(0.50, baseWeight-float64(rank)*0.04)
			// 1. Contextual substitution variant: replace matched term in-place so
			// surrounding query constraints remain anchored.
			replaced := replaceCaseInsensitive(trimmed, matchedForm, repl)
			if !strings.EqualFold(replaced, trimmed) {
				addVariant(replaced, decay, entry.OntologyID, matchedForm, repl)
			}
			// 2. Bilingual term-pair variant for short abbreviations or scientific
			// names (e.g. "GrLng" -> "grain length 粒长") to maximize BM25 recall
			// across Chinese and English papers.
			addVariant(repl, math.Max(0.45, decay-0.06), entry.OntologyID, matchedForm, repl)
		}

		// Bundle top Chinese + English + Scientific canonical synonyms into a compact
		// bilingual recall query when available.
		var bundle []string
		if len(entry.ChineseTerms) > 0 && !strings.EqualFold(entry.ChineseTerms[0], matchedForm) {
			bundle = append(bundle, entry.ChineseTerms[0])
		}
		if len(entry.EnglishTerms) > 0 && !strings.EqualFold(entry.EnglishTerms[0], matchedForm) {
			bundle = append(bundle, entry.EnglishTerms[0])
		}
		if len(entry.ScientificNames) > 0 && !strings.EqualFold(entry.ScientificNames[0], matchedForm) {
			bundle = append(bundle, entry.ScientificNames[0])
		}
		if len(bundle) >= 2 {
			addVariant(strings.Join(bundle, " "), math.Max(0.52, baseWeight-0.02), entry.OntologyID, matchedForm, strings.Join(bundle, " / "))
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Weight != candidates[j].Weight {
			return candidates[i].Weight > candidates[j].Weight
		}
		return len(candidates[i].Query) > len(candidates[j].Query)
	})
	if len(candidates) > maxVariants {
		candidates = candidates[:maxVariants]
	}
	plan.WeightedVariants = candidates
	return plan
}

// ExpandTermsForCoverage returns all canonical and synonym surface forms that
// correspond to terms appearing in query, used by EvidenceGate to recognize
// bilingual/scientific matches as valid evidence coverage.
func (c *Catalog) ExpandTermsForCoverage(query string) map[string][]string {
	entries, hits := c.MatchText(query)
	out := make(map[string][]string, len(entries))
	for i, e := range entries {
		out[hits[i]] = e.AllSurfaceForms()
	}
	return out
}

func prioritizedReplacements(entry Entry, matched string) []string {
	var ordered []string
	ordered = append(ordered, entry.ChineseTerms...)
	ordered = append(ordered, entry.EnglishTerms...)
	ordered = append(ordered, entry.ScientificNames...)
	ordered = append(ordered, entry.Abbreviations...)
	seen := map[string]struct{}{
		strings.ToLower(strings.TrimSpace(matched)): {},
	}
	var res []string
	for _, s := range ordered {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		k := strings.ToLower(s)
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		res = append(res, s)
	}
	return res
}

func findMatchingForm(normText string, asciiTokens map[string]struct{}, entry Entry) string {
	forms := entry.AllSurfaceForms()
	// Check longer surface forms first so "Saccharum officinarum" wins over "Saccharum".
	sort.SliceStable(forms, func(i, j int) bool {
		return len(forms[i]) > len(forms[j])
	})
	for _, form := range forms {
		nf := normalizeForMatch(form)
		if nf == "" {
			continue
		}
		if isPureASCIIWord(nf) {
			// Short ASCII abbreviations (e.g. "LA", "SN", "PH", "RSD", "GrLng")
			// must match on full token boundaries so "plan" never triggers "LA"!
			if len(nf) <= 3 {
				// 2-letter ultra-short codes like "LA"/"PH"/"SN" only match when
				// uppercase in original text or exact token for >=3-char codes.
				if len(nf) <= 2 {
					if _, ok := asciiTokens["CASE:"+strings.TrimSpace(form)]; ok {
						return form
					}
					continue
				}
			}
			if _, ok := asciiTokens[nf]; ok {
				return form
			}
			continue
		}
		if strings.Contains(nf, " ") {
			if containsBoundedPhrase(normText, nf) {
				return form
			}
			continue
		}
		if strings.Contains(normText, nf) {
			return form
		}
	}
	return ""
}

func normalizeForMatch(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if r == '*' || r == '_' || r == '`' || r == '"' || r == '\'' {
			// Strip markdown italics around scientific names (*Saccharum officinarum*).
			continue
		}
		if unicode.IsSpace(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		lastSpace = false
		b.WriteRune(unicode.ToLower(r))
	}
	return strings.TrimSpace(b.String())
}

func tokenizeASCII(s string) map[string]struct{} {
	out := make(map[string]struct{})
	var cur strings.Builder
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		raw := cur.String()
		out[strings.ToLower(raw)] = struct{}{}
		out["CASE:"+raw] = struct{}{}
		cur.Reset()
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func isPureASCIIWord(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-') {
			return false
		}
	}
	return true
}

func containsBoundedPhrase(haystack, needle string) bool {
	idx := strings.Index(haystack, needle)
	for idx >= 0 {
		beforeOK := idx == 0 || !isASCIIAlphaNum(haystack[idx-1])
		end := idx + len(needle)
		afterOK := end == len(haystack) || !isASCIIAlphaNum(haystack[end])
		if beforeOK && afterOK {
			return true
		}
		next := strings.Index(haystack[idx+1:], needle)
		if next < 0 {
			break
		}
		idx += 1 + next
	}
	return false
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func replaceCaseInsensitive(text, target, replacement string) string {
	if target == "" {
		return text
	}
	// Handle markdown italicized target like *Saccharum officinarum* first.
	italicTarget := "*" + target + "*"
	if idx := strings.Index(strings.ToLower(text), strings.ToLower(italicTarget)); idx >= 0 {
		return text[:idx] + replacement + text[idx+len(italicTarget):]
	}
	lowerText := strings.ToLower(text)
	lowerTarget := strings.ToLower(target)
	idx := strings.Index(lowerText, lowerTarget)
	if idx < 0 {
		return text
	}
	return text[:idx] + replacement + text[idx+len(target):]
}
