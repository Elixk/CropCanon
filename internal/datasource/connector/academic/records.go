// SPDX-License-Identifier: MIT
// Package academic implements CropCanon's open-access academic literature
// data source connector strictly restricted to compliant open metadata and
// full-text repositories.
package academic

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

const (
	PlatformOpenAlex        = "openalex"
	PlatformCrossRef        = "crossref"
	PlatformSemanticScholar = "semantic_scholar"
	PlatformEuropePMC       = "europe_pmc"
	PlatformPubMed          = "pubmed"
	PlatformPMC             = "pmc"
	PlatformArXiv           = "arxiv"
	PlatformJournalRSS      = "journal_rss"
	PlatformUnpaywall       = "unpaywall"
	PlatformOpenAIRE        = "openaire"

	AccessStatusOpenAccess       = "open_access"
	AccessStatusNeedsInstitution = "needs_institution"

	PDFVerifyStatusVerified       = "verified"
	PDFVerifyStatusNotChecked     = "not_checked"
	PDFVerifyStatusRejectedNotPDF = "rejected_not_pdf"
	PDFVerifyStatusRejectedTitle  = "rejected_title_mismatch"
)

var (
	// ErrFakeOrInvalidPDF is returned when a downloaded OA full-text response
	// fails PDF magic-header, structure, or title/DOI consistency verification.
	ErrFakeOrInvalidPDF = errors.New("academic connector: response failed OA PDF verification")

	// ErrDisallowedSourcePlatform is returned when configuration requests a
	// metadata or full-text source outside the compliant open whitelist.
	ErrDisallowedSourcePlatform = errors.New("academic connector: source platform is not in the open whitelist")
)

var allowedMetadataPlatforms = map[string]bool{
	PlatformOpenAlex:        true,
	PlatformCrossRef:        true,
	PlatformSemanticScholar: true,
	PlatformEuropePMC:       true,
	PlatformPubMed:          true,
	PlatformArXiv:           true,
	PlatformOpenAIRE:        true,
	PlatformJournalRSS:      true,
}

var allowedOAFullTextProviders = map[string]bool{
	PlatformArXiv:     true,
	PlatformPMC:       true,
	PlatformEuropePMC: true,
	PlatformUnpaywall: true,
	PlatformOpenAIRE:  true,
}

// FieldSourceProvenance records the provenance of a metadata field across merged records.
type FieldSourceProvenance struct {
	Platform     string `json:"platform"`
	SourceURL    string `json:"source_url,omitempty"`
	CheckedAt    string `json:"checked_at"`
	EvidenceType string `json:"evidence_type"`
}

// AcademicRecord represents a normalized academic literature record before conversion
// into a WeKnora FetchedItem.
type AcademicRecord struct {
	ExternalID            string                             `json:"external_id"`
	Title                 string                             `json:"title"`
	Authors               []string                           `json:"authors"`
	Year                  int                                `json:"year,omitempty"`
	PublicationDate       string                             `json:"publication_date,omitempty"`
	Venue                 string                             `json:"venue,omitempty"`
	DOI                   string                             `json:"doi,omitempty"`
	ArXivID               string                             `json:"arxiv_id,omitempty"`
	PMID                  string                             `json:"pmid,omitempty"`
	PMCID                 string                             `json:"pmcid,omitempty"`
	Abstract              string                             `json:"abstract,omitempty"`
	Keywords              []string                           `json:"keywords,omitempty"`
	URL                   string                             `json:"url,omitempty"`
	PDFURL                string                             `json:"pdf_url,omitempty"`
	FullTextProvider      string                             `json:"full_text_provider,omitempty"`
	IsOpenAccess          bool                               `json:"is_open_access"`
	AccessStatus          string                             `json:"access_status"`
	License               string                             `json:"license,omitempty"`
	SourcePlatforms       []string                           `json:"source_platforms"`
	FieldSources          map[string][]FieldSourceProvenance `json:"field_sources"`
	PDFBytes              []byte                             `json:"-"`
	PDFSHA256             string                             `json:"pdf_sha256,omitempty"`
	PDFVerificationStatus string                             `json:"pdf_verification_status,omitempty"`
	UpdatedAt             time.Time                          `json:"updated_at"`
}

var (
	doiPattern    = regexp.MustCompile(`(?i)^10\.\d{4,9}/[^\s]+$`)
	arxivModernRe = regexp.MustCompile(`(?i)^(\d{4}\.\d{4,5})(?:v\d+)?$`)
	arxivLegacyRe = regexp.MustCompile(`(?i)^([a-z\-]+(?:\.[a-z]{2})?/\d{7})(?:v\d+)?$`)
	pmidDigitsRe  = regexp.MustCompile(`^\d{1,10}$`)
)

// IsAllowedMetadataPlatform checks whether platform is in the open metadata whitelist.
func IsAllowedMetadataPlatform(platform string) bool {
	key := strings.ToLower(strings.TrimSpace(platform))
	return allowedMetadataPlatforms[key]
}

// IsAllowedOAFullTextProvider checks whether provider is in the open OA full-text whitelist.
func IsAllowedOAFullTextProvider(provider string) bool {
	key := strings.ToLower(strings.TrimSpace(provider))
	return allowedOAFullTextProviders[key]
}

// NormalizeDOI extracts and lowercases a canonical DOI (10.xxxx/...) from raw
// strings or doi.org URLs. Returns "" if invalid.
func NormalizeDOI(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "http://") || strings.HasPrefix(strings.ToLower(s), "https://") {
		if u, err := url.Parse(s); err == nil {
			host := strings.ToLower(u.Hostname())
			if host == "doi.org" || host == "dx.doi.org" || host == "www.doi.org" {
				s = strings.TrimPrefix(u.Path, "/")
			}
		}
	}
	lower := strings.ToLower(s)
	for _, prefix := range []string{"doi:", "urn:doi:"} {
		if strings.HasPrefix(lower, prefix) {
			s = strings.TrimSpace(s[len(prefix):])
			break
		}
	}
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimRight(s, ".,;)")
	if !doiPattern.MatchString(s) {
		return ""
	}
	return s
}

// NormalizeArXivID extracts a canonical versionless arXiv identifier from raw
// strings or arxiv.org URLs. Returns "" if invalid.
func NormalizeArXivID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "http://") || strings.HasPrefix(strings.ToLower(s), "https://") {
		if u, err := url.Parse(s); err == nil && strings.HasSuffix(strings.ToLower(u.Hostname()), "arxiv.org") {
			p := strings.TrimPrefix(u.Path, "/abs/")
			p = strings.TrimPrefix(p, "/pdf/")
			p = strings.TrimSuffix(p, ".pdf")
			s = strings.TrimPrefix(p, "/")
		}
	}
	if strings.HasPrefix(strings.ToLower(s), "arxiv:") {
		s = strings.TrimSpace(s[len("arxiv:"):])
	}
	s = strings.ToLower(strings.TrimSpace(s))
	if m := arxivModernRe.FindStringSubmatch(s); len(m) == 2 {
		return m[1]
	}
	if m := arxivLegacyRe.FindStringSubmatch(s); len(m) == 2 {
		return m[1]
	}
	return ""
}

// NormalizePMID extracts a canonical numeric PubMed ID. Returns "" if invalid.
func NormalizePMID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "http://") || strings.HasPrefix(strings.ToLower(s), "https://") {
		if u, err := url.Parse(s); err == nil && strings.Contains(strings.ToLower(u.Hostname()), "ncbi.nlm.nih.gov") {
			s = strings.Trim(u.Path, "/")
			if idx := strings.LastIndexByte(s, '/'); idx >= 0 {
				s = s[idx+1:]
			}
		}
	}
	if strings.HasPrefix(strings.ToLower(s), "pmid:") {
		s = strings.TrimSpace(s[len("pmid:"):])
	}
	s = strings.TrimLeft(strings.TrimSpace(s), "0")
	if s == "" || !pmidDigitsRe.MatchString(s) {
		return ""
	}
	return s
}

// CanonicalExternalID computes the cascading canonical ExternalID following
// priority: DOI (doi:<normalized>) -> arXiv ID (arxiv:<id>) -> PMID (pmid:<id>)
// -> title hash fallback.
func CanonicalExternalID(rec AcademicRecord) string {
	if doi := NormalizeDOI(rec.DOI); doi != "" {
		return "doi:" + doi
	}
	if ax := NormalizeArXivID(rec.ArXivID); ax != "" {
		return "arxiv:" + ax
	}
	if pm := NormalizePMID(rec.PMID); pm != "" {
		return "pmid:" + pm
	}
	normTitle := strings.ToLower(strings.TrimSpace(rec.Title))
	sum := sha256.Sum256([]byte(normTitle))
	return "title:" + hex.EncodeToString(sum[:8])
}

// DeduplicateAndMergeRecords performs cascading idempotent deduplication across
// DOI -> arXiv ID -> PMID, merging complimentary metadata fields and recording
// per-field provenance in FieldSources.
func DeduplicateAndMergeRecords(records []AcademicRecord) []AcademicRecord {
	if len(records) == 0 {
		return nil
	}

	// Resolve connected identifier components before merging metadata. A later
	// bridge record may connect an existing DOI-only and arXiv-only record;
	// selecting just the first matching index leaves a duplicate behind.
	normalized := make([]AcademicRecord, len(records))
	parents := make([]int, len(records))
	indices := map[string]int{}
	var root func(int) int
	root = func(i int) int {
		if parents[i] != i {
			parents[i] = root(parents[i])
		}
		return parents[i]
	}
	for i, raw := range records {
		parents[i] = i
		rec := normalizeRecordIdentifiers(raw)
		ensureRecordFieldSources(&rec)
		normalized[i] = rec
		keys := []string{rec.ExternalID}
		if rec.DOI != "" {
			keys = append(keys, "doi:"+rec.DOI)
		}
		if rec.ArXivID != "" {
			keys = append(keys, "arxiv:"+rec.ArXivID)
		}
		if rec.PMID != "" {
			keys = append(keys, "pmid:"+rec.PMID)
		}
		for _, key := range keys {
			if previous, ok := indices[key]; ok {
				left, right := root(i), root(previous)
				if left > right {
					parents[left] = right
				} else {
					parents[right] = left
				}
			} else {
				indices[key] = i
			}
		}
	}
	var merged []AcademicRecord
	positions := map[int]int{}
	for i, rec := range normalized {
		component := root(i)
		if at, ok := positions[component]; ok {
			mergeIntoRecord(&merged[at], rec)
		} else {
			positions[component] = len(merged)
			merged = append(merged, rec)
		}
	}
	for i := range merged {
		merged[i].ExternalID = CanonicalExternalID(merged[i])
	}
	return merged
}

func normalizeRecordIdentifiers(rec AcademicRecord) AcademicRecord {
	rec.DOI = NormalizeDOI(rec.DOI)
	rec.ArXivID = NormalizeArXivID(rec.ArXivID)
	rec.PMID = NormalizePMID(rec.PMID)
	rec.Title = strings.TrimSpace(rec.Title)
	rec.FullTextProvider = strings.ToLower(strings.TrimSpace(rec.FullTextProvider))
	if rec.FullTextProvider != "" && !IsAllowedOAFullTextProvider(rec.FullTextProvider) {
		rec.FullTextProvider = ""
	}
	if rec.FullTextProvider == "" && strings.TrimSpace(rec.PDFURL) != "" {
		if direct := directOAFullTextProviderForURL(rec.PDFURL); direct != "" {
			rec.FullTextProvider = direct
		}
	}
	rec.ExternalID = CanonicalExternalID(rec)
	if rec.IsOpenAccess && strings.TrimSpace(rec.PDFURL) != "" {
		rec.AccessStatus = AccessStatusOpenAccess
	} else if rec.AccessStatus == "" {
		rec.AccessStatus = AccessStatusNeedsInstitution
	}
	return rec
}

// NormalizeAliasTitle produces a punctuation-stripped, lowercased, space-normalized
// title string for cross-sync alias deduplication.
func NormalizeAliasTitle(title string) string {
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, strings.ToLower(cur.String()))
			cur.Reset()
		}
	}
	for _, r := range title {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return strings.Join(tokens, " ")
}

func isSpecificAliasTitle(normTitle string) bool {
	if normTitle == "" {
		return false
	}
	runeCount := len([]rune(normTitle))
	wordCount := len(strings.Fields(normTitle))
	return wordCount >= 3 || runeCount >= 12
}

// BuildRecordAliasKeys returns all normalized cross-sync lookup keys for rec
// in descending priority: DOI, arXiv ID, PMID, and normalized title+year.
func BuildRecordAliasKeys(rec AcademicRecord) []string {
	var keys []string
	seen := make(map[string]struct{}, 5)
	add := func(k string) {
		if k == "" {
			return
		}
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	if doi := NormalizeDOI(rec.DOI); doi != "" {
		add("doi:" + doi)
	}
	if ax := NormalizeArXivID(rec.ArXivID); ax != "" {
		add("arxiv:" + ax)
	}
	if pm := NormalizePMID(rec.PMID); pm != "" {
		add("pmid:" + pm)
	}
	if normTitle := NormalizeAliasTitle(rec.Title); isSpecificAliasTitle(normTitle) {
		add("title:" + normTitle + "|" + strconv.Itoa(rec.Year))
	}
	return keys
}

func hasStrongIDConflict(rec AcademicRecord, canonicalID string) bool {
	switch {
	case strings.HasPrefix(canonicalID, "doi:"):
		if doi := NormalizeDOI(rec.DOI); doi != "" && canonicalID != "doi:"+doi {
			return true
		}
	case strings.HasPrefix(canonicalID, "arxiv:"):
		if ax := NormalizeArXivID(rec.ArXivID); ax != "" && canonicalID != "arxiv:"+ax {
			return true
		}
	case strings.HasPrefix(canonicalID, "pmid:"):
		if pm := NormalizePMID(rec.PMID); pm != "" && canonicalID != "pmid:"+pm {
			return true
		}
	}
	return false
}

func ensureRecordFieldSources(rec *AcademicRecord) {
	if rec.FieldSources == nil {
		rec.FieldSources = make(map[string][]FieldSourceProvenance)
	}
	platform := "unknown"
	if len(rec.SourcePlatforms) > 0 && strings.TrimSpace(rec.SourcePlatforms[0]) != "" {
		platform = strings.TrimSpace(rec.SourcePlatforms[0])
	}
	checkedAt := rec.UpdatedAt.UTC().Format(time.RFC3339)
	if rec.UpdatedAt.IsZero() {
		checkedAt = time.Now().UTC().Format(time.RFC3339)
	}
	prov := FieldSourceProvenance{
		Platform:     platform,
		SourceURL:    rec.URL,
		CheckedAt:    checkedAt,
		EvidenceType: "source_metadata",
	}

	addProv := func(field string, present bool) {
		if !present {
			return
		}
		if len(rec.FieldSources[field]) == 0 {
			rec.FieldSources[field] = []FieldSourceProvenance{prov}
		}
	}

	addProv("title", rec.Title != "")
	addProv("doi", rec.DOI != "")
	addProv("arxiv_id", rec.ArXivID != "")
	addProv("pmid", rec.PMID != "")
	addProv("abstract", rec.Abstract != "")
	addProv("authors", len(rec.Authors) > 0)
	addProv("venue", rec.Venue != "")
	addProv("year", rec.Year > 0)
	addProv("pdf_url", rec.PDFURL != "")
	addProv("access_status", rec.AccessStatus != "")
}

func mergeIntoRecord(dst *AcademicRecord, src AcademicRecord) {
	if dst.Title == "" && src.Title != "" {
		dst.Title = src.Title
	}
	if dst.DOI == "" && src.DOI != "" {
		dst.DOI = src.DOI
	}
	if dst.ArXivID == "" && src.ArXivID != "" {
		dst.ArXivID = src.ArXivID
	}
	if dst.PMID == "" && src.PMID != "" {
		dst.PMID = src.PMID
	}
	if dst.PMCID == "" && src.PMCID != "" {
		dst.PMCID = src.PMCID
	}
	// Prefer longer abstract when merging multiple metadata sources (e.g. CrossRef + OpenAlex).
	if len(src.Abstract) > len(dst.Abstract) {
		dst.Abstract = src.Abstract
	}
	if len(dst.Authors) == 0 && len(src.Authors) > 0 {
		dst.Authors = append([]string(nil), src.Authors...)
	}
	if dst.Year == 0 && src.Year > 0 {
		dst.Year = src.Year
	}
	if dst.PublicationDate == "" && src.PublicationDate != "" {
		dst.PublicationDate = src.PublicationDate
	}
	if dst.Venue == "" && src.Venue != "" {
		dst.Venue = src.Venue
	}
	if dst.URL == "" && src.URL != "" {
		dst.URL = src.URL
	}
	if dst.PDFURL == "" && src.PDFURL != "" {
		dst.PDFURL = src.PDFURL
		dst.FullTextProvider = src.FullTextProvider
	} else if dst.FullTextProvider == "" && src.FullTextProvider != "" && src.PDFURL != "" {
		// Prefer an authorized OA full-text provider URL over an unverified metadata link.
		dst.PDFURL = src.PDFURL
		dst.FullTextProvider = src.FullTextProvider
	}
	if src.IsOpenAccess {
		dst.IsOpenAccess = true
	}
	if dst.IsOpenAccess && dst.PDFURL != "" {
		dst.AccessStatus = AccessStatusOpenAccess
	}
	if dst.License == "" && src.License != "" {
		dst.License = src.License
	}
	dst.Keywords = unionStrings(dst.Keywords, src.Keywords)
	dst.SourcePlatforms = unionStrings(dst.SourcePlatforms, src.SourcePlatforms)

	if dst.FieldSources == nil {
		dst.FieldSources = make(map[string][]FieldSourceProvenance)
	}
	for field, provs := range src.FieldSources {
		existing := dst.FieldSources[field]
		for _, p := range provs {
			dup := false
			for _, ep := range existing {
				if ep.Platform == p.Platform && ep.EvidenceType == p.EvidenceType {
					dup = true
					break
				}
			}
			if !dup {
				existing = append(existing, p)
			}
		}
		dst.FieldSources[field] = existing
	}
}

func unionStrings(a, b []string) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	var out []string
	for _, list := range [][]string{a, b} {
		for _, item := range list {
			trimmed := strings.TrimSpace(item)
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
	}
	return out
}

// VerifyOAPDF validates downloaded OA PDF bytes:
//  1. Checks the %PDF-1.x / %PDF-2.x magic header and rejects HTML block pages
//     or non-PDF payloads masquerading as PDFs;
//  2. Computes the SHA-256 hex digest of the PDF payload;
//  3. Extracts real first-page PDF content stream text (bounded <= 2 MiB) plus
//     decoded /Title metadata, rejecting mismatched wrong documents even when
//     /Title metadata is absent or generic, and keeping scanned/image-only
//     PDFs without text as not_checked.
func VerifyOAPDF(data []byte, expectedTitle, expectedDOI string) (string, string, error) {
	if len(data) < 16 {
		return "", PDFVerifyStatusRejectedNotPDF, fmt.Errorf("%w: payload too short (%d bytes)", ErrFakeOrInvalidPDF, len(data))
	}

	trimmed := bytes.TrimLeft(data, "\x00\t\r\n ")
	if !bytes.HasPrefix(trimmed, []byte("%PDF-")) {
		preview := strings.ToLower(string(trimmed[:minInt(len(trimmed), 256)]))
		if strings.Contains(preview, "<html") || strings.Contains(preview, "<!doctype") || strings.Contains(preview, "cloudflare") {
			return "", PDFVerifyStatusRejectedNotPDF, fmt.Errorf("%w: received HTML interception page instead of PDF", ErrFakeOrInvalidPDF)
		}
		return "", PDFVerifyStatusRejectedNotPDF, fmt.Errorf("%w: missing %%PDF- magic header", ErrFakeOrInvalidPDF)
	}

	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])

	headWindow := data
	if len(headWindow) > 65536 {
		headWindow = headWindow[:65536]
	}
	nonStreamHead := stripPDFBinaryStreams(headWindow)
	lowerNonStream := strings.ToLower(string(nonStreamHead))

	// Reject explicit HTML error/challenge embedded outside binary PDF streams.
	if strings.Contains(lowerNonStream, "<!doctype html") || strings.Contains(lowerNonStream, "<html") {
		return digest, PDFVerifyStatusRejectedNotPDF, fmt.Errorf("%w: embedded HTML block page detected", ErrFakeOrInvalidPDF)
	}

	signals := extractPDFIdentitySignals(data)
	normDOI := NormalizeDOI(expectedDOI)
	titleTokens := significantTitleTokens(expectedTitle)

	lowerPage := strings.ToLower(signals.FirstPageText)
	pageTokens := significantTitleTokens(signals.FirstPageText)
	substantivePage := len(pageTokens) >= 4 || countAlnumCJKRunes(signals.FirstPageText) >= 30

	if substantivePage {
		if normDOI != "" && strings.Contains(lowerPage, strings.ToLower(normDOI)) {
			return digest, PDFVerifyStatusVerified, nil
		}
		if len(titleTokens) > 0 {
			matched := countMatchedTitleTokens(lowerPage, titleTokens)
			if meetsTitleVerificationThreshold(matched, len(titleTokens)) {
				return digest, PDFVerifyStatusVerified, nil
			}
			overlap := float64(matched) / float64(len(titleTokens))
			if overlap < 0.35 || (len(titleTokens) >= 2 && matched < 2) {
				return digest, PDFVerifyStatusRejectedTitle, fmt.Errorf(
					"%w: first-page PDF text does not match expected paper title %q",
					ErrFakeOrInvalidPDF, expectedTitle,
				)
			}
			return digest, PDFVerifyStatusNotChecked, nil
		}
		if normDOI != "" && strings.Contains(strings.ToLower(signals.MetadataText), strings.ToLower(normDOI)) {
			return digest, PDFVerifyStatusVerified, nil
		}
		return digest, PDFVerifyStatusNotChecked, nil
	}

	// No substantive page-1 text extracted (synthetic metadata-only PDF or image/scanned PDF).
	lowerMeta := strings.ToLower(signals.MetadataText + " " + signals.FirstPageText)
	if normDOI != "" && strings.Contains(lowerMeta, strings.ToLower(normDOI)) {
		return digest, PDFVerifyStatusVerified, nil
	}
	if len(titleTokens) > 0 {
		matched := countMatchedTitleTokens(lowerMeta, titleTokens)
		if meetsTitleVerificationThreshold(matched, len(titleTokens)) {
			return digest, PDFVerifyStatusVerified, nil
		}
		if hasExplicitContradictingDecodedTitles(signals.ExplicitTitles, titleTokens) {
			return digest, PDFVerifyStatusRejectedTitle, fmt.Errorf(
				"%w: PDF /Title metadata does not match expected paper title %q",
				ErrFakeOrInvalidPDF, expectedTitle,
			)
		}
	}

	return digest, PDFVerifyStatusNotChecked, nil
}

func countMatchedTitleTokens(textLower string, titleTokens []string) int {
	matched := 0
	for _, tok := range titleTokens {
		if strings.Contains(textLower, tok) {
			matched++
		}
	}
	return matched
}

func meetsTitleVerificationThreshold(matched, total int) bool {
	if total == 0 || matched == 0 {
		return false
	}
	if total == 1 {
		return matched >= 1
	}
	return matched >= 2 && float64(matched)/float64(total) >= 0.40
}

func countAlnumCJKRunes(s string) int {
	count := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			count++
		}
	}
	return count
}

func stripPDFBinaryStreams(data []byte) []byte {
	var out bytes.Buffer
	rest := data
	for len(rest) > 0 {
		idx := bytes.Index(rest, []byte("stream"))
		if idx < 0 {
			out.Write(rest)
			break
		}
		// Ensure "stream" is not the tail of "endstream".
		if idx >= 3 && bytes.Equal(rest[idx-3:idx], []byte("end")) {
			out.Write(rest[:idx+6])
			rest = rest[idx+6:]
			continue
		}
		after := idx + 6
		if after < len(rest) && (rest[after] == '\r' || rest[after] == '\n') {
			out.Write(rest[:idx])
			out.WriteByte(' ')
			endIdx := bytes.Index(rest[after:], []byte("endstream"))
			if endIdx < 0 {
				break
			}
			rest = rest[after+endIdx+len("endstream"):]
			continue
		}
		out.Write(rest[:after])
		rest = rest[after:]
	}
	return out.Bytes()
}

var pdfTitleKeyRe = regexp.MustCompile(`(?i)/Title\s*`)

func extractPDFTitleStrings(nonStream []byte) []string {
	matches := pdfTitleKeyRe.FindAllIndex(nonStream, -1)
	var titles []string
	for _, m := range matches {
		pos := m[1]
		if pos >= len(nonStream) {
			continue
		}
		switch nonStream[pos] {
		case '(':
			if raw, ok := readPDFLiteralString(nonStream[pos:]); ok {
				if decoded := decodePDFBytesToUTF8(raw); strings.TrimSpace(decoded) != "" {
					titles = append(titles, strings.TrimSpace(decoded))
				}
			}
		case '<':
			if pos+1 < len(nonStream) && nonStream[pos+1] != '<' {
				if raw, ok := readPDFHexString(nonStream[pos:]); ok {
					if decoded := decodePDFBytesToUTF8(raw); strings.TrimSpace(decoded) != "" {
						titles = append(titles, strings.TrimSpace(decoded))
					}
				}
			}
		}
	}
	return titles
}

func readPDFLiteralString(s []byte) ([]byte, bool) {
	raw, consumed := readPDFLiteralStringWithLen(s)
	return raw, consumed > 0
}

const maxPDFHexBytes = 65536

func readPDFHexString(s []byte) ([]byte, bool) {
	raw, _, ok := readPDFHexStringBounded(s)
	return raw, ok
}

// readPDFHexStringBounded decodes a <...> hex string within maxPDFHexBytes.
// When unclosed before the cap, returned scannedLen lets callers skip the
// scanned prefix in O(N) without quadratic re-scanning.
func readPDFHexStringBounded(s []byte) ([]byte, int, bool) {
	if len(s) == 0 || s[0] != '<' {
		return nil, 0, false
	}
	window := s[1:]
	if len(window) > maxPDFHexBytes {
		window = window[:maxPDFHexBytes]
	}
	end := bytes.IndexByte(window, '>')
	if end < 0 {
		return nil, 1 + len(window), false
	}
	var hexChars []byte
	for _, b := range window[:end] {
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
			continue
		}
		hexChars = append(hexChars, b)
	}
	if len(hexChars)%2 == 1 {
		hexChars = append(hexChars, '0')
	}
	raw, err := hex.DecodeString(string(hexChars))
	if err != nil {
		return nil, 1 + end + 1, false
	}
	return raw, 1 + end + 1, true
}

func decodePDFBytesToUTF8(raw []byte) string {
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		payload := raw[2:]
		u16 := make([]uint16, 0, len(payload)/2)
		for i := 0; i+1 < len(payload); i += 2 {
			u16 = append(u16, uint16(payload[i])<<8|uint16(payload[i+1]))
		}
		return string(utf16.Decode(u16))
	}
	if len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
		payload := raw[2:]
		u16 := make([]uint16, 0, len(payload)/2)
		for i := 0; i+1 < len(payload); i += 2 {
			u16 = append(u16, uint16(payload[i])|uint16(payload[i+1])<<8)
		}
		return string(utf16.Decode(u16))
	}
	return string(raw)
}

var genericPDFTitleStopwords = map[string]bool{
	"untitled": true, "document": true, "microsoft": true, "word": true,
	"latex": true, "hyperref": true, "acrobat": true, "article": true,
	"manuscript": true, "preprint": true, "fulltext": true, "default": true,
}

func hasExplicitContradictingDecodedTitles(explicitTitles []string, expectedTokens []string) bool {
	for _, title := range explicitTitles {
		lowerTitle := strings.ToLower(title)
		candTokens := significantTitleTokens(title)
		var substantive []string
		for _, ct := range candTokens {
			if !genericPDFTitleStopwords[ct] {
				substantive = append(substantive, ct)
			}
		}
		if len(substantive) < 2 {
			continue
		}
		matched := false
		for _, exp := range expectedTokens {
			if strings.Contains(lowerTitle, exp) {
				matched = true
				break
			}
		}
		if !matched {
			return true
		}
	}
	return false
}

func significantTitleTokens(title string) []string {
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		tok := strings.ToLower(cur.String())
		cur.Reset()
		if len(tok) >= 4 || hasCJK(tok) {
			tokens = append(tokens, tok)
		}
	}
	for _, r := range title {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	sort.Strings(tokens)
	return tokens
}

func hasCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
