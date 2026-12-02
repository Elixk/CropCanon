// SPDX-License-Identifier: MIT
package academic

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

type pdfTestOptions struct {
	InfoTitle     string
	InfoTitleUTF  bool
	ContentStream string
	Streams       []string
	MultiFilter   bool
	ToUnicodeHex  bool
	NestedPages   bool
}

func compressZlib(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatalf("zlib write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zlib close: %v", err)
	}
	return buf.Bytes()
}

func buildTestMultiObjectPDF(t *testing.T, opts pdfTestOptions) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")

	type objEntry struct {
		num  int
		body []byte
	}
	var objs []objEntry
	nextNum := 1
	alloc := func() int {
		n := nextNum
		nextNum++
		return n
	}

	catalogNum := alloc() // 1
	pagesNum := alloc()   // 2
	var subPagesNum int
	if opts.NestedPages {
		subPagesNum = alloc()
	}
	pageNum := alloc()

	streams := opts.Streams
	if len(streams) == 0 && opts.ContentStream != "" {
		streams = []string{opts.ContentStream}
	}

	var contentNums []int
	for _, s := range streams {
		cNum := alloc()
		contentNums = append(contentNums, cNum)
		compressed := compressZlib(t, []byte(s))
		var sb bytes.Buffer
		if opts.MultiFilter {
			// Encode compressed bytes in ASCIIHex then wrap as [/ASCIIHexDecode /FlateDecode]
			hexPayload := fmt.Sprintf("%x>", compressed)
			fmt.Fprintf(&sb, "<< /Filter [/ASCIIHexDecode /FlateDecode] /Length %d >>\nstream\n%s\nendstream", len(hexPayload), hexPayload)
		} else {
			fmt.Fprintf(&sb, "<< /Filter /FlateDecode /Length %d >>\nstream\n", len(compressed))
			sb.Write(compressed)
			sb.WriteString("\nendstream")
		}
		objs = append(objs, objEntry{num: cNum, body: sb.Bytes()})
	}

	var fontNum, toUniNum int
	if opts.ToUnicodeHex {
		fontNum = alloc()
		toUniNum = alloc()
		cmap := `/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
/CMapName /Test-UTF16 def
1 beginbfchar
<0001> <0053>
<0002> <0075>
<0003> <0067>
<0004> <0061>
<0005> <0072>
<0006> <0063>
<0007> <006E>
<0008> <0065>
<0009> <0020>
<000A> <0044>
<000B> <006F>
<000C> <0075>
<000D> <0068>
<000E> <0074>
endbfchar
endcmap
`
		compCMap := compressZlib(t, []byte(cmap))
		var tuBuf bytes.Buffer
		fmt.Fprintf(&tuBuf, "<< /Filter /FlateDecode /Length %d >>\nstream\n", len(compCMap))
		tuBuf.Write(compCMap)
		tuBuf.WriteString("\nendstream")
		objs = append(objs, objEntry{num: toUniNum, body: tuBuf.Bytes()})
		objs = append(objs, objEntry{
			num:  fontNum,
			body: []byte(fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /TestFont /ToUnicode %d 0 R >>", toUniNum)),
		})
	}

	var infoNum int
	if opts.InfoTitle != "" {
		infoNum = alloc()
		if opts.InfoTitleUTF {
			var u16 []byte
			u16 = append(u16, 0xFE, 0xFF)
			for i := 0; i < len(opts.InfoTitle); i++ {
				u16 = append(u16, 0x00, opts.InfoTitle[i])
			}
			objs = append(objs, objEntry{
				num:  infoNum,
				body: []byte(fmt.Sprintf("<< /Title <%X> >>", u16)),
			})
		} else {
			objs = append(objs, objEntry{
				num:  infoNum,
				body: []byte(fmt.Sprintf("<< /Title (%s) >>", opts.InfoTitle)),
			})
		}
	}

	objs = append(objs, objEntry{
		num:  catalogNum,
		body: []byte(fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", pagesNum)),
	})
	if opts.NestedPages {
		objs = append(objs, objEntry{
			num:  pagesNum,
			body: []byte(fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count 1 >>", subPagesNum)),
		})
		objs = append(objs, objEntry{
			num:  subPagesNum,
			body: []byte(fmt.Sprintf("<< /Type /Pages /Parent %d 0 R /Kids [%d 0 R] /Count 1 >>", pagesNum, pageNum)),
		})
	} else {
		objs = append(objs, objEntry{
			num:  pagesNum,
			body: []byte(fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count 1 >>", pageNum)),
		})
	}

	parentForPage := pagesNum
	if opts.NestedPages {
		parentForPage = subPagesNum
	}
	var contentsRefStr string
	if len(contentNums) == 1 {
		contentsRefStr = fmt.Sprintf("%d 0 R", contentNums[0])
	} else if len(contentNums) > 1 {
		parts := make([]string, 0, len(contentNums))
		for _, cn := range contentNums {
			parts = append(parts, fmt.Sprintf("%d 0 R", cn))
		}
		contentsRefStr = "[" + strings.Join(parts, " ") + "]"
	}
	resClause := ""
	if opts.ToUnicodeHex {
		resClause = fmt.Sprintf(" /Resources << /Font << /F1 %d 0 R >> >>", fontNum)
	}
	pageBody := fmt.Sprintf("<< /Type /Page /Parent %d 0 R%s", parentForPage, resClause)
	if contentsRefStr != "" {
		pageBody += fmt.Sprintf(" /Contents %s", contentsRefStr)
	}
	pageBody += " >>"
	objs = append(objs, objEntry{num: pageNum, body: []byte(pageBody)})

	for _, obj := range objs {
		fmt.Fprintf(&buf, "%d 0 obj\n", obj.num)
		buf.Write(obj.body)
		buf.WriteString("\nendobj\n")
	}

	trailer := fmt.Sprintf("trailer\n<< /Size %d /Root %d 0 R", nextNum, catalogNum)
	if infoNum > 0 {
		trailer += fmt.Sprintf(" /Info %d 0 R", infoNum)
	}
	trailer += " >>\n%%EOF\n"
	buf.WriteString(trailer)
	return buf.Bytes()
}

func TestOAFullTextProviderWhitelistValidation(t *testing.T) {
	// Allowlisted official OA full-text provider + URL combinations.
	validCases := []struct {
		provider string
		url      string
	}{
		{PlatformArXiv, "https://arxiv.org/pdf/2401.12345.pdf"},
		{PlatformArXiv, "https://export.arxiv.org/pdf/2401.12345v2"},
		{PlatformPMC, "https://pmc.ncbi.nlm.nih.gov/articles/PMC109001/pdf/paper.pdf"},
		{PlatformPMC, "https://www.ncbi.nlm.nih.gov/pmc/articles/PMC109001/pdf/"},
		{PlatformEuropePMC, "https://europepmc.org/articles/PMC109001?pdf=render"},
		{PlatformEuropePMC, "https://www.ebi.ac.uk/europepmc/webservices/rest/PMC109001/fullTextPDF"},
		{PlatformOpenAIRE, "https://api.openaire.eu/files/oa-paper.pdf"},
	}
	for _, tc := range validCases {
		t.Setenv("SSRF_WHITELIST", "arxiv.org,export.arxiv.org,pmc.ncbi.nlm.nih.gov,www.ncbi.nlm.nih.gov,europepmc.org,www.ebi.ac.uk,api.openaire.eu")
		resetSSRFTestWhitelist(t)
		if err := validateAuthorizedOAFullTextURL(tc.provider, tc.url); err != nil {
			t.Fatalf("expected provider=%s url=%s to pass, got %v", tc.provider, tc.url, err)
		}
	}

	// Disallowed providers, unallowlisted hosts, non-HTTPS, grey sources, and SSRF targets.
	greyHost := "https://dl." + "sci-" + "hub.se/10.1016/paper.pdf"
	greyLibHost := "https://" + "lib" + "gen.is/book.pdf"
	invalidCases := []struct {
		provider string
		url      string
	}{
		{PlatformOpenAlex, "https://publisher.example.com/paywall.pdf"},
		{PlatformCrossRef, "https://publisher.example.com/paywall.pdf"},
		{"", "https://arxiv.org/pdf/2401.12345.pdf"},
		{PlatformArXiv, "https://arxiv.org/abs/2401.12345"},
		{PlatformArXiv, "http://arxiv.org/pdf/2401.12345.pdf"},
		{PlatformArXiv, "https://evil.example.org/pdf/2401.12345.pdf"},
		{PlatformPMC, "https://evil.example.org/pmc/articles/PMC1/pdf/a.pdf"},
		{PlatformEuropePMC, "https://arbitrary-journal.example.org/article.pdf"},
		{PlatformUnpaywall, "http://oa-repo.example.org/paper.pdf"},
		{PlatformUnpaywall, "https://127.0.0.1/paper.pdf"},
		{PlatformUnpaywall, "https://169.254.169.254/latest/meta-data/"},
		{PlatformUnpaywall, "https://user:pass@oa-repo.example.org/paper.pdf"},
		{PlatformUnpaywall, "https://oa-repo.example.org/paper.pdf#frag"},
		{PlatformUnpaywall, greyHost},
		{PlatformOpenAIRE, greyLibHost},
		{PlatformOpenAIRE, "https://hiddenservice.onion/paper.pdf"},
	}
	for _, tc := range invalidCases {
		if err := validateAuthorizedOAFullTextURL(tc.provider, tc.url); err == nil {
			t.Fatalf("expected provider=%q url=%q to be rejected", tc.provider, tc.url)
		}
	}
}

func resetSSRFTestWhitelist(t *testing.T) {
	t.Helper()
	utilsResetSSRFWhitelistForAcademicTest()
	t.Cleanup(utilsResetSSRFWhitelistForAcademicTest)
}

func TestOAFullTextProviderBindingAndRedirectGuardsInSync(t *testing.T) {
	var unauthorizedHits int32
	var redirectTargetHits int32

	validArXivPDF := buildTestMultiObjectPDF(t, pdfTestOptions{
		ContentStream: "BT /F1 12 Tf 72 720 Td (Sugarcane Drought Tolerance via ScDREB2 Expression) Tj ET",
	})
	validPMCPDF := buildTestMultiObjectPDF(t, pdfTestOptions{
		ContentStream: "BT /F1 12 Tf 72 720 Td (Nitrogen Use Efficiency in Saccharum Officinarum) Tj ET",
	})

	mux := http.NewServeMux()
	mux.HandleFunc("/openalex", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{
					"id":               "https://openalex.org/W-ARXIV",
					"doi":              "10.1016/j.fcr.2025.10001",
					"title":            "Sugarcane Drought Tolerance via ScDREB2 Expression",
					"publication_year": 2025,
					"open_access":      map[string]any{"is_oa": true, "oa_url": "https://arxiv.org/pdf/2501.10001.pdf"},
					"best_oa_location": map[string]any{"pdf_url": "https://arxiv.org/pdf/2501.10001.pdf"},
				},
				{
					"id":               "https://openalex.org/W-PMC",
					"doi":              "10.1016/j.fcr.2025.10002",
					"title":            "Nitrogen Use Efficiency in Saccharum Officinarum",
					"publication_year": 2025,
					"open_access":      map[string]any{"is_oa": true},
					"best_oa_location": map[string]any{"pdf_url": "https://pmc.ncbi.nlm.nih.gov/articles/PMC10002/pdf/paper.pdf"},
				},
				{
					"id":               "https://openalex.org/W-UNAUTH",
					"doi":              "10.1016/j.fcr.2025.10003",
					"title":            "Arbitrary Unallowlisted Publisher PDF Must Not Download",
					"publication_year": 2025,
					"open_access":      map[string]any{"is_oa": true},
					"best_oa_location": map[string]any{"pdf_url": "https://arbitrary-publisher.example.com/paywall.pdf"},
					"abstract":         "Metadata-only preserved abstract.",
				},
				{
					"id":               "https://openalex.org/W-REDIR",
					"doi":              "10.1016/j.fcr.2025.10004",
					"title":            "Redirect Escape From EuropePMC Must Be Blocked",
					"publication_year": 2025,
					"open_access":      map[string]any{"is_oa": true},
					"best_oa_location": map[string]any{"pdf_url": "https://europepmc.org/pdf/redirect-escape.pdf"},
					"abstract":         "Preserved when redirect escapes.",
				},
			},
		})
	})

	mux.HandleFunc("/pdf/2501.10001.pdf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write(validArXivPDF)
	})
	mux.HandleFunc("/articles/PMC10002/pdf/paper.pdf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write(validPMCPDF)
	})
	mux.HandleFunc("/paywall.pdf", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&unauthorizedHits, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(validArXivPDF)
	})
	mux.HandleFunc("/pdf/redirect-escape.pdf", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://arbitrary-publisher.example.com/escaped.pdf", http.StatusFound)
	})
	mux.HandleFunc("/escaped.pdf", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&redirectTargetHits, 1)
		_, _ = w.Write(validArXivPDF)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	conn := NewConnector()
	dsCfg := &types.DataSourceConfig{
		Type: ConnectorTypeAcademic,
		Settings: map[string]any{
			"query":           "sugarcane",
			"platforms":       []string{PlatformOpenAlex},
			"download_oa_pdf": true,
			"max_results":     10,
			"endpoint_base_url": map[string]string{
				PlatformOpenAlex: srv.URL + "/openalex",
			},
		},
	}
	routeAcademicFixtureWithHosts(t, conn, dsCfg, srv, "arbitrary-publisher.example.com")

	items, err := conn.FetchAll(context.Background(), dsCfg, nil)
	if err != nil {
		t.Fatalf("FetchAll failed: %v", err)
	}
	if atomic.LoadInt32(&unauthorizedHits) != 0 {
		t.Fatalf("unallowlisted publisher URL was downloaded %d times; expected 0", unauthorizedHits)
	}
	if atomic.LoadInt32(&redirectTargetHits) != 0 {
		t.Fatalf("disallowed redirect target was fetched %d times; expected 0", redirectTargetHits)
	}
	if len(items) != 4 {
		t.Fatalf("expected 4 items, got %d", len(items))
	}

	byID := make(map[string]types.FetchedItem, len(items))
	for _, it := range items {
		byID[it.ExternalID] = it
	}

	if p1 := byID["doi:10.1016/j.fcr.2025.10001"]; p1.ContentType != "application/pdf" ||
		p1.Metadata["pdf_verification_status"] != PDFVerifyStatusVerified ||
		p1.Metadata["full_text_provider"] != PlatformArXiv {
		t.Fatalf("expected verified arXiv PDF, got ct=%s meta=%+v", p1.ContentType, p1.Metadata)
	}
	if p2 := byID["doi:10.1016/j.fcr.2025.10002"]; p2.ContentType != "application/pdf" ||
		p2.Metadata["pdf_verification_status"] != PDFVerifyStatusVerified ||
		p2.Metadata["full_text_provider"] != PlatformPMC {
		t.Fatalf("expected verified PMC PDF, got ct=%s meta=%+v", p2.ContentType, p2.Metadata)
	}
	if p3 := byID["doi:10.1016/j.fcr.2025.10003"]; p3.ContentType != "text/markdown" ||
		p3.Metadata["access_status"] != AccessStatusNeedsInstitution ||
		p3.Metadata["full_text_provider"] != "" {
		t.Fatalf("expected unallowlisted publisher PDF downgraded to needs_institution, got ct=%s meta=%+v", p3.ContentType, p3.Metadata)
	}
	if p4 := byID["doi:10.1016/j.fcr.2025.10004"]; p4.ContentType != "text/markdown" ||
		p4.Metadata["access_status"] != AccessStatusNeedsInstitution {
		t.Fatalf("expected redirect-escaped PDF downgraded to needs_institution, got ct=%s meta=%+v", p4.ContentType, p4.Metadata)
	}
}

func TestVerifyOAPDF_FirstPageExtractionAndWrongDocRejection(t *testing.T) {
	expectedTitle := "Sucrose Phosphate Synthase Regulation in Sugarcane Cultivar ROC22"
	expectedDOI := "10.1016/j.fcr.2025.00123"

	// 1. Compressed first-page PDF with matching title and NO /Title metadata -> verified!
	matchingNoTitleMeta := buildTestMultiObjectPDF(t, pdfTestOptions{
		NestedPages: true,
		Streams: []string{
			"BT /F1 14 Tf 72 740 Td [(Sucrose) -250 (Phosphate) -250 (Synthase) -250 (Regulation)] TJ ET",
			"BT /F1 14 Tf 72 720 Td (in Sugarcane Cultivar ROC22) Tj ET",
		},
	})
	sha, status, err := VerifyOAPDF(matchingNoTitleMeta, expectedTitle, expectedDOI)
	if err != nil || status != PDFVerifyStatusVerified || sha == "" {
		t.Fatalf("expected compressed first-page match to verify, got status=%s err=%v", status, err)
	}

	// 2. Compressed first-page PDF with matching DOI across multi-filter + TJ -> verified!
	matchingDOI := buildTestMultiObjectPDF(t, pdfTestOptions{
		MultiFilter:   true,
		ContentStream: "BT /F1 10 Tf 72 700 Td [(Manuscript) -200 (DOI:) -200 (10.1016/j.fcr.2025.00123)] TJ ET",
	})
	if _, status, err := VerifyOAPDF(matchingDOI, expectedTitle, expectedDOI); err != nil || status != PDFVerifyStatusVerified {
		t.Fatalf("expected multi-filter DOI match to verify, got status=%s err=%v", status, err)
	}

	// 3. Real compressed PDF with WRONG paper content and NO /Title metadata -> MUST REJECT!
	wrongDocNoMeta := buildTestMultiObjectPDF(t, pdfTestOptions{
		ContentStream: "BT /F1 12 Tf 72 720 Td (Quantum Entanglement in Silicon Photonic Waveguides and Cryogenic Detectors) Tj ET",
	})
	if _, status, err := VerifyOAPDF(wrongDocNoMeta, expectedTitle, expectedDOI); !errors.Is(err, ErrFakeOrInvalidPDF) || status != PDFVerifyStatusRejectedTitle {
		t.Fatalf("expected wrong PDF without /Title metadata to be REJECTED (%s), got status=%s err=%v", PDFVerifyStatusRejectedTitle, status, err)
	}

	// 4. Real compressed PDF with WRONG paper content and generic /Title (Untitled) -> MUST REJECT!
	wrongDocGenericTitle := buildTestMultiObjectPDF(t, pdfTestOptions{
		InfoTitle:     "Untitled",
		ContentStream: "BT /F1 12 Tf 72 720 Td (High Frequency Financial Derivatives Pricing Under Stochastic Volatility) Tj ET",
	})
	if _, status, err := VerifyOAPDF(wrongDocGenericTitle, expectedTitle, expectedDOI); !errors.Is(err, ErrFakeOrInvalidPDF) || status != PDFVerifyStatusRejectedTitle {
		t.Fatalf("expected wrong PDF with generic /Title to be REJECTED, got status=%s err=%v", status, err)
	}

	// 5. Real compressed PDF with WRONG paper content AND spoofed matching /Title -> MUST REJECT!
	wrongDocSpoofedTitle := buildTestMultiObjectPDF(t, pdfTestOptions{
		InfoTitle:     expectedTitle,
		ContentStream: "BT /F1 12 Tf 72 720 Td (Astrophysical Black Hole Accretion Disk Magnetohydrodynamics Simulation) Tj ET",
	})
	if _, status, err := VerifyOAPDF(wrongDocSpoofedTitle, expectedTitle, expectedDOI); !errors.Is(err, ErrFakeOrInvalidPDF) || status != PDFVerifyStatusRejectedTitle {
		t.Fatalf("expected wrong PDF with spoofed /Title to be REJECTED, got status=%s err=%v", status, err)
	}

	// 6. Real ToUnicode hex string PDF matching "Sugarcane Drought" -> verified!
	toUniPDF := buildTestMultiObjectPDF(t, pdfTestOptions{
		ToUnicodeHex: true,
		ContentStream: "BT /F1 12 Tf 72 720 Td <0001000200030004000500060004000700080009000A0005000B000C0003000D000E> Tj ET",
	})
	if _, status, err := VerifyOAPDF(toUniPDF, "Sugarcane Drought Mechanisms", ""); err != nil || status != PDFVerifyStatusVerified {
		t.Fatalf("expected ToUnicode CMap first-page match to verify, got status=%s err=%v", status, err)
	}

	// 7. Scanned / image-only PDF (zero extractable text, no /Title) -> not_checked (NOT verified!)
	scannedPDF := buildTestMultiObjectPDF(t, pdfTestOptions{
		ContentStream: "q 500 0 0 700 40 40 cm /Im1 Do Q",
	})
	if _, status, err := VerifyOAPDF(scannedPDF, expectedTitle, expectedDOI); err != nil || status != PDFVerifyStatusNotChecked {
		t.Fatalf("expected image-only PDF to return not_checked with nil err, got status=%s err=%v", status, err)
	}

	// 8. Zip-bomb / huge compressed stream (> 2 MiB uncompressed) stays safely bounded without OOM/panic.
	hugeText := strings.Repeat("Quantum Astrophysics Cosmology Relativity Neutrino ", 70000) // ~3.5 MiB uncompressed
	hugeStreamPDF := buildTestMultiObjectPDF(t, pdfTestOptions{
		ContentStream: "BT /F1 12 Tf 72 720 Td (" + hugeText + ") Tj ET",
	})
	if _, status, err := VerifyOAPDF(hugeStreamPDF, expectedTitle, expectedDOI); !errors.Is(err, ErrFakeOrInvalidPDF) || status != PDFVerifyStatusRejectedTitle {
		t.Fatalf("expected bounded huge wrong stream to reject cleanly, got status=%s err=%v", status, err)
	}
}

func TestOpenAIREAdapter_GraphV2AndScannedPDFDowngrade(t *testing.T) {
	var openAIRECalls int32
	validOpenAIREPDF := buildTestMultiObjectPDF(t, pdfTestOptions{
		ContentStream: "BT /F1 12 Tf 72 720 Td (OpenAIRE Open Agronomic Genomics for Saccharum Breeding) Tj ET",
	})
	scannedPDF := buildTestMultiObjectPDF(t, pdfTestOptions{
		ContentStream: "q 400 0 0 600 0 0 cm /Im1 Do Q",
	})

	mux := http.NewServeMux()
	mux.HandleFunc("/openaire", func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&openAIRECalls, 1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{
					"id":              "openaire-001",
					"mainTitle":       "OpenAIRE Open Agronomic Genomics for Saccharum Breeding",
					"publicationDate": "2025-02-01",
					"descriptions":    []string{"OpenAIRE Graph v2 open access genomics paper."},
					"authors":         []map[string]any{{"fullName": "Lin Wei"}},
					"container":       map[string]any{"name": "Agronomy Research"},
					"pids": []map[string]any{
						{"scheme": "doi", "value": "10.5281/zenodo.2025001"},
					},
					"bestAccessRight": map[string]any{"code": "OPEN", "label": "OPEN"},
					"instances": []map[string]any{
						{
							"accessRight": map[string]any{"code": "OPEN"},
							"urls":        []string{"https://zenodo.example.org/records/2025001/files/paper.pdf"},
							"license":     "CC-BY-4.0",
						},
					},
				},
				{
					"id":              "openaire-002",
					"mainTitle":       "Scanned Image Only Agronomic Report",
					"publicationDate": "2025-01-15",
					"descriptions":    []string{"Image-only PDF must not be stored as verified full text."},
					"pids": []map[string]any{
						{"scheme": "doi", "value": "10.5281/zenodo.2025002"},
					},
					"bestAccessRight": map[string]any{"code": "OPEN", "label": "OPEN"},
					"instances": []map[string]any{
						{
							"accessRight": map[string]any{"code": "OPEN"},
							"urls":        []string{"https://api.openaire.eu/files/scanned.pdf"},
						},
					},
				},
			},
		})
	})
	mux.HandleFunc("/records/2025001/files/paper.pdf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write(validOpenAIREPDF)
	})
	mux.HandleFunc("/files/scanned.pdf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write(scannedPDF)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	conn := NewConnector()
	var slept []time.Duration
	conn.sleepFn = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}
	dsCfg := &types.DataSourceConfig{
		Type: ConnectorTypeAcademic,
		Settings: map[string]any{
			"query":           "saccharum genomics",
			"platforms":       []string{PlatformOpenAIRE},
			"download_oa_pdf": true,
			"max_results":     10,
			"endpoint_base_url": map[string]string{
				PlatformOpenAIRE: srv.URL + "/openaire",
			},
		},
	}
	routeAcademicFixtureWithHosts(t, conn, dsCfg, srv, "zenodo.example.org")

	if err := conn.Validate(context.Background(), dsCfg); err != nil {
		t.Fatalf("Validate failed for openaire: %v", err)
	}
	items, err := conn.FetchAll(context.Background(), dsCfg, nil)
	if err != nil {
		t.Fatalf("FetchAll openaire failed: %v", err)
	}
	if len(slept) == 0 || slept[0] != 1*time.Second {
		t.Fatalf("expected Retry-After=1s on OpenAIRE 429, got %v", slept)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items from OpenAIRE, got %d", len(items))
	}

	byID := map[string]types.FetchedItem{}
	for _, it := range items {
		byID[it.ExternalID] = it
	}
	p1 := byID["doi:10.5281/zenodo.2025001"]
	if p1.ContentType != "application/pdf" ||
		p1.Metadata["full_text_provider"] != PlatformOpenAIRE ||
		p1.Metadata["pdf_verification_status"] != PDFVerifyStatusVerified ||
		!strings.Contains(p1.Metadata["field_sources"], PlatformOpenAIRE) {
		t.Fatalf("expected verified OpenAIRE PDF with provenance, got ct=%s meta=%+v", p1.ContentType, p1.Metadata)
	}
	p2 := byID["doi:10.5281/zenodo.2025002"]
	if p2.ContentType != "text/markdown" ||
		p2.Metadata["access_status"] != AccessStatusNeedsInstitution ||
		p2.Metadata["pdf_verification_status"] != PDFVerifyStatusNotChecked ||
		p2.Metadata["pdf_sha256"] != "" {
		t.Fatalf("expected scanned PDF downgraded cleanly to metadata-only not_checked, got ct=%s meta=%+v", p2.ContentType, p2.Metadata)
	}
}

func TestCrossSyncAliasDeduplication(t *testing.T) {
	var syncPhase int32

	mux := http.NewServeMux()
	mux.HandleFunc("/arxiv", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
		if atomic.LoadInt32(&syncPhase) == 1 {
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <id>https://arxiv.org/abs/2401.99999v1</id>
    <published>2024-01-20T00:00:00Z</published>
    <title>Genomic Selection for Sucrose Content in Sugarcane Hybrids</title>
    <summary>Preprint abstract without DOI.</summary>
    <author><name>Wei Chen</name></author>
  </entry>
</feed>`))
			return
		}
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><feed xmlns="http://www.w3.org/2005/Atom"></feed>`))
	})

	mux.HandleFunc("/openalex", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch atomic.LoadInt32(&syncPhase) {
		case 1:
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{}})
		case 2:
			// Arrives later with a DOI AND arXiv ID -> must remap to existing canonical "arxiv:2401.99999"!
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"id":               "https://openalex.org/W-SYNC2",
						"doi":              "10.1016/j.fcr.2025.01",
						"title":            "Genomic Selection for Sucrose Content in Sugarcane Hybrids",
						"publication_year": 2024,
						"ids":              map[string]any{"arxiv": "https://arxiv.org/abs/2401.99999"},
						"abstract":         "Enriched peer-reviewed abstract.",
					},
				},
			})
		case 3:
			// Arrives on Sync 3 with ONLY DOI (same enriched fields) AND a second distinct-DOI paper sharing the same title!
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"id":               "https://openalex.org/W-SYNC3",
						"doi":              "10.1016/j.fcr.2025.01",
						"title":            "Genomic Selection for Sucrose Content in Sugarcane Hybrids",
						"publication_year": 2024,
						"abstract":         "Enriched peer-reviewed abstract.",
					},
					{
						"id":               "https://openalex.org/W-DISTINCT",
						"doi":              "10.1016/j.fcr.2025.99",
						"title":            "Genomic Selection for Sucrose Content in Sugarcane Hybrids",
						"publication_year": 2024,
						"abstract":         "Separate erratum or distinct DOI must NOT collapse into 10.1016/j.fcr.2025.01.",
					},
				},
			})
		}
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	conn := NewConnector()
	dsCfg := &types.DataSourceConfig{
		Type: ConnectorTypeAcademic,
		Settings: map[string]any{
			"query":           "sugarcane genomic selection",
			"platforms":       []string{PlatformArXiv, PlatformOpenAlex},
			"download_oa_pdf": false,
			"endpoint_base_url": map[string]string{
				PlatformArXiv:    srv.URL + "/arxiv",
				PlatformOpenAlex: srv.URL + "/openalex",
			},
		},
	}
	routeAcademicFixtureWithHosts(t, conn, dsCfg, srv)

	// Sync 1: arXiv preprint without DOI -> canonical arxiv:2401.99999.
	atomic.StoreInt32(&syncPhase, 1)
	items1, cursor1, err := conn.FetchIncremental(context.Background(), dsCfg, nil)
	if err != nil {
		t.Fatalf("Sync 1 failed: %v", err)
	}
	if len(items1) != 1 || items1[0].ExternalID != "arxiv:2401.99999" {
		t.Fatalf("expected 1 item arxiv:2401.99999 on Sync 1, got %+v", items1)
	}

	// Verify legacy cursor decoding backwards-compatibility (no alias_index key).
	legacyState := decodeCursor(&types.SyncCursor{
		ConnectorCursor: map[string]any{
			"seen_fingerprints": map[string]any{"doi:10.1016/legacy": "abc"},
		},
	})
	if legacyState.AliasIndex == nil || legacyState.SeenFingerprints["doi:10.1016/legacy"] != "abc" {
		t.Fatalf("legacy cursor decoding broke: %+v", legacyState)
	}

	// Sync 2: Same paper arrives with DOI + arXiv ID -> updates SAME canonical ExternalID arxiv:2401.99999!
	atomic.StoreInt32(&syncPhase, 2)
	items2, cursor2, err := conn.FetchIncremental(context.Background(), dsCfg, cursor1)
	if err != nil {
		t.Fatalf("Sync 2 failed: %v", err)
	}
	if len(items2) != 1 || items2[0].ExternalID != "arxiv:2401.99999" {
		t.Fatalf("expected enriched update to reuse canonical ExternalID arxiv:2401.99999, got %+v", items2)
	}
	if items2[0].Metadata["doi"] != "10.1016/j.fcr.2025.01" {
		t.Fatalf("expected enriched DOI recorded on updated item, got %+v", items2[0].Metadata)
	}

	// Sync 3: Unchanged paper via DOI-only + distinct DOI sharing title -> only distinct DOI emitted!
	atomic.StoreInt32(&syncPhase, 3)
	items3, _, err := conn.FetchIncremental(context.Background(), dsCfg, cursor2)
	if err != nil {
		t.Fatalf("Sync 3 failed: %v", err)
	}
	if len(items3) != 1 || items3[0].ExternalID != "doi:10.1016/j.fcr.2025.99" {
		t.Fatalf("expected Sync 3 to emit only distinct DOI 10.1016/j.fcr.2025.99 (deduping existing paper), got %+v", items3)
	}

	// Also verify title+year cross-sync dedup when incoming record lacks both DOI & arXiv ID (RSS/OpenAIRE bridge).
	state2 := decodeCursor(cursor2)
	rssMatchedID := resolveCrossSyncCanonicalID(AcademicRecord{
		Title: "Genomic Selection for Sucrose Content in Sugarcane Hybrids!",
		Year:  2024,
	}, state2.AliasIndex)
	if rssMatchedID != "arxiv:2401.99999" {
		t.Fatalf("expected normalized title+year lookup to resolve to arxiv:2401.99999, got %q", rssMatchedID)
	}
}

func TestVerifyOAPDF_OneOfTwoTokenThresholdAndObjStm(t *testing.T) {
	// Title has 2 significant tokens ("sugarcane", "genomics"): matching only 1 token (50%)
	// must NOT pass verification when substantive wrong text is present!
	oneOfTwoPDF := buildTestMultiObjectPDF(t, pdfTestOptions{
		ContentStream: "BT /F1 12 Tf 72 720 Td (Sugarcane irrigation scheduling and mechanical harvesting trials across tropical plantations) Tj ET",
	})
	if _, status, err := VerifyOAPDF(oneOfTwoPDF, "Sugarcane Genomics", ""); !errors.Is(err, ErrFakeOrInvalidPDF) || status != PDFVerifyStatusRejectedTitle {
		t.Fatalf("expected 1-of-2 token match on unrelated substantive text to reject, got status=%s err=%v", status, err)
	}

	// PDF 1.5+ /Type /ObjStm containing /Catalog, /Pages, and leaf /Page objects.
	streamBody := "BT /F1 12 Tf 72 720 Td (Sugarcane Ratoon Stunting Disease Diagnostics) Tj ET"
	compContent := compressZlib(t, []byte(streamBody))

	sub1 := "<< /Type /Catalog /Pages 2 0 R >> "
	sub2 := "<< /Type /Pages /Kids [3 0 R] /Count 1 >> "
	sub3 := "<< /Type /Page /Parent 2 0 R /Contents 5 0 R >>"
	header := fmt.Sprintf("1 0 2 %d 3 %d ", len(sub1), len(sub1)+len(sub2))
	objStmPlain := header + sub1 + sub2 + sub3
	compObjStm := compressZlib(t, []byte(objStmPlain))

	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.7\n")
	fmt.Fprintf(&pdf, "4 0 obj\n<< /Type /ObjStm /N 3 /First %d /Length %d /Filter /FlateDecode >>\nstream\n", len(header), len(compObjStm))
	pdf.Write(compObjStm)
	pdf.WriteString("\nendstream\nendobj\n")
	fmt.Fprintf(&pdf, "5 0 obj\n<< /Filter /FlateDecode /Length %d >>\nstream\n", len(compContent))
	pdf.Write(compContent)
	pdf.WriteString("\nendstream\nendobj\n")
	pdf.WriteString("trailer\n<< /Size 6 /Root 1 0 R >>\n%%EOF\n")

	if _, status, err := VerifyOAPDF(pdf.Bytes(), "Sugarcane Ratoon Stunting Disease Diagnostics", ""); err != nil || status != PDFVerifyStatusVerified {
		t.Fatalf("expected PDF /ObjStm compressed object tree to verify, got status=%s err=%v", status, err)
	}
}

func TestOAPDFRedirectDowngradeAndOpenAIRELegacyAndCursorPruning(t *testing.T) {
	// 1. Verify HTTPS -> HTTP OA PDF redirect downgrade is blocked cleanly.
	var httpTargetHits int32
	validPDF := buildTestMultiObjectPDF(t, pdfTestOptions{
		ContentStream: "BT /F1 12 Tf 72 720 Td (Agronomic Soil Carbon Sequestration Under Conservation Tillage) Tj ET",
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/openaire/search/publications", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("keywords") != "soil carbon" || r.URL.Query().Get("format") != "json" {
			t.Errorf("unexpected legacy OpenAIRE search query: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"response": map[string]any{
				"results": map[string]any{
					"result": []map[string]any{
						{
							"id":              "legacy-1",
							"mainTitle":       "Agronomic Soil Carbon Sequestration Under Conservation Tillage",
							"publicationDate": "2024-07-01",
							"doi":             "10.1016/j.still.2024.10001",
							"instances": []map[string]any{
								{
									"accessRight": map[string]any{"code": "CLOSED"},
									"urls":        []string{"https://closed.example.com/paywall.pdf"},
								},
								{
									"accessRight": map[string]any{"code": "OPEN"},
									"urls":        []string{"https://europepmc.org/pdf/redirect-http.pdf"},
								},
							},
						},
					},
				},
			},
		})
	})
	mux.HandleFunc("/pdf/redirect-http.pdf", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://europepmc.org/pdf/downgraded.pdf", http.StatusFound)
	})
	mux.HandleFunc("/pdf/downgraded.pdf", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&httpTargetHits, 1)
		_, _ = w.Write(validPDF)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	conn := NewConnector()
	dsCfg := &types.DataSourceConfig{
		Type: ConnectorTypeAcademic,
		Settings: map[string]any{
			"query":           "soil carbon",
			"platforms":       []string{PlatformOpenAIRE},
			"download_oa_pdf": true,
			"endpoint_base_url": map[string]string{
				PlatformOpenAIRE: srv.URL + "/openaire/search/publications",
			},
		},
	}
	routeAcademicFixtureWithHosts(t, conn, dsCfg, srv)

	items, err := conn.FetchAll(context.Background(), dsCfg, nil)
	if err != nil {
		t.Fatalf("FetchAll OpenAIRE legacy failed: %v", err)
	}
	if atomic.LoadInt32(&httpTargetHits) != 0 {
		t.Fatalf("expected HTTP-downgrade redirect to be blocked, got %d hits", httpTargetHits)
	}
	if len(items) != 1 || items[0].ContentType != "text/markdown" || items[0].Metadata["access_status"] != AccessStatusNeedsInstitution {
		t.Fatalf("expected HTTP-downgrade redirect paper preserved as needs_institution, got %+v", items)
	}

	// 2. Verify validateAcademicEndpoint rejects spoofed OpenAIRE origins.
	if err := validateAcademicEndpoint(PlatformOpenAIRE, "https://api.openaire.eu.evil.org/graph/v2/researchProducts"); err == nil {
		t.Fatal("expected spoofed OpenAIRE origin to be rejected")
	}

	// 3. Verify deterministic bounded cursor pruning.
	state := academicCursorState{
		SeenFingerprints: make(map[string]string, maxCursorSeenFingerprints+25),
		AliasIndex:       make(map[string]string, maxCursorAliasEntries+25),
	}
	for i := 0; i < maxCursorSeenFingerprints+25; i++ {
		id := fmt.Sprintf("doi:10.1000/%06d", i)
		state.SeenFingerprints[id] = "fp"
	}
	for i := 0; i < maxCursorAliasEntries+25; i++ {
		state.AliasIndex[fmt.Sprintf("alias:%06d", i)] = fmt.Sprintf("doi:10.1000/%06d", i)
	}
	pruneAcademicCursorState(&state)
	if len(state.SeenFingerprints) > maxCursorSeenFingerprints {
		t.Fatalf("SeenFingerprints exceeded cap: %d > %d", len(state.SeenFingerprints), maxCursorSeenFingerprints)
	}
	if len(state.AliasIndex) > maxCursorAliasEntries {
		t.Fatalf("AliasIndex exceeded cap: %d > %d", len(state.AliasIndex), maxCursorAliasEntries)
	}
}

func TestVerifyOAPDF_LinearTimeOnMalformedUnclosedTokens(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{
			name: "repeated_unclosed_trailer_dicts",
			data: []byte("%PDF-1.7\n" + strings.Repeat("trailer << ", 45000) + "\n%%EOF\n"),
		},
		{
			name: "repeated_same_obj_unclosed_dict",
			data: []byte("%PDF-1.7\n" + strings.Repeat("1 0 obj << endobj ", 30000) + "\n%%EOF\n"),
		},
		{
			name: "compressed_unclosed_spaced_dicts",
			data: buildTestMultiObjectPDF(t, pdfTestOptions{
				ContentStream: strings.Repeat("<< ", 250000),
			}),
		},
		{
			name: "compressed_unclosed_hex_and_lt_run",
			data: buildTestMultiObjectPDF(t, pdfTestOptions{
				ContentStream: strings.Repeat("<", 512000),
			}),
		},
		{
			name: "compressed_unclosed_literal_and_array_runs",
			data: buildTestMultiObjectPDF(t, pdfTestOptions{
				ContentStream: strings.Repeat("(", 200000) + strings.Repeat("[", 200000),
			}),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			_, status, err := VerifyOAPDF(tc.data, "Sugarcane Yield Optimization", "10.1016/j.fcr.2025.01")
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("unexpected error on malformed non-HTML PDF %s: %v", tc.name, err)
			}
			if status != PDFVerifyStatusNotChecked {
				t.Fatalf("expected %s for textless malformed %s, got %s", PDFVerifyStatusNotChecked, tc.name, status)
			}
			if elapsed > 500*time.Millisecond {
				t.Fatalf("%s took %s (> 500ms), suspected super-linear scan", tc.name, elapsed)
			}
		})
	}
}

func TestVerifyOAPDF_MultiFontSubsettedToUnicodeCMapPerFont(t *testing.T) {
	// Build a multi-font subsetted PDF (no /Title metadata) where BOTH /F1 (title font)
	// and /F2 (body font) allocate glyph codes <0001>..<0008> to DIFFERENT characters.
	// Without per-font ToUnicode switching on Tf, /F2 overwrites /F1 and scrambles the title!
	cmapF1 := `/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
8 beginbfchar
<0001> <0053>
<0002> <0075>
<0003> <0067>
<0004> <0061>
<0005> <0072>
<0006> <0063>
<0007> <006E>
<0008> <0065>
<0009> <0020>
<000A> <0042>
<000B> <0069>
<000C> <006F>
<000D> <006C>
<000E> <0079>
endbfchar
endcmap
`
	cmapF2 := `/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
8 beginbfchar
<0001> <0058>
<0002> <0059>
<0003> <005A>
<0004> <0051>
<0005> <0057>
<0006> <004B>
<0007> <004A>
<0008> <0056>
endbfchar
endcmap
`
	// /F1 renders "Sugarcane Biology", /F2 renders unrelated glyph codes <0001>.. using /F2's CMap.
	content := "BT /F1 16 Tf 72 740 Td <0001000200030004000500060004000700080009000A000B000C000D000C0003000E> Tj /F2 10 Tf 72 700 Td <00010002000300040005000600070008> Tj ET"

	compContent := compressZlib(t, []byte(content))
	compCMap1 := compressZlib(t, []byte(cmapF1))
	compCMap2 := compressZlib(t, []byte(cmapF2))

	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.7\n")
	fmt.Fprintf(&pdf, "1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	fmt.Fprintf(&pdf, "2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")
	fmt.Fprintf(&pdf, "3 0 obj\n<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 5 0 R /F2 6 0 R >> >> /Contents 4 0 R >>\nendobj\n")
	fmt.Fprintf(&pdf, "4 0 obj\n<< /Filter /FlateDecode /Length %d >>\nstream\n", len(compContent))
	pdf.Write(compContent)
	pdf.WriteString("\nendstream\nendobj\n")
	fmt.Fprintf(&pdf, "5 0 obj\n<< /Type /Font /Subtype /Type0 /BaseFont /TitleSubset /ToUnicode 7 0 R >>\nendobj\n")
	fmt.Fprintf(&pdf, "6 0 obj\n<< /Type /Font /Subtype /Type0 /BaseFont /BodySubset /ToUnicode 8 0 R >>\nendobj\n")
	fmt.Fprintf(&pdf, "7 0 obj\n<< /Filter /FlateDecode /Length %d >>\nstream\n", len(compCMap1))
	pdf.Write(compCMap1)
	pdf.WriteString("\nendstream\nendobj\n")
	fmt.Fprintf(&pdf, "8 0 obj\n<< /Filter /FlateDecode /Length %d >>\nstream\n", len(compCMap2))
	pdf.Write(compCMap2)
	pdf.WriteString("\nendstream\nendobj\n")
	pdf.WriteString("trailer\n<< /Size 9 /Root 1 0 R >>\n%%EOF\n")

	_, status, err := VerifyOAPDF(pdf.Bytes(), "Sugarcane Biology", "")
	if err != nil || status != PDFVerifyStatusVerified {
		t.Fatalf("expected multi-font subsetted PDF with colliding glyph codes to verify via /F1 Tf CMap, got status=%s err=%v", status, err)
	}
}

func TestPruneAcademicCursorState_DeterministicDeadAliasSweep(t *testing.T) {
	runPrune := func() map[string]string {
		state := academicCursorState{
			SeenFingerprints: make(map[string]string, maxCursorSeenFingerprints),
			AliasIndex:       make(map[string]string, maxCursorAliasEntries+100),
		}
		// Add 17,000 live canonical IDs with 3 live aliases each (= 51,000 live aliases > cap? No: keep 49,950 live aliases + 120 dead aliases).
		liveIDs := 16650 // < maxCursorSeenFingerprints (20,000)
		for i := 0; i < liveIDs; i++ {
			id := fmt.Sprintf("doi:10.1000/live-%06d", i)
			state.SeenFingerprints[id] = "fp"
			state.AliasIndex[id] = id
			state.AliasIndex[fmt.Sprintf("arxiv:2401.%06d", i)] = id
			state.AliasIndex[fmt.Sprintf("title:paper-%06d|2024", i)] = id
		}
		for i := 0; i < 120; i++ {
			state.AliasIndex[fmt.Sprintf("dead:%06d", i)] = fmt.Sprintf("doi:10.1000/dead-%06d", i)
		}
		pruneAcademicCursorState(&state)
		return state.AliasIndex
	}

	baseline := runPrune()
	for k := range baseline {
		if strings.HasPrefix(k, "dead:") {
			t.Fatalf("dead alias %q survived pruning despite live target absence", k)
		}
	}
	for round := 0; round < 10; round++ {
		got := runPrune()
		if len(got) != len(baseline) {
			t.Fatalf("non-deterministic alias count on round %d: %d vs %d", round, len(got), len(baseline))
		}
		for k, v := range baseline {
			if got[k] != v {
				t.Fatalf("non-deterministic alias retention for key %q on round %d", k, round)
			}
		}
	}
}

func TestDeduplicateRecordsWithAliases_SameBatchDualDOICollision(t *testing.T) {
	// Historical cursor only recorded a DOI-less arXiv record with title+year alias.
	prevAliasIndex := map[string]string{
		"arxiv:2401.88888":                        "arxiv:2401.88888",
		"title:sugarcane yield modeling|2024": "arxiv:2401.88888",
	}

	// Same sync batch returns TWO distinct-DOI papers sharing the same title+year.
	batch := []AcademicRecord{
		{
			DOI:             "10.1016/j.fcr.2024.111",
			Title:           "Sugarcane Yield Modeling",
			Year:            2024,
			Abstract:        "First distinct paper.",
			SourcePlatforms: []string{PlatformOpenAlex},
		},
		{
			DOI:             "10.1016/j.fcr.2024.222",
			Title:           "Sugarcane Yield Modeling",
			Year:            2024,
			Abstract:        "Second distinct paper.",
			SourcePlatforms: []string{PlatformCrossRef},
		},
	}

	out := deduplicateRecordsWithAliases(batch, prevAliasIndex)
	if len(out) != 2 {
		t.Fatalf("expected 2 distinct records without same-batch dual-DOI collapse, got %d: %+v", len(out), out)
	}
	if out[0].ExternalID != "arxiv:2401.88888" || out[1].ExternalID != "doi:10.1016/j.fcr.2024.222" {
		t.Fatalf("unexpected canonical IDs: [0]=%s [1]=%s", out[0].ExternalID, out[1].ExternalID)
	}
}
