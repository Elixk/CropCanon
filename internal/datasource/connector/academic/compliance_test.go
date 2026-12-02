// SPDX-License-Identifier: MIT
package academic

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

func TestMain(m *testing.M) {
	_ = os.Setenv("SSRF_WHITELIST", "127.0.0.1,::1")
	utils.ResetSSRFWhitelistForTest()
	os.Exit(m.Run())
}

func TestAcademicConnector_StaticComplianceGuard(t *testing.T) {
	// Assemble prohibited tokens dynamically so even a raw grep over this test file
	// finds zero literal forbidden strings in internal/datasource/connector/academic/.
	prohibited := []string{
		"sci-" + "hub",
		"lib" + "gen",
		"annas-" + "archive",
		"z-" + "lib",
		"tor" + "project",
		"Insecure" + "SkipVerify",
		"patch" + "right",
		"cloak" + "browser",
		"cloud" + "scraper",
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	scannedFiles := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		scannedFiles++
		raw, err := os.ReadFile(filepath.Join(".", entry.Name()))
		if err != nil {
			t.Fatalf("ReadFile %s: %v", entry.Name(), err)
		}
		content := string(raw)
		lower := strings.ToLower(content)
		for _, bad := range prohibited {
			if strings.Contains(lower, strings.ToLower(bad)) {
				t.Fatalf("COMPLIANCE VIOLATION: prohibited token %q found in %s", bad, entry.Name())
			}
		}
	}
	if scannedFiles < 3 {
		t.Fatalf("expected at least 3 .go files scanned in academic package, got %d", scannedFiles)
	}
}

type testStreamCollector struct {
	items       []types.FetchedItem
	checkpoints []*types.SyncCursor
}

func (s *testStreamCollector) Emit(_ context.Context, item types.FetchedItem) error {
	s.items = append(s.items, item)
	return nil
}

func (s *testStreamCollector) Checkpoint(_ context.Context, cursor *types.SyncCursor) error {
	s.checkpoints = append(s.checkpoints, cursor)
	return nil
}

func TestAcademicConnector_OpenAlexCrossRefDedupFakePDFAndCursor(t *testing.T) {
	var openAlexCalls int32
	var includeArXivPaper int32

	mux := http.NewServeMux()

	mux.HandleFunc("/openalex", func(w http.ResponseWriter, r *http.Request) {
		callNum := atomic.AddInt32(&openAlexCalls, 1)
		if callNum == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		results := []map[string]interface{}{
			{
				"id":               "https://openalex.org/W1001",
				"doi":              "https://doi.org/10.1016/J.FCR.2024.109001",
				"title":            "Sucrose Accumulation and ScSPS1 Regulation in Sugarcane ROC22",
				"publication_year": 2024,
				"publication_date": "2024-03-15",
				"open_access": map[string]interface{}{
					"is_oa":     true,
					"oa_status": "gold",
					"oa_url":    "https://europepmc.org/pdf/valid.pdf",
				},
				"best_oa_location": map[string]interface{}{
					"pdf_url": "https://europepmc.org/pdf/valid.pdf",
					"license": "cc-by",
				},
				"authorships": []map[string]interface{}{
					{"author": map[string]interface{}{"display_name": "Wei Chen"}},
				},
				"abstract": "Short OpenAlex abstract on sugarcane ROC22.",
			},
			{
				"id":               "https://openalex.org/W1002",
				"doi":              "10.1007/s00122-024-04500-2",
				"title":            "Closed Access Sugarcane Ratoon Stunting Study",
				"publication_year": 2024,
				"open_access": map[string]interface{}{
					"is_oa":     false,
					"oa_status": "closed",
				},
				"abstract": "Paywalled study abstract.",
			},
			{
				"id":               "https://openalex.org/W1003",
				"doi":              "10.1016/j.agwat.2024.999999",
				"title":            "Paper With Intercepted Fake HTML PDF",
				"publication_year": 2024,
				"open_access": map[string]interface{}{
					"is_oa":  true,
					"oa_url": "https://europepmc.org/pdf/fake-html.pdf",
				},
			},
		}
		if atomic.LoadInt32(&includeArXivPaper) == 1 {
			results = append(results, map[string]interface{}{
				"id":               "https://openalex.org/W1004",
				"title":            "Incremental ArXiv Preprint on Sugarcane Genome",
				"publication_year": 2025,
				"ids": map[string]interface{}{
					"arxiv": "https://arxiv.org/abs/2405.12345v2",
				},
				"open_access": map[string]interface{}{
					"is_oa": false,
				},
				"abstract": "Newly published preprint.",
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"results": results})
	})

	mux.HandleFunc("/crossref", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Returns the SAME paper 10.1016/j.fcr.2024.109001 with richer abstract and venue
		// to test idempotent DOI deduplication and field_sources merging.
		resp := map[string]interface{}{
			"message": map[string]interface{}{
				"items": []map[string]interface{}{
					{
						"DOI":             "10.1016/j.fcr.2024.109001",
						"title":           []string{"Sucrose Accumulation and ScSPS1 Regulation in Sugarcane ROC22"},
						"container-title": []string{"Field Crops Research"},
						"abstract":        "Comprehensive CrossRef abstract on Sucrose Accumulation and ScSPS1 Regulation in Sugarcane ROC22.",
						"URL":             "https://doi.org/10.1016/j.fcr.2024.109001",
						"issued": map[string]interface{}{
							"date-parts": [][]int{{2024, 3, 15}},
						},
						"is_oa": true,
						"link": []map[string]interface{}{
							{"URL": "https://europepmc.org/pdf/valid.pdf", "content-type": "application/pdf"},
						},
					},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})

	mux.HandleFunc("/pdf/valid.pdf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		pdfPayload := "%PDF-1.7\n" +
			"1 0 obj << /Title (Sucrose Accumulation and ScSPS1 Regulation in Sugarcane ROC22) /DOI (10.1016/j.fcr.2024.109001) >> endobj\n" +
			"startxref\n9\n%%EOF\n"
		_, _ = w.Write([]byte(pdfPayload))
	})

	mux.HandleFunc("/pdf/fake-html.pdf", func(w http.ResponseWriter, r *http.Request) {
		// Server returns 200 OK with application/pdf header, but body is an HTML block page!
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("<!DOCTYPE html><html><head><title>Access Denied</title></head><body>Please sign in through your institution</body></html>"))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	conn := NewConnector()
	reg := datasource.NewConnectorRegistry()
	if err := reg.Register(conn); err != nil {
		t.Fatalf("Register academic connector failed: %v", err)
	}
	if _, err := reg.Get(types.ConnectorTypeAcademic); err != nil {
		t.Fatalf("Get academic connector from registry failed: %v", err)
	}
	var sleptDurations []time.Duration
	conn.sleepFn = func(_ context.Context, d time.Duration) error {
		sleptDurations = append(sleptDurations, d)
		return nil
	}

	dsCfg := &types.DataSourceConfig{
		Type: ConnectorTypeAcademic,
		Settings: map[string]interface{}{
			"query":           "sugarcane ScSPS1",
			"platforms":       []string{PlatformOpenAlex, PlatformCrossRef},
			"download_oa_pdf": true,
			"max_results":     10,
			"endpoint_base_url": map[string]string{
				PlatformOpenAlex: srv.URL + "/openalex",
				PlatformCrossRef: srv.URL + "/crossref",
			},
		},
	}

	routeAcademicFixture(t, conn, dsCfg, srv)
	if err := conn.Validate(context.Background(), dsCfg); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	// Run initial sync via FetchIncremental (nil cursor)
	items, cursor1, err := conn.FetchIncremental(context.Background(), dsCfg, nil)
	if err != nil {
		t.Fatalf("FetchIncremental initial failed: %v", err)
	}

	// Verify Retry-After was honored when OpenAlex returned 429 on first request
	if len(sleptDurations) == 0 || sleptDurations[0] != 1*time.Second {
		t.Fatalf("expected Retry-After=1s backoff to be honored, got slept=%v", sleptDurations)
	}

	// Paper 1 (valid OA PDF, deduplicated across OpenAlex + CrossRef), Paper 2 (needs_institution metadata-only),
	// AND Paper 3 (intercepted fake HTML PDF downgraded to needs_institution metadata-only per contract §5.4)
	// MUST all be returned as 3 items, with Paper 3 NEVER ingested as application/pdf!
	if len(items) != 3 {
		t.Fatalf("expected 3 items (1 verified OA PDF + 1 closed + 1 fake-PDF downgraded to needs_institution), got %d: %+v", len(items), items)
	}

	byID := make(map[string]types.FetchedItem)
	for _, it := range items {
		byID[it.ExternalID] = it
	}

	p1, ok := byID["doi:10.1016/j.fcr.2024.109001"]
	if !ok {
		t.Fatalf("missing deduplicated canonical ExternalID doi:10.1016/j.fcr.2024.109001 in %+v", byID)
	}
	if p1.ContentType != "application/pdf" || p1.Metadata["pdf_verification_status"] != PDFVerifyStatusVerified || p1.Metadata["pdf_sha256"] == "" {
		t.Fatalf("expected verified OA PDF for p1, got contentType=%s meta=%+v", p1.ContentType, p1.Metadata)
	}
	if !strings.Contains(p1.Metadata["field_sources"], PlatformOpenAlex) || !strings.Contains(p1.Metadata["field_sources"], PlatformCrossRef) {
		t.Fatalf("expected field_sources to record both openalex and crossref provenance, got %s", p1.Metadata["field_sources"])
	}

	p2, ok := byID["doi:10.1007/s00122-024-04500-2"]
	if !ok {
		t.Fatalf("missing paywalled paper doi:10.1007/s00122-024-04500-2")
	}
	if p2.ContentType != "text/markdown" || p2.Metadata["access_status"] != AccessStatusNeedsInstitution {
		t.Fatalf("expected paywalled paper to be metadata-only with access_status=needs_institution, got contentType=%s meta=%+v", p2.ContentType, p2.Metadata)
	}

	p3, ok := byID["doi:10.1016/j.agwat.2024.999999"]
	if !ok {
		t.Fatalf("HTML-intercepted paper metadata must be preserved as needs_institution instead of dropped")
	}
	if p3.ContentType != "text/markdown" ||
		p3.Metadata["access_status"] != AccessStatusNeedsInstitution ||
		p3.Metadata["pdf_verification_status"] != PDFVerifyStatusRejectedNotPDF ||
		p3.Metadata["pdf_sha256"] != "" {
		t.Fatalf("expected HTML-intercepted paper to downgrade to markdown needs_institution with rejected_not_pdf, got contentType=%s meta=%+v",
			p3.ContentType, p3.Metadata)
	}
	if strings.Contains(strings.ToLower(string(p3.Content)), "<!doctype html") {
		t.Fatalf("fake HTML interstitial content leaked into preserved metadata item: %s", string(p3.Content))
	}

	// Second incremental sync with unchanged upstream: 0 items emitted
	items2, cursor2, err := conn.FetchIncremental(context.Background(), dsCfg, cursor1)
	if err != nil {
		t.Fatalf("second FetchIncremental failed: %v", err)
	}
	if len(items2) != 0 {
		t.Fatalf("expected 0 items on unchanged incremental sync, got %d", len(items2))
	}

	// Add a new arXiv paper upstream and run FetchStream with cursor2: only the new paper should be emitted!
	atomic.StoreInt32(&includeArXivPaper, 1)
	collector := &testStreamCollector{}
	cursor3, err := conn.FetchStream(context.Background(), dsCfg, cursor2, collector)
	if err != nil {
		t.Fatalf("FetchStream incremental failed: %v", err)
	}
	if cursor3 == nil || len(collector.items) != 1 {
		t.Fatalf("expected 1 new item emitted in incremental stream, got %d", len(collector.items))
	}
	if collector.items[0].ExternalID != "arxiv:2405.12345" {
		t.Fatalf("expected canonical ExternalID arxiv:2405.12345, got %s", collector.items[0].ExternalID)
	}
}

func TestAcademicConnector_JournalRSSRetryAfterAndCascadingDedup(t *testing.T) {
	var rssCalls int32
	mux := http.NewServeMux()
	var srvURL string

	mux.HandleFunc("/journal-rss.xml", func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&rssCalls, 1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("rate limited"))
			return
		}
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:prism="http://prismstandard.org/namespaces/basic/2.0/">
  <channel>
    <title>Field Crops Research</title>
    <item>
      <title>Sucrose accumulation in sugarcane cultivar ROC22 under drip fertigation</title>
      <link>https://doi.org/10.1016/j.fcr.2025.109888</link>
      <prism:doi>10.1016/j.fcr.2025.109888</prism:doi>
      <dc:creator>Lin Chen</dc:creator>
      <dc:creator>Mei Zhou</dc:creator>
      <pubDate>Mon, 10 Feb 2025 08:00:00 GMT</pubDate>
      <description><![CDATA[<p>Drip fertigation significantly increases sucrose yield in ROC22.</p>]]></description>
    </item>
    <item>
      <title>Smut resistance locus mapping in Saccharum hybrids</title>
      <link>https://pubmed.ncbi.nlm.nih.gov/39123456/</link>
      <dc:identifier>PMID:39123456</dc:identifier>
      <pubDate>Tue, 11 Feb 2025 08:00:00 GMT</pubDate>
      <description>Identified resistance markers against Sporisorium scitamineum.</description>
    </item>
  </channel>
</rss>`))
	})

	mux.HandleFunc("/journal-atom.xml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>CropCanon Preprint &amp; Agronomy Feed</title>
  <entry>
    <id>https://doi.org/10.1016/J.FCR.2025.109888</id>
    <title>Sucrose accumulation in sugarcane cultivar ROC22 under drip fertigation</title>
    <updated>2025-02-12T10:00:00Z</updated>
    <author><name>Lin Chen</name></author>
    <summary>Duplicate DOI entry across Atom feed to verify cascading deduplication.</summary>
    <link rel="alternate" href="https://example.org/articles/109888"/>
  </entry>
  <entry>
    <id>http://arxiv.org/abs/2502.09999v1</id>
    <title>Multi-hop ontology retrieval for sugarcane breeding</title>
    <published>2025-02-13T09:30:00Z</published>
    <author><name>Hao Wu</name></author>
    <summary>Evaluates HippoRAG-2 Personalized PageRank over agronomic graphs.</summary>
    <link rel="alternate" href="https://arxiv.org/abs/2502.09999"/>
  </entry>
</feed>`))
	})

	mux.HandleFunc("/openalex", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{
					"id":               "https://openalex.org/W2025888",
					"title":            "Sucrose accumulation in sugarcane cultivar ROC22 under drip fertigation",
					"publication_year": 2025,
					"doi":              "https://doi.org/10.1016/j.fcr.2025.109888",
					"open_access":      map[string]any{"is_oa": false},
				},
			},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL

	var slept []time.Duration
	conn := NewConnector()
	conn.httpClient = srv.Client()
	conn.sleepFn = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}

	dsCfg := &types.DataSourceConfig{
		Type: ConnectorTypeAcademic,
		Settings: map[string]any{
			"platforms": []string{PlatformJournalRSS, PlatformOpenAlex},
			"rss_feed_urls": []string{
				srvURL + "/journal-rss.xml",
				srvURL + "/journal-atom.xml",
			},
			"endpoint_base_url": map[string]string{
				PlatformOpenAlex: srvURL + "/openalex",
			},
		},
	}

	routeAcademicFixture(t, conn, dsCfg, srv)
	if err := conn.Validate(context.Background(), dsCfg); err != nil {
		t.Fatalf("Validate journal_rss config failed: %v", err)
	}

	items, err := conn.FetchAll(context.Background(), dsCfg, nil)
	if err != nil {
		t.Fatalf("FetchAll with journal_rss failed: %v", err)
	}
	if len(slept) == 0 || slept[0] != 1*time.Second {
		t.Fatalf("expected Retry-After=1s backoff on journal_rss 429, got %v", slept)
	}
	if len(items) != 3 {
		t.Fatalf("expected 3 deduplicated items (1 DOI merged across RSS+Atom+OpenAlex, 1 PMID, 1 arXiv), got %d: %+v", len(items), items)
	}

	byID := make(map[string]types.FetchedItem, len(items))
	for _, it := range items {
		byID[it.ExternalID] = it
	}
	doiItem, ok := byID["doi:10.1016/j.fcr.2025.109888"]
	if !ok {
		t.Fatalf("missing canonical DOI item doi:10.1016/j.fcr.2025.109888 in %+v", byID)
	}
	if !strings.Contains(doiItem.Metadata["source_platforms"], PlatformJournalRSS) ||
		!strings.Contains(doiItem.Metadata["source_platforms"], PlatformOpenAlex) {
		t.Fatalf("expected merged source_platforms to contain journal_rss and openalex, got %s", doiItem.Metadata["source_platforms"])
	}
	if _, ok := byID["pmid:39123456"]; !ok {
		t.Fatalf("missing canonical PMID item pmid:39123456 in %+v", byID)
	}
	if _, ok := byID["arxiv:2502.09999"]; !ok {
		t.Fatalf("missing canonical arXiv item arxiv:2502.09999 in %+v", byID)
	}
}

func TestAcademicConnector_SemanticScholarEuropePMCArXivUnpaywallAndUTF16PDF(t *testing.T) {
	var pdfDownloadHits int32
	mux := http.NewServeMux()
	var srvURL string

	mux.HandleFunc("/s2", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("query") != "sugarcane drought" || r.URL.Query().Get("limit") != "5" {
			t.Errorf("unexpected Semantic Scholar query params: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"total": 1,
			"data": []map[string]any{
				{
					"paperId":      "s2-paper-1",
					"title":        "Drought Tolerance Mechanisms in Sugarcane Cultivar GT42",
					"abstract":     "Semantic Scholar abstract on sugarcane cultivar GT42 drought tolerance.",
					"venue":        "Plant Physiology",
					"year":         2024,
					"isOpenAccess": false,
					"externalIds":  map[string]any{"DOI": "10.1104/pp.2024.00111"},
					"authors":      []map[string]any{{"name": "Fang Liu"}, {"name": "Jun Li"}},
				},
			},
		})
	})

	mux.HandleFunc("/epmc", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("format") != "json" || r.URL.Query().Get("pageSize") != "5" {
			t.Errorf("unexpected Europe PMC query params: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"resultList": map[string]any{
				"result": []map[string]any{
					{
						"id":           "38990011",
						"source":       "MED",
						"pmid":         "38990011",
						"pmcid":        "PMC10990011",
						"title":        "Transcriptomic Profiling of Saccharum Hybrids Under Water Deficit",
						"authorString": "Zhang Y, Wang H.",
						"journalTitle": "BMC Plant Biology",
						"pubYear":      "2024",
						"abstractText": "Europe PMC core abstract on Saccharum water deficit.",
						"isOpenAccess": "Y",
						"fullTextUrlList": map[string]any{
							"fullTextUrl": []map[string]any{
								{
									"documentStyle":    "pdf",
									"availabilityCode": "OA",
									"url":              "https://europepmc.org/pdf/utf16-title.pdf",
								},
							},
						},
					},
				},
			},
		})
	})

	mux.HandleFunc("/arxiv", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Query().Get("search_query"), "sugarcane drought") || r.URL.Query().Get("max_results") != "5" {
			t.Errorf("unexpected arXiv query params: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xmlns:arxiv="http://arxiv.org/schemas/atom">
  <entry>
    <id>http://arxiv.org/abs/2408.05432v1</id>
    <updated>2024-08-10T00:00:00Z</updated>
    <published>2024-08-09T00:00:00Z</published>
    <title>Graph Neural Phenotyping for Sugarcane Canopy Architecture</title>
    <summary>Atom XML entry from arXiv API describing 3D canopy phenotyping.</summary>
    <author><name>Ming Zhao</name></author>
    <link href="http://arxiv.org/abs/2408.05432v1" rel="alternate" type="text/html"/>
    <link title="pdf" href="https://arxiv.org/pdf/arxiv-failed.pdf" rel="related" type="application/pdf"/>
  </entry>
</feed>`))
	})

	mux.HandleFunc("/unpaywall/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("email") != "cropcanon-team@example.org" {
			t.Errorf("expected Unpaywall email param, got %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"is_oa": true,
			"best_oa_location": map[string]any{
				"url_for_pdf": "https://oa-repo.example.org/pdf/unpaywall-gt42.pdf",
				"license":     "cc-by",
			},
		})
	})

	mux.HandleFunc("/pdf/unpaywall-gt42.pdf", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&pdfDownloadHits, 1)
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("%PDF-1.7\n1 0 obj << /Title (Drought Tolerance Mechanisms in Sugarcane Cultivar GT42) >> endobj\n%%EOF\n"))
	})

	// Valid PDF with UTF-16BE BOM (\xFE\xFF) /Title and binary FlateDecode stream containing "(bt...)" noise.
	mux.HandleFunc("/pdf/utf16-title.pdf", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&pdfDownloadHits, 1)
		w.Header().Set("Content-Type", "application/pdf")
		// Encode "Transcriptomic Profiling of Saccharum Hybrids" in UTF-16BE with FE FF BOM.
		titleASCII := "Transcriptomic Profiling of Saccharum Hybrids"
		var utf16Buf []byte
		utf16Buf = append(utf16Buf, 0xFE, 0xFF)
		for i := 0; i < len(titleASCII); i++ {
			utf16Buf = append(utf16Buf, 0x00, titleASCII[i])
		}
		var payload []byte
		payload = append(payload, []byte("%PDF-1.6\n1 0 obj << /Title (")...)
		payload = append(payload, utf16Buf...)
		payload = append(payload, []byte(") >> endobj\n2 0 obj << /Filter /FlateDecode /Length 24 >>\nstream\nx\x9cbt(unrelated_binary_noise)\nendstream\nendobj\n%%EOF\n")...)
		_, _ = w.Write(payload)
	})

	// Simulate failed OA PDF download (HTTP 500) -> metadata must still be preserved as needs_institution!
	mux.HandleFunc("/pdf/arxiv-failed.pdf", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("not found"))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL

	conn := NewConnectorWithHTTPClient(srv.Client())
	dsCfg := &types.DataSourceConfig{
		Type: ConnectorTypeAcademic,
		Settings: map[string]any{
			"query":           "sugarcane drought",
			"platforms":       []string{PlatformSemanticScholar, PlatformEuropePMC, PlatformArXiv},
			"unpaywall_email": "cropcanon-team@example.org",
			"download_oa_pdf": true,
			"max_results":     5,
			"endpoint_base_url": map[string]string{
				PlatformSemanticScholar: srvURL + "/s2",
				PlatformEuropePMC:       srvURL + "/epmc",
				PlatformArXiv:           srvURL + "/arxiv",
				PlatformUnpaywall:       srvURL + "/unpaywall",
			},
		},
	}

	routeAcademicFixture(t, conn, dsCfg, srv)
	if err := conn.Validate(context.Background(), dsCfg); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	items, cursor1, err := conn.FetchIncremental(context.Background(), dsCfg, nil)
	if err != nil {
		t.Fatalf("FetchIncremental failed: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("expected 3 items across S2+Unpaywall, EuropePMC UTF-16BE PDF, and arXiv downgraded metadata, got %d", len(items))
	}

	byID := map[string]types.FetchedItem{}
	for _, it := range items {
		byID[it.ExternalID] = it
	}

	// 1. S2 closed record upgraded to verified OA PDF via Unpaywall!
	s2Item, ok := byID["doi:10.1104/pp.2024.00111"]
	if !ok || s2Item.ContentType != "application/pdf" || !strings.Contains(s2Item.Metadata["field_sources"], PlatformUnpaywall) {
		t.Fatalf("expected Unpaywall-enriched verified PDF for S2 paper, got %+v", s2Item)
	}

	// 2. Europe PMC PDF with UTF-16BE BOM /Title and binary FlateDecode stream accepted!
	epmcItem, ok := byID["pmid:38990011"]
	if !ok || epmcItem.ContentType != "application/pdf" || epmcItem.Metadata["pdf_verification_status"] != PDFVerifyStatusVerified {
		t.Fatalf("expected UTF-16BE PDF to pass VerifyOAPDF, got %+v", epmcItem)
	}

	// 3. arXiv paper whose OA PDF returned 404 preserved as markdown needs_institution!
	axItem, ok := byID["arxiv:2408.05432"]
	if !ok || axItem.ContentType != "text/markdown" || axItem.Metadata["access_status"] != AccessStatusNeedsInstitution {
		t.Fatalf("expected failed-PDF arXiv paper preserved as markdown needs_institution, got %+v", axItem)
	}

	// 4. Incremental sync skips unchanged verified PDFs BEFORE re-downloading!
	hitsBeforeIncremental := atomic.LoadInt32(&pdfDownloadHits)
	items2, _, err := conn.FetchIncremental(context.Background(), dsCfg, cursor1)
	if err != nil {
		t.Fatalf("second FetchIncremental failed: %v", err)
	}
	if len(items2) != 0 {
		t.Fatalf("expected 0 items on unchanged second sync, got %d", len(items2))
	}
	if gotAfter := atomic.LoadInt32(&pdfDownloadHits); gotAfter != hitsBeforeIncremental {
		t.Fatalf("incremental sync re-downloaded PDFs (%d -> %d) instead of checking seen_fingerprints first",
			hitsBeforeIncremental, gotAfter)
	}
}

func TestAcademicConnector_SSRFValidationRejectsPrivateLoopbackAndMetadataTargets(t *testing.T) {
	// Temporarily restore strict production SSRF policy (empty whitelist).
	_ = os.Setenv("SSRF_WHITELIST", "")
	utils.ResetSSRFWhitelistForTest()
	defer func() {
		_ = os.Setenv("SSRF_WHITELIST", "127.0.0.1,::1")
		utils.ResetSSRFWhitelistForTest()
	}()

	conn := NewConnector()

	badConfigs := []*types.DataSourceConfig{
		{
			Type: ConnectorTypeAcademic,
			Settings: map[string]any{
				"query":     "sugarcane",
				"platforms": []string{PlatformOpenAlex},
				"endpoint_base_url": map[string]string{
					PlatformOpenAlex: "http://127.0.0.1:8080/internal",
				},
			},
		},
		{
			Type: ConnectorTypeAcademic,
			Settings: map[string]any{
				"platforms":     []string{PlatformJournalRSS},
				"rss_feed_urls": []string{"http://169.254.169.254/latest/meta-data/"},
			},
		},
		{
			Type: ConnectorTypeAcademic,
			Settings: map[string]any{
				"platforms":     []string{PlatformJournalRSS},
				"rss_feed_urls": []string{"http://localhost:6379/rss.xml"},
			},
		},
	}

	for i, badCfg := range badConfigs {
		if err := conn.Validate(context.Background(), badCfg); err == nil {
			t.Fatalf("expected Validate to reject SSRF target #%d (%+v)", i, badCfg.Settings)
		}
	}

	if _, err := conn.doGETWithRetryAfter(context.Background(), "http://169.254.169.254/latest/meta-data/"); err == nil {
		t.Fatal("expected runtime doGETWithRetryAfter to block link-local metadata SSRF URL")
	}
}

// Rewrite only the transport of official metadata URLs. Production validates
// the same official origin as a real request; no insecure test mode is shipped.
type fixtureRoundTripper func(*http.Request) (*http.Response, error)

func (f fixtureRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func utilsResetSSRFWhitelistForAcademicTest() {
	utils.ResetSSRFWhitelistForTest()
}

func routeAcademicFixture(t *testing.T, conn *Connector, cfg *types.DataSourceConfig, server *httptest.Server) {
	t.Helper()
	routeAcademicFixtureWithHosts(t, conn, cfg, server, "oa-repo.example.org")
}

func routeAcademicFixtureWithHosts(t *testing.T, conn *Connector, cfg *types.DataSourceConfig, server *httptest.Server, extraHosts ...string) {
	t.Helper()
	bases, ok := cfg.Settings["endpoint_base_url"].(map[string]string)
	if !ok {
		return
	}
	local, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	hosts := make(map[string]bool)
	for platform, base := range bases {
		host := academicEndpointHost(platform)
		if host == "" {
			continue
		}
		u, err := url.Parse(base)
		if err != nil {
			t.Fatal(err)
		}
		u.Scheme, u.Host = "https", host
		hosts[host] = true
		bases[platform] = u.String()
	}
	for host := range officialOAFullTextHosts {
		hosts[host] = true
	}
	for _, extra := range extraHosts {
		if trimmed := strings.ToLower(strings.TrimSpace(extra)); trimmed != "" {
			hosts[trimmed] = true
		}
	}
	// The metadata and OA fixture transport is wholly local; avoid resolving official
	// names through the host's DNS/proxy. This is test-scoped, restored before other
	// SSRF tests, and does not add any production exception.
	oldWhitelist := os.Getenv("SSRF_WHITELIST")
	whitelist := oldWhitelist
	for host := range hosts {
		whitelist += "," + host
	}
	t.Setenv("SSRF_WHITELIST", whitelist)
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(func() { _ = os.Setenv("SSRF_WHITELIST", oldWhitelist); utils.ResetSSRFWhitelistForTest() })
	transport := server.Client().Transport
	conn.httpClient = &http.Client{Transport: fixtureRoundTripper(func(r *http.Request) (*http.Response, error) {
		cloned := r.Clone(r.Context())
		u := *r.URL
		cloned.URL = &u
		if hosts[u.Host] {
			cloned.URL.Scheme, cloned.URL.Host = local.Scheme, local.Host
			cloned.Host = local.Host
		}
		return transport.RoundTrip(cloned)
	})}
}

func TestMetadataEndpointCannotImpersonateOfficialPlatform(t *testing.T) {
	for _, endpoint := range []string{"https://example.org/works", "https://api.openalex.org.example.org/works", "http://api.openalex.org/works"} {
		if err := validateAcademicEndpoint(PlatformOpenAlex, endpoint); err == nil {
			t.Fatalf("accepted %s", endpoint)
		}
	}
}
func TestUnidentifiedPDFRemainsUnverified(t *testing.T) {
	_, status, err := VerifyOAPDF([]byte("%PDF-1.7\n1 0 obj << /Type /Catalog >> endobj\n%%EOF"), "Sugarcane nitrogen uptake", "10.1234/example")
	if err != nil || status != PDFVerifyStatusNotChecked {
		t.Fatalf("status=%s err=%v", status, err)
	}
}
