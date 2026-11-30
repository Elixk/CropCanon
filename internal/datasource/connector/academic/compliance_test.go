// SPDX-License-Identifier: MIT
package academic

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
)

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

	var srvURL string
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
					"oa_url":    srvURL + "/pdf/valid.pdf",
				},
				"best_oa_location": map[string]interface{}{
					"pdf_url": srvURL + "/pdf/valid.pdf",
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
					"oa_url": srvURL + "/pdf/fake-html.pdf",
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
							{"URL": srvURL + "/pdf/valid.pdf", "content-type": "application/pdf"},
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
	srvURL = srv.URL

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

	// Paper 1 (valid OA PDF, deduplicated across OpenAlex + CrossRef) and Paper 2 (needs_institution metadata-only)
	// MUST be returned, while Paper 3 (fake HTML PDF) MUST be rejected and NOT ingested!
	if len(items) != 2 {
		t.Fatalf("expected exactly 2 ingested items (1 deduplicated OA PDF + 1 needs_institution; fake HTML PDF rejected), got %d: %+v", len(items), items)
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

	if _, fakeIngested := byID["doi:10.1016/j.agwat.2024.999999"]; fakeIngested {
		t.Fatalf("HTML fake-PDF paper should have been rejected and NEVER ingested")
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
