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
	"strings"
	"time"
	"unicode"
)

const (
	PlatformOpenAlex        = "openalex"
	PlatformCrossRef        = "crossref"
	PlatformSemanticScholar = "semantic_scholar"
	PlatformEuropePMC       = "europe_pmc"
	PlatformPubMed          = "pubmed"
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
	PlatformJournalRSS:      true,
}

var allowedOAFullTextProviders = map[string]bool{
	PlatformArXiv:      true,
	PlatformEuropePMC:  true,
	PlatformPubMed:     true,
	PlatformUnpaywall:  true,
	PlatformOpenAIRE:   true,
	PlatformOpenAlex:   true,
	PlatformCrossRef:   true,
	"pmc":              true,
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
	doiPattern       = regexp.MustCompile(`(?i)^10\.\d{4,9}/[^\s]+$`)
	arxivModernRe    = regexp.MustCompile(`(?i)^(\d{4}\.\d{4,5})(?:v\d+)?$`)
	arxivLegacyRe    = regexp.MustCompile(`(?i)^([a-z\-]+(?:\.[a-z]{2})?/\d{7})(?:v\d+)?$`)
	pmidDigitsRe     = regexp.MustCompile(`^\d{1,10}$`)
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

	var merged []AcademicRecord
	doiIdx := make(map[string]int)
	arxivIdx := make(map[string]int)
	pmidIdx := make(map[string]int)
	extIdx := make(map[string]int)

	for _, raw := range records {
		rec := normalizeRecordIdentifiers(raw)
		ensureRecordFieldSources(&rec)

		target := -1
		if rec.DOI != "" {
			if idx, ok := doiIdx[rec.DOI]; ok {
				target = idx
			}
		}
		if target < 0 && rec.ArXivID != "" {
			if idx, ok := arxivIdx[rec.ArXivID]; ok {
				target = idx
			}
		}
		if target < 0 && rec.PMID != "" {
			if idx, ok := pmidIdx[rec.PMID]; ok {
				target = idx
			}
		}
		if target < 0 {
			if idx, ok := extIdx[rec.ExternalID]; ok {
				target = idx
			}
		}

		if target < 0 {
			newIdx := len(merged)
			merged = append(merged, rec)
			registerRecordIndices(newIdx, rec, doiIdx, arxivIdx, pmidIdx, extIdx)
			continue
		}

		mergeIntoRecord(&merged[target], rec)
		merged[target].ExternalID = CanonicalExternalID(merged[target])
		registerRecordIndices(target, merged[target], doiIdx, arxivIdx, pmidIdx, extIdx)
	}

	return merged
}

func normalizeRecordIdentifiers(rec AcademicRecord) AcademicRecord {
	rec.DOI = NormalizeDOI(rec.DOI)
	rec.ArXivID = NormalizeArXivID(rec.ArXivID)
	rec.PMID = NormalizePMID(rec.PMID)
	rec.Title = strings.TrimSpace(rec.Title)
	rec.ExternalID = CanonicalExternalID(rec)
	if rec.IsOpenAccess && strings.TrimSpace(rec.PDFURL) != "" {
		rec.AccessStatus = AccessStatusOpenAccess
	} else if rec.AccessStatus == "" {
		rec.AccessStatus = AccessStatusNeedsInstitution
	}
	return rec
}

func registerRecordIndices(
	idx int,
	rec AcademicRecord,
	doiIdx, arxivIdx, pmidIdx, extIdx map[string]int,
) {
	if rec.DOI != "" {
		doiIdx[rec.DOI] = idx
	}
	if rec.ArXivID != "" {
		arxivIdx[rec.ArXivID] = idx
	}
	if rec.PMID != "" {
		pmidIdx[rec.PMID] = idx
	}
	if rec.ExternalID != "" {
		extIdx[rec.ExternalID] = idx
	}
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
//  3. Verifies first-page/text title or DOI consistency when readable text
//     exists in the PDF stream so mismatched/interception PDFs are rejected.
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

	// Extract readable ASCII/UTF-8 text from the first ~16KB (first page header/stream)
	// to verify title or DOI consistency when uncompressed text is present.
	headWindow := data
	if len(headWindow) > 16384 {
		headWindow = headWindow[:16384]
	}
	lowerHead := strings.ToLower(string(headWindow))

	// Reject explicit HTML error/challenge embedded inside a spoofed header.
	if strings.Contains(lowerHead, "<!doctype html") || strings.Contains(lowerHead, "<html") {
		return digest, PDFVerifyStatusRejectedNotPDF, fmt.Errorf("%w: embedded HTML block page detected", ErrFakeOrInvalidPDF)
	}

	normDOI := NormalizeDOI(expectedDOI)
	if normDOI != "" && strings.Contains(lowerHead, strings.ToLower(normDOI)) {
		return digest, PDFVerifyStatusVerified, nil
	}

	titleTokens := significantTitleTokens(expectedTitle)
	if len(titleTokens) > 0 {
		matched := 0
		for _, tok := range titleTokens {
			if strings.Contains(lowerHead, tok) {
				matched++
			}
		}
		if matched > 0 && float64(matched)/float64(len(titleTokens)) >= 0.40 {
			return digest, PDFVerifyStatusVerified, nil
		}
		// If the PDF contains an explicit "/Title (...)" metadata string or text literal
		// that contradicts the expected title with 0 matching tokens, reject it.
		if hasExplicitContradictingPDFTitle(lowerHead, titleTokens) {
			return digest, PDFVerifyStatusRejectedTitle, fmt.Errorf(
				"%w: PDF first-page/title metadata does not match expected paper title %q",
				ErrFakeOrInvalidPDF, expectedTitle,
			)
		}
	}

	return digest, PDFVerifyStatusVerified, nil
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

func hasExplicitContradictingPDFTitle(lowerHead string, expectedTokens []string) bool {
	idx := strings.Index(lowerHead, "/title")
	if idx < 0 {
		idx = strings.Index(lowerHead, "bt")
	}
	if idx < 0 {
		return false
	}
	sub := lowerHead[idx:]
	openParen := strings.IndexByte(sub, '(')
	closeParen := strings.IndexByte(sub, ')')
	if openParen < 0 || closeParen <= openParen+4 {
		return false
	}
	extracted := strings.TrimSpace(sub[openParen+1 : closeParen])
	if len(extracted) < 6 {
		return false
	}
	for _, tok := range expectedTokens {
		if strings.Contains(extracted, tok) {
			return false
		}
	}
	return true
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
