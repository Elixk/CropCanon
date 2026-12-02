// SPDX-License-Identifier: MIT
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/cropcanon/bookdistill"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type stubBookDocReader struct {
	mu       sync.Mutex
	requests []*types.ReadRequest
	fn       func(ctx context.Context, req *types.ReadRequest) (*types.ReadResult, error)
}

func (s *stubBookDocReader) Read(ctx context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
	s.mu.Lock()
	s.requests = append(s.requests, req)
	s.mu.Unlock()
	return s.fn(ctx, req)
}

type stubBookKnowledgeService struct {
	interfaces.KnowledgeService
	files map[string]struct {
		tenantID uint64
		name     string
		data     []byte
	}
}

func (s *stubBookKnowledgeService) GetKnowledgeFile(ctx context.Context, id string) (io.ReadCloser, string, error) {
	tid, ok := types.TenantIDFromContext(ctx)
	if !ok || tid == 0 {
		return nil, "", errors.New("tenant ID does not match")
	}
	entry, exists := s.files[id]
	if !exists || entry.tenantID != tid {
		return nil, "", errors.New("knowledge not found")
	}
	return io.NopCloser(strings.NewReader(string(entry.data))), entry.name, nil
}

type stubBookModelService struct {
	interfaces.ModelService
	models []*types.Model
	vlm    vlm.VLM
	vlmErr error
}

func (s *stubBookModelService) ListModels(_ context.Context) ([]*types.Model, error) {
	return s.models, nil
}

func (s *stubBookModelService) GetVLMModel(_ context.Context, id string) (vlm.VLM, error) {
	if s.vlmErr != nil {
		return nil, s.vlmErr
	}
	return s.vlm, nil
}

type stubBookTenantService struct {
	interfaces.TenantService
	tenants map[uint64]*types.Tenant
}

func (s *stubBookTenantService) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	t, ok := s.tenants[id]
	if !ok {
		return nil, errors.New("tenant not found")
	}
	return t, nil
}

type stubBookVLM struct {
	vlm.VLM
	mu        sync.Mutex
	active    atomic.Int32
	maxActive atomic.Int32
	calls     int
	prompts   []string
	fn        func(ctx context.Context, images [][]byte, prompt string, opts *vlm.PredictOptions) (string, error)
}

func (v *stubBookVLM) Predict(ctx context.Context, imgBytes [][]byte, prompt string) (string, error) {
	return v.PredictWithOptions(ctx, imgBytes, prompt, nil)
}

func (v *stubBookVLM) PredictWithOptions(ctx context.Context, imgBytes [][]byte, prompt string, opts *vlm.PredictOptions) (string, error) {
	cur := v.active.Add(1)
	for {
		prev := v.maxActive.Load()
		if cur <= prev || v.maxActive.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer v.active.Add(-1)

	v.mu.Lock()
	v.calls++
	v.prompts = append(v.prompts, prompt)
	v.mu.Unlock()
	return v.fn(ctx, imgBytes, prompt, opts)
}

func mustMarshalBookPayload(t *testing.T, payload docReaderBookPagesPayload) string {
	t.Helper()
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	return string(raw)
}

func TestBookDistillIngestorValidationAndFormatGuards(t *testing.T) {
	ingestor := NewBookDistillIngestor(nil, nil, nil, &stubBookDocReader{})
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(5))

	// Empty file
	_, err := ingestor.ExtractPagesFromBytes(ctx, "empty.pdf", nil, BookDistillIngestOptions{})
	require.ErrorIs(t, err, ErrBookDistillValidation)

	// Oversized (>64 MiB)
	tooBig := make([]byte, MaxBookDistillUploadBytes+1)
	_, err = ingestor.ExtractPagesFromBytes(ctx, "huge.pdf", tooBig, BookDistillIngestOptions{})
	require.ErrorIs(t, err, ErrBookDistillTooLarge)

	// CNKI CAJ by extension and by disguised magic header
	_, err = ingestor.ExtractPagesFromBytes(ctx, "paper.caj", []byte("CAJ\x00data"), BookDistillIngestOptions{})
	require.ErrorIs(t, err, ErrBookDistillValidation)
	require.Contains(t, err.Error(), "ERR_CNKI_CAJ_UNSUPPORTED")

	_, err = ingestor.ExtractPagesFromBytes(ctx, "disguised.pdf", []byte("KDH\x01binary"), BookDistillIngestOptions{})
	require.ErrorIs(t, err, ErrBookDistillValidation)
	require.Contains(t, err.Error(), "ERR_CNKI_CAJ_UNSUPPORTED")

	// Legacy .mobi/.azw3/.doc conversion guidance
	for _, ext := range []string{".mobi", ".azw", ".azw3", ".doc"} {
		_, err = ingestor.ExtractPagesFromBytes(ctx, "monograph"+ext, []byte("payload"), BookDistillIngestOptions{})
		require.ErrorIs(t, err, ErrBookDistillValidation)
	}

	// Explicit ocr_mode=mineru without key or endpoint fails fast with actionable error
	_, err = ingestor.ExtractPagesFromBytes(ctx, "book.pdf", []byte("%PDF-1.4\n%%EOF"), BookDistillIngestOptions{
		OCRMode: bookdistill.OCRModeMinerU,
	})
	require.ErrorIs(t, err, ErrBookDistillValidation)
	require.Contains(t, err.Error(), "mineru_api_key")
}

func TestBookDistillIngestorAutoThreeTierWithMinerUAndFallback(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(9))
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{
		ID: 9,
		ParserEngineConfig: &types.ParserEngineConfig{
			MinerUAPIKey: "mineru-tenant-key",
		},
	})

	docReader := &stubBookDocReader{
		fn: func(_ context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
			require.Equal(t, bookPagesDocReaderType, req.FileType)
			if req.ParserEngineOverrides["return_pdf_subset"] == "true" {
				require.Equal(t, "33,35", req.ParserEngineOverrides["subset_pages"])
				return &types.ReadResult{
					MarkdownContent: "{}",
					ImageRefs: []types.ImageRef{
						{Filename: "subset.pdf", OriginalRef: "subset.pdf", MimeType: "application/octet-stream", ImageData: []byte("%PDF-subset-33-35")},
					},
				}, nil
			}
			require.Equal(t, "31", req.ParserEngineOverrides["start_page"])
			require.Equal(t, "5", req.ParserEngineOverrides["max_pages"])
			if req.ParserEngineOverrides["ocr_mode"] == bookdistill.OCRModeMinerU {
				require.Equal(t, "none", req.ParserEngineOverrides["return_images_for"])
			} else {
				require.Equal(t, "escalated", req.ParserEngineOverrides["return_images_for"])
			}

			payload := docReaderBookPagesPayload{
				SourceFormat:    "pdf",
				TotalPages:      320,
				StartPage:       31,
				EndPage:         35,
				InspectorEngine: "pdf_inspector",
				OCREngine:       "rapidocr_ppocr",
				Pages: []docReaderBookPage{
					{PageNumber: 31, Text: "Native text page 31", Route: "native_text", Confidence: 1.0},
					{PageNumber: 32, Text: "RapidOCR good page 32", Route: "local_ocr", Confidence: 0.91},
					{PageNumber: 33, Text: "Tier1 fallback p33", Route: "local_ocr_escalated", Confidence: 0.51, NeedsHostedEscalation: true, ImageKey: "book_page_33.jpg"},
					{PageNumber: 34, Text: "", Route: "empty_skipped", Confidence: 1.0},
					{PageNumber: 35, Text: "Tier1 fallback p35", Route: "local_ocr_escalated", Confidence: 0.48, NeedsHostedEscalation: true, ImageKey: "book_page_35.jpg"},
				},
			}
			payload.Stats.NativeTextPages = 1
			payload.Stats.LocalOCRPages = 1
			payload.Stats.EscalatedPages = 2
			payload.Stats.EmptyPages = 1
			payload.Stats.ElapsedMs = 310

			return &types.ReadResult{
				MarkdownContent: mustMarshalBookPayload(t, payload),
				ImageRefs: []types.ImageRef{
					{Filename: "book_page_33.jpg", OriginalRef: "book_page_33.jpg", MimeType: "image/jpeg", ImageData: []byte("jpg-33")},
					{Filename: "book_page_35.jpg", OriginalRef: "book_page_35.jpg", MimeType: "image/jpeg", ImageData: []byte("jpg-35")},
				},
			}, nil
		},
	}

	var mineruReq *types.ReadRequest
	ingestor := NewBookDistillIngestor(nil, nil, nil, docReader)
	ingestor.readerFactory = func(engine string, overrides map[string]string) interfaces.DocReader {
		require.Equal(t, docparser.MinerUCloudEngineName, engine)
		require.Equal(t, "mineru-tenant-key", overrides["mineru_api_key"])
		return stubBookReaderFunc(func(_ context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
			mineruReq = req
			require.Equal(t, []byte("%PDF-subset-33-35"), req.FileContent)
			require.Equal(t, "true", req.ParserEngineOverrides["mineru_cloud_enable_formula"])
			require.Equal(t, "true", req.ParserEngineOverrides["mineru_cloud_enable_table"])
			require.Equal(t, "true", req.ParserEngineOverrides["mineru_cloud_enable_ocr"])
			require.Equal(t, "ch", req.ParserEngineOverrides["mineru_cloud_language"])
			md := "Page 33 table $$E=mc^2$$\n\nPage 35 cultivar ROC22"
			idx2 := strings.Index(md, "Page 35")
			return &types.ReadResult{
				MarkdownContent: md,
				SourceBlocks: []types.SourceBlock{
					{Start: 0, End: idx2 - 2, Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 1}},
					{Start: idx2, End: len([]rune(md)), Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 2}},
				},
			}, nil
		})
	}

	out, err := ingestor.ExtractPagesFromBytes(ctx, "sugarcane.pdf", []byte("%PDF-1.7 full book\n%%EOF"), BookDistillIngestOptions{
		OCRMode:   bookdistill.OCRModeAuto,
		StartPage: 31,
		MaxPages:  5,
	})
	require.NoError(t, err)
	require.NotNil(t, mineruReq)
	require.Equal(t, 320, out.TotalPages)
	require.Equal(t, []int{31, 32, 33, 34, 35}, out.PageNumbers)
	require.Equal(t, "Native text page 31", out.Pages[0])
	require.Equal(t, "RapidOCR good page 32", out.Pages[1])
	require.Equal(t, "Page 33 table $$E=mc^2$$", out.Pages[2])
	require.Equal(t, "", out.Pages[3])
	require.Equal(t, "Page 35 cultivar ROC22", out.Pages[4])
	require.Equal(t, 1, out.Stats.NativeTextPages)
	require.Equal(t, 1, out.Stats.LocalOCRPages)
	require.Equal(t, 2, out.Stats.MinerUPages)
	require.Equal(t, 1, out.Stats.EmptyPages)

	// Fallback test in auto mode: when MinerU fails and no VLM exists, preserve Tier-1 RapidOCR text!
	ingestor.readerFactory = func(_ string, _ map[string]string) interfaces.DocReader {
		return stubBookReaderFunc(func(_ context.Context, _ *types.ReadRequest) (*types.ReadResult, error) {
			return nil, errors.New("mineru upstream 503")
		})
	}
	outFallback, err := ingestor.ExtractPagesFromBytes(ctx, "sugarcane.pdf", []byte("%PDF-1.7 full book\n%%EOF"), BookDistillIngestOptions{
		OCRMode:   bookdistill.OCRModeAuto,
		StartPage: 31,
		MaxPages:  5,
	})
	require.NoError(t, err)
	require.Equal(t, "Tier1 fallback p33", outFallback.Pages[2])
	require.Equal(t, "Tier1 fallback p35", outFallback.Pages[4])
	require.Equal(t, 0, outFallback.Stats.MinerUPages)
	require.Equal(t, 3, outFallback.Stats.LocalOCRPages)

	// Explicit ocr_mode=mineru must fail instead of falling back silently
	_, err = ingestor.ExtractPagesFromBytes(ctx, "sugarcane.pdf", []byte("%PDF-1.7 full book\n%%EOF"), BookDistillIngestOptions{
		OCRMode:   bookdistill.OCRModeMinerU,
		StartPage: 31,
		MaxPages:  5,
	})
	require.ErrorContains(t, err, "MinerU escalation failed")
}

func TestBookDistillIngestorPaddleOCRVLAndTenantVLMConcurrency(t *testing.T) {
	// 1. PaddleOCR-VL escalation using attached 1-to-1 JPEG images
	ctxPaddle := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(3))
	t.Setenv("PADDLEOCR_VL_CLOUD_TOKEN", "paddle-env-token")

	docReader := &stubBookDocReader{
		fn: func(_ context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
			payload := docReaderBookPagesPayload{
				SourceFormat:    "pdf",
				TotalPages:      2,
				StartPage:       1,
				EndPage:         2,
				InspectorEngine: "pypdfium2",
				OCREngine:       "rapidocr_ppocr",
				Pages: []docReaderBookPage{
					{PageNumber: 1, Text: "tier1 p1", Route: "pending_paddleocr", NeedsHostedEscalation: true, ImageKey: "book_page_1.jpg"},
					{PageNumber: 2, Text: "tier1 p2", Route: "pending_paddleocr", NeedsHostedEscalation: true, ImageKey: "book_page_2.jpg"},
				},
			}
			return &types.ReadResult{
				MarkdownContent: mustMarshalBookPayload(t, payload),
				ImageRefs: []types.ImageRef{
					{Filename: "book_page_1.jpg", OriginalRef: "book_page_1.jpg", MimeType: "image/jpeg", ImageData: []byte("img-1")},
					{Filename: "book_page_2.jpg", OriginalRef: "book_page_2.jpg", MimeType: "image/jpeg", ImageData: []byte("img-2")},
				},
			}, nil
		},
	}

	ingestorPaddle := NewBookDistillIngestor(nil, nil, nil, docReader)
	ingestorPaddle.readerFactory = func(engine string, overrides map[string]string) interfaces.DocReader {
		require.Equal(t, docparser.PaddleOCRVLCloudEngineName, engine)
		require.Equal(t, "paddle-env-token", overrides["paddleocr_vl_cloud_token"])
		return stubBookReaderFunc(func(_ context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
			return &types.ReadResult{MarkdownContent: "PaddleVL: " + string(req.FileContent)}, nil
		})
	}
	resPaddle, err := ingestorPaddle.ExtractPagesFromBytes(ctxPaddle, "scanned.pdf", []byte("%PDF-1.4\n%%EOF"), BookDistillIngestOptions{
		OCRMode: bookdistill.OCRModePaddleOCR,
	})
	require.NoError(t, err)
	require.Equal(t, []string{"PaddleVL: img-1", "PaddleVL: img-2"}, resPaddle.Pages)
	require.Equal(t, 2, resPaddle.Stats.PaddleVLPages)

	// 2. Tenant VLM with vision-capable KnowledgeQA model & bounded concurrency (<= 3)
	vlmFake := &stubBookVLM{
		fn: func(_ context.Context, images [][]byte, prompt string, opts *vlm.PredictOptions) (string, error) {
			require.Len(t, images, 1)
			require.Contains(t, prompt, "cultivar names")
			require.NotNil(t, opts)
			require.NotNil(t, opts.Thinking)
			require.False(t, *opts.Thinking)
			return "VLM transcribed: " + string(images[0]), nil
		},
	}
	modelSvc := &stubBookModelService{
		models: []*types.Model{
			{
				ID:     "chat-vision-1",
				Type:   types.ModelTypeKnowledgeQA,
				Status: types.ModelStatusActive,
				Parameters: types.ModelParameters{
					SupportsVision: true,
				},
			},
		},
		vlm: vlmFake,
	}

	docReaderVision := &stubBookDocReader{
		fn: func(_ context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
			require.Equal(t, "vision_all", req.ParserEngineOverrides["return_images_for"])
			pages := make([]docReaderBookPage, 5)
			refs := make([]types.ImageRef, 5)
			for i := 0; i < 5; i++ {
				key := fmt.Sprintf("book_page_%d.jpg", i+1)
				pages[i] = docReaderBookPage{
					PageNumber:            i + 1,
					Route:                 "pending_vlm",
					NeedsHostedEscalation: true,
					ImageKey:              key,
				}
				refs[i] = types.ImageRef{
					Filename:    key,
					OriginalRef: key,
					MimeType:    "image/jpeg",
					ImageData:   []byte(fmt.Sprintf("jpeg-%d", i+1)),
				}
			}
			return &types.ReadResult{
				MarkdownContent: mustMarshalBookPayload(t, docReaderBookPagesPayload{
					SourceFormat: "pdf",
					TotalPages:   5,
					StartPage:    1,
					EndPage:      5,
					Pages:        pages,
				}),
				ImageRefs: refs,
			}, nil
		},
	}

	ingestorVLM := NewBookDistillIngestor(nil, modelSvc, nil, docReaderVision)
	resVLM, err := ingestorVLM.ExtractPagesFromBytes(ctxPaddle, "scanned-5p.pdf", []byte("%PDF-1.4\n%%EOF"), BookDistillIngestOptions{
		OCRMode: bookdistill.OCRModeVision,
	})
	require.NoError(t, err)
	require.Equal(t, 5, resVLM.Stats.VLMPages)
	require.Equal(t, "VLM transcribed: jpeg-1", resVLM.Pages[0])
	require.Equal(t, "VLM transcribed: jpeg-5", resVLM.Pages[4])
	require.LessOrEqual(t, int(vlmFake.maxActive.Load()), bookDistillVLMConcurrency)
}

func TestBookDistillIngestorFromKnowledgeTenantIsolation(t *testing.T) {
	kbSvc := &stubBookKnowledgeService{
		files: map[string]struct {
			tenantID uint64
			name     string
			data     []byte
		}{
			"know-10": {tenantID: 10, name: "monograph.epub", data: []byte("PK\x03\x04epub-bytes")},
		},
	}
	docReader := &stubBookDocReader{
		fn: func(_ context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
			require.Equal(t, "epub", req.ParserEngineOverrides["source_format"])
			return &types.ReadResult{
				MarkdownContent: mustMarshalBookPayload(t, docReaderBookPagesPayload{
					SourceFormat:    "epub",
					TotalPages:      2,
					StartPage:       1,
					EndPage:         2,
					InspectorEngine: "epub_spine",
					Pages: []docReaderBookPage{
						{PageNumber: 1, Text: "EPUB Chapter 1", Route: "reflowable"},
						{PageNumber: 2, Text: "EPUB Chapter 2", Route: "reflowable"},
					},
				}),
			}, nil
		},
	}

	ingestor := NewBookDistillIngestor(kbSvc, nil, &stubBookTenantService{}, docReader)

	// Missing tenant rejected
	_, err := ingestor.ExtractPagesFromKnowledge(context.Background(), "know-10", BookDistillIngestOptions{})
	require.ErrorIs(t, err, ErrBookDistillTenantForbidden)

	// Cross-tenant rejected as not found
	ctxOther := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(99))
	_, err = ingestor.ExtractPagesFromKnowledge(ctxOther, "know-10", BookDistillIngestOptions{})
	require.ErrorIs(t, err, ErrBookDistillNotFound)

	// Authorized tenant succeeds
	ctxOwner := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(10))
	out, err := ingestor.ExtractPagesFromKnowledge(ctxOwner, "know-10", BookDistillIngestOptions{})
	require.NoError(t, err)
	require.Equal(t, "epub", out.SourceFormat)
	require.Equal(t, []string{"EPUB Chapter 1", "EPUB Chapter 2"}, out.Pages)
}

func TestBookDistillIngestorProgressiveResumeAndTenantKeyPrecedenceAndSinglePageBlocks(t *testing.T) {
	// 1. Progressive resume: when StartPage == 0 and matching checkpoint is at page 5 of 12,
	// ExtractPagesFromBytes advances start_page to 6 cleanly; when complete (>= 12), 0 docreader calls occur.
	pdfPayload := []byte("%PDF-1.7 progressive-test\n%%EOF")
	fileSHA := bookdistill.ComputeBytesSHA256(pdfPayload)
	expectedContentSHA := bookdistill.ComputeSourceSHA256(fileSHA, bookdistill.OCRModeAuto)

	var seenStartPage string
	docCalls := 0
	docReader := &stubBookDocReader{
		fn: func(_ context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
			docCalls++
			seenStartPage = req.ParserEngineOverrides["start_page"]
			payload := docReaderBookPagesPayload{
				SourceFormat: "pdf",
				TotalPages:   12,
				StartPage:    6,
				EndPage:      10,
				Pages: []docReaderBookPage{
					{PageNumber: 6, Text: "Page 6 resumed", Route: "native_text"},
				},
			}
			return &types.ReadResult{MarkdownContent: mustMarshalBookPayload(t, payload)}, nil
		},
	}

	ingestor := NewBookDistillIngestor(nil, nil, nil, docReader)
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(21))

	resumed, err := ingestor.ExtractPagesFromBytes(ctx, "mono.pdf", pdfPayload, BookDistillIngestOptions{
		MaxPages: 5,
		ResumeCheckpoint: &bookdistill.CheckpointState{
			TenantID:          21,
			BookID:            "mono",
			ContentSHA256:     expectedContentSHA,
			TotalPages:        12,
			LastCompletedPage: 5,
		},
	})
	require.NoError(t, err)
	require.False(t, resumed.AlreadyCompleted)
	require.Equal(t, "6", seenStartPage)
	require.Equal(t, 1, docCalls)
	require.Equal(t, []int{6}, resumed.PageNumbers)

	// Already-completed checkpoint returns immediately with 0 docreader calls.
	completed, err := ingestor.ExtractPagesFromBytes(ctx, "mono.pdf", pdfPayload, BookDistillIngestOptions{
		MaxPages: 5,
		ResumeCheckpoint: &bookdistill.CheckpointState{
			TenantID:          21,
			BookID:            "mono",
			ContentSHA256:     expectedContentSHA,
			TotalPages:        12,
			LastCompletedPage: 12,
			PageRoutingStats:  &bookdistill.PageRoutingStats{NativeTextPages: 12},
		},
	})
	require.NoError(t, err)
	require.True(t, completed.AlreadyCompleted)
	require.Equal(t, 1, docCalls)
	require.Equal(t, 12, completed.Stats.NativeTextPages)

	// Mismatched content SHA rejects silent overwrite on auto-resume.
	_, err = ingestor.ExtractPagesFromBytes(ctx, "mono.pdf", pdfPayload, BookDistillIngestOptions{
		ResumeCheckpoint: &bookdistill.CheckpointState{
			TenantID:          21,
			BookID:            "mono",
			ContentSHA256:     "stale-sha",
			TotalPages:        12,
			LastCompletedPage: 5,
		},
	})
	require.ErrorIs(t, err, bookdistill.ErrSHA256Mismatch)

	// 2. Tenant MinerU Cloud key & PaddleOCR-VL Cloud token must NOT be shadowed by env endpoints.
	t.Setenv("CROPCANON_MINERU_ENDPOINT", "http://mineru:8000")
	t.Setenv("MINERU_ENDPOINT", "http://mineru:8000")
	t.Setenv("CROPCANON_PADDLEOCR_VL_ENDPOINT", "http://paddleocr:8080")
	ctxTenantKeys := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(22))
	ctxTenantKeys = context.WithValue(ctxTenantKeys, types.TenantInfoContextKey, &types.Tenant{
		ID: 22,
		ParserEngineConfig: &types.ParserEngineConfig{
			MinerUAPIKey:          "tenant-cloud-mineru-key",
			PaddleOCRVLCloudToken: "tenant-cloud-paddle-token",
		},
	})
	resolved := ingestor.resolveParserOverrides(ctxTenantKeys)
	require.Equal(t, "tenant-cloud-mineru-key", resolved["mineru_api_key"])
	require.Empty(t, resolved["mineru_endpoint"])
	require.Equal(t, "tenant-cloud-paddle-token", resolved["paddleocr_vl_cloud_token"])
	require.Empty(t, resolved["paddleocr_vl_endpoint"])

	chosenEngine := ""
	ingestor.readerFactory = func(engine string, overrides map[string]string) interfaces.DocReader {
		chosenEngine = engine
		return stubBookReaderFunc(func(_ context.Context, _ *types.ReadRequest) (*types.ReadResult, error) {
			return &types.ReadResult{MarkdownContent: "Cloud result"}, nil
		})
	}
	_, err = ingestor.newMinerUReader(resolved)
	require.NoError(t, err)
	require.Equal(t, docparser.MinerUCloudEngineName, chosenEngine)

	_, err = ingestor.newPaddleOCRVLReader(resolved)
	require.NoError(t, err)
	require.Equal(t, docparser.PaddleOCRVLCloudEngineName, chosenEngine)

	// 3. splitResultMarkdownByPages preserves 1 content page + 1 blank page via SourceBlocks
	// and strips synthetic HTML page markers (`<!-- Original PDF pages 1-2 -->`) cleanly.
	markerPrefix := "<!-- Original PDF pages 1-2 -->\n\n"
	body := "First paragraph on page 1.\n\nSecond paragraph on page 1."
	fullMD := markerPrefix + body
	offset := len([]rune(markerPrefix))
	split := splitResultMarkdownByPages(&types.ReadResult{
		MarkdownContent: fullMD,
		SourceBlocks: []types.SourceBlock{
			{Start: offset, End: len([]rune(fullMD)), Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 1}},
		},
	}, 2)
	require.Len(t, split, 2)
	require.Equal(t, body, split[0])
	require.Empty(t, split[1])
}

type stubBookReaderFunc func(context.Context, *types.ReadRequest) (*types.ReadResult, error)

func (f stubBookReaderFunc) Read(ctx context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
	return f(ctx, req)
}
