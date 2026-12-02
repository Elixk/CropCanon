// SPDX-License-Identifier: MIT
package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/cropcanon/bookdistill"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	// MaxBookDistillUploadBytes bounds binary e-book / scanned PDF uploads and KB reads at 64 MiB.
	MaxBookDistillUploadBytes = 64 << 20

	bookPagesDocReaderType     = "cropcanon-book-pages"
	bookPDFPageDocReaderType   = "cropcanon-pdf-page"
	bookDistillMineruBatchSize = 10
	bookDistillVLMConcurrency  = 3
	bookDistillVLMPageTimeout  = 60 * time.Second
	bookDistillMaxSinglePDF    = 32 << 20

	bookDistillVLMPrompt = "Transcribe all legible text, tables (in Markdown), formulas, and figure captions on this scanned monograph page faithfully in reading order. Preserve exact numbers, units, cultivar names, and gene symbols. Do not invent illegible text."
)

var (
	// ErrBookDistillValidation indicates an invalid request, unsupported format, or missing explicit backend config.
	ErrBookDistillValidation = errors.New("bookdistill ingest validation error")
	// ErrBookDistillTooLarge indicates the uploaded or stored book exceeds MaxBookDistillUploadBytes.
	ErrBookDistillTooLarge = errors.New("bookdistill file exceeds 64 MiB limit")
	// ErrBookDistillNotFound indicates the requested knowledge entry was not found for the caller's tenant.
	ErrBookDistillNotFound = errors.New("bookdistill knowledge not found")
	// ErrBookDistillTenantForbidden indicates cross-tenant access was denied.
	ErrBookDistillTenantForbidden = errors.New("bookdistill tenant forbidden")
)

// BookDistillIngestOptions configures multi-format book extraction and OCR escalation.
type BookDistillIngestOptions struct {
	OCRMode                string
	StartPage              int
	MaxPages               int
	SourceFormat           string
	ResumeCheckpoint       *bookdistill.CheckpointState
	ResumeCheckpointLookup func(fileName string) (*bookdistill.CheckpointState, error)
}

// BookDistillIngestedPages holds extracted, OCR-escalated monograph pages ready for Distiller.
type BookDistillIngestedPages struct {
	Pages               []string
	PageNumbers         []int
	TotalPages          int
	SourceFormat        string
	OCRMode             string
	SourceSHA256        string
	FileName            string
	Stats               *bookdistill.PageRoutingStats
	AlreadyCompleted    bool
	CompletedCheckpoint *bookdistill.CheckpointState
}

// BookDistillIngestor orchestrates multi-format e-book pagination and three-tier Speed × Quality OCR:
// Tier 0 (fast native inspection) -> Tier 1 (local Baidu RapidOCR) -> Tier 2 (MinerU / PaddleOCR-VL / Tenant VLM).
type BookDistillIngestor struct {
	knowledgeService interfaces.KnowledgeService
	modelService     interfaces.ModelService
	tenantService    interfaces.TenantService
	docReader        interfaces.DocReader
	readerFactory    func(engine string, overrides map[string]string) interfaces.DocReader
}

// NewBookDistillIngestor creates a BookDistillIngestor backed by KnowledgeService, ModelService, TenantService, and DocReader.
func NewBookDistillIngestor(
	knowledgeService interfaces.KnowledgeService,
	modelService interfaces.ModelService,
	tenantService interfaces.TenantService,
	docReader interfaces.DocReader,
) *BookDistillIngestor {
	return &BookDistillIngestor{
		knowledgeService: knowledgeService,
		modelService:     modelService,
		tenantService:    tenantService,
		docReader:        docReader,
		readerFactory:    defaultBookDistillReaderFactory,
	}
}

func defaultBookDistillReaderFactory(engine string, overrides map[string]string) interfaces.DocReader {
	switch engine {
	case docparser.MinerUEngineName:
		return docparser.NewMinerUReader(overrides)
	case docparser.MinerUCloudEngineName:
		return docparser.NewMinerUCloudReader(overrides)
	case docparser.PaddleOCRVLEngineName:
		return docparser.NewPaddleOCRVLReader(overrides)
	case docparser.PaddleOCRVLCloudEngineName:
		return docparser.NewPaddleOCRVLCloudReader(overrides)
	default:
		return nil
	}
}

type docReaderBookPage struct {
	PageNumber            int     `json:"page_number"`
	Text                  string  `json:"text"`
	Route                 string  `json:"route"`
	Confidence            float64 `json:"confidence"`
	NeedsHostedEscalation bool    `json:"needs_hosted_escalation"`
	ImageKey              string  `json:"image_key"`
}

type docReaderBookPagesPayload struct {
	SourceFormat    string              `json:"source_format"`
	TotalPages      int                 `json:"total_pages"`
	StartPage       int                 `json:"start_page"`
	EndPage         int                 `json:"end_page"`
	InspectorEngine string              `json:"inspector_engine"`
	OCREngine       string              `json:"ocr_engine"`
	Pages           []docReaderBookPage `json:"pages"`
	Stats           struct {
		NativeTextPages int   `json:"native_text_pages"`
		LocalOCRPages   int   `json:"local_ocr_pages"`
		EscalatedPages  int   `json:"escalated_pages"`
		EmptyPages      int   `json:"empty_pages"`
		ElapsedMs       int64 `json:"elapsed_ms"`
	} `json:"stats"`
}

// ExtractPagesFromKnowledge reads an authorized tenant's original file via KnowledgeService
// and runs multi-format pagination + three-tier OCR orchestration.
func (s *BookDistillIngestor) ExtractPagesFromKnowledge(
	ctx context.Context,
	knowledgeID string,
	opts BookDistillIngestOptions,
) (*BookDistillIngestedPages, error) {
	if s == nil || s.knowledgeService == nil {
		return nil, fmt.Errorf("bookdistill knowledge service is unavailable")
	}
	cleanID := strings.TrimSpace(knowledgeID)
	if cleanID == "" {
		return nil, fmt.Errorf("%w: knowledge_id cannot be empty", ErrBookDistillValidation)
	}
	if _, ok := types.TenantIDFromContext(ctx); !ok {
		return nil, fmt.Errorf("%w: tenant context is required", ErrBookDistillTenantForbidden)
	}

	rc, fileName, err := s.knowledgeService.GetKnowledgeFile(ctx, cleanID)
	if err != nil {
		msg := strings.ToLower(err.Error())
		switch {
		case strings.Contains(msg, "tenant id does not match") || strings.Contains(msg, "forbidden"):
			return nil, fmt.Errorf("%w: %v", ErrBookDistillTenantForbidden, err)
		case strings.Contains(msg, "not found"):
			return nil, fmt.Errorf("%w: %v", ErrBookDistillNotFound, err)
		default:
			return nil, fmt.Errorf("failed reading knowledge file %s: %w", cleanID, err)
		}
	}
	if rc == nil {
		return nil, fmt.Errorf("%w: knowledge file %s has no readable stream", ErrBookDistillNotFound, cleanID)
	}
	defer rc.Close()

	data, err := io.ReadAll(io.LimitReader(rc, MaxBookDistillUploadBytes+1))
	if err != nil {
		return nil, fmt.Errorf("failed reading knowledge file bytes: %w", err)
	}
	if len(data) > MaxBookDistillUploadBytes {
		return nil, fmt.Errorf("%w: knowledge file exceeds 64 MiB limit", ErrBookDistillTooLarge)
	}
	if strings.TrimSpace(fileName) == "" {
		fileName = cleanID + ".md"
	}
	if opts.StartPage <= 0 && opts.ResumeCheckpoint == nil && opts.ResumeCheckpointLookup != nil {
		cp, cpErr := opts.ResumeCheckpointLookup(fileName)
		if cpErr != nil {
			return nil, cpErr
		}
		opts.ResumeCheckpoint = cp
	}
	return s.ExtractPagesFromBytes(ctx, fileName, data, opts)
}

// ExtractPagesFromBytes validates file format & size, dispatches pagination + Tier-0/Tier-1
// extraction via docreader, and selectively escalates difficult pages to MinerU, PaddleOCR-VL, or Tenant VLM.
func (s *BookDistillIngestor) ExtractPagesFromBytes(
	ctx context.Context,
	fileName string,
	data []byte,
	opts BookDistillIngestOptions,
) (*BookDistillIngestedPages, error) {
	if s == nil {
		return nil, fmt.Errorf("bookdistill ingestor is unavailable")
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: book file cannot be empty", ErrBookDistillValidation)
	}
	if len(data) > MaxBookDistillUploadBytes {
		return nil, fmt.Errorf("%w: book file size %d exceeds 64 MiB limit", ErrBookDistillTooLarge, len(data))
	}
	if opts.StartPage < 0 {
		return nil, fmt.Errorf("%w: start_page must be >= 1", ErrBookDistillValidation)
	}
	if opts.MaxPages < 0 {
		return nil, fmt.Errorf("%w: max_pages must be >= 0", ErrBookDistillValidation)
	}

	ocrMode, err := bookdistill.NormalizeOCRMode(opts.OCRMode)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBookDistillValidation, err)
	}

	sourceFormat, err := detectAndValidateBookFormat(fileName, opts.SourceFormat, data)
	if err != nil {
		return nil, err
	}

	overrides := s.resolveParserOverrides(ctx)
	if ocrMode == bookdistill.OCRModeMinerU && sourceFormat == "pdf" && !hasMinerUConfigured(overrides) {
		return nil, fmt.Errorf("%w: ocr_mode=mineru requires mineru_api_key or mineru_endpoint (configure tenant parser settings or MINERU_API_KEY, or use ocr_mode=auto)", ErrBookDistillValidation)
	}

	started := time.Now()
	fileSHA256 := bookdistill.ComputeBytesSHA256(data)

	startPage := opts.StartPage
	if cp := opts.ResumeCheckpoint; cp != nil && startPage <= 0 {
		expectedSHA := bookdistill.ComputeSourceSHA256(fileSHA256, ocrMode)
		if cp.ContentSHA256 != expectedSHA {
			return nil, fmt.Errorf("%w (checkpoint=%s, current=%s)", bookdistill.ErrSHA256Mismatch, cp.ContentSHA256, expectedSHA)
		}
		if cp.TotalPages > 0 && cp.LastCompletedPage >= cp.TotalPages {
			return &BookDistillIngestedPages{
				TotalPages:          cp.TotalPages,
				SourceFormat:        sourceFormat,
				OCRMode:             ocrMode,
				SourceSHA256:        fileSHA256,
				FileName:            fileName,
				Stats:               cp.PageRoutingStats,
				AlreadyCompleted:    true,
				CompletedCheckpoint: cp,
			}, nil
		}
		if cp.LastCompletedPage > 0 {
			startPage = cp.LastCompletedPage + 1
		}
	}
	if startPage <= 0 {
		startPage = 1
	}

	if s.docReader == nil {
		return nil, fmt.Errorf("docreader service is unavailable")
	}

	returnImagesFor := resolveReturnImagesFor(ocrMode, overrides)
	reqOverrides := map[string]string{
		"source_format":     sourceFormat,
		"ocr_mode":          ocrMode,
		"start_page":        strconv.Itoa(startPage),
		"max_pages":         strconv.Itoa(opts.MaxPages),
		"return_images_for": returnImagesFor,
		"return_pdf_subset": "false",
	}

	stepAResult, err := s.docReader.Read(ctx, &types.ReadRequest{
		FileName:              sanitizeBookUploadFileName(fileName, sourceFormat),
		FileType:              bookPagesDocReaderType,
		FileContent:           data,
		ParserEngineOverrides: reqOverrides,
	})
	if err != nil {
		return nil, fmt.Errorf("docreader book extraction failed: %w", err)
	}
	if stepAResult == nil {
		return nil, fmt.Errorf("docreader returned nil result")
	}
	if strings.TrimSpace(stepAResult.Error) != "" {
		if strings.Contains(stepAResult.Error, "ERR_CNKI_CAJ_UNSUPPORTED") ||
			strings.Contains(strings.ToLower(stepAResult.Error), "unsupported") ||
			strings.Contains(strings.ToLower(stepAResult.Error), "start_page") {
			return nil, fmt.Errorf("%w: %s", ErrBookDistillValidation, stepAResult.Error)
		}
		return nil, fmt.Errorf("docreader book extraction error: %s", stepAResult.Error)
	}

	var parsed docReaderBookPagesPayload
	if err := json.Unmarshal([]byte(stepAResult.MarkdownContent), &parsed); err != nil {
		return nil, fmt.Errorf("invalid docreader book-pages payload: %w", err)
	}
	if parsed.SourceFormat != "" {
		sourceFormat = strings.ToLower(strings.TrimSpace(parsed.SourceFormat))
	}
	if parsed.TotalPages == 0 || len(parsed.Pages) == 0 {
		if parsed.TotalPages > 0 && startPage > parsed.TotalPages {
			return nil, fmt.Errorf("%w: start_page %d exceeds total_pages %d", ErrBookDistillValidation, startPage, parsed.TotalPages)
		}
		return nil, fmt.Errorf("%w: document produced no readable pages", ErrBookDistillValidation)
	}

	stats := &bookdistill.PageRoutingStats{
		SourceFormat:    sourceFormat,
		OCRMode:         ocrMode,
		InspectorEngine: parsed.InspectorEngine,
		OCREngine:       parsed.OCREngine,
		StartPage:       parsed.StartPage,
		EndPage:         parsed.EndPage,
		NativeTextPages: parsed.Stats.NativeTextPages,
		LocalOCRPages:   parsed.Stats.LocalOCRPages,
		EmptyPages:      parsed.Stats.EmptyPages,
	}

	imagesByKey := indexImageRefs(stepAResult.ImageRefs)

	// Collect pages requiring Tier-2 hosted OCR / VLM escalation.
	var escalatedIndices []int
	for i := range parsed.Pages {
		if parsed.Pages[i].NeedsHostedEscalation {
			escalatedIndices = append(escalatedIndices, i)
		}
	}

	if len(escalatedIndices) > 0 {
		if err := s.runSelectiveEscalation(
			ctx,
			ocrMode,
			sourceFormat,
			sanitizeBookUploadFileName(fileName, sourceFormat),
			data,
			parsed.TotalPages,
			overrides,
			parsed.Pages,
			escalatedIndices,
			imagesByKey,
			stats,
		); err != nil {
			return nil, err
		}
	}

	pages := make([]string, len(parsed.Pages))
	pageNumbers := make([]int, len(parsed.Pages))
	for i, pg := range parsed.Pages {
		pages[i] = pg.Text
		pageNumbers[i] = pg.PageNumber
		if pg.NeedsHostedEscalation {
			// DocReader counted this page only in stats.escalated_pages. Now that Tier-2
			// has resolved or fallen back, account the final outcome once without double-counting.
			if strings.TrimSpace(pg.Text) != "" {
				stats.LocalOCRPages++
			} else {
				stats.EmptyPages++
			}
		}
	}

	elapsedMs := time.Since(started).Milliseconds()
	if parsed.Stats.ElapsedMs > elapsedMs {
		elapsedMs = parsed.Stats.ElapsedMs
	}
	stats.ElapsedMs = elapsedMs

	return &BookDistillIngestedPages{
		Pages:        pages,
		PageNumbers:  pageNumbers,
		TotalPages:   parsed.TotalPages,
		SourceFormat: sourceFormat,
		OCRMode:      ocrMode,
		SourceSHA256: fileSHA256,
		FileName:     fileName,
		Stats:        stats,
	}, nil
}

func (s *BookDistillIngestor) runSelectiveEscalation(
	ctx context.Context,
	ocrMode string,
	sourceFormat string,
	fileName string,
	rawData []byte,
	totalBookPages int,
	overrides map[string]string,
	pages []docReaderBookPage,
	escalatedIndices []int,
	imagesByKey map[string][]byte,
	stats *bookdistill.PageRoutingStats,
) error {
	remaining := append([]int(nil), escalatedIndices...)

	switch ocrMode {
	case bookdistill.OCRModeMinerU:
		if !hasMinerUConfigured(overrides) {
			return fmt.Errorf("%w: ocr_mode=mineru requires mineru_api_key or mineru_endpoint", ErrBookDistillValidation)
		}
		_, err := s.escalateViaMinerU(ctx, fileName, sourceFormat, rawData, totalBookPages, overrides, pages, remaining, stats, true)
		return err

	case bookdistill.OCRModePaddleOCR:
		if !hasPaddleOCRVLConfigured(overrides) {
			// Local Baidu RapidOCR already populated Tier-1 text when PaddleOCR-VL is unconfigured.
			return nil
		}
		_, err := s.escalateViaPaddleOCRVL(ctx, fileName, sourceFormat, rawData, totalBookPages, overrides, pages, remaining, imagesByKey, stats, true)
		return err

	case bookdistill.OCRModeVision:
		_, err := s.escalateViaTenantVLM(ctx, fileName, sourceFormat, rawData, pages, remaining, imagesByKey, stats, true)
		return err

	case bookdistill.OCRModeAuto:
		var err error
		if hasMinerUConfigured(overrides) && sourceFormat == "pdf" && len(remaining) > 0 {
			remaining, err = s.escalateViaMinerU(ctx, fileName, sourceFormat, rawData, totalBookPages, overrides, pages, remaining, stats, false)
			if err != nil {
				logger.Warnf(ctx, "[BookDistillIngest] MinerU auto escalation failed, trying next fallback: %v", err)
			}
		}
		if len(remaining) > 0 && hasPaddleOCRVLConfigured(overrides) {
			remaining, err = s.escalateViaPaddleOCRVL(ctx, fileName, sourceFormat, rawData, totalBookPages, overrides, pages, remaining, imagesByKey, stats, false)
			if err != nil {
				logger.Warnf(ctx, "[BookDistillIngest] PaddleOCR-VL auto escalation failed, trying next fallback: %v", err)
			}
		}
		if len(remaining) > 0 && s.modelService != nil {
			remaining, err = s.escalateViaTenantVLM(ctx, fileName, sourceFormat, rawData, pages, remaining, imagesByKey, stats, false)
			if err != nil {
				logger.Warnf(ctx, "[BookDistillIngest] VLM auto escalation failed, falling back to Tier-1 RapidOCR: %v", err)
			}
		}
		// Any remaining pages in auto mode retain their Tier-1 RapidOCR fallback text cleanly.
		return nil

	default:
		return nil
	}
}

func (s *BookDistillIngestor) escalateViaMinerU(
	ctx context.Context,
	fileName string,
	sourceFormat string,
	rawData []byte,
	totalBookPages int,
	overrides map[string]string,
	pages []docReaderBookPage,
	targetIndices []int,
	stats *bookdistill.PageRoutingStats,
	strict bool,
) ([]int, error) {
	if len(targetIndices) == 0 {
		return nil, nil
	}
	reader, err := s.newMinerUReader(overrides)
	if err != nil {
		if strict {
			return targetIndices, err
		}
		return targetIndices, err
	}

	var unresolved []int
	for start := 0; start < len(targetIndices); start += bookDistillMineruBatchSize {
		if err := ctx.Err(); err != nil {
			return targetIndices[start:], err
		}
		end := start + bookDistillMineruBatchSize
		if end > len(targetIndices) {
			end = len(targetIndices)
		}
		batch := targetIndices[start:end]

		var pdfBytes []byte
		if sourceFormat == "pdf" && totalBookPages > 0 && len(batch) == totalBookPages && totalBookPages <= 20 {
			pdfBytes = rawData
		} else {
			pageNums := make([]int, len(batch))
			for i, idx := range batch {
				pageNums[i] = pages[idx].PageNumber
			}
			subsetBytes, subErr := s.fetchPDFSubset(ctx, fileName, rawData, pageNums)
			if subErr != nil {
				if strict {
					return targetIndices[start:], fmt.Errorf("MinerU subset PDF generation failed: %w", subErr)
				}
				unresolved = append(unresolved, batch...)
				continue
			}
			pdfBytes = subsetBytes
		}

		batchName := fmt.Sprintf("%s-pages-%d-%d.pdf", strings.TrimSuffix(filepath.Base(fileName), filepath.Ext(fileName)), pages[batch[0]].PageNumber, pages[batch[len(batch)-1]].PageNumber)
		res, readErr := reader.Read(ctx, &types.ReadRequest{
			FileName:              batchName,
			FileType:              "pdf",
			FileContent:           pdfBytes,
			ParserEngineOverrides: withBookMinerUOverrides(overrides),
		})
		if readErr != nil || res == nil || strings.TrimSpace(res.Error) != "" || strings.TrimSpace(res.MarkdownContent) == "" {
			detail := readErr
			if detail == nil && res != nil && res.Error != "" {
				detail = errors.New(res.Error)
			}
			if detail == nil {
				detail = errors.New("MinerU returned empty markdown")
			}
			if strict {
				return targetIndices[start:], fmt.Errorf("MinerU escalation failed: %w", detail)
			}
			logger.Warnf(ctx, "[BookDistillIngest] MinerU batch failed (%v); preserving fallback", detail)
			unresolved = append(unresolved, batch...)
			continue
		}

		splitTexts := splitResultMarkdownByPages(res, len(batch))
		for i, pageIdx := range batch {
			txt := ""
			if i < len(splitTexts) {
				txt = strings.TrimSpace(splitTexts[i])
			}
			if txt == "" {
				unresolved = append(unresolved, pageIdx)
				continue
			}
			pages[pageIdx].Text = txt
			pages[pageIdx].NeedsHostedEscalation = false
			stats.MinerUPages++
		}
	}
	return unresolved, nil
}

func (s *BookDistillIngestor) escalateViaPaddleOCRVL(
	ctx context.Context,
	fileName string,
	sourceFormat string,
	rawData []byte,
	totalBookPages int,
	overrides map[string]string,
	pages []docReaderBookPage,
	targetIndices []int,
	imagesByKey map[string][]byte,
	stats *bookdistill.PageRoutingStats,
	strict bool,
) ([]int, error) {
	if len(targetIndices) == 0 {
		return nil, nil
	}
	reader, err := s.newPaddleOCRVLReader(overrides)
	if err != nil {
		return targetIndices, err
	}

	// Prefer 1-to-1 per-page JPEG images when attached for exact page alignment.
	var needPDFSubset []int
	var withImage []int
	for _, idx := range targetIndices {
		if img := lookupPageImage(pages[idx], imagesByKey); len(img) > 0 {
			withImage = append(withImage, idx)
		} else {
			needPDFSubset = append(needPDFSubset, idx)
		}
	}

	var unresolved []int
	if len(withImage) > 0 {
		type pageOutcome struct {
			text string
			err  error
		}
		outcomes := make([]pageOutcome, len(withImage))
		var wg sync.WaitGroup
		sem := make(chan struct{}, bookDistillVLMConcurrency)

		for pos, pageIdx := range withImage {
			if ctx.Err() != nil {
				return targetIndices, ctx.Err()
			}
			imgBytes := lookupPageImage(pages[pageIdx], imagesByKey)
			wg.Add(1)
			go func(pos, pageIdx int, imgBytes []byte) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					outcomes[pos] = pageOutcome{err: ctx.Err()}
					return
				}
				defer func() { <-sem }()

				res, readErr := reader.Read(ctx, &types.ReadRequest{
					FileName:              fmt.Sprintf("book_page_%d.jpg", pages[pageIdx].PageNumber),
					FileType:              "jpg",
					FileContent:           imgBytes,
					ParserEngineOverrides: overrides,
				})
				if readErr != nil {
					outcomes[pos] = pageOutcome{err: readErr}
					return
				}
				if res == nil || strings.TrimSpace(res.Error) != "" {
					errMsg := "empty PaddleOCR-VL response"
					if res != nil && strings.TrimSpace(res.Error) != "" {
						errMsg = res.Error
					}
					outcomes[pos] = pageOutcome{err: errors.New(errMsg)}
					return
				}
				outcomes[pos] = pageOutcome{text: strings.TrimSpace(res.MarkdownContent)}
			}(pos, pageIdx, imgBytes)
		}
		wg.Wait()

		for pos, pageIdx := range withImage {
			out := outcomes[pos]
			if out.err != nil {
				if strict {
					return targetIndices, fmt.Errorf("PaddleOCR-VL page %d failed: %w", pages[pageIdx].PageNumber, out.err)
				}
				logger.Warnf(ctx, "[BookDistillIngest] PaddleOCR-VL page %d failed: %v", pages[pageIdx].PageNumber, out.err)
				unresolved = append(unresolved, pageIdx)
				continue
			}
			if out.text == "" {
				unresolved = append(unresolved, pageIdx)
				continue
			}
			pages[pageIdx].Text = out.text
			pages[pageIdx].NeedsHostedEscalation = false
			stats.PaddleVLPages++
		}
	}

	if len(needPDFSubset) > 0 && sourceFormat == "pdf" {
		for start := 0; start < len(needPDFSubset); start += bookDistillMineruBatchSize {
			if ctx.Err() != nil {
				return targetIndices, ctx.Err()
			}
			end := start + bookDistillMineruBatchSize
			if end > len(needPDFSubset) {
				end = len(needPDFSubset)
			}
			batch := needPDFSubset[start:end]

			var pdfBytes []byte
			if totalBookPages > 0 && len(batch) == totalBookPages && totalBookPages <= 20 {
				pdfBytes = rawData
			} else {
				pageNums := make([]int, len(batch))
				for i, idx := range batch {
					pageNums[i] = pages[idx].PageNumber
				}
				subBytes, subErr := s.fetchPDFSubset(ctx, fileName, rawData, pageNums)
				if subErr != nil {
					if strict {
						return targetIndices, fmt.Errorf("PaddleOCR-VL subset PDF failed: %w", subErr)
					}
					unresolved = append(unresolved, batch...)
					continue
				}
				pdfBytes = subBytes
			}

			res, readErr := reader.Read(ctx, &types.ReadRequest{
				FileName:              "subset.pdf",
				FileType:              "pdf",
				FileContent:           pdfBytes,
				ParserEngineOverrides: overrides,
			})
			if readErr != nil || res == nil || strings.TrimSpace(res.Error) != "" || strings.TrimSpace(res.MarkdownContent) == "" {
				detail := readErr
				if detail == nil && res != nil && res.Error != "" {
					detail = errors.New(res.Error)
				}
				if detail == nil {
					detail = errors.New("PaddleOCR-VL returned empty markdown")
				}
				if strict {
					return targetIndices, fmt.Errorf("PaddleOCR-VL escalation failed: %w", detail)
				}
				unresolved = append(unresolved, batch...)
				continue
			}
			splitTexts := splitResultMarkdownByPages(res, len(batch))
			for i, pageIdx := range batch {
				txt := ""
				if i < len(splitTexts) {
					txt = strings.TrimSpace(splitTexts[i])
				}
				if txt == "" {
					unresolved = append(unresolved, pageIdx)
					continue
				}
				pages[pageIdx].Text = txt
				pages[pageIdx].NeedsHostedEscalation = false
				stats.PaddleVLPages++
			}
		}
	} else if len(needPDFSubset) > 0 {
		unresolved = append(unresolved, needPDFSubset...)
	}

	return unresolved, nil
}

func (s *BookDistillIngestor) escalateViaTenantVLM(
	ctx context.Context,
	fileName string,
	sourceFormat string,
	rawData []byte,
	pages []docReaderBookPage,
	targetIndices []int,
	imagesByKey map[string][]byte,
	stats *bookdistill.PageRoutingStats,
	strict bool,
) ([]int, error) {
	if len(targetIndices) == 0 {
		return nil, nil
	}
	vlmModel, err := s.resolveVLMModel(ctx)
	if err != nil {
		if strict {
			return targetIndices, fmt.Errorf("%w: ocr_mode=vision failed to resolve tenant VLM: %v", ErrBookDistillValidation, err)
		}
		return targetIndices, err
	}

	// Ensure every target page has its 150 DPI JPEG image (fetches on-demand if docreader capped at 24 images).
	pageImages := make([][]byte, len(targetIndices))
	for pos, pageIdx := range targetIndices {
		img := lookupPageImage(pages[pageIdx], imagesByKey)
		if len(img) == 0 && sourceFormat == "pdf" && len(rawData) <= bookDistillMaxSinglePDF && s.docReader != nil {
			fetched, fetchErr := s.fetchSinglePDFPageJPEG(ctx, fileName, rawData, pages[pageIdx].PageNumber)
			if fetchErr == nil && len(fetched) > 0 {
				img = fetched
			}
		}
		pageImages[pos] = img
	}

	type vlmOutcome struct {
		text string
		err  error
	}
	outcomes := make([]vlmOutcome, len(targetIndices))
	var wg sync.WaitGroup
	sem := make(chan struct{}, bookDistillVLMConcurrency)

	for pos, pageIdx := range targetIndices {
		imgBytes := pageImages[pos]
		if len(imgBytes) == 0 {
			if strict {
				return targetIndices, fmt.Errorf("VLM escalation missing page image for page %d", pages[pageIdx].PageNumber)
			}
			outcomes[pos] = vlmOutcome{err: fmt.Errorf("missing page image for page %d", pages[pageIdx].PageNumber)}
			continue
		}
		if ctx.Err() != nil {
			return targetIndices, ctx.Err()
		}

		wg.Add(1)
		go func(pos, pageIdx int, imgBytes []byte) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				outcomes[pos] = vlmOutcome{err: ctx.Err()}
				return
			}
			defer func() { <-sem }()

			pageCtx, cancel := context.WithTimeout(ctx, bookDistillVLMPageTimeout)
			defer cancel()

			thinking := false
			text, predErr := vlmModel.PredictWithOptions(
				pageCtx,
				[][]byte{imgBytes},
				bookDistillVLMPrompt,
				&vlm.PredictOptions{Thinking: &thinking},
			)
			if predErr != nil {
				outcomes[pos] = vlmOutcome{err: predErr}
				return
			}
			outcomes[pos] = vlmOutcome{text: strings.TrimSpace(text)}
		}(pos, pageIdx, imgBytes)
	}
	wg.Wait()

	var unresolved []int
	for pos, pageIdx := range targetIndices {
		out := outcomes[pos]
		if out.err != nil {
			if strict {
				return targetIndices, fmt.Errorf("VLM transcription failed on page %d: %w", pages[pageIdx].PageNumber, out.err)
			}
			logger.Warnf(ctx, "[BookDistillIngest] VLM fallback failed on page %d: %v", pages[pageIdx].PageNumber, out.err)
			unresolved = append(unresolved, pageIdx)
			continue
		}
		if out.text == "" {
			unresolved = append(unresolved, pageIdx)
			continue
		}
		pages[pageIdx].Text = out.text
		pages[pageIdx].NeedsHostedEscalation = false
		stats.VLMPages++
	}
	return unresolved, nil
}

func (s *BookDistillIngestor) resolveVLMModel(ctx context.Context) (vlm.VLM, error) {
	if s.modelService == nil {
		return nil, errors.New("model service is unavailable")
	}
	models, err := s.modelService.ListModels(ctx)
	if err != nil {
		return nil, fmt.Errorf("list tenant models: %w", err)
	}
	var picked *types.Model
	if tenant, ok := types.TenantInfoFromContext(ctx); ok && tenant != nil && tenant.DefaultSettings != nil {
		preferredID := strings.TrimSpace(tenant.DefaultSettings.VLMModelID)
		if preferredID != "" {
			for _, m := range models {
				if m != nil && m.ID == preferredID && m.Status == types.ModelStatusActive && m.SupportsType(types.ModelTypeVLLM) {
					picked = m
					break
				}
			}
		}
	}
	if picked == nil {
		picked = types.PickDefaultModel(models, types.ModelTypeVLLM)
	}
	if picked == nil {
		return nil, errors.New("no active VLM or vision-capable chat model configured for this tenant")
	}
	vlmClient, err := s.modelService.GetVLMModel(ctx, picked.ID)
	if err != nil {
		return nil, fmt.Errorf("get VLM model %s: %w", picked.ID, err)
	}
	if vlmClient == nil {
		return nil, fmt.Errorf("VLM model %s returned nil", picked.ID)
	}
	return vlmClient, nil
}

func (s *BookDistillIngestor) fetchPDFSubset(ctx context.Context, fileName string, rawData []byte, pageNumbers []int) ([]byte, error) {
	if s.docReader == nil {
		return nil, errors.New("docreader service is unavailable")
	}
	strs := make([]string, len(pageNumbers))
	for i, p := range pageNumbers {
		strs[i] = strconv.Itoa(p)
	}
	res, err := s.docReader.Read(ctx, &types.ReadRequest{
		FileName:    fileName,
		FileType:    bookPagesDocReaderType,
		FileContent: rawData,
		ParserEngineOverrides: map[string]string{
			"source_format":     "pdf",
			"ocr_mode":          bookdistill.OCRModeOff,
			"start_page":        strs[0],
			"max_pages":         strconv.Itoa(len(pageNumbers)),
			"return_images_for": "none",
			"return_pdf_subset": "true",
			"subset_pages":      strings.Join(strs, ","),
		},
	})
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, errors.New("docreader returned nil subset response")
	}
	if strings.TrimSpace(res.Error) != "" {
		return nil, errors.New(res.Error)
	}
	for _, ref := range res.ImageRefs {
		if (ref.OriginalRef == "subset.pdf" || ref.Filename == "subset.pdf") && len(ref.ImageData) > 0 {
			return ref.ImageData, nil
		}
	}
	return nil, errors.New("docreader did not attach subset.pdf")
}

func (s *BookDistillIngestor) fetchSinglePDFPageJPEG(ctx context.Context, fileName string, rawData []byte, pageNum int) ([]byte, error) {
	if s.docReader == nil || pageNum <= 0 {
		return nil, errors.New("docreader unavailable for single-page render")
	}
	res, err := s.docReader.Read(ctx, &types.ReadRequest{
		FileName:    fileName,
		FileType:    bookPDFPageDocReaderType,
		FileContent: rawData,
		ParserEngineOverrides: map[string]string{
			"page": strconv.Itoa(pageNum),
		},
	})
	if err != nil || res == nil || res.Error != "" || len(res.ImageRefs) == 0 {
		return nil, errors.New("single-page JPEG render failed")
	}
	return res.ImageRefs[0].ImageData, nil
}

func (s *BookDistillIngestor) newMinerUReader(overrides map[string]string) (interfaces.DocReader, error) {
	factory := s.readerFactory
	if factory == nil {
		factory = defaultBookDistillReaderFactory
	}
	merged := withBookMinerUOverrides(overrides)
	if strings.TrimSpace(merged["mineru_endpoint"]) != "" {
		r := factory(docparser.MinerUEngineName, merged)
		if r == nil {
			return nil, errors.New("failed creating self-hosted MinerU reader")
		}
		return r, nil
	}
	if strings.TrimSpace(merged["mineru_api_key"]) != "" {
		r := factory(docparser.MinerUCloudEngineName, merged)
		if r == nil {
			return nil, errors.New("failed creating MinerU Cloud reader")
		}
		return r, nil
	}
	return nil, errors.New("MinerU is not configured")
}

func (s *BookDistillIngestor) newPaddleOCRVLReader(overrides map[string]string) (interfaces.DocReader, error) {
	factory := s.readerFactory
	if factory == nil {
		factory = defaultBookDistillReaderFactory
	}
	if strings.TrimSpace(overrides["paddleocr_vl_endpoint"]) != "" {
		r := factory(docparser.PaddleOCRVLEngineName, overrides)
		if r == nil {
			return nil, errors.New("failed creating self-hosted PaddleOCR-VL reader")
		}
		return r, nil
	}
	if strings.TrimSpace(overrides["paddleocr_vl_cloud_token"]) != "" {
		r := factory(docparser.PaddleOCRVLCloudEngineName, overrides)
		if r == nil {
			return nil, errors.New("failed creating PaddleOCR-VL Cloud reader")
		}
		return r, nil
	}
	return nil, errors.New("PaddleOCR-VL is not configured")
}

func (s *BookDistillIngestor) resolveParserOverrides(ctx context.Context) map[string]string {
	overrides := make(map[string]string)
	var tenant *types.Tenant
	if v := ctx.Value(types.TenantInfoContextKey); v != nil {
		if t, ok := v.(*types.Tenant); ok && t != nil {
			tenant = t
		}
	}
	if tenant == nil && s.tenantService != nil {
		if tid, ok := types.TenantIDFromContext(ctx); ok && tid > 0 {
			if t, err := s.tenantService.GetTenantByID(ctx, tid); err == nil && t != nil {
				tenant = t
			}
		}
	}
	if tenant != nil && tenant.ParserEngineConfig != nil {
		for k, v := range tenant.ParserEngineConfig.ToOverridesMap() {
			overrides[k] = v
		}
	}

	// Only backfill engine env defaults when the tenant configured neither cloud credentials
	// nor an explicit endpoint for that engine; never let env endpoints shadow tenant keys.
	backfillEngineEnvIfUnconfigured(
		overrides,
		"mineru_api_key", []string{"CROPCANON_MINERU_API_KEY", "MINERU_API_KEY"},
		"mineru_endpoint", []string{"CROPCANON_MINERU_ENDPOINT", "MINERU_ENDPOINT", "CROPCANON_MINERU_URL"},
	)
	backfillEngineEnvIfUnconfigured(
		overrides,
		"paddleocr_vl_cloud_token", []string{"CROPCANON_PADDLEOCR_VL_CLOUD_TOKEN", "PADDLEOCR_VL_CLOUD_TOKEN"},
		"paddleocr_vl_endpoint", []string{"CROPCANON_PADDLEOCR_VL_ENDPOINT", "PADDLEOCR_VL_ENDPOINT"},
	)
	return overrides
}

func backfillEngineEnvIfUnconfigured(
	overrides map[string]string,
	primaryKey string,
	primaryEnvs []string,
	endpointKey string,
	endpointEnvs []string,
) {
	if strings.TrimSpace(overrides[primaryKey]) != "" || strings.TrimSpace(overrides[endpointKey]) != "" {
		return
	}
	fillEnvIfEmpty(overrides, primaryKey, primaryEnvs...)
	fillEnvIfEmpty(overrides, endpointKey, endpointEnvs...)
}

func fillEnvIfEmpty(dst map[string]string, key string, envKeys ...string) {
	if strings.TrimSpace(dst[key]) != "" {
		return
	}
	for _, envKey := range envKeys {
		if val := strings.TrimSpace(os.Getenv(envKey)); val != "" {
			dst[key] = val
			return
		}
	}
}

func hasMinerUConfigured(overrides map[string]string) bool {
	return strings.TrimSpace(overrides["mineru_api_key"]) != "" ||
		strings.TrimSpace(overrides["mineru_endpoint"]) != ""
}

func hasPaddleOCRVLConfigured(overrides map[string]string) bool {
	return strings.TrimSpace(overrides["paddleocr_vl_cloud_token"]) != "" ||
		strings.TrimSpace(overrides["paddleocr_vl_endpoint"]) != ""
}

func withBookMinerUOverrides(base map[string]string) map[string]string {
	out := make(map[string]string, len(base)+8)
	for k, v := range base {
		out[k] = v
	}
	out["mineru_cloud_enable_formula"] = "true"
	out["mineru_cloud_enable_table"] = "true"
	out["mineru_cloud_enable_ocr"] = "true"
	if strings.TrimSpace(out["mineru_cloud_language"]) == "" {
		out["mineru_cloud_language"] = "ch"
	}
	out["mineru_enable_formula"] = "true"
	out["mineru_enable_table"] = "true"
	out["mineru_parse_method"] = types.MinerUParseMethodOCR
	if strings.TrimSpace(out["mineru_language"]) == "" {
		out["mineru_language"] = "ch"
	}
	return out
}

func resolveReturnImagesFor(ocrMode string, overrides map[string]string) string {
	switch ocrMode {
	case bookdistill.OCRModeAuto:
		return "escalated"
	case bookdistill.OCRModeVision:
		return "vision_all"
	case bookdistill.OCRModePaddleOCR:
		if hasPaddleOCRVLConfigured(overrides) {
			return "escalated"
		}
		return "none"
	case bookdistill.OCRModeMinerU, bookdistill.OCRModeRapidOCR, bookdistill.OCRModeOff:
		return "none"
	default:
		return "none"
	}
}

func detectAndValidateBookFormat(fileName string, explicitFormat string, data []byte) (string, error) {
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(explicitFormat), "."))
	if ext == "" {
		ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSpace(fileName)), "."))
	}

	if magic := detectCAJMagic(data); magic != "" || ext == "caj" || ext == "kdh" || ext == "nh" || ext == "teb" {
		detected := magic
		if detected == "" {
			detected = strings.ToUpper(ext)
		}
		return "", fmt.Errorf(
			"%w: ERR_CNKI_CAJ_UNSUPPORTED: 检测到知网 %s 专用格式，请先在知网下载标准 PDF、使用 CAJViewer 另存为 PDF 或 caj2pdf 转换后再蒸馏",
			ErrBookDistillValidation,
			detected,
		)
	}

	switch ext {
	case "mobi", "azw", "azw3":
		return "", fmt.Errorf("%w: 不支持直接解析 .%s 格式电子书，请先使用 Calibre 转换为 .epub 或 .pdf 后再上传蒸馏", ErrBookDistillValidation, ext)
	case "doc":
		return "", fmt.Errorf("%w: 不支持直接解析旧版二进制 .doc 格式，请先另存为 .docx 或 .pdf 后再上传蒸馏", ErrBookDistillValidation)
	case "markdown":
		return "md", nil
	case "pdf", "epub", "docx", "md", "txt":
		return ext, nil
	case "":
		if bytes.HasPrefix(data, []byte("%PDF-")) {
			return "pdf", nil
		}
		return "", fmt.Errorf("%w: 无法识别专著文件格式，请上传 .pdf、.epub、.docx、.md 或 .txt 文件", ErrBookDistillValidation)
	default:
		return "", fmt.Errorf("%w: 不支持的专著格式 .%s（支持 .pdf、.epub、.docx、.md、.txt）", ErrBookDistillValidation, ext)
	}
}

func detectCAJMagic(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	head := data
	if len(head) > 16 {
		head = head[:16]
	}
	for _, magic := range [][]byte{[]byte("CAJ"), []byte("KDH"), []byte("NH"), []byte("TEB")} {
		if bytes.HasPrefix(head, magic) {
			return string(magic)
		}
	}
	return ""
}

func sanitizeBookUploadFileName(fileName string, sourceFormat string) string {
	base := filepath.Base(strings.TrimSpace(fileName))
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return "monograph." + sourceFormat
	}
	if filepath.Ext(base) == "" && sourceFormat != "" {
		return base + "." + sourceFormat
	}
	return base
}

func indexImageRefs(refs []types.ImageRef) map[string][]byte {
	out := make(map[string][]byte, len(refs)*2)
	for _, ref := range refs {
		if len(ref.ImageData) == 0 {
			continue
		}
		if ref.OriginalRef != "" {
			out[ref.OriginalRef] = ref.ImageData
		}
		if ref.Filename != "" {
			if _, exists := out[ref.Filename]; !exists {
				out[ref.Filename] = ref.ImageData
			}
		}
	}
	return out
}

func lookupPageImage(pg docReaderBookPage, images map[string][]byte) []byte {
	if pg.ImageKey != "" {
		if data := images[pg.ImageKey]; len(data) > 0 {
			return data
		}
	}
	fallbackKey := fmt.Sprintf("book_page_%d.jpg", pg.PageNumber)
	return images[fallbackKey]
}

var explicitPageMarkerRe = regexp.MustCompile(`(?im)^\s*(?:<!--\s*(?:Original PDF )?page[s]?\s+\d+[^>]*-->|(?:={3,}|-{3,})\s*PAGE\s+\d+[^=\-\n]*(?:={3,}|-{3,})?)\s*$`)

func stripExplicitPageMarkers(s string) string {
	return strings.TrimSpace(explicitPageMarkerRe.ReplaceAllString(s, ""))
}

// splitResultMarkdownByPages aligns a batch ReadResult's MarkdownContent back into expectedPages
// strings, preferring exact SourceBlocks page boundaries, then explicit markers, then proportional
// paragraph boundaries.
func splitResultMarkdownByPages(res *types.ReadResult, expectedPages int) []string {
	if expectedPages <= 0 || res == nil {
		return nil
	}
	md := strings.TrimSpace(strings.ReplaceAll(res.MarkdownContent, "\r\n", "\n"))
	if expectedPages == 1 {
		return []string{stripExplicitPageMarkers(md)}
	}
	if md == "" {
		return make([]string, expectedPages)
	}

	if byBlocks, ok := splitMarkdownBySourceBlocks(md, res.SourceBlocks, expectedPages); ok {
		return byBlocks
	}

	if strings.Contains(md, "\f") {
		parts := strings.Split(md, "\f")
		if len(parts) == expectedPages {
			for i := range parts {
				parts[i] = stripExplicitPageMarkers(parts[i])
			}
			return parts
		}
	}

	if explicitPageMarkerRe.MatchString(md) {
		rawParts := explicitPageMarkerRe.Split(md, -1)
		var nonEmpty []string
		for _, p := range rawParts {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				nonEmpty = append(nonEmpty, trimmed)
			}
		}
		if len(nonEmpty) == expectedPages {
			return nonEmpty
		}
	}

	cleaned := stripExplicitPageMarkers(md)
	if cleaned == "" {
		return make([]string, expectedPages)
	}
	return splitMarkdownProportionally(cleaned, expectedPages)
}

func splitMarkdownBySourceBlocks(md string, blocks []types.SourceBlock, expectedPages int) ([]string, bool) {
	if len(blocks) == 0 || expectedPages <= 1 {
		return nil, false
	}
	runes := []rune(md)
	nRunes := len(runes)
	if nRunes == 0 {
		return nil, false
	}

	pageStarts := make(map[int]int)
	for _, b := range blocks {
		p := b.Locator.Page
		if p < 1 || p > expectedPages {
			continue
		}
		start := int(b.Start)
		if start < 0 {
			start = 0
		}
		if start > nRunes {
			start = nRunes
		}
		if prev, exists := pageStarts[p]; !exists || start < prev {
			pageStarts[p] = start
		}
	}
	if len(pageStarts) < 1 {
		return nil, false
	}

	presentPages := make([]int, 0, len(pageStarts))
	for p := range pageStarts {
		presentPages = append(presentPages, p)
	}
	sort.Ints(presentPages)

	// Verify starts are non-decreasing with page order.
	prevStart := -1
	for _, p := range presentPages {
		if pageStarts[p] < prevStart {
			return nil, false
		}
		prevStart = pageStarts[p]
	}

	out := make([]string, expectedPages)
	for i, p := range presentPages {
		start := pageStarts[p]
		if i == 0 && start > 0 && p == 1 {
			start = 0
		}
		end := nRunes
		if i+1 < len(presentPages) {
			end = pageStarts[presentPages[i+1]]
		}
		if end < start {
			end = start
		}
		out[p-1] = stripExplicitPageMarkers(string(runes[start:end]))
	}
	return out, true
}

func splitMarkdownProportionally(md string, expectedPages int) []string {
	out := make([]string, expectedPages)
	paragraphs := strings.Split(md, "\n\n")
	if len(paragraphs) >= expectedPages {
		// Group contiguous paragraphs proportionally across expectedPages buckets.
		totalRunes := 0
		pRunes := make([]int, len(paragraphs))
		for i, p := range paragraphs {
			c := len([]rune(p))
			pRunes[i] = c
			totalRunes += c
		}
		pIdx := 0
		consumed := 0
		for page := 0; page < expectedPages; page++ {
			if pIdx >= len(paragraphs) {
				break
			}
			remainingPages := expectedPages - page
			remainingParas := len(paragraphs) - pIdx
			if remainingPages == 1 {
				out[page] = strings.TrimSpace(strings.Join(paragraphs[pIdx:], "\n\n"))
				break
			}
			targetCum := (totalRunes * (page + 1)) / expectedPages
			var bucket []string
			for pIdx < len(paragraphs) {
				bucket = append(bucket, paragraphs[pIdx])
				consumed += pRunes[pIdx]
				pIdx++
				remainingParas = len(paragraphs) - pIdx
				if remainingParas < remainingPages-1 {
					break
				}
				if consumed >= targetCum && remainingParas >= remainingPages-1 {
					break
				}
			}
			out[page] = strings.TrimSpace(strings.Join(bucket, "\n\n"))
		}
		return out
	}

	runes := []rune(md)
	total := len(runes)
	for i := 0; i < expectedPages; i++ {
		start := (total * i) / expectedPages
		end := (total * (i + 1)) / expectedPages
		out[i] = strings.TrimSpace(string(runes[start:end]))
	}
	return out
}
