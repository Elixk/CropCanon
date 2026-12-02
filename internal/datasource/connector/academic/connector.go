// SPDX-License-Identifier: MIT
package academic

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

const (
	ConnectorTypeAcademic     = "academic"
	defaultHTTPTimeout        = 25 * time.Second
	maxRetryAfterWait         = 5 * time.Second
	maxRateLimitAttempts      = 3
	maxPDFBytes               = 32 << 20 // 32 MiB
	maxCursorSeenFingerprints = 20000
	maxCursorAliasEntries     = 50000
)

var (
	_ datasource.Connector          = (*Connector)(nil)
	_ datasource.StreamingConnector = (*Connector)(nil)
)

// Config holds the parsed configuration for the compliant academic literature connector.
type Config struct {
	Query           string            `json:"query"`
	Platforms       []string          `json:"platforms"`
	UnpaywallEmail  string            `json:"unpaywall_email,omitempty"`
	DownloadOAPDF   bool              `json:"download_oa_pdf"`
	MaxResults      int               `json:"max_results"`
	EndpointBaseURL map[string]string `json:"endpoint_base_url,omitempty"`
	RSSFeedURLs     []string          `json:"rss_feed_urls,omitempty"`
}

type academicCursorState struct {
	LastSyncTime     time.Time         `json:"last_sync_time"`
	SeenFingerprints map[string]string `json:"seen_fingerprints"`
	AliasIndex       map[string]string `json:"alias_index,omitempty"`
}

// Connector implements datasource.Connector and datasource.StreamingConnector
// for open-whitelist academic literature metadata and verified OA full texts.
type Connector struct {
	httpClient *http.Client
	sleepFn    func(ctx context.Context, d time.Duration) error
}

// NewConnector constructs a new compliant open academic connector backed by
// WeKnora's SSRF-safe connector HTTP client.
func NewConnector() *Connector {
	return &Connector{
		httpClient: datasource.NewConnectorHTTPClient(defaultHTTPTimeout),
		sleepFn:    defaultContextSleep,
	}
}

// NewConnectorWithHTTPClient constructs an academic connector with a caller-supplied
// HTTP client (for example an httptest server client in unit tests).
func NewConnectorWithHTTPClient(client *http.Client) *Connector {
	if client == nil {
		client = datasource.NewConnectorHTTPClient(defaultHTTPTimeout)
	}
	return &Connector{
		httpClient: client,
		sleepFn:    defaultContextSleep,
	}
}

// WithHTTPClient overrides the HTTP client on Connector and returns it for chaining.
func (c *Connector) WithHTTPClient(client *http.Client) *Connector {
	if client == nil {
		c.httpClient = datasource.NewConnectorHTTPClient(defaultHTTPTimeout)
	} else {
		c.httpClient = client
	}
	return c
}

// Type returns the connector type identifier ("academic").
func (c *Connector) Type() string {
	return ConnectorTypeAcademic
}

// Validate verifies that the connector configuration specifies only open-whitelist
// platforms, SSRF-safe endpoint/feed URLs, and a valid search query or feed list.
func (c *Connector) Validate(_ context.Context, dsCfg *types.DataSourceConfig) error {
	cfg, err := parseConfig(dsCfg)
	if err != nil {
		return err
	}
	for _, p := range cfg.Platforms {
		if !IsAllowedMetadataPlatform(p) {
			return fmt.Errorf("%w: %q", ErrDisallowedSourcePlatform, p)
		}
	}
	for platform, baseURL := range cfg.EndpointBaseURL {
		key := strings.ToLower(strings.TrimSpace(platform))
		if !IsAllowedMetadataPlatform(key) && key != PlatformUnpaywall {
			return fmt.Errorf("%w: %q", ErrDisallowedSourcePlatform, platform)
		}
		if err := validateAcademicEndpoint(key, baseURL); err != nil {
			return fmt.Errorf("invalid endpoint_base_url for %s: %w", platform, err)
		}
	}
	for _, feedURL := range cfg.RSSFeedURLs {
		if _, err := validateJournalFeedURL(feedURL); err != nil {
			return err
		}
	}
	if strings.TrimSpace(cfg.Query) == "" && len(cfg.RSSFeedURLs) == 0 {
		return fmt.Errorf("academic connector requires a non-empty query or rss_feed_urls")
	}
	return nil
}

// ResolveResourceAncestors returns an empty slice because academic literature
// sources form a flat resource list.
func (c *Connector) ResolveResourceAncestors(
	_ context.Context, _ *types.DataSourceConfig, _ []string,
) ([]string, error) {
	return []string{}, nil
}

// ListResources returns one selectable resource per configured open metadata platform.
func (c *Connector) ListResources(
	_ context.Context, dsCfg *types.DataSourceConfig, parentID string,
) ([]types.Resource, error) {
	if parentID != "" {
		return []types.Resource{}, nil
	}
	cfg, err := parseConfig(dsCfg)
	if err != nil {
		return nil, err
	}
	resources := make([]types.Resource, 0, len(cfg.Platforms))
	for _, p := range cfg.Platforms {
		resources = append(resources, types.Resource{
			ExternalID:  p,
			Name:        fmt.Sprintf("%s (%s)", strings.ToUpper(p), cfg.Query),
			Type:        "academic_source",
			Description: "Compliant open academic literature source: " + p,
		})
	}
	return resources, nil
}

// FetchAll performs a full sync across the configured open academic sources,
// deduplicating records via DOI -> arXiv -> PMID and verifying OA PDFs.
func (c *Connector) FetchAll(
	ctx context.Context, dsCfg *types.DataSourceConfig, resourceIDs []string,
) ([]types.FetchedItem, error) {
	items, _, err := c.syncRecords(ctx, dsCfg, resourceIDs, nil, nil)
	return items, err
}

// FetchIncremental performs a cursor-based incremental sync, omitting unchanged
// papers whose canonical ExternalID and content fingerprint match the cursor.
func (c *Connector) FetchIncremental(
	ctx context.Context, dsCfg *types.DataSourceConfig, cursor *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	var resourceIDs []string
	if dsCfg != nil {
		resourceIDs = dsCfg.ResourceIDs
	}
	return c.syncRecords(ctx, dsCfg, resourceIDs, cursor, nil)
}

// FetchStream implements datasource.StreamingConnector, emitting each new or
// updated academic item via h.Emit and checkpointing the resumable cursor.
func (c *Connector) FetchStream(
	ctx context.Context,
	dsCfg *types.DataSourceConfig,
	cursor *types.SyncCursor,
	h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	var resourceIDs []string
	if dsCfg != nil {
		resourceIDs = dsCfg.ResourceIDs
	}
	_, nextCursor, err := c.syncRecords(ctx, dsCfg, resourceIDs, cursor, h)
	return nextCursor, err
}

func (c *Connector) syncRecords(
	ctx context.Context,
	dsCfg *types.DataSourceConfig,
	resourceIDs []string,
	prevCursor *types.SyncCursor,
	streamHandler datasource.StreamHandler,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	cfg, err := parseConfig(dsCfg)
	if err != nil {
		return nil, nil, err
	}

	platforms := cfg.Platforms
	if len(resourceIDs) > 0 {
		platforms = resourceIDs
	}
	for _, p := range platforms {
		if !IsAllowedMetadataPlatform(p) {
			return nil, nil, fmt.Errorf("%w: %q", ErrDisallowedSourcePlatform, p)
		}
	}

	for platform, baseURL := range cfg.EndpointBaseURL {
		if err := validateAcademicEndpoint(platform, baseURL); err != nil {
			return nil, nil, fmt.Errorf("invalid endpoint_base_url for %s: %w", platform, err)
		}
	}

	prevState := decodeCursor(prevCursor)
	nextState := academicCursorState{
		LastSyncTime:     time.Now().UTC(),
		SeenFingerprints: make(map[string]string, len(prevState.SeenFingerprints)),
		AliasIndex:       make(map[string]string, len(prevState.AliasIndex)),
	}
	for k, v := range prevState.SeenFingerprints {
		nextState.SeenFingerprints[k] = v
	}
	for k, v := range prevState.AliasIndex {
		nextState.AliasIndex[k] = v
	}

	var rawRecords []AcademicRecord
	for _, platform := range platforms {
		recs, fetchErr := c.fetchPlatformMetadata(ctx, cfg, platform)
		if fetchErr != nil {
			logger.Warnf(ctx, "[Academic] fetch platform %s failed: %v", platform, fetchErr)
			return nil, nil, fetchErr
		}
		rawRecords = append(rawRecords, recs...)
	}

	deduped := deduplicateRecordsWithAliases(rawRecords, prevState.AliasIndex)

	var out []types.FetchedItem
	for _, rec := range deduped {
		// Enrich closed/missing/unverified-OA DOI records via Unpaywall when unpaywall_email is configured.
		_, hasAuthorizedOA := resolveAuthorizedOAFullTextProvider(&rec, cfg)
		if strings.TrimSpace(cfg.UnpaywallEmail) != "" && rec.DOI != "" &&
			(!rec.IsOpenAccess || strings.TrimSpace(rec.PDFURL) == "" || !hasAuthorizedOA) {
			// Skip Unpaywall network call on incremental sync if non-Unpaywall record was already finalized.
			basePreFP := computeRecordMetaFingerprint(rec, cfg.DownloadOAPDF)
			if prevCursor == nil || prevState.SeenFingerprints[rec.ExternalID] != basePreFP {
				c.enrichRecordWithUnpaywall(ctx, cfg, &rec)
			}
		}

		// Check incremental fingerprint BEFORE downloading up to 32 MiB OA PDFs!
		preFP := computeRecordMetaFingerprint(rec, cfg.DownloadOAPDF)
		if prevCursor != nil && prevState.SeenFingerprints[rec.ExternalID] == preFP {
			nextState.SeenFingerprints[rec.ExternalID] = preFP
			registerRecordAliases(&nextState, rec)
			continue
		}

		transientPDFErr := false
		// Only authorize OA PDF downloads when BOTH DownloadOAPDF == true AND
		// the candidate URL passes explicit OA full-text provider whitelist + SSRF binding.
		if cfg.DownloadOAPDF && rec.IsOpenAccess && strings.TrimSpace(rec.PDFURL) != "" {
			provider, providerOK := resolveAuthorizedOAFullTextProvider(&rec, cfg)
			if !providerOK {
				logger.Warnf(ctx, "[Academic] blocked unverified OA PDF provider for %s (%s), downgrading to needs_institution",
					rec.ExternalID, publicAcademicURL(rec.PDFURL))
				downgradeRecordToNeedsInstitution(&rec, PDFVerifyStatusNotChecked, true)
			} else if authErr := validateAuthorizedOAFullTextURL(provider, rec.PDFURL); authErr != nil {
				logger.Warnf(ctx, "[Academic] blocked unauthorized OA PDF URL for %s (%s via %s), downgrading to needs_institution: %v",
					rec.ExternalID, publicAcademicURL(rec.PDFURL), provider, authErr)
				downgradeRecordToNeedsInstitution(&rec, PDFVerifyStatusNotChecked, true)
			} else {
				rec.FullTextProvider = provider
				pdfBytes, getErr := c.doGETWithRetryAfterAndProvider(ctx, rec.PDFURL, provider)
				if getErr != nil {
					// Preserve paper metadata/abstract with access_status="needs_institution" per contract §5.4.
					logger.Warnf(ctx, "[Academic] OA PDF download failed for %s (%s), downgrading to needs_institution: %v",
						rec.ExternalID, publicAcademicURL(rec.PDFURL), getErr)
					downgradeRecordToNeedsInstitution(&rec, PDFVerifyStatusNotChecked, false)
					transientPDFErr = true
				} else {
					shaHex, status, verifyErr := VerifyOAPDF(pdfBytes, rec.Title, rec.DOI)
					rec.PDFVerificationStatus = status
					if verifyErr != nil || status != PDFVerifyStatusVerified {
						// Reject fake/mismatched/unverified PDFs while preserving paper metadata/abstract!
						logger.Warnf(ctx, "[Academic] rejected or unverified OA PDF for %s (%s), preserving metadata as needs_institution: %v",
							rec.ExternalID, publicAcademicURL(rec.PDFURL), verifyErr)
						downgradeRecordToNeedsInstitution(&rec, status, true)
					} else {
						rec.PDFSHA256 = shaHex
						rec.PDFBytes = pdfBytes
						rec.AccessStatus = AccessStatusOpenAccess
					}
				}
			}
		}

		item := buildFetchedItem(rec)
		storedFP := preFP
		if transientPDFErr {
			storedFP = "retry_pdf:" + preFP
		}
		if prevCursor != nil && prevState.SeenFingerprints[rec.ExternalID] == storedFP {
			nextState.SeenFingerprints[rec.ExternalID] = storedFP
			registerRecordAliases(&nextState, rec)
			continue
		}

		nextState.SeenFingerprints[rec.ExternalID] = storedFP
		registerRecordAliases(&nextState, rec)
		if streamHandler != nil {
			if err := streamHandler.Emit(ctx, item); err != nil {
				return nil, nil, err
			}
			pruneAcademicCursorState(&nextState)
			if err := streamHandler.Checkpoint(ctx, encodeCursor(nextState)); err != nil {
				return nil, nil, err
			}
		} else {
			out = append(out, item)
		}
	}

	pruneAcademicCursorState(&nextState)
	return out, encodeCursor(nextState), nil
}

func (c *Connector) fetchPlatformMetadata(ctx context.Context, cfg Config, platform string) ([]AcademicRecord, error) {
	norm := strings.ToLower(strings.TrimSpace(platform))
	switch norm {
	case PlatformOpenAlex:
		return c.fetchOpenAlex(ctx, cfg)
	case PlatformCrossRef:
		return c.fetchCrossRef(ctx, cfg)
	case PlatformSemanticScholar:
		return c.fetchSemanticScholar(ctx, cfg)
	case PlatformEuropePMC, PlatformPubMed:
		return c.fetchEuropePMC(ctx, cfg, norm)
	case PlatformArXiv:
		return c.fetchArXiv(ctx, cfg)
	case PlatformOpenAIRE:
		return c.fetchOpenAIRE(ctx, cfg)
	case PlatformJournalRSS:
		return c.fetchJournalRSS(ctx, cfg)
	default:
		return nil, nil
	}
}

func (c *Connector) fetchOpenAlex(ctx context.Context, cfg Config) ([]AcademicRecord, error) {
	base := cfg.EndpointBaseURL[PlatformOpenAlex]
	if base == "" {
		base = "https://api.openalex.org/works"
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	if cfg.Query != "" {
		q.Set("search", cfg.Query)
	}
	q.Set("per-page", strconv.Itoa(cfg.MaxResults))
	u.RawQuery = q.Encode()

	body, err := c.doGETWithRetryAfter(ctx, u.String())
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Results []struct {
			ID              string `json:"id"`
			DOI             string `json:"doi"`
			Title           string `json:"title"`
			DisplayName     string `json:"display_name"`
			PublicationYear int    `json:"publication_year"`
			PublicationDate string `json:"publication_date"`
			IDs             struct {
				DOI   string `json:"doi"`
				PMID  string `json:"pmid"`
				PMCID string `json:"pmcid"`
				ArXiv string `json:"arxiv"`
			} `json:"ids"`
			OpenAccess struct {
				IsOA     bool   `json:"is_oa"`
				OAStatus string `json:"oa_status"`
				OAURL    string `json:"oa_url"`
			} `json:"open_access"`
			BestOALocation *struct {
				PDFURL     string `json:"pdf_url"`
				LandingURL string `json:"landing_page_url"`
				License    string `json:"license"`
			} `json:"best_oa_location"`
			PrimaryLocation *struct {
				Source *struct {
					DisplayName string `json:"display_name"`
				} `json:"source"`
			} `json:"primary_location"`
			Authorships []struct {
				Author struct {
					DisplayName string `json:"display_name"`
				} `json:"author"`
			} `json:"authorships"`
			Abstract string `json:"abstract"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("parse openalex json: %w", err)
	}

	out := make([]AcademicRecord, 0, len(parsed.Results))
	for _, w := range parsed.Results {
		title := strings.TrimSpace(w.Title)
		if title == "" {
			title = strings.TrimSpace(w.DisplayName)
		}
		doi := w.DOI
		if doi == "" {
			doi = w.IDs.DOI
		}
		var authors []string
		for _, a := range w.Authorships {
			if name := strings.TrimSpace(a.Author.DisplayName); name != "" {
				authors = append(authors, name)
			}
		}
		pdfURL := ""
		license := ""
		if w.BestOALocation != nil {
			pdfURL = strings.TrimSpace(w.BestOALocation.PDFURL)
			license = strings.TrimSpace(w.BestOALocation.License)
		}
		if pdfURL == "" && w.OpenAccess.IsOA {
			pdfURL = strings.TrimSpace(w.OpenAccess.OAURL)
		}
		venue := ""
		if w.PrimaryLocation != nil && w.PrimaryLocation.Source != nil {
			venue = strings.TrimSpace(w.PrimaryLocation.Source.DisplayName)
		}
		isOA := w.OpenAccess.IsOA && pdfURL != ""
		accessStatus := AccessStatusNeedsInstitution
		if isOA {
			accessStatus = AccessStatusOpenAccess
		}
		rec := AcademicRecord{
			Title:           title,
			Authors:         authors,
			Year:            w.PublicationYear,
			PublicationDate: w.PublicationDate,
			Venue:           venue,
			DOI:             doi,
			ArXivID:         w.IDs.ArXiv,
			PMID:            w.IDs.PMID,
			PMCID:           w.IDs.PMCID,
			Abstract:        strings.TrimSpace(w.Abstract),
			URL:             w.ID,
			PDFURL:          pdfURL,
			IsOpenAccess:    isOA,
			AccessStatus:    accessStatus,
			License:         license,
			SourcePlatforms: []string{PlatformOpenAlex},
			UpdatedAt:       time.Now().UTC(),
		}
		out = append(out, rec)
	}
	return out, nil
}

func (c *Connector) fetchCrossRef(ctx context.Context, cfg Config) ([]AcademicRecord, error) {
	base := cfg.EndpointBaseURL[PlatformCrossRef]
	if base == "" {
		base = "https://api.crossref.org/works"
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	if cfg.Query != "" {
		q.Set("query", cfg.Query)
	}
	q.Set("rows", strconv.Itoa(cfg.MaxResults))
	u.RawQuery = q.Encode()

	body, err := c.doGETWithRetryAfter(ctx, u.String())
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Message struct {
			Items []struct {
				DOI            string   `json:"DOI"`
				Title          []string `json:"title"`
				Abstract       string   `json:"abstract"`
				ContainerTitle []string `json:"container-title"`
				URL            string   `json:"URL"`
				Author         []struct {
					Given  string `json:"given"`
					Family string `json:"family"`
					Name   string `json:"name"`
				} `json:"author"`
				Issued struct {
					DateParts [][]int `json:"date-parts"`
				} `json:"issued"`
				Link []struct {
					URL         string `json:"URL"`
					ContentType string `json:"content-type"`
				} `json:"link"`
				IsOA bool `json:"is_oa"`
			} `json:"items"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("parse crossref json: %w", err)
	}

	out := make([]AcademicRecord, 0, len(parsed.Message.Items))
	for _, it := range parsed.Message.Items {
		title := ""
		if len(it.Title) > 0 {
			title = strings.TrimSpace(it.Title[0])
		}
		venue := ""
		if len(it.ContainerTitle) > 0 {
			venue = strings.TrimSpace(it.ContainerTitle[0])
		}
		var authors []string
		for _, a := range it.Author {
			full := strings.TrimSpace(strings.TrimSpace(a.Given + " " + a.Family))
			if full == "" {
				full = strings.TrimSpace(a.Name)
			}
			if full != "" {
				authors = append(authors, full)
			}
		}
		year := 0
		if len(it.Issued.DateParts) > 0 && len(it.Issued.DateParts[0]) > 0 {
			year = it.Issued.DateParts[0][0]
		}
		pdfURL := ""
		for _, l := range it.Link {
			if strings.Contains(strings.ToLower(l.ContentType), "pdf") {
				pdfURL = strings.TrimSpace(l.URL)
				break
			}
		}
		isOA := it.IsOA && pdfURL != ""
		accessStatus := AccessStatusNeedsInstitution
		if isOA {
			accessStatus = AccessStatusOpenAccess
		}
		out = append(out, AcademicRecord{
			Title:           title,
			Authors:         authors,
			Year:            year,
			Venue:           venue,
			DOI:             it.DOI,
			Abstract:        strings.TrimSpace(it.Abstract),
			URL:             it.URL,
			PDFURL:          pdfURL,
			IsOpenAccess:    isOA,
			AccessStatus:    accessStatus,
			SourcePlatforms: []string{PlatformCrossRef},
			UpdatedAt:       time.Now().UTC(),
		})
	}
	return out, nil
}

func (c *Connector) fetchSemanticScholar(ctx context.Context, cfg Config) ([]AcademicRecord, error) {
	base := strings.TrimSpace(cfg.EndpointBaseURL[PlatformSemanticScholar])
	if base == "" {
		base = "https://api.semanticscholar.org/graph/v1/paper/search"
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	if cfg.Query != "" {
		q.Set("query", cfg.Query)
	}
	limit := cfg.MaxResults
	if limit > 100 {
		limit = 100
	}
	q.Set("limit", strconv.Itoa(limit))
	if q.Get("fields") == "" {
		q.Set("fields", "paperId,externalIds,url,title,abstract,venue,year,publicationDate,isOpenAccess,openAccessPdf,authors")
	}
	u.RawQuery = q.Encode()

	body, err := c.doGETWithRetryAfter(ctx, u.String())
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Data []struct {
			PaperID         string `json:"paperId"`
			Title           string `json:"title"`
			Abstract        string `json:"abstract"`
			Venue           string `json:"venue"`
			Year            int    `json:"year"`
			PublicationDate string `json:"publicationDate"`
			URL             string `json:"url"`
			IsOpenAccess    bool   `json:"isOpenAccess"`
			IsOAAlt         bool   `json:"is_open_access"`
			DOIAlt          string `json:"doi"`
			ArXivAlt        string `json:"arxiv_id"`
			PMIDAlt         string `json:"pmid"`
			PDFURLAlt       string `json:"pdf_url"`
			OpenAccessPDF   *struct {
				URL     string `json:"url"`
				License string `json:"license"`
			} `json:"openAccessPdf"`
			ExternalIDs map[string]interface{} `json:"externalIds"`
			AuthorsRaw  json.RawMessage        `json:"authors"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("parse semantic_scholar json: %w", err)
	}

	out := make([]AcademicRecord, 0, len(parsed.Data))
	for _, it := range parsed.Data {
		doi := it.DOIAlt
		arxivID := it.ArXivAlt
		pmid := it.PMIDAlt
		pmcid := ""
		for k, v := range it.ExternalIDs {
			val := strings.TrimSpace(fmt.Sprintf("%v", v))
			if val == "" || val == "<nil>" {
				continue
			}
			switch strings.ToLower(k) {
			case "doi":
				if doi == "" {
					doi = val
				}
			case "arxiv":
				if arxivID == "" {
					arxivID = val
				}
			case "pubmed", "pmid":
				if pmid == "" {
					pmid = val
				}
			case "pubmedcentral", "pmcid":
				if pmcid == "" {
					pmcid = val
				}
			}
		}
		var authors []string
		if len(it.AuthorsRaw) > 0 {
			var objAuthors []struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(it.AuthorsRaw, &objAuthors); err == nil && len(objAuthors) > 0 {
				for _, a := range objAuthors {
					if n := strings.TrimSpace(a.Name); n != "" {
						authors = append(authors, n)
					}
				}
			} else {
				var strAuthors []string
				if err := json.Unmarshal(it.AuthorsRaw, &strAuthors); err == nil {
					authors = unionStrings(nil, strAuthors)
				}
			}
		}
		pdfURL := strings.TrimSpace(it.PDFURLAlt)
		license := ""
		if it.OpenAccessPDF != nil {
			if pdfURL == "" {
				pdfURL = strings.TrimSpace(it.OpenAccessPDF.URL)
			}
			license = strings.TrimSpace(it.OpenAccessPDF.License)
		}
		isOA := (it.IsOpenAccess || it.IsOAAlt) && pdfURL != ""
		accessStatus := AccessStatusNeedsInstitution
		if isOA {
			accessStatus = AccessStatusOpenAccess
		}
		pageURL := strings.TrimSpace(it.URL)
		if pageURL == "" && it.PaperID != "" {
			pageURL = "https://www.semanticscholar.org/paper/" + it.PaperID
		}
		out = append(out, AcademicRecord{
			Title:           strings.TrimSpace(it.Title),
			Authors:         authors,
			Year:            it.Year,
			PublicationDate: strings.TrimSpace(it.PublicationDate),
			Venue:           strings.TrimSpace(it.Venue),
			DOI:             doi,
			ArXivID:         arxivID,
			PMID:            pmid,
			PMCID:           pmcid,
			Abstract:        strings.TrimSpace(it.Abstract),
			URL:             pageURL,
			PDFURL:          pdfURL,
			IsOpenAccess:    isOA,
			AccessStatus:    accessStatus,
			License:         license,
			SourcePlatforms: []string{PlatformSemanticScholar},
			UpdatedAt:       time.Now().UTC(),
		})
	}
	return out, nil
}

func (c *Connector) fetchEuropePMC(ctx context.Context, cfg Config, platform string) ([]AcademicRecord, error) {
	sourceTag := PlatformEuropePMC
	if platform == PlatformPubMed {
		sourceTag = PlatformPubMed
	}
	base := strings.TrimSpace(cfg.EndpointBaseURL[platform])
	if base == "" && platform == PlatformPubMed {
		base = strings.TrimSpace(cfg.EndpointBaseURL[PlatformEuropePMC])
	}
	if base == "" {
		base = "https://www.ebi.ac.uk/europepmc/webservices/rest/search"
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	queryExpr := strings.TrimSpace(cfg.Query)
	if platform == PlatformPubMed && queryExpr != "" && !strings.Contains(strings.ToUpper(queryExpr), "SRC:MED") {
		queryExpr = "(" + queryExpr + ") AND SRC:MED"
	}
	if queryExpr != "" {
		q.Set("query", queryExpr)
	}
	q.Set("format", "json")
	q.Set("resultType", "core")
	q.Set("pageSize", strconv.Itoa(cfg.MaxResults))
	u.RawQuery = q.Encode()

	body, err := c.doGETWithRetryAfter(ctx, u.String())
	if err != nil {
		return nil, err
	}

	type epmcItem struct {
		ID                   string `json:"id"`
		Source               string `json:"source"`
		PMID                 string `json:"pmid"`
		PMCID                string `json:"pmcid"`
		DOI                  string `json:"doi"`
		Title                string `json:"title"`
		AuthorString         string `json:"authorString"`
		JournalTitle         string `json:"journalTitle"`
		VenueAlt             string `json:"venue"`
		PubYear              string `json:"pubYear"`
		YearAlt              int    `json:"year"`
		FirstPublicationDate string `json:"firstPublicationDate"`
		AbstractText         string `json:"abstractText"`
		AbstractAlt          string `json:"abstract"`
		IsOpenAccess         any    `json:"isOpenAccess"`
		IsOAAlt              bool   `json:"is_open_access"`
		PDFURLAlt            string `json:"pdf_url"`
		URLAlt               string `json:"url"`
		AuthorList           *struct {
			Author []struct {
				FullName string `json:"fullName"`
			} `json:"author"`
		} `json:"authorList"`
		JournalInfo *struct {
			Journal *struct {
				Title string `json:"title"`
			} `json:"journal"`
		} `json:"journalInfo"`
		FullTextURLList *struct {
			FullTextURL []struct {
				DocumentStyle    string `json:"documentStyle"`
				AvailabilityCode string `json:"availabilityCode"`
				URL              string `json:"url"`
			} `json:"fullTextUrl"`
		} `json:"fullTextUrlList"`
	}

	var parsed struct {
		ResultList *struct {
			Result []epmcItem `json:"result"`
		} `json:"resultList"`
		Results []epmcItem `json:"results"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("parse %s json: %w", sourceTag, err)
	}
	items := parsed.Results
	if parsed.ResultList != nil && len(parsed.ResultList.Result) > 0 {
		items = parsed.ResultList.Result
	}

	out := make([]AcademicRecord, 0, len(items))
	for _, it := range items {
		var authors []string
		if it.AuthorList != nil {
			for _, a := range it.AuthorList.Author {
				if fn := strings.TrimSpace(a.FullName); fn != "" {
					authors = append(authors, fn)
				}
			}
		}
		if len(authors) == 0 && strings.TrimSpace(it.AuthorString) != "" {
			for _, part := range strings.Split(strings.TrimRight(it.AuthorString, "."), ",") {
				if p := strings.TrimSpace(part); p != "" {
					authors = append(authors, p)
				}
			}
		}
		venue := strings.TrimSpace(it.JournalTitle)
		if venue == "" && it.JournalInfo != nil && it.JournalInfo.Journal != nil {
			venue = strings.TrimSpace(it.JournalInfo.Journal.Title)
		}
		if venue == "" {
			venue = strings.TrimSpace(it.VenueAlt)
		}
		year := it.YearAlt
		if year == 0 && strings.TrimSpace(it.PubYear) != "" {
			year, _ = strconv.Atoi(strings.TrimSpace(it.PubYear))
		}
		abstract := strings.TrimSpace(it.AbstractText)
		if abstract == "" {
			abstract = strings.TrimSpace(it.AbstractAlt)
		}
		isOAFlag := it.IsOAAlt
		switch v := it.IsOpenAccess.(type) {
		case string:
			isOAFlag = isOAFlag || strings.EqualFold(strings.TrimSpace(v), "Y") || strings.EqualFold(strings.TrimSpace(v), "true")
		case bool:
			isOAFlag = isOAFlag || v
		}
		pdfURL := strings.TrimSpace(it.PDFURLAlt)
		pageURL := strings.TrimSpace(it.URLAlt)
		if it.FullTextURLList != nil {
			for _, uEntry := range it.FullTextURLList.FullTextURL {
				cand := strings.TrimSpace(uEntry.URL)
				if cand == "" {
					continue
				}
				style := strings.ToLower(strings.TrimSpace(uEntry.DocumentStyle))
				avail := strings.ToUpper(strings.TrimSpace(uEntry.AvailabilityCode))
				if (style == "pdf" || strings.HasSuffix(strings.ToLower(cand), ".pdf")) && (avail == "" || avail == "OA" || avail == "F") {
					if pdfURL == "" {
						pdfURL = upgradeOfficialOAHostHTTPS(cand)
					}
				} else if pageURL == "" {
					pageURL = cand
				}
			}
		}
		if pdfURL != "" {
			pdfURL = upgradeOfficialOAHostHTTPS(pdfURL)
		}
		pmid := strings.TrimSpace(it.PMID)
		if pmid == "" && strings.EqualFold(it.Source, "MED") {
			pmid = strings.TrimSpace(it.ID)
		}
		if pageURL == "" && pmid != "" {
			pageURL = "https://pubmed.ncbi.nlm.nih.gov/" + pmid + "/"
		}
		isOA := isOAFlag && pdfURL != ""
		accessStatus := AccessStatusNeedsInstitution
		if isOA {
			accessStatus = AccessStatusOpenAccess
		}
		out = append(out, AcademicRecord{
			Title:            strings.TrimSpace(it.Title),
			Authors:          authors,
			Year:             year,
			PublicationDate:  strings.TrimSpace(it.FirstPublicationDate),
			Venue:            venue,
			DOI:              it.DOI,
			PMID:             pmid,
			PMCID:            strings.TrimSpace(it.PMCID),
			Abstract:         abstract,
			URL:              pageURL,
			PDFURL:           pdfURL,
			FullTextProvider: directOAFullTextProviderForURL(pdfURL),
			IsOpenAccess:     isOA,
			AccessStatus:     accessStatus,
			SourcePlatforms:  []string{sourceTag},
			UpdatedAt:        time.Now().UTC(),
		})
	}
	return out, nil
}

func (c *Connector) fetchArXiv(ctx context.Context, cfg Config) ([]AcademicRecord, error) {
	base := strings.TrimSpace(cfg.EndpointBaseURL[PlatformArXiv])
	if base == "" {
		base = "https://export.arxiv.org/api/query"
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	if rawQ := strings.TrimSpace(cfg.Query); rawQ != "" {
		if strings.Contains(rawQ, ":") {
			q.Set("search_query", rawQ)
		} else {
			q.Set("search_query", "all:"+rawQ)
		}
	}
	q.Set("start", "0")
	q.Set("max_results", strconv.Itoa(cfg.MaxResults))
	u.RawQuery = q.Encode()

	body, err := c.doGETWithRetryAfter(ctx, u.String())
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(body)
	if bytes.HasPrefix(trimmed, []byte("{")) {
		var parsed struct {
			Results []AcademicRecord `json:"results"`
		}
		if err := json.Unmarshal(trimmed, &parsed); err != nil {
			return nil, fmt.Errorf("parse arxiv json: %w", err)
		}
		for i := range parsed.Results {
			parsed.Results[i].PDFURL = upgradeOfficialOAHostHTTPS(parsed.Results[i].PDFURL)
			if parsed.Results[i].FullTextProvider == "" {
				parsed.Results[i].FullTextProvider = directOAFullTextProviderForURL(parsed.Results[i].PDFURL)
			}
			parsed.Results[i].SourcePlatforms = unionStrings(parsed.Results[i].SourcePlatforms, []string{PlatformArXiv})
		}
		return parsed.Results, nil
	}

	var feed struct {
		Entries []struct {
			ID         string           `xml:"id"`
			Title      string           `xml:"title"`
			Summary    string           `xml:"summary"`
			Published  string           `xml:"published"`
			Updated    string           `xml:"updated"`
			Authors    []xmlAtomAuthor  `xml:"author"`
			Links      []xmlLinkElement `xml:"link"`
			DOI        string           `xml:"doi"`
			JournalRef string           `xml:"journal_ref"`
			Categories []struct {
				Term string `xml:"term,attr"`
			} `xml:"category"`
		} `xml:"entry"`
	}
	dec := xml.NewDecoder(bytes.NewReader(trimmed))
	dec.Strict = false
	if err := dec.Decode(&feed); err != nil {
		return nil, fmt.Errorf("parse arxiv atom xml: %w", err)
	}

	out := make([]AcademicRecord, 0, len(feed.Entries))
	for _, entry := range feed.Entries {
		title := cleanFeedText(entry.Title)
		if title == "" {
			continue
		}
		arxivID := NormalizeArXivID(entry.ID)
		var authors []string
		for _, a := range entry.Authors {
			if name := cleanFeedText(a.Name); name != "" {
				authors = append(authors, name)
			}
		}
		var pageURL, pdfURL string
		for _, lk := range entry.Links {
			href := strings.TrimSpace(lk.Href)
			if href == "" {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(lk.Type), "application/pdf") || strings.HasSuffix(strings.ToLower(href), ".pdf") {
				if pdfURL == "" {
					pdfURL = upgradeOfficialOAHostHTTPS(href)
				}
			} else if pageURL == "" || strings.EqualFold(strings.TrimSpace(lk.Rel), "alternate") {
				pageURL = href
			}
		}
		if pageURL == "" {
			pageURL = strings.TrimSpace(entry.ID)
		}
		if pdfURL == "" && arxivID != "" && cfg.EndpointBaseURL[PlatformArXiv] == "" {
			pdfURL = "https://arxiv.org/pdf/" + arxivID + ".pdf"
		}
		if pdfURL != "" {
			pdfURL = upgradeOfficialOAHostHTTPS(pdfURL)
		}
		var keywords []string
		for _, cat := range entry.Categories {
			if t := strings.TrimSpace(cat.Term); t != "" {
				keywords = append(keywords, t)
			}
		}
		pubTime, pubYear := parseFeedTimestamp(entry.Published, entry.Updated)
		venue := cleanFeedText(entry.JournalRef)
		if venue == "" {
			venue = "arXiv"
		}
		isOA := pdfURL != ""
		accessStatus := AccessStatusNeedsInstitution
		if isOA {
			accessStatus = AccessStatusOpenAccess
		}
		out = append(out, AcademicRecord{
			Title:            title,
			Authors:          authors,
			Year:             pubYear,
			PublicationDate:  strings.TrimSpace(entry.Published),
			Venue:            venue,
			DOI:              entry.DOI,
			ArXivID:          arxivID,
			Abstract:         cleanFeedText(entry.Summary),
			Keywords:         unionStrings(nil, keywords),
			URL:              pageURL,
			PDFURL:           pdfURL,
			FullTextProvider: directOAFullTextProviderForURL(pdfURL),
			IsOpenAccess:     isOA,
			AccessStatus:     accessStatus,
			SourcePlatforms:  []string{PlatformArXiv},
			UpdatedAt:        pubTime,
		})
	}
	return out, nil
}

func (c *Connector) fetchOpenAIRE(ctx context.Context, cfg Config) ([]AcademicRecord, error) {
	base := strings.TrimSpace(cfg.EndpointBaseURL[PlatformOpenAIRE])
	if base == "" {
		base = "https://api.openaire.eu/graph/v2/researchProducts"
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	limit := cfg.MaxResults
	if limit <= 0 {
		limit = 25
	}
	if strings.Contains(strings.ToLower(u.Path), "/search/") {
		if cfg.Query != "" {
			q.Set("keywords", cfg.Query)
		}
		q.Set("size", strconv.Itoa(limit))
		q.Set("format", "json")
	} else {
		if cfg.Query != "" {
			q.Set("search", cfg.Query)
		}
		q.Set("pageSize", strconv.Itoa(limit))
	}
	u.RawQuery = q.Encode()

	body, err := c.doGETWithRetryAfter(ctx, u.String())
	if err != nil {
		return nil, err
	}

	type openAIREAccessRight struct {
		Code  string `json:"code"`
		Label string `json:"label"`
	}
	type openAIREInstance struct {
		AccessRight *openAIREAccessRight `json:"accessRight"`
		URLs        []string             `json:"urls"`
		URL         string               `json:"url"`
		PDFURL      string               `json:"pdf_url"`
		URLForPDF   string               `json:"url_for_pdf"`
		License     string               `json:"license"`
	}
	type openAIREItem struct {
		ID              string               `json:"id"`
		MainTitle       string               `json:"mainTitle"`
		TitleRaw        json.RawMessage      `json:"title"`
		Descriptions    []string             `json:"descriptions"`
		Description     string               `json:"description"`
		Abstract        string               `json:"abstract"`
		PublicationDate string               `json:"publicationDate"`
		Year            int                  `json:"year"`
		DOI             string               `json:"doi"`
		ArXivID         string               `json:"arxiv_id"`
		PMID            string               `json:"pmid"`
		PMCID           string               `json:"pmcid"`
		Venue           string               `json:"venue"`
		BestAccessRight *openAIREAccessRight `json:"bestAccessRight"`
		IsOpenAccess    bool                 `json:"isOpenAccess"`
		IsOAAlt         bool                 `json:"is_open_access"`
		Container       *struct {
			Name string `json:"name"`
		} `json:"container"`
		Journal *struct {
			Name string `json:"name"`
		} `json:"journal"`
		PIDs []struct {
			Scheme string `json:"scheme"`
			Value  string `json:"value"`
		} `json:"pids"`
		Authors []struct {
			FullName string `json:"fullName"`
			Name     string `json:"name"`
			Surname  string `json:"surname"`
		} `json:"authors"`
		Creators  []string           `json:"creators"`
		Instances []openAIREInstance `json:"instances"`
	}

	var parsed struct {
		Results  []openAIREItem `json:"results"`
		Response *struct {
			Results *struct {
				Result []openAIREItem `json:"result"`
			} `json:"results"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("parse openaire json: %w", err)
	}
	items := parsed.Results
	if len(items) == 0 && parsed.Response != nil && parsed.Response.Results != nil {
		items = parsed.Response.Results.Result
	}

	isOpenCode := func(ar *openAIREAccessRight) bool {
		if ar == nil {
			return false
		}
		code := strings.ToUpper(strings.TrimSpace(ar.Code))
		label := strings.ToUpper(strings.TrimSpace(ar.Label))
		return code == "OPEN" || code == "OPEN_ACCESS" || label == "OPEN" || label == "OPEN ACCESS"
	}
	isRestrictedCode := func(ar *openAIREAccessRight) bool {
		if ar == nil {
			return false
		}
		code := strings.ToUpper(strings.TrimSpace(ar.Code))
		return code == "CLOSED" || code == "RESTRICTED" || code == "EMBARGO"
	}

	nowUTC := time.Now().UTC()
	out := make([]AcademicRecord, 0, len(items))
	for _, it := range items {
		title := strings.TrimSpace(it.MainTitle)
		if title == "" && len(it.TitleRaw) > 0 {
			var strTitle string
			if err := json.Unmarshal(it.TitleRaw, &strTitle); err == nil {
				title = strings.TrimSpace(strTitle)
			} else {
				var objTitle struct {
					Value string `json:"$"`
				}
				if err := json.Unmarshal(it.TitleRaw, &objTitle); err == nil {
					title = strings.TrimSpace(objTitle.Value)
				}
			}
		}
		if title == "" {
			continue
		}

		doi, arxivID, pmid, pmcid := it.DOI, it.ArXivID, it.PMID, it.PMCID
		for _, pid := range it.PIDs {
			val := strings.TrimSpace(pid.Value)
			if val == "" {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(pid.Scheme)) {
			case "doi":
				if doi == "" {
					doi = val
				}
			case "arxiv":
				if arxivID == "" {
					arxivID = val
				}
			case "pmid", "pubmed":
				if pmid == "" {
					pmid = val
				}
			case "pmc", "pmcid":
				if pmcid == "" {
					pmcid = val
				}
			}
		}

		var authors []string
		for _, a := range it.Authors {
			name := strings.TrimSpace(a.FullName)
			if name == "" {
				name = strings.TrimSpace(strings.TrimSpace(a.Name + " " + a.Surname))
			}
			if name != "" {
				authors = append(authors, name)
			}
		}
		authors = unionStrings(authors, it.Creators)

		abstract := strings.TrimSpace(it.Abstract)
		if abstract == "" {
			abstract = strings.TrimSpace(it.Description)
		}
		if abstract == "" {
			for _, d := range it.Descriptions {
				if trimmedDesc := strings.TrimSpace(d); trimmedDesc != "" {
					abstract = trimmedDesc
					break
				}
			}
		}

		venue := strings.TrimSpace(it.Venue)
		if venue == "" && it.Container != nil {
			venue = strings.TrimSpace(it.Container.Name)
		}
		if venue == "" && it.Journal != nil {
			venue = strings.TrimSpace(it.Journal.Name)
		}

		year := it.Year
		if year == 0 && len(it.PublicationDate) >= 4 {
			if y, err := strconv.Atoi(it.PublicationDate[:4]); err == nil && y > 0 {
				year = y
			}
		}

		bestOpen := isOpenCode(it.BestAccessRight) || it.IsOpenAccess || it.IsOAAlt
		foundOpenInstance := false
		var pageURL, pdfURL, license string
		for _, inst := range it.Instances {
			instOpen := isOpenCode(inst.AccessRight) || (bestOpen && !isRestrictedCode(inst.AccessRight))
			var instURLs []string
			for _, candidate := range append([]string{inst.PDFURL, inst.URLForPDF, inst.URL}, inst.URLs...) {
				trimmedCand := strings.TrimSpace(candidate)
				if trimmedCand != "" {
					instURLs = append(instURLs, trimmedCand)
				}
			}
			for _, cand := range instURLs {
				if pageURL == "" && !isOpenAIREPDFCandidateURL(cand) {
					pageURL = cand
				}
				if instOpen && pdfURL == "" && (cand == strings.TrimSpace(inst.PDFURL) || cand == strings.TrimSpace(inst.URLForPDF) || isOpenAIREPDFCandidateURL(cand)) {
					pdfURL = upgradeOfficialOAHostHTTPS(cand)
					foundOpenInstance = true
					if license == "" {
						license = strings.TrimSpace(inst.License)
					}
				}
			}
		}
		if pageURL == "" && it.ID != "" {
			pageURL = "https://explore.openaire.eu/search/publication?articleId=" + url.QueryEscape(it.ID)
		}

		isOA := (bestOpen || foundOpenInstance) && pdfURL != "" && !isRestrictedCode(it.BestAccessRight)
		accessStatus := AccessStatusNeedsInstitution
		fullTextProvider := ""
		if isOA {
			accessStatus = AccessStatusOpenAccess
			fullTextProvider = PlatformOpenAIRE
		}

		rec := AcademicRecord{
			Title:            title,
			Authors:          authors,
			Year:             year,
			PublicationDate:  strings.TrimSpace(it.PublicationDate),
			Venue:            venue,
			DOI:              doi,
			ArXivID:          arxivID,
			PMID:             pmid,
			PMCID:            pmcid,
			Abstract:         abstract,
			URL:              pageURL,
			PDFURL:           pdfURL,
			FullTextProvider: fullTextProvider,
			IsOpenAccess:     isOA,
			AccessStatus:     accessStatus,
			License:          license,
			SourcePlatforms:  []string{PlatformOpenAIRE},
			UpdatedAt:        nowUTC,
		}
		ensureRecordFieldSources(&rec)
		if isOA {
			prov := FieldSourceProvenance{
				Platform:     PlatformOpenAIRE,
				SourceURL:    publicAcademicURL(u.String()),
				CheckedAt:    nowUTC.Format(time.RFC3339),
				EvidenceType: "oa_location",
			}
			rec.FieldSources["pdf_url"] = []FieldSourceProvenance{prov}
			rec.FieldSources["access_status"] = []FieldSourceProvenance{prov}
		}
		out = append(out, rec)
	}
	return out, nil
}

func isOpenAIREPDFCandidateURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	if directOAFullTextProviderForURL(raw) != "" {
		return true
	}
	lowerPath := strings.ToLower(u.Path)
	lowerRaw := strings.ToLower(raw)
	return strings.HasSuffix(lowerPath, ".pdf") ||
		strings.Contains(lowerPath, "/pdf/") ||
		strings.Contains(lowerPath, "/files/") ||
		strings.Contains(lowerPath, "/bitstream/") ||
		strings.Contains(lowerRaw, "download")
}

func (c *Connector) enrichRecordWithUnpaywall(ctx context.Context, cfg Config, rec *AcademicRecord) {
	email := strings.TrimSpace(cfg.UnpaywallEmail)
	doi := NormalizeDOI(rec.DOI)
	if email == "" || doi == "" {
		return
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.EndpointBaseURL[PlatformUnpaywall]), "/")
	if base == "" {
		base = "https://api.unpaywall.org/v2"
	}
	endpoint := fmt.Sprintf("%s/%s?email=%s", base, url.PathEscape(doi), url.QueryEscape(email))
	body, err := c.doGETWithRetryAfter(ctx, endpoint)
	if err != nil {
		logger.Warnf(ctx, "[Academic] Unpaywall lookup failed for %s: %v", doi, err)
		return
	}
	type oaLoc struct {
		URLForPDF string `json:"url_for_pdf"`
		URL       string `json:"url"`
		License   string `json:"license"`
	}
	var parsed struct {
		IsOA           bool    `json:"is_oa"`
		BestOALocation *oaLoc  `json:"best_oa_location"`
		OALocations    []oaLoc `json:"oa_locations"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || !parsed.IsOA {
		return
	}
	pdfURL := ""
	license := ""
	if parsed.BestOALocation != nil {
		pdfURL = strings.TrimSpace(parsed.BestOALocation.URLForPDF)
		license = strings.TrimSpace(parsed.BestOALocation.License)
	}
	if pdfURL == "" {
		for _, loc := range parsed.OALocations {
			if u := strings.TrimSpace(loc.URLForPDF); u != "" {
				pdfURL = u
				if license == "" {
					license = strings.TrimSpace(loc.License)
				}
				break
			}
		}
	}
	if pdfURL == "" {
		return
	}
	rec.PDFURL = upgradeOfficialOAHostHTTPS(pdfURL)
	rec.FullTextProvider = PlatformUnpaywall
	rec.IsOpenAccess = true
	rec.AccessStatus = AccessStatusOpenAccess
	if rec.License == "" && license != "" {
		rec.License = license
	}
	rec.SourcePlatforms = unionStrings(rec.SourcePlatforms, []string{PlatformUnpaywall})
	if rec.FieldSources == nil {
		rec.FieldSources = make(map[string][]FieldSourceProvenance)
	}
	prov := FieldSourceProvenance{
		Platform:     PlatformUnpaywall,
		SourceURL:    publicAcademicURL(endpoint),
		CheckedAt:    time.Now().UTC().Format(time.RFC3339),
		EvidenceType: "oa_location",
	}
	rec.FieldSources["pdf_url"] = append(rec.FieldSources["pdf_url"], prov)
	rec.FieldSources["access_status"] = append(rec.FieldSources["access_status"], prov)
}

var (
	rssHTMLTagRe     = regexp.MustCompile(`<[^>]+>`)
	rssInlineDOIFind = regexp.MustCompile(`(?i)\b(10\.\d{4,9}/[^\s<>"']+)`)
	rssInlineArXivRe = regexp.MustCompile(`(?i)\barxiv[:/](\d{4}\.\d{4,5})(?:v\d+)?\b`)
	rssInlinePMIDRe  = regexp.MustCompile(`(?i)\bpmid[:/\s]+(\d{1,10})\b`)
)

type xmlFeedEnvelope struct {
	Title   string         `xml:"title"`
	Channel *xmlRSSChannel `xml:"channel"`
	Items   []xmlRSSItem   `xml:"item"`
	Entries []xmlAtomEntry `xml:"entry"`
}

type xmlRSSChannel struct {
	Title string       `xml:"title"`
	Items []xmlRSSItem `xml:"item"`
}

type xmlLinkElement struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
	Text string `xml:",chardata"`
}

type xmlEnclosure struct {
	URL  string `xml:"url,attr"`
	Type string `xml:"type,attr"`
}

type xmlAtomAuthor struct {
	Name string `xml:"name"`
	Text string `xml:",chardata"`
}

type xmlRSSItem struct {
	Title           string           `xml:"title"`
	Links           []xmlLinkElement `xml:"link"`
	GUID            string           `xml:"guid"`
	Description     string           `xml:"description"`
	Encoded         string           `xml:"encoded"`
	PubDate         string           `xml:"pubDate"`
	DCDate          string           `xml:"date"`
	Authors         []string         `xml:"author"`
	Creators        []string         `xml:"creator"`
	Identifiers     []string         `xml:"identifier"`
	DOI             string           `xml:"doi"`
	PublicationName string           `xml:"publicationName"`
	Categories      []string         `xml:"category"`
	Enclosures      []xmlEnclosure   `xml:"enclosure"`
}

type xmlAtomEntry struct {
	ID          string           `xml:"id"`
	Title       string           `xml:"title"`
	Links       []xmlLinkElement `xml:"link"`
	Summary     string           `xml:"summary"`
	Content     string           `xml:"content"`
	Published   string           `xml:"published"`
	Updated     string           `xml:"updated"`
	Authors     []xmlAtomAuthor  `xml:"author"`
	DOI         string           `xml:"doi"`
	Identifiers []string         `xml:"identifier"`
}

func validateJournalFeedURL(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", fmt.Errorf("empty journal_rss feed URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid journal_rss feed URL %q", trimmed)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported scheme %q for journal_rss feed URL", u.Scheme)
	}
	if err := utils.ValidateURLForSSRF(trimmed); err != nil {
		return "", fmt.Errorf("journal_rss feed URL SSRF validation failed: %w", err)
	}
	return trimmed, nil
}

func (c *Connector) fetchJournalRSS(ctx context.Context, cfg Config) ([]AcademicRecord, error) {
	var feedURLs []string
	seenURL := make(map[string]struct{})
	addFeed := func(raw string) error {
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		valid, err := validateJournalFeedURL(raw)
		if err != nil {
			return err
		}
		if _, exists := seenURL[valid]; !exists {
			seenURL[valid] = struct{}{}
			feedURLs = append(feedURLs, valid)
		}
		return nil
	}
	for _, u := range cfg.RSSFeedURLs {
		if err := addFeed(u); err != nil {
			return nil, err
		}
	}
	if base := cfg.EndpointBaseURL[PlatformJournalRSS]; base != "" {
		if err := addFeed(base); err != nil {
			return nil, err
		}
	}
	if len(feedURLs) == 0 {
		return nil, nil
	}

	var out []AcademicRecord
	for _, feedURL := range feedURLs {
		body, err := c.doGETWithRetryAfter(ctx, feedURL)
		if err != nil {
			return nil, err
		}
		recs, err := parseJournalFeedXML(body)
		if err != nil {
			return nil, fmt.Errorf("parse journal_rss XML from %s: %w", feedURL, err)
		}
		for _, rec := range recs {
			out = append(out, rec)
			if cfg.MaxResults > 0 && len(out) >= cfg.MaxResults {
				return out, nil
			}
		}
	}
	return out, nil
}

func parseJournalFeedXML(raw []byte) ([]AcademicRecord, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = false
	var env xmlFeedEnvelope
	if err := dec.Decode(&env); err != nil {
		return nil, err
	}

	feedVenue := cleanFeedText(env.Title)
	var rssItems []xmlRSSItem
	if env.Channel != nil {
		if chTitle := cleanFeedText(env.Channel.Title); chTitle != "" {
			feedVenue = chTitle
		}
		rssItems = append(rssItems, env.Channel.Items...)
	}
	rssItems = append(rssItems, env.Items...)

	var records []AcademicRecord
	for _, item := range rssItems {
		title := cleanFeedText(item.Title)
		if title == "" {
			continue
		}
		abstract := cleanFeedText(item.Description)
		if abstract == "" {
			abstract = cleanFeedText(item.Encoded)
		}
		venue := cleanFeedText(item.PublicationName)
		if venue == "" {
			venue = feedVenue
		}

		var pageURL, pdfURL string
		for _, lk := range item.Links {
			href := strings.TrimSpace(lk.Href)
			if href == "" {
				href = strings.TrimSpace(lk.Text)
			}
			if href == "" {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(lk.Type), "application/pdf") || strings.HasSuffix(strings.ToLower(href), ".pdf") {
				if pdfURL == "" {
					pdfURL = href
				}
			} else if pageURL == "" {
				pageURL = href
			}
		}
		for _, enc := range item.Enclosures {
			u := strings.TrimSpace(enc.URL)
			if u != "" && (strings.EqualFold(strings.TrimSpace(enc.Type), "application/pdf") || strings.HasSuffix(strings.ToLower(u), ".pdf")) {
				if pdfURL == "" {
					pdfURL = u
				}
			}
		}

		var authors []string
		for _, a := range append(item.Creators, item.Authors...) {
			if cleaned := cleanFeedText(a); cleaned != "" {
				authors = append(authors, cleaned)
			}
		}

		candidates := append([]string{item.DOI, item.GUID, pageURL, abstract}, item.Identifiers...)
		doi, arxivID, pmid := extractFeedIdentifiers(candidates)
		pubTime, pubYear := parseFeedTimestamp(item.PubDate, item.DCDate)

		isOA := pdfURL != ""
		accessStatus := AccessStatusNeedsInstitution
		if isOA {
			accessStatus = AccessStatusOpenAccess
		}

		records = append(records, AcademicRecord{
			Title:           title,
			Authors:         unionStrings(nil, authors),
			Year:            pubYear,
			Venue:           venue,
			DOI:             doi,
			ArXivID:         arxivID,
			PMID:            pmid,
			Abstract:        abstract,
			Keywords:        unionStrings(nil, item.Categories),
			URL:             pageURL,
			PDFURL:          pdfURL,
			IsOpenAccess:    isOA,
			AccessStatus:    accessStatus,
			SourcePlatforms: []string{PlatformJournalRSS},
			UpdatedAt:       pubTime,
		})
	}

	for _, entry := range env.Entries {
		title := cleanFeedText(entry.Title)
		if title == "" {
			continue
		}
		abstract := cleanFeedText(entry.Summary)
		if abstract == "" {
			abstract = cleanFeedText(entry.Content)
		}

		var pageURL, pdfURL string
		for _, lk := range entry.Links {
			href := strings.TrimSpace(lk.Href)
			if href == "" {
				href = strings.TrimSpace(lk.Text)
			}
			if href == "" {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(lk.Type), "application/pdf") || strings.HasSuffix(strings.ToLower(href), ".pdf") {
				if pdfURL == "" {
					pdfURL = href
				}
			} else if pageURL == "" || strings.EqualFold(strings.TrimSpace(lk.Rel), "alternate") {
				pageURL = href
			}
		}

		var authors []string
		for _, a := range entry.Authors {
			name := cleanFeedText(a.Name)
			if name == "" {
				name = cleanFeedText(a.Text)
			}
			if name != "" {
				authors = append(authors, name)
			}
		}

		candidates := append([]string{entry.DOI, entry.ID, pageURL, abstract}, entry.Identifiers...)
		doi, arxivID, pmid := extractFeedIdentifiers(candidates)
		pubTime, pubYear := parseFeedTimestamp(entry.Published, entry.Updated)

		isOA := pdfURL != ""
		accessStatus := AccessStatusNeedsInstitution
		if isOA {
			accessStatus = AccessStatusOpenAccess
		}

		records = append(records, AcademicRecord{
			Title:           title,
			Authors:         unionStrings(nil, authors),
			Year:            pubYear,
			Venue:           feedVenue,
			DOI:             doi,
			ArXivID:         arxivID,
			PMID:            pmid,
			Abstract:        abstract,
			URL:             pageURL,
			PDFURL:          pdfURL,
			IsOpenAccess:    isOA,
			AccessStatus:    accessStatus,
			SourcePlatforms: []string{PlatformJournalRSS},
			UpdatedAt:       pubTime,
		})
	}

	return records, nil
}

func cleanFeedText(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	stripped := rssHTMLTagRe.ReplaceAllString(trimmed, " ")
	return strings.Join(strings.Fields(stripped), " ")
}

func extractFeedIdentifiers(candidates []string) (doi, arxivID, pmid string) {
	for _, raw := range candidates {
		val := strings.TrimSpace(raw)
		if val == "" {
			continue
		}
		if doi == "" {
			if d := NormalizeDOI(val); d != "" {
				doi = d
			} else if m := rssInlineDOIFind.FindStringSubmatch(val); len(m) == 2 {
				doi = NormalizeDOI(m[1])
			}
		}
		if arxivID == "" {
			if ax := NormalizeArXivID(val); ax != "" {
				arxivID = ax
			} else if m := rssInlineArXivRe.FindStringSubmatch(val); len(m) == 2 {
				arxivID = NormalizeArXivID(m[1])
			}
		}
		if pmid == "" {
			if strings.HasPrefix(strings.ToLower(val), "pmid:") || strings.Contains(strings.ToLower(val), "ncbi.nlm.nih.gov") {
				pmid = NormalizePMID(val)
			} else if m := rssInlinePMIDRe.FindStringSubmatch(val); len(m) == 2 {
				pmid = NormalizePMID(m[1])
			}
		}
	}
	return doi, arxivID, pmid
}

func parseFeedTimestamp(values ...string) (time.Time, int) {
	layouts := []string{
		time.RFC1123Z,
		time.RFC1123,
		time.RFC3339,
		time.RFC3339Nano,
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02",
	}
	for _, raw := range values {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		for _, layout := range layouts {
			if t, err := time.Parse(layout, s); err == nil {
				utc := t.UTC()
				return utc, utc.Year()
			}
		}
	}
	now := time.Now().UTC()
	return now, 0
}

func (c *Connector) doGETWithRetryAfter(ctx context.Context, targetURL string) ([]byte, error) {
	return c.doGETWithRetryAfterAndProvider(ctx, targetURL, "")
}

func (c *Connector) doGETWithRetryAfterAndProvider(ctx context.Context, targetURL, oaProvider string) ([]byte, error) {
	publicURL := publicAcademicURL(targetURL)
	if oaProvider != "" {
		if err := validateAuthorizedOAFullTextURL(oaProvider, targetURL); err != nil {
			return nil, err
		}
	}
	if err := utils.ValidateURLForSSRF(targetURL); err != nil {
		return nil, fmt.Errorf("SSRF validation failed for %s: %w", publicURL, err)
	}
	client := c.httpClient
	if client == nil {
		client = datasource.NewConnectorHTTPClient(defaultHTTPTimeout)
	}
	// API provenance stays on the official origin even after redirects. OA PDF
	// downloads enforce per-hop HTTPS, grey-source, SSRF, and provider rules.
	origin, _ := url.Parse(targetURL)
	pinned := false
	for _, platform := range []string{PlatformOpenAlex, PlatformCrossRef, PlatformSemanticScholar, PlatformEuropePMC, PlatformPubMed, PlatformArXiv, PlatformUnpaywall, PlatformOpenAIRE} {
		if origin != nil && strings.EqualFold(origin.Hostname(), academicEndpointHost(platform)) {
			pinned = true
		}
	}
	copyClient := *client
	previousRedirect := client.CheckRedirect
	copyClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("too many academic redirects")
		}
		if oaProvider != "" {
			if err := isAllowedOAPDFRedirectTarget(oaProvider, req.URL); err != nil {
				return err
			}
		} else if pinned && (req.URL.Scheme != "https" || !strings.EqualFold(req.URL.Host, origin.Host)) {
			return fmt.Errorf("academic metadata redirect changed origin")
		}
		if err := utils.ValidateURLForSSRF(req.URL.String()); err != nil {
			return err
		}
		if previousRedirect != nil {
			return previousRedirect(req, via)
		}
		return nil
	}
	client = &copyClient
	sleepFn := c.sleepFn
	if sleepFn == nil {
		sleepFn = defaultContextSleep
	}

	var lastErr error
	for attempt := 1; attempt <= maxRateLimitAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "CropCanon-OpenAcademicConnector/1.0")
		req.Header.Set("Accept", "application/json, application/pdf;q=0.9, */*;q=0.8")

		resp, err := client.Do(req)
		if err != nil {
			if detail, ok := err.(*url.Error); ok {
				copyError := *detail
				copyError.URL = publicAcademicURL(detail.URL)
				return nil, &copyError
			}
			return nil, err
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxPDFBytes+1))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if int64(len(body)) > maxPDFBytes {
			return nil, fmt.Errorf("response from %s exceeds maximum allowed size (%d bytes)", publicURL, maxPDFBytes)
		}

		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
			waitDur := parseRetryAfterHeader(resp.Header.Get("Retry-After"))
			lastErr = fmt.Errorf("HTTP %d from %s (Retry-After=%s)", resp.StatusCode, publicURL, waitDur)
			if attempt < maxRateLimitAttempts {
				if err := sleepFn(ctx, waitDur); err != nil {
					return nil, err
				}
				continue
			}
			return nil, lastErr
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, publicURL)
		}
		return body, nil
	}
	return nil, lastErr
}

func upgradeOfficialOAHostHTTPS(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	if strings.EqualFold(u.Scheme, "http") {
		if _, ok := officialOAFullTextHosts[strings.ToLower(u.Hostname())]; ok {
			u.Scheme = "https"
			return u.String()
		}
	}
	return trimmed
}

func resolveAuthorizedOAFullTextProvider(rec *AcademicRecord, cfg Config) (string, bool) {
	if rec == nil || !rec.IsOpenAccess || strings.TrimSpace(rec.PDFURL) == "" {
		return "", false
	}
	if direct := directOAFullTextProviderForURL(rec.PDFURL); direct != "" {
		// Preserve explicit OpenAIRE/Unpaywall provenance when present, otherwise bind to direct host provider.
		p := strings.ToLower(strings.TrimSpace(rec.FullTextProvider))
		if (p == PlatformUnpaywall && strings.TrimSpace(cfg.UnpaywallEmail) != "" && hasRecordPlatformProvenance(rec, PlatformUnpaywall)) ||
			(p == PlatformOpenAIRE && hasRecordPlatformProvenance(rec, PlatformOpenAIRE)) {
			return p, true
		}
		return direct, true
	}
	p := strings.ToLower(strings.TrimSpace(rec.FullTextProvider))
	switch p {
	case PlatformUnpaywall:
		if strings.TrimSpace(cfg.UnpaywallEmail) != "" && hasRecordPlatformProvenance(rec, PlatformUnpaywall) {
			return PlatformUnpaywall, true
		}
	case PlatformOpenAIRE:
		if hasRecordPlatformProvenance(rec, PlatformOpenAIRE) {
			return PlatformOpenAIRE, true
		}
	}
	return "", false
}

func hasRecordPlatformProvenance(rec *AcademicRecord, platform string) bool {
	if rec == nil {
		return false
	}
	for _, sp := range rec.SourcePlatforms {
		if strings.EqualFold(strings.TrimSpace(sp), platform) {
			return true
		}
	}
	if rec.FieldSources != nil {
		for _, p := range rec.FieldSources["pdf_url"] {
			if strings.EqualFold(strings.TrimSpace(p.Platform), platform) {
				return true
			}
		}
	}
	return false
}

func downgradeRecordToNeedsInstitution(rec *AcademicRecord, verifyStatus string, clearPDFProvenance bool) {
	if rec == nil {
		return
	}
	rec.AccessStatus = AccessStatusNeedsInstitution
	rec.IsOpenAccess = false
	rec.PDFURL = ""
	rec.PDFBytes = nil
	rec.PDFSHA256 = ""
	rec.FullTextProvider = ""
	rec.PDFVerificationStatus = verifyStatus
	if clearPDFProvenance && rec.FieldSources != nil {
		delete(rec.FieldSources, "pdf_url")
	}
}

type canonicalKnownStrongIDs struct {
	dois     map[string]map[string]struct{}
	arxivIDs map[string]map[string]struct{}
	pmids    map[string]map[string]struct{}
}

func buildCanonicalKnownStrongIDs(aliasIndex map[string]string) canonicalKnownStrongIDs {
	known := canonicalKnownStrongIDs{
		dois:     make(map[string]map[string]struct{}),
		arxivIDs: make(map[string]map[string]struct{}),
		pmids:    make(map[string]map[string]struct{}),
	}
	add := func(m map[string]map[string]struct{}, canonical, val string) {
		if canonical == "" || val == "" {
			return
		}
		set := m[canonical]
		if set == nil {
			set = make(map[string]struct{}, 1)
			m[canonical] = set
		}
		set[val] = struct{}{}
	}
	for k, canonical := range aliasIndex {
		switch {
		case strings.HasPrefix(k, "doi:"):
			add(known.dois, canonical, strings.TrimPrefix(k, "doi:"))
		case strings.HasPrefix(k, "arxiv:"):
			add(known.arxivIDs, canonical, strings.TrimPrefix(k, "arxiv:"))
		case strings.HasPrefix(k, "pmid:"):
			add(known.pmids, canonical, strings.TrimPrefix(k, "pmid:"))
		}
	}
	return known
}

func hasCrossSyncIDConflict(rec AcademicRecord, canonical string, known canonicalKnownStrongIDs) bool {
	if hasStrongIDConflict(rec, canonical) {
		return true
	}
	if doi := NormalizeDOI(rec.DOI); doi != "" {
		if set := known.dois[canonical]; len(set) > 0 {
			if _, ok := set[doi]; !ok {
				return true
			}
		}
	}
	if ax := NormalizeArXivID(rec.ArXivID); ax != "" {
		if set := known.arxivIDs[canonical]; len(set) > 0 {
			if _, ok := set[ax]; !ok {
				return true
			}
		}
	}
	if pm := NormalizePMID(rec.PMID); pm != "" {
		if set := known.pmids[canonical]; len(set) > 0 {
			if _, ok := set[pm]; !ok {
				return true
			}
		}
	}
	return false
}

func singleMapKey(m map[string]struct{}) string {
	if len(m) != 1 {
		return ""
	}
	for k := range m {
		return k
	}
	return ""
}

func hasRecordStrongIDConflict(a, b AcademicRecord) bool {
	if da, db := NormalizeDOI(a.DOI), NormalizeDOI(b.DOI); da != "" && db != "" && da != db {
		return true
	}
	if xa, xb := NormalizeArXivID(a.ArXivID), NormalizeArXivID(b.ArXivID); xa != "" && xb != "" && xa != xb {
		return true
	}
	if pa, pb := NormalizePMID(a.PMID), NormalizePMID(b.PMID); pa != "" && pb != "" && pa != pb {
		return true
	}
	return false
}

func recordCanonicalStrongIDs(known *canonicalKnownStrongIDs, canonicalID string, rec AcademicRecord) {
	if known == nil || canonicalID == "" {
		return
	}
	add := func(m map[string]map[string]struct{}, val string) {
		if val == "" {
			return
		}
		set := m[canonicalID]
		if set == nil {
			set = make(map[string]struct{}, 1)
			m[canonicalID] = set
		}
		set[val] = struct{}{}
	}
	add(known.dois, NormalizeDOI(rec.DOI))
	add(known.arxivIDs, NormalizeArXivID(rec.ArXivID))
	add(known.pmids, NormalizePMID(rec.PMID))
}

func deduplicateRecordsWithAliases(rawRecords []AcademicRecord, prevAliasIndex map[string]string) []AcademicRecord {
	deduped := DeduplicateAndMergeRecords(rawRecords)
	if len(deduped) == 0 || len(prevAliasIndex) == 0 {
		return deduped
	}
	known := buildCanonicalKnownStrongIDs(prevAliasIndex)
	merged := make([]AcademicRecord, 0, len(deduped))
	posByCanonical := make(map[string]int, len(deduped))
	for _, rec := range deduped {
		canonicalID := resolveCrossSyncCanonicalIDWithKnown(rec, prevAliasIndex, known)
		if canonicalID != "" && canonicalID != rec.ExternalID {
			rec.ExternalID = canonicalID
			if rec.DOI == "" {
				rec.DOI = singleMapKey(known.dois[canonicalID])
			}
			if rec.ArXivID == "" {
				rec.ArXivID = singleMapKey(known.arxivIDs[canonicalID])
			}
			if rec.PMID == "" {
				rec.PMID = singleMapKey(known.pmids[canonicalID])
			}
		}
		if idx, exists := posByCanonical[rec.ExternalID]; exists && !hasRecordStrongIDConflict(merged[idx], rec) {
			mergeIntoRecord(&merged[idx], rec)
			merged[idx].ExternalID = rec.ExternalID
			recordCanonicalStrongIDs(&known, merged[idx].ExternalID, merged[idx])
			continue
		} else if exists {
			// Guard against same-batch strong-ID collision on an earlier alias match.
			rec.ExternalID = CanonicalExternalID(rec)
		}
		if idx, exists := posByCanonical[rec.ExternalID]; exists && !hasRecordStrongIDConflict(merged[idx], rec) {
			mergeIntoRecord(&merged[idx], rec)
			merged[idx].ExternalID = rec.ExternalID
			recordCanonicalStrongIDs(&known, merged[idx].ExternalID, merged[idx])
		} else {
			posByCanonical[rec.ExternalID] = len(merged)
			merged = append(merged, rec)
			recordCanonicalStrongIDs(&known, rec.ExternalID, rec)
		}
	}
	return merged
}

func resolveCrossSyncCanonicalID(rec AcademicRecord, aliasIndex map[string]string) string {
	return resolveCrossSyncCanonicalIDWithKnown(rec, aliasIndex, buildCanonicalKnownStrongIDs(aliasIndex))
}

func resolveCrossSyncCanonicalIDWithKnown(rec AcademicRecord, aliasIndex map[string]string, known canonicalKnownStrongIDs) string {
	if len(aliasIndex) == 0 {
		return rec.ExternalID
	}
	if existing, ok := aliasIndex[rec.ExternalID]; ok && existing != "" {
		return existing
	}
	if doi := NormalizeDOI(rec.DOI); doi != "" {
		if existing, ok := aliasIndex["doi:"+doi]; ok && existing != "" {
			return existing
		}
	}
	if ax := NormalizeArXivID(rec.ArXivID); ax != "" {
		if existing, ok := aliasIndex["arxiv:"+ax]; ok && existing != "" {
			return existing
		}
	}
	if pm := NormalizePMID(rec.PMID); pm != "" {
		if existing, ok := aliasIndex["pmid:"+pm]; ok && existing != "" {
			return existing
		}
	}
	if normTitle := NormalizeAliasTitle(rec.Title); isSpecificAliasTitle(normTitle) {
		key := "title:" + normTitle + "|" + strconv.Itoa(rec.Year)
		if existing, ok := aliasIndex[key]; ok && existing != "" && !hasCrossSyncIDConflict(rec, existing, known) {
			return existing
		}
	}
	return rec.ExternalID
}

func registerRecordAliases(state *academicCursorState, rec AcademicRecord) {
	if state == nil || rec.ExternalID == "" {
		return
	}
	if state.AliasIndex == nil {
		state.AliasIndex = make(map[string]string)
	}
	state.AliasIndex[rec.ExternalID] = rec.ExternalID
	for _, key := range BuildRecordAliasKeys(rec) {
		state.AliasIndex[key] = rec.ExternalID
	}
}

func pruneAcademicCursorState(state *academicCursorState) {
	if state == nil {
		return
	}
	if len(state.SeenFingerprints) > maxCursorSeenFingerprints {
		keys := make([]string, 0, len(state.SeenFingerprints))
		for k := range state.SeenFingerprints {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		excess := len(keys) - maxCursorSeenFingerprints
		for i := 0; i < excess; i++ {
			delete(state.SeenFingerprints, keys[i])
		}
	}
	if len(state.AliasIndex) > maxCursorAliasEntries {
		// Sweep ALL dead aliases deterministically before sorted-key truncation.
		for alias, target := range state.AliasIndex {
			if _, live := state.SeenFingerprints[target]; !live {
				delete(state.AliasIndex, alias)
			}
		}
		if len(state.AliasIndex) > maxCursorAliasEntries {
			keys := make([]string, 0, len(state.AliasIndex))
			for k := range state.AliasIndex {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			excess := len(keys) - maxCursorAliasEntries
			for i := 0; i < excess; i++ {
				delete(state.AliasIndex, keys[i])
			}
		}
	}
}

func publicAcademicURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "invalid URL"
	}
	parsed.User = nil
	parsed.RawQuery, parsed.Fragment = "", ""
	return parsed.String()
}

func computeRecordMetaFingerprint(rec AcademicRecord, downloadOAPDF bool) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s|%s|%s|%s|%s|%s|%s|%d|%t|%s|%s|%t",
		rec.ExternalID,
		rec.Title,
		rec.Abstract,
		rec.DOI,
		rec.ArXivID,
		rec.PMID,
		rec.Venue,
		rec.Year,
		rec.IsOpenAccess,
		strings.TrimSpace(rec.PDFURL),
		strings.TrimSpace(rec.FullTextProvider),
		downloadOAPDF,
	)
	return hex.EncodeToString(h.Sum(nil))
}

func parseRetryAfterHeader(raw string) time.Duration {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 100 * time.Millisecond
	}
	if secs, err := strconv.Atoi(trimmed); err == nil {
		if secs <= 0 {
			return 50 * time.Millisecond
		}
		d := time.Duration(secs) * time.Second
		if d > maxRetryAfterWait {
			return maxRetryAfterWait
		}
		return d
	}
	if t, err := http.ParseTime(trimmed); err == nil {
		d := time.Until(t)
		if d <= 0 {
			return 50 * time.Millisecond
		}
		if d > maxRetryAfterWait {
			return maxRetryAfterWait
		}
		return d
	}
	return 100 * time.Millisecond
}

func defaultContextSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func buildFetchedItem(rec AcademicRecord) types.FetchedItem {
	fieldSourcesJSON, _ := json.Marshal(rec.FieldSources)
	platformsJSON, _ := json.Marshal(rec.SourcePlatforms)

	meta := map[string]string{
		"external_id":      rec.ExternalID,
		"doi":              rec.DOI,
		"arxiv_id":         rec.ArXivID,
		"pmid":             rec.PMID,
		"venue":            rec.Venue,
		"access_status":    rec.AccessStatus,
		"is_open_access":   strconv.FormatBool(rec.IsOpenAccess),
		"field_sources":    string(fieldSourcesJSON),
		"source_platforms": string(platformsJSON),
	}
	if rec.Year > 0 {
		meta["year"] = strconv.Itoa(rec.Year)
	}
	if rec.PDFSHA256 != "" {
		meta["pdf_sha256"] = rec.PDFSHA256
	}
	if rec.PDFVerificationStatus != "" {
		meta["pdf_verification_status"] = rec.PDFVerificationStatus
	}
	if rec.FullTextProvider != "" && len(rec.PDFBytes) > 0 && rec.PDFVerificationStatus == PDFVerifyStatusVerified {
		meta["full_text_provider"] = rec.FullTextProvider
	}

	if len(rec.PDFBytes) > 0 && rec.PDFVerificationStatus == PDFVerifyStatusVerified {
		return types.FetchedItem{
			ExternalID:  rec.ExternalID,
			Title:       rec.Title,
			Content:     rec.PDFBytes,
			ContentType: "application/pdf",
			FileName:    sanitizeFileName(rec.ExternalID) + ".pdf",
			URL:         rec.PDFURL,
			UpdatedAt:   rec.UpdatedAt,
			Metadata:    meta,
		}
	}

	var md strings.Builder
	fmt.Fprintf(&md, "# %s\n\n", rec.Title)
	if len(rec.Authors) > 0 {
		fmt.Fprintf(&md, "- **Authors**: %s\n", strings.Join(rec.Authors, ", "))
	}
	if rec.Venue != "" {
		fmt.Fprintf(&md, "- **Venue**: %s\n", rec.Venue)
	}
	if rec.Year > 0 {
		fmt.Fprintf(&md, "- **Year**: %d\n", rec.Year)
	}
	if rec.DOI != "" {
		fmt.Fprintf(&md, "- **DOI**: %s\n", rec.DOI)
	}
	fmt.Fprintf(&md, "- **Access Status**: %s\n", rec.AccessStatus)
	if rec.Abstract != "" {
		fmt.Fprintf(&md, "\n## Abstract\n\n%s\n", rec.Abstract)
	}

	return types.FetchedItem{
		ExternalID:  rec.ExternalID,
		Title:       rec.Title,
		Content:     []byte(md.String()),
		ContentType: "text/markdown",
		FileName:    sanitizeFileName(rec.ExternalID) + ".md",
		URL:         rec.URL,
		UpdatedAt:   rec.UpdatedAt,
		Metadata:    meta,
	}
}

func computeItemFingerprint(rec AcademicRecord, item types.FetchedItem) string {
	h := sha256.New()
	_, _ = h.Write([]byte(rec.ExternalID))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(rec.AccessStatus))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write(item.Content)
	return hex.EncodeToString(h.Sum(nil))
}

func sanitizeFileName(extID string) string {
	r := strings.NewReplacer(":", "_", "/", "_", "\\", "_", " ", "_")
	return r.Replace(extID)
}

func parseConfig(dsCfg *types.DataSourceConfig) (Config, error) {
	cfg := Config{
		Platforms:       []string{PlatformOpenAlex, PlatformCrossRef},
		MaxResults:      25,
		EndpointBaseURL: make(map[string]string),
	}
	if dsCfg == nil || len(dsCfg.Settings) == 0 {
		return cfg, nil
	}
	raw, err := json.Marshal(dsCfg.Settings)
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, err
	}
	if len(cfg.Platforms) == 0 {
		cfg.Platforms = []string{PlatformOpenAlex, PlatformCrossRef}
	}
	if cfg.MaxResults <= 0 {
		cfg.MaxResults = 25
	}
	if cfg.EndpointBaseURL == nil {
		cfg.EndpointBaseURL = make(map[string]string)
	}
	return cfg, nil
}

func decodeCursor(c *types.SyncCursor) academicCursorState {
	state := academicCursorState{
		SeenFingerprints: make(map[string]string),
		AliasIndex:       make(map[string]string),
	}
	if c == nil || len(c.ConnectorCursor) == 0 {
		return state
	}
	raw, err := json.Marshal(c.ConnectorCursor)
	if err != nil {
		return state
	}
	_ = json.Unmarshal(raw, &state)
	if state.SeenFingerprints == nil {
		state.SeenFingerprints = make(map[string]string)
	}
	if state.AliasIndex == nil {
		state.AliasIndex = make(map[string]string)
	}
	return state
}

func encodeCursor(state academicCursorState) *types.SyncCursor {
	m := make(map[string]interface{})
	raw, err := json.Marshal(state)
	if err == nil {
		_ = json.Unmarshal(raw, &m)
	}
	return &types.SyncCursor{
		LastSyncTime:    state.LastSyncTime,
		ConnectorCursor: m,
	}
}
