// SPDX-License-Identifier: MIT
// Note: .agents/notes/implemented/architecture/2026-11-30-cropcanon-m6-eval-distill-and-api-freeze.md
package bookdistill

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// PrevTailRunes is the exact rune budget taken from the end of page N-1.
	PrevTailRunes = 600
	// RecentGistsWindow is the sliding window size of recent non-empty page gists.
	RecentGistsWindow = 5
	// RecentNotesWindow is the sliding window size of recent agronomic notes.
	RecentNotesWindow = 8
	// CompressInterval is the page interval at which running_understanding is compressed.
	CompressInterval = 20
	// MaxUnderstandingRunes caps the running understanding text injected into page prompts.
	MaxUnderstandingRunes = 2500

	// Supported OCR orchestration modes for multi-format monograph ingestion.
	OCRModeAuto      = "auto"
	OCRModeRapidOCR  = "rapidocr"
	OCRModePaddleOCR = "paddleocr"
	OCRModeMinerU    = "mineru"
	OCRModeVision    = "vision"
	OCRModeOff       = "off"
)

var (
	// ErrSHA256Mismatch indicates the underlying book content changed since the checkpoint was saved.
	ErrSHA256Mismatch = errors.New("bookdistill: input content SHA-256 does not match existing checkpoint; rerun with reset=true")
	// ErrInterrupted indicates the distillation job was intentionally stopped at a page boundary.
	ErrInterrupted = errors.New("bookdistill: distillation interrupted at checkpoint boundary")
	// ErrTenantMismatch indicates a checkpoint's persisted tenant_id does not match the caller's tenant_id.
	ErrTenantMismatch = errors.New("bookdistill: checkpoint tenant_id does not match request tenant_id")
	// ErrInvalidBookPath indicates a book_id or checkpoint path failed confinement validation.
	ErrInvalidBookPath = errors.New("bookdistill: invalid or unconfined checkpoint path")
)

// PageGistEntry holds a single page gist in the rolling window.
type PageGistEntry struct {
	Page int    `json:"page"`
	Gist string `json:"gist"`
}

// AgronomicNote holds a single page-anchored agronomic fact extracted from a monograph page.
type AgronomicNote struct {
	Page    int    `json:"page"`
	Chapter string `json:"chapter,omitempty"`
	Text    string `json:"text"`
}

// RunningUnderstanding represents the periodically compressed understanding state (every 20 pages).
type RunningUnderstanding struct {
	Text             string `json:"text"`
	ThroughPage      int    `json:"through_page"`
	CompressionCount int    `json:"compression_count"`
}

// RollingMemoryWindow captures the bounded context window injected into step N.
type RollingMemoryWindow struct {
	PrevTail600          string               `json:"prev_tail_600"`
	RecentGists          []PageGistEntry      `json:"recent_gists"`
	RecentNotes          []AgronomicNote      `json:"recent_notes"`
	RunningUnderstanding RunningUnderstanding `json:"running_understanding"`
}

// PageExtraction is the structured output of reading a single page.
type PageExtraction struct {
	HasContent     bool     `json:"has_content"`
	ChapterTitle   string   `json:"chapter_title,omitempty"`
	PageGist       string   `json:"page_gist"`
	AgronomicNotes []string `json:"agronomic_notes"`
}

// PageCheckpointRecord persists the outcome and memory window of one distilled page.
type PageCheckpointRecord struct {
	PageNumber     int                 `json:"page_number"`
	HasContent     bool                `json:"has_content"`
	ChapterTitle   string              `json:"chapter_title,omitempty"`
	Gist           string              `json:"gist"`
	Notes          []AgronomicNote     `json:"notes"`
	MemorySnapshot RollingMemoryWindow `json:"memory_snapshot"`
}

// PageRoutingStats captures per-page routing and OCR escalation telemetry for a book distillation run.
type PageRoutingStats struct {
	SourceFormat    string `json:"source_format,omitempty"`
	OCRMode         string `json:"ocr_mode,omitempty"`
	InspectorEngine string `json:"inspector_engine,omitempty"`
	OCREngine       string `json:"ocr_engine,omitempty"`
	StartPage       int    `json:"start_page,omitempty"`
	EndPage         int    `json:"end_page,omitempty"`
	NativeTextPages int    `json:"native_text_pages"`
	LocalOCRPages   int    `json:"local_ocr_pages"`
	MinerUPages     int    `json:"mineru_pages"`
	PaddleVLPages   int    `json:"paddle_vl_pages"`
	VLMPages        int    `json:"vlm_pages"`
	EmptyPages      int    `json:"empty_pages"`
	ElapsedMs       int64  `json:"elapsed_ms,omitempty"`
}

func clonePageRoutingStats(src *PageRoutingStats) *PageRoutingStats {
	if src == nil {
		return nil
	}
	cp := *src
	return &cp
}

func mergePageRoutingStats(existing, incoming *PageRoutingStats) *PageRoutingStats {
	if incoming == nil {
		return clonePageRoutingStats(existing)
	}
	if existing == nil {
		return clonePageRoutingStats(incoming)
	}
	merged := *existing
	if sf := strings.TrimSpace(incoming.SourceFormat); sf != "" {
		merged.SourceFormat = sf
	}
	if om := strings.TrimSpace(incoming.OCRMode); om != "" {
		merged.OCRMode = om
	}
	if ie := strings.TrimSpace(incoming.InspectorEngine); ie != "" {
		merged.InspectorEngine = ie
	}
	if oe := strings.TrimSpace(incoming.OCREngine); oe != "" {
		merged.OCREngine = oe
	}
	if incoming.StartPage > 0 && (merged.StartPage == 0 || incoming.StartPage < merged.StartPage) {
		merged.StartPage = incoming.StartPage
	}
	if incoming.EndPage > merged.EndPage {
		merged.EndPage = incoming.EndPage
	}
	merged.NativeTextPages += incoming.NativeTextPages
	merged.LocalOCRPages += incoming.LocalOCRPages
	merged.MinerUPages += incoming.MinerUPages
	merged.PaddleVLPages += incoming.PaddleVLPages
	merged.VLMPages += incoming.VLMPages
	merged.EmptyPages += incoming.EmptyPages
	merged.ElapsedMs += incoming.ElapsedMs
	return &merged
}

// CheckpointState is the durable on-disk JSON state saved atomically after every completed page.
type CheckpointState struct {
	TenantID             uint64                 `json:"tenant_id,omitempty"`
	BookID               string                 `json:"book_id"`
	BookTitle            string                 `json:"book_title"`
	CropDomain           string                 `json:"crop_domain,omitempty"`
	SourceFormat         string                 `json:"source_format,omitempty"`
	OCRMode              string                 `json:"ocr_mode,omitempty"`
	ContentSHA256        string                 `json:"content_sha256"`
	TotalPages           int                    `json:"total_pages"`
	LastCompletedPage    int                    `json:"last_completed_page"`
	LastPageTail         string                 `json:"last_page_tail,omitempty"`
	RunningUnderstanding RunningUnderstanding   `json:"running_understanding"`
	Pages                []PageCheckpointRecord `json:"pages"`
	Notes                []AgronomicNote        `json:"notes"`
	NotesSinceCompress   []AgronomicNote        `json:"notes_since_compress"`
	PageLLMCalls         int                    `json:"page_llm_calls"`
	CompressionLLMCalls  int                    `json:"compression_llm_calls"`
	PageRoutingStats     *PageRoutingStats      `json:"page_routing_stats,omitempty"`
	UpdatedAt            time.Time              `json:"updated_at"`
}

// ChapterOutlineSummary represents a distilled chapter outline assembled from monograph pages.
type ChapterOutlineSummary struct {
	ChapterIndex int      `json:"chapter_index"`
	ChapterTitle string   `json:"chapter_title"`
	StartPage    int      `json:"start_page"`
	EndPage      int      `json:"end_page"`
	Summary      string   `json:"summary"`
	KeyNotes     []string `json:"key_notes"`
}

// WikiDraftPage represents a topic Wiki draft generated from the distilled monograph.
type WikiDraftPage struct {
	Slug          string `json:"slug"`
	Title         string `json:"title"`
	CategoryPath  string `json:"category_path"`
	CropDomain    string `json:"crop_domain,omitempty"`
	StartPage     int    `json:"start_page"`
	EndPage       int    `json:"end_page"`
	Markdown      string `json:"markdown"`
	PageCitations []int  `json:"page_citations"`
	ContentSHA256 string `json:"content_sha256"`
}

// DistillationResult is the final output of a completed monograph distillation run.
type DistillationResult struct {
	BookID                   string                  `json:"book_id"`
	BookTitle                string                  `json:"book_title"`
	CropDomain               string                  `json:"crop_domain,omitempty"`
	SourceFormat             string                  `json:"source_format,omitempty"`
	OCRMode                  string                  `json:"ocr_mode,omitempty"`
	ContentSHA256            string                  `json:"content_sha256"`
	TotalPages               int                     `json:"total_pages"`
	ProcessedPages           int                     `json:"processed_pages"`
	ResumedFromPage          int                     `json:"resumed_from_page"`
	RunningUnderstanding     RunningUnderstanding    `json:"running_understanding"`
	ChapterOutlines          []ChapterOutlineSummary `json:"chapter_outlines"`
	WikiDraftPages           []WikiDraftPage         `json:"wiki_draft_pages"`
	Pages                    []PageCheckpointRecord  `json:"pages"`
	RunPageLLMCalls          int                     `json:"run_page_llm_calls"`
	RunCompressionLLMCalls   int                     `json:"run_compression_llm_calls"`
	TotalPageLLMCalls        int                     `json:"total_page_llm_calls"`
	TotalCompressionLLMCalls int                     `json:"total_compression_llm_calls"`
	PageRoutingStats         *PageRoutingStats       `json:"page_routing_stats,omitempty"`
	CheckpointPath           string                  `json:"checkpoint_path,omitempty"`
}

// DistillRequest configures a book distillation execution.
type DistillRequest struct {
	TenantID         uint64            `json:"-"`
	BookID           string            `json:"book_id"`
	BookTitle        string            `json:"book_title"`
	CropDomain       string            `json:"crop_domain,omitempty"`
	KnowledgeID      string            `json:"knowledge_id,omitempty"`
	OCRMode          string            `json:"ocr_mode,omitempty"`
	StartPage        int               `json:"start_page,omitempty"`
	MaxPages         int               `json:"max_pages,omitempty"`
	SourceFormat     string            `json:"source_format,omitempty"`
	Pages            []string          `json:"pages"`
	RawFileBytes     []byte            `json:"-"`
	SourceSHA256     string            `json:"-"`
	PageNumbers      []int             `json:"-"`
	TotalBookPages   int               `json:"-"`
	PageRoutingStats *PageRoutingStats `json:"-"`
	CheckpointDir    string            `json:"-"`
	Reset            bool              `json:"reset,omitempty"`
	StopAfterPage    int               `json:"stop_after_page,omitempty"`
}

// Backend abstracts the LLM calls for per-page extraction and 20-page understanding compression.
type Backend interface {
	ExtractPage(ctx context.Context, pageNum int, totalPages int, pageText string, window RollingMemoryWindow, prompt string) (PageExtraction, error)
	CompressUnderstanding(ctx context.Context, pageNum int, totalPages int, prev RunningUnderstanding, newNotes []AgronomicNote, prompt string) (string, error)
}

// Distiller orchestrates rolling-memory monograph distillation with SHA-256 checkpoint resume.
type Distiller struct {
	backend       Backend
	checkpointDir string
	mu            sync.RWMutex
}

// NewDistiller creates a new Distiller with the given Backend and checkpoint directory.
// A nil backend permits checkpoint reads but Distill fails explicitly.
func NewDistiller(backend Backend, checkpointDir string) *Distiller {
	if strings.TrimSpace(checkpointDir) == "" {
		checkpointDir = filepath.Join("data", "bookdistill")
	}
	return &Distiller{
		backend:       backend,
		checkpointDir: checkpointDir,
	}
}

// NormalizeOCRMode validates and canonicalizes an OCR orchestration mode.
// An empty string defaults to OCRModeAuto ("auto").
func NormalizeOCRMode(mode string) (string, error) {
	cleaned := strings.ToLower(strings.TrimSpace(mode))
	if cleaned == "" {
		return OCRModeAuto, nil
	}
	switch cleaned {
	case OCRModeAuto, OCRModeRapidOCR, OCRModePaddleOCR, OCRModeMinerU, OCRModeVision, OCRModeOff:
		return cleaned, nil
	default:
		return "", fmt.Errorf("bookdistill: unsupported ocr_mode %q (want auto, rapidocr, paddleocr, mineru, vision, or off)", mode)
	}
}

// ComputePagesSHA256 computes a deterministic SHA-256 hex digest over a slice of page texts.
func ComputePagesSHA256(pages []string) string {
	h := sha256.New()
	// Versioned length-prefix encoding binds page boundaries and count. Text
	// containing the old page delimiter must never alias a different book.
	_, _ = fmt.Fprintf(h, "cropcanon-pages-v2:%d:", len(pages))
	for _, p := range pages {
		_, _ = fmt.Fprintf(h, "%d:", len(p))
		_, _ = h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ComputeBytesSHA256 computes the SHA-256 hex digest of raw file bytes.
func ComputeBytesSHA256(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// ComputeSourceSHA256 binds an underlying source file digest and OCR mode into a
// deterministic checkpoint fingerprint that remains stable across start_page/max_pages windows.
func ComputeSourceSHA256(fileSHA256 string, ocrMode string) string {
	normMode, err := NormalizeOCRMode(ocrMode)
	if err != nil {
		normMode = strings.ToLower(strings.TrimSpace(ocrMode))
	}
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "cropcanon-source-v1:%s:%s", strings.TrimSpace(fileSHA256), normMode)
	return hex.EncodeToString(h.Sum(nil))
}

// TrailingRunes600 returns at most the trailing 600 runes of s.
func TrailingRunes600(s string) string {
	trimmed := strings.TrimSpace(s)
	runes := []rune(trimmed)
	if len(runes) <= PrevTailRunes {
		return trimmed
	}
	return string(runes[len(runes)-PrevTailRunes:])
}

// BuildRollingWindow constructs the bounded rolling memory window for pageNum (1-indexed).
func BuildRollingWindow(state *CheckpointState, prevPageText string) RollingMemoryWindow {
	prevTail := TrailingRunes600(prevPageText)

	gists := make([]PageGistEntry, 0, RecentGistsWindow)
	for i := len(state.Pages) - 1; i >= 0 && len(gists) < RecentGistsWindow; i-- {
		p := state.Pages[i]
		if strings.TrimSpace(p.Gist) != "" {
			gists = append(gists, PageGistEntry{
				Page: p.PageNumber,
				Gist: p.Gist,
			})
		}
	}
	// Reverse gists back to chronological order
	for l, r := 0, len(gists)-1; l < r; l, r = l+1, r-1 {
		gists[l], gists[r] = gists[r], gists[l]
	}

	var recentNotes []AgronomicNote
	if len(state.Notes) > RecentNotesWindow {
		recentNotes = append(recentNotes, state.Notes[len(state.Notes)-RecentNotesWindow:]...)
	} else if len(state.Notes) > 0 {
		recentNotes = append(recentNotes, state.Notes...)
	}

	return RollingMemoryWindow{
		PrevTail600:          prevTail,
		RecentGists:          gists,
		RecentNotes:          recentNotes,
		RunningUnderstanding: state.RunningUnderstanding,
	}
}

// BuildPagePrompt renders the bounded page prompt (clean-room port of read_books.py page_prompt).
func BuildPagePrompt(bookTitle string, pageNum int, totalPages int, pageText string, window RollingMemoryWindow) string {
	var parts []string
	if strings.TrimSpace(bookTitle) != "" {
		parts = append(parts, fmt.Sprintf("Book: %s, page %d of %d", bookTitle, pageNum, totalPages))
	} else {
		parts = append(parts, fmt.Sprintf("Page %d of %d", pageNum, totalPages))
	}

	if uText := strings.TrimSpace(window.RunningUnderstanding.Text); uText != "" {
		runes := []rune(uText)
		if len(runes) > MaxUnderstandingRunes {
			uText = string(runes[:MaxUnderstandingRunes]) + "\n[...]"
		}
		parts = append(parts, fmt.Sprintf(
			"What you understood after page %d:\n<understanding>\n%s\n</understanding>",
			window.RunningUnderstanding.ThroughPage,
			uText,
		))
	}

	if len(window.RecentGists) > 0 {
		var gistLines []string
		for _, g := range window.RecentGists {
			gistLines = append(gistLines, fmt.Sprintf("[page %d] %s", g.Page, g.Gist))
		}
		parts = append(parts, "What the last pages you read were about:\n"+strings.Join(gistLines, "\n"))
	}

	if len(window.RecentNotes) > 0 {
		var noteLines []string
		for _, n := range window.RecentNotes {
			noteLines = append(noteLines, fmt.Sprintf("[page %d] %s", n.Page, n.Text))
		}
		parts = append(parts, "Your most recent notes:\n"+strings.Join(noteLines, "\n"))
	} else {
		parts = append(parts, "Your most recent notes:\n(none yet)")
	}

	if strings.TrimSpace(window.PrevTail600) != "" && pageNum > 1 {
		parts = append(parts, fmt.Sprintf(
			"The last lines of page %d:\n<previous_page_end>\n%s\n</previous_page_end>",
			pageNum-1,
			strings.TrimSpace(window.PrevTail600),
		))
	}

	cleanPage := strings.TrimSpace(pageText)
	if cleanPage == "" {
		cleanPage = "(this page has no text)"
	}
	parts = append(parts, fmt.Sprintf("Now read page %d:\n<page>\n%s\n</page>", pageNum, cleanPage))
	return strings.Join(parts, "\n\n")
}

// BuildUnderstandingPrompt renders the prompt for periodic 20-page understanding compression.
func BuildUnderstandingPrompt(bookTitle string, pageNum int, totalPages int, prev RunningUnderstanding, newNotes []AgronomicNote) string {
	before := "This is your first look back: you have not written down your understanding yet."
	if strings.TrimSpace(prev.Text) != "" {
		before = fmt.Sprintf(
			"What you understood after page %d:\n<understanding>\n%s\n</understanding>",
			prev.ThroughPage,
			strings.TrimSpace(prev.Text),
		)
	}
	var noteLines []string
	for _, n := range newNotes {
		noteLines = append(noteLines, fmt.Sprintf("[page %d] %s", n.Page, n.Text))
	}
	title := strings.TrimSpace(bookTitle)
	if title == "" {
		title = "this agronomic monograph"
	}
	return fmt.Sprintf(
		"Book: %s. You have now read up to page %d of %d.\n\n%s\n\nYour notes from the pages since:\n<notes>\n%s\n</notes>\n\nWrite what you understand so far, after page %d.",
		title,
		pageNum,
		totalPages,
		before,
		strings.Join(noteLines, "\n"),
		pageNum,
	)
}

var unsafeBookIDCharsRe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// SanitizeBookID strips directory separators, traversal tokens, and unsafe filename characters.
func SanitizeBookID(bookID string) string {
	cleaned := strings.TrimSpace(bookID)
	cleaned = strings.ReplaceAll(cleaned, "\\", "_")
	cleaned = strings.ReplaceAll(cleaned, "/", "_")
	for strings.Contains(cleaned, "..") {
		cleaned = strings.ReplaceAll(cleaned, "..", "_")
	}
	safeID := unsafeBookIDCharsRe.ReplaceAllString(cleaned, "_")
	safeID = strings.Trim(safeID, "._-")
	if safeID == "" || safeID == "." || safeID == ".." {
		return "monograph"
	}
	return safeID
}

func verifyPathConfinement(baseDir string, targetPath string, requireDirectChild bool) (string, error) {
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidBookPath, err)
	}
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidBookPath, err)
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidBookPath, err)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%w: target escapes base directory", ErrInvalidBookPath)
	}
	if requireDirectChild && strings.Contains(rel, string(filepath.Separator)) {
		return "", fmt.Errorf("%w: target must reside directly inside tenant directory", ErrInvalidBookPath)
	}
	return absTarget, nil
}

func (d *Distiller) checkpointPath(baseDir string, tenantID uint64, bookID string) (string, error) {
	dir := strings.TrimSpace(baseDir)
	if dir == "" {
		dir = d.checkpointDir
	}
	tenantDirCandidate := filepath.Join(dir, fmt.Sprintf("tenant_%d", tenantID))
	absTenantDir, err := verifyPathConfinement(dir, tenantDirCandidate, true)
	if err != nil {
		return "", err
	}
	safeID := SanitizeBookID(bookID)
	cpCandidate := filepath.Join(absTenantDir, safeID+".checkpoint.json")
	return verifyPathConfinement(absTenantDir, cpCandidate, true)
}

// LoadCheckpoint reads an existing tenant-scoped checkpoint for bookID and verifies tenant ownership.
func (d *Distiller) LoadCheckpoint(tenantID uint64, bookID string, checkpointDir string) (*CheckpointState, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	cpPath, err := d.checkpointPath(checkpointDir, tenantID, bookID)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(cpPath)
	if err != nil {
		return nil, err
	}
	var state CheckpointState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("failed to parse checkpoint %s: %w", cpPath, err)
	}
	if state.TenantID != tenantID {
		return nil, fmt.Errorf("%w: checkpoint tenant %d != requested tenant %d", ErrTenantMismatch, state.TenantID, tenantID)
	}
	return &state, nil
}

func (d *Distiller) saveCheckpointAtomic(cpPath string, state *CheckpointState) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	cpDir := filepath.Dir(cpPath)
	if err := os.MkdirAll(cpDir, 0o755); err != nil {
		return err
	}
	state.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(cpDir, filepath.Base(cpPath)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, cpPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

type distillStep struct {
	pageNum      int
	pageText     string
	prevPageText string
}

func validateDistillRequest(req DistillRequest) (string, int, error) {
	if len(req.Pages) == 0 {
		return "", 0, errors.New("bookdistill: pages cannot be empty")
	}
	if req.StartPage < 0 {
		return "", 0, fmt.Errorf("bookdistill: start_page must be >= 1, got %d", req.StartPage)
	}
	if req.MaxPages < 0 {
		return "", 0, fmt.Errorf("bookdistill: max_pages must be >= 0, got %d", req.MaxPages)
	}
	ocrMode, err := NormalizeOCRMode(req.OCRMode)
	if err != nil {
		return "", 0, err
	}

	totalPages := len(req.Pages)
	if len(req.PageNumbers) > 0 {
		if len(req.PageNumbers) != len(req.Pages) {
			return "", 0, fmt.Errorf("bookdistill: page_numbers length (%d) does not match pages length (%d)", len(req.PageNumbers), len(req.Pages))
		}
		prev := 0
		for i, p := range req.PageNumbers {
			if p <= 0 || p <= prev {
				return "", 0, fmt.Errorf("bookdistill: page_numbers[%d]=%d must be positive and strictly increasing", i, p)
			}
			prev = p
		}
		if req.TotalBookPages > 0 {
			if req.TotalBookPages < prev {
				return "", 0, fmt.Errorf("bookdistill: total_book_pages (%d) is smaller than max page number (%d)", req.TotalBookPages, prev)
			}
			totalPages = req.TotalBookPages
		} else {
			totalPages = prev
		}
	} else if req.TotalBookPages > 0 {
		if req.TotalBookPages < len(req.Pages) {
			return "", 0, fmt.Errorf("bookdistill: total_book_pages (%d) is smaller than pages length (%d)", req.TotalBookPages, len(req.Pages))
		}
		totalPages = req.TotalBookPages
	}

	if req.StartPage > totalPages {
		return "", 0, fmt.Errorf("bookdistill: start_page %d exceeds total_pages %d", req.StartPage, totalPages)
	}
	return ocrMode, totalPages, nil
}

func computeRequestContentSHA(req DistillRequest, normalizedOCRMode string) string {
	if src := strings.TrimSpace(req.SourceSHA256); src != "" {
		return ComputeSourceSHA256(src, normalizedOCRMode)
	}
	hasExplicitMode := strings.TrimSpace(req.OCRMode) != ""
	if len(req.RawFileBytes) > 0 {
		rawDigest := ComputeBytesSHA256(req.RawFileBytes)
		if hasExplicitMode {
			return ComputeSourceSHA256(rawDigest, normalizedOCRMode)
		}
		return rawDigest
	}
	pagesDigest := ComputePagesSHA256(req.Pages)
	if hasExplicitMode {
		return ComputeSourceSHA256(pagesDigest, normalizedOCRMode)
	}
	return pagesDigest
}

func planDistillSteps(req DistillRequest, lastCompletedPage int, totalPages int) []distillStep {
	if len(req.PageNumbers) > 0 {
		steps := make([]distillStep, 0, len(req.Pages))
		for i, pageNum := range req.PageNumbers {
			if pageNum <= lastCompletedPage {
				continue
			}
			if req.StartPage > 0 && pageNum < req.StartPage {
				continue
			}
			prevText := ""
			if i > 0 && req.PageNumbers[i-1] == pageNum-1 {
				prevText = req.Pages[i-1]
			}
			steps = append(steps, distillStep{
				pageNum:      pageNum,
				pageText:     req.Pages[i],
				prevPageText: prevText,
			})
			if req.MaxPages > 0 && len(steps) >= req.MaxPages {
				break
			}
		}
		return steps
	}

	startIdx := lastCompletedPage
	if req.StartPage > 1 && req.StartPage-1 > startIdx {
		startIdx = req.StartPage - 1
	}
	runLimit := totalPages
	if req.MaxPages > 0 && startIdx+req.MaxPages < runLimit {
		runLimit = startIdx + req.MaxPages
	}
	if startIdx >= runLimit {
		return nil
	}
	steps := make([]distillStep, 0, runLimit-startIdx)
	for idx := startIdx; idx < runLimit; idx++ {
		prevText := ""
		if idx > 0 {
			prevText = req.Pages[idx-1]
		}
		steps = append(steps, distillStep{
			pageNum:      idx + 1,
			pageText:     req.Pages[idx],
			prevPageText: prevText,
		})
	}
	return steps
}

// Distill executes or resumes the rolling-memory distillation state machine over req.Pages.
func (d *Distiller) Distill(ctx context.Context, req DistillRequest) (*DistillationResult, error) {
	if d.backend == nil {
		return nil, errors.New("bookdistill: no model backend configured")
	}
	_, heuristic := d.backend.(*HeuristicBackend)
	normalizedOCRMode, totalPages, err := validateDistillRequest(req)
	if err != nil {
		return nil, err
	}

	rawBookID := strings.TrimSpace(req.BookID)
	if rawBookID == "" {
		rawBookID = "default-monograph"
	}
	bookID := SanitizeBookID(rawBookID)
	bookTitle := strings.TrimSpace(req.BookTitle)
	if bookTitle == "" {
		bookTitle = bookID
	}
	dir := strings.TrimSpace(req.CheckpointDir)
	if dir == "" {
		dir = d.checkpointDir
	}
	cpPath, err := d.checkpointPath(dir, req.TenantID, rawBookID)
	if err != nil {
		return nil, err
	}

	// Serialize concurrent Distill runs for the same (tenantID, bookID) across
	// reset, checkpoint load, page extraction, periodic compression, and final save.
	unlock, err := lockCheckpoint(ctx, cpPath)
	if err != nil {
		return nil, err
	}
	defer unlock()

	contentSHA := computeRequestContentSHA(req, normalizedOCRMode)

	if req.Reset {
		_ = os.Remove(cpPath)
	}

	var state *CheckpointState
	resumedFromPage := 0

	existing, loadErr := d.LoadCheckpoint(req.TenantID, rawBookID, dir)
	if loadErr != nil && !errors.Is(loadErr, os.ErrNotExist) {
		return nil, loadErr
	}
	if loadErr == nil && existing != nil {
		if existing.TenantID != req.TenantID {
			return nil, fmt.Errorf("%w: checkpoint tenant %d != request tenant %d", ErrTenantMismatch, existing.TenantID, req.TenantID)
		}
		if existing.ContentSHA256 != contentSHA {
			return nil, fmt.Errorf("%w (checkpoint=%s, current=%s)", ErrSHA256Mismatch, existing.ContentSHA256, contentSHA)
		}
		if existing.TotalPages != totalPages || existing.LastCompletedPage < 0 || existing.LastCompletedPage > totalPages {
			return nil, fmt.Errorf("%w: checkpoint page count does not match input; reset is required", ErrSHA256Mismatch)
		}
		state = existing
		resumedFromPage = existing.LastCompletedPage
	} else {
		state = &CheckpointState{
			TenantID:      req.TenantID,
			BookID:        bookID,
			BookTitle:     bookTitle,
			CropDomain:    strings.TrimSpace(req.CropDomain),
			SourceFormat:  strings.TrimSpace(req.SourceFormat),
			OCRMode:       normalizedOCRMode,
			ContentSHA256: contentSHA,
			TotalPages:    totalPages,
		}
	}
	if sf := strings.TrimSpace(req.SourceFormat); sf != "" {
		state.SourceFormat = sf
	}
	if strings.TrimSpace(req.OCRMode) != "" || state.OCRMode == "" {
		state.OCRMode = normalizedOCRMode
	}

	runPageLLMCalls := 0
	runCompressionLLMCalls := 0
	currentChapter := "Chapter 1: Introduction & Agronomic Overview"
	if len(state.Pages) > 0 {
		if lastCh := strings.TrimSpace(state.Pages[len(state.Pages)-1].ChapterTitle); lastCh != "" {
			currentChapter = lastCh
		}
	}

	// If a previous run completed a 20-page boundary page and saved its page extraction
	// before a compression error occurred, finish that pending boundary compression first.
	if state.LastCompletedPage > 0 &&
		state.LastCompletedPage < totalPages &&
		state.LastCompletedPage%CompressInterval == 0 &&
		len(state.NotesSinceCompress) > 0 &&
		state.RunningUnderstanding.ThroughPage < state.LastCompletedPage {
		uPrompt := BuildUnderstandingPrompt(bookTitle, state.LastCompletedPage, totalPages, state.RunningUnderstanding, state.NotesSinceCompress)
		compressed, cErr := d.backend.CompressUnderstanding(ctx, state.LastCompletedPage, totalPages, state.RunningUnderstanding, state.NotesSinceCompress, uPrompt)
		if cErr != nil {
			return nil, fmt.Errorf("bookdistill: failed compressing understanding at page %d: %w", state.LastCompletedPage, cErr)
		}
		if !heuristic {
			runCompressionLLMCalls++
			state.CompressionLLMCalls++
		}
		state.RunningUnderstanding = RunningUnderstanding{
			Text:             strings.TrimSpace(compressed),
			ThroughPage:      state.LastCompletedPage,
			CompressionCount: state.RunningUnderstanding.CompressionCount + 1,
		}
		state.NotesSinceCompress = nil
		if err := d.saveCheckpointAtomic(cpPath, state); err != nil {
			return nil, fmt.Errorf("bookdistill: failed saving checkpoint after resumed compression at page %d: %w", state.LastCompletedPage, err)
		}
	}

	steps := planDistillSteps(req, state.LastCompletedPage, totalPages)
	statsMerged := false
	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pageNum := step.pageNum
		if req.StopAfterPage > 0 && pageNum > req.StopAfterPage {
			return nil, ErrInterrupted
		}

		prevText := step.prevPageText
		if prevText == "" && pageNum == state.LastCompletedPage+1 && strings.TrimSpace(state.LastPageTail) != "" {
			prevText = state.LastPageTail
		}
		window := BuildRollingWindow(state, prevText)

		var record PageCheckpointRecord
		if strings.TrimSpace(step.pageText) == "" {
			// Skip empty/blank pages with 0 LLM calls while still advancing checkpoint progress.
			record = PageCheckpointRecord{
				PageNumber:     pageNum,
				HasContent:     false,
				ChapterTitle:   currentChapter,
				Gist:           "",
				MemorySnapshot: window,
			}
			state.LastPageTail = ""
		} else {
			pagePrompt := BuildPagePrompt(bookTitle, pageNum, totalPages, step.pageText, window)
			extraction, err := d.backend.ExtractPage(ctx, pageNum, totalPages, step.pageText, window, pagePrompt)
			if err != nil {
				return nil, fmt.Errorf("bookdistill: failed on page %d: %w", pageNum, err)
			}
			if !heuristic {
				runPageLLMCalls++
				state.PageLLMCalls++
			}

			if ch := strings.TrimSpace(extraction.ChapterTitle); ch != "" {
				currentChapter = ch
			}

			pageNotes := make([]AgronomicNote, 0, len(extraction.AgronomicNotes))
			if extraction.HasContent {
				for _, rawNote := range extraction.AgronomicNotes {
					nt := strings.TrimSpace(rawNote)
					if nt == "" {
						continue
					}
					note := AgronomicNote{
						Page:    pageNum,
						Chapter: currentChapter,
						Text:    nt,
					}
					pageNotes = append(pageNotes, note)
					state.Notes = append(state.Notes, note)
					state.NotesSinceCompress = append(state.NotesSinceCompress, note)
				}
			}

			record = PageCheckpointRecord{
				PageNumber:     pageNum,
				HasContent:     extraction.HasContent,
				ChapterTitle:   currentChapter,
				Gist:           strings.TrimSpace(extraction.PageGist),
				Notes:          pageNotes,
				MemorySnapshot: window,
			}
			state.LastPageTail = TrailingRunes600(step.pageText)
		}

		if !statsMerged && req.PageRoutingStats != nil {
			state.PageRoutingStats = mergePageRoutingStats(state.PageRoutingStats, req.PageRoutingStats)
			statsMerged = true
		}

		state.Pages = append(state.Pages, record)
		state.LastCompletedPage = pageNum

		// Compress running_understanding every CompressInterval (20) pages
		if pageNum%CompressInterval == 0 && len(state.NotesSinceCompress) > 0 {
			uPrompt := BuildUnderstandingPrompt(bookTitle, pageNum, totalPages, state.RunningUnderstanding, state.NotesSinceCompress)
			compressed, cErr := d.backend.CompressUnderstanding(ctx, pageNum, totalPages, state.RunningUnderstanding, state.NotesSinceCompress, uPrompt)
			if cErr != nil {
				// Persist the completed page extraction before surfacing compression error
				// so resuming does not repeat page extraction LLM calls.
				if saveErr := d.saveCheckpointAtomic(cpPath, state); saveErr != nil {
					return nil, fmt.Errorf("bookdistill: failed compressing understanding at page %d (%v) and saving checkpoint: %w", pageNum, cErr, saveErr)
				}
				return nil, fmt.Errorf("bookdistill: failed compressing understanding at page %d: %w", pageNum, cErr)
			}
			if !heuristic {
				runCompressionLLMCalls++
				state.CompressionLLMCalls++
			}
			state.RunningUnderstanding = RunningUnderstanding{
				Text:             strings.TrimSpace(compressed),
				ThroughPage:      pageNum,
				CompressionCount: state.RunningUnderstanding.CompressionCount + 1,
			}
			state.NotesSinceCompress = nil
		}

		// Atomically persist checkpoint immediately after page succeeds
		if err := d.saveCheckpointAtomic(cpPath, state); err != nil {
			return nil, fmt.Errorf("bookdistill: failed saving checkpoint after page %d: %w", pageNum, err)
		}

		if req.StopAfterPage > 0 && pageNum == req.StopAfterPage && pageNum < totalPages {
			return nil, ErrInterrupted
		}
	}

	// Persist metadata updates when 0 new pages ran (without double-counting PageRoutingStats).
	if len(steps) == 0 && existing != nil {
		if state.PageRoutingStats == nil && req.PageRoutingStats != nil {
			state.PageRoutingStats = clonePageRoutingStats(req.PageRoutingStats)
		}
		if err := d.saveCheckpointAtomic(cpPath, state); err != nil {
			return nil, fmt.Errorf("bookdistill: failed saving checkpoint state: %w", err)
		}
	}

	// Final understanding fold once the monograph reaches its final page and trailing notes remain.
	if state.LastCompletedPage >= totalPages && len(state.NotesSinceCompress) > 0 && state.RunningUnderstanding.ThroughPage < totalPages {
		uPrompt := BuildUnderstandingPrompt(bookTitle, totalPages, totalPages, state.RunningUnderstanding, state.NotesSinceCompress)
		compressed, cErr := d.backend.CompressUnderstanding(ctx, totalPages, totalPages, state.RunningUnderstanding, state.NotesSinceCompress, uPrompt)
		if cErr != nil {
			return nil, fmt.Errorf("bookdistill: failed compressing trailing understanding at page %d: %w", totalPages, cErr)
		}
		if strings.TrimSpace(compressed) != "" {
			if !heuristic {
				runCompressionLLMCalls++
				state.CompressionLLMCalls++
			}
			state.RunningUnderstanding = RunningUnderstanding{
				Text:             strings.TrimSpace(compressed),
				ThroughPage:      totalPages,
				CompressionCount: state.RunningUnderstanding.CompressionCount + 1,
			}
			state.NotesSinceCompress = nil
			if err := d.saveCheckpointAtomic(cpPath, state); err != nil {
				return nil, fmt.Errorf("bookdistill: failed saving final checkpoint after page %d: %w", totalPages, err)
			}
		}
	}

	chapters := assembleChapterOutlines(state)
	wikiDrafts := assembleWikiDraftPages(state, chapters)

	resultStats := clonePageRoutingStats(state.PageRoutingStats)
	if resultStats == nil {
		resultStats = clonePageRoutingStats(req.PageRoutingStats)
	}

	return &DistillationResult{
		BookID:                   bookID,
		BookTitle:                bookTitle,
		CropDomain:               state.CropDomain,
		SourceFormat:             state.SourceFormat,
		OCRMode:                  state.OCRMode,
		ContentSHA256:            state.ContentSHA256,
		TotalPages:               totalPages,
		ProcessedPages:           state.LastCompletedPage,
		ResumedFromPage:          resumedFromPage,
		RunningUnderstanding:     state.RunningUnderstanding,
		ChapterOutlines:          chapters,
		WikiDraftPages:           wikiDrafts,
		Pages:                    state.Pages,
		RunPageLLMCalls:          runPageLLMCalls,
		RunCompressionLLMCalls:   runCompressionLLMCalls,
		TotalPageLLMCalls:        state.PageLLMCalls,
		TotalCompressionLLMCalls: state.CompressionLLMCalls,
		PageRoutingStats:         resultStats,
		CheckpointPath:           cpPath,
	}, nil
}

// BuildResultFromCheckpoint assembles a DistillationResult directly from an existing checkpoint
// when all pages have already been distilled (0 new LLM or DocReader calls).
func (d *Distiller) BuildResultFromCheckpoint(state *CheckpointState) *DistillationResult {
	if state == nil {
		return nil
	}
	chapters := assembleChapterOutlines(state)
	wikiDrafts := assembleWikiDraftPages(state, chapters)
	return &DistillationResult{
		BookID:                   state.BookID,
		BookTitle:                state.BookTitle,
		CropDomain:               state.CropDomain,
		SourceFormat:             state.SourceFormat,
		OCRMode:                  state.OCRMode,
		ContentSHA256:            state.ContentSHA256,
		TotalPages:               state.TotalPages,
		ProcessedPages:           state.LastCompletedPage,
		ResumedFromPage:          state.LastCompletedPage,
		RunningUnderstanding:     state.RunningUnderstanding,
		ChapterOutlines:          chapters,
		WikiDraftPages:           wikiDrafts,
		Pages:                    state.Pages,
		RunPageLLMCalls:          0,
		RunCompressionLLMCalls:   0,
		TotalPageLLMCalls:        state.PageLLMCalls,
		TotalCompressionLLMCalls: state.CompressionLLMCalls,
		PageRoutingStats:         clonePageRoutingStats(state.PageRoutingStats),
		CheckpointPath:           "",
	}
}

func assembleChapterOutlines(state *CheckpointState) []ChapterOutlineSummary {
	var chapters []ChapterOutlineSummary
	byTitle := make(map[string]int)

	for _, p := range state.Pages {
		chTitle := strings.TrimSpace(p.ChapterTitle)
		if chTitle == "" {
			chTitle = "Chapter 1: Introduction & Agronomic Overview"
		}
		idx, exists := byTitle[chTitle]
		if !exists {
			idx = len(chapters)
			byTitle[chTitle] = idx
			chapters = append(chapters, ChapterOutlineSummary{
				ChapterIndex: idx + 1,
				ChapterTitle: chTitle,
				StartPage:    p.PageNumber,
				EndPage:      p.PageNumber,
			})
		}
		ch := &chapters[idx]
		if p.PageNumber < ch.StartPage {
			ch.StartPage = p.PageNumber
		}
		if p.PageNumber > ch.EndPage {
			ch.EndPage = p.PageNumber
		}
		for _, n := range p.Notes {
			ch.KeyNotes = append(ch.KeyNotes, fmt.Sprintf("[p.%d] %s", n.Page, n.Text))
		}
	}

	for i := range chapters {
		ch := &chapters[i]
		if len(ch.KeyNotes) > 0 {
			limit := min(len(ch.KeyNotes), 5)
			ch.Summary = strings.Join(ch.KeyNotes[:limit], " ")
		} else {
			ch.Summary = fmt.Sprintf("%s (pp. %d–%d)", ch.ChapterTitle, ch.StartPage, ch.EndPage)
		}
	}
	return chapters
}

func assembleWikiDraftPages(state *CheckpointState, chapters []ChapterOutlineSummary) []WikiDraftPage {
	crop := state.CropDomain
	if crop == "" {
		crop = "general_agronomy"
	}
	drafts := make([]WikiDraftPage, 0, len(chapters)+1)

	// 1. Monograph overview Wiki draft page
	overviewStart := 1
	overviewEnd := state.TotalPages
	if len(state.Pages) > 0 {
		overviewStart = state.Pages[0].PageNumber
		overviewEnd = state.Pages[len(state.Pages)-1].PageNumber
	}

	allCitations := make([]int, 0, len(state.Pages))
	var overviewBuilder strings.Builder
	fmt.Fprintf(&overviewBuilder, "# %s — 专著蒸馏总览\n\n", state.BookTitle)
	fmt.Fprintf(&overviewBuilder, "- **Crop Domain**: `%s`\n", crop)
	fmt.Fprintf(&overviewBuilder, "- **Content SHA-256**: `%s`\n", state.ContentSHA256)
	fmt.Fprintf(&overviewBuilder, "- **Pages Distilled**: `%d–%d`\n\n", overviewStart, overviewEnd)
	if state.RunningUnderstanding.Text != "" {
		fmt.Fprintf(&overviewBuilder, "## 全书核心理解 (Running Understanding)\n\n%s\n\n", state.RunningUnderstanding.Text)
	}
	fmt.Fprintf(&overviewBuilder, "## 章节大纲结构\n\n")
	for _, ch := range chapters {
		fmt.Fprintf(&overviewBuilder, "1. **%s** (pp. %d–%d): %s\n", ch.ChapterTitle, ch.StartPage, ch.EndPage, ch.Summary)
	}
	for _, p := range state.Pages {
		allCitations = append(allCitations, p.PageNumber)
	}

	drafts = append(drafts, WikiDraftPage{
		Slug:          fmt.Sprintf("%s-overview", state.BookID),
		Title:         fmt.Sprintf("%s — 专著蒸馏总览", state.BookTitle),
		CategoryPath:  fmt.Sprintf("crops/%s/monographs", crop),
		CropDomain:    crop,
		StartPage:     overviewStart,
		EndPage:       overviewEnd,
		Markdown:      overviewBuilder.String(),
		PageCitations: allCitations,
		ContentSHA256: state.ContentSHA256,
	})

	// 2. Per-chapter Wiki draft pages
	for _, ch := range chapters {
		var md strings.Builder
		fmt.Fprintf(&md, "# %s\n\n", ch.ChapterTitle)
		fmt.Fprintf(&md, "> 来源专著：《%s》 (pp. %d–%d) · SHA-256: `%s`\n\n", state.BookTitle, ch.StartPage, ch.EndPage, state.ContentSHA256)
		fmt.Fprintf(&md, "## 章节摘要\n\n%s\n\n", ch.Summary)
		fmt.Fprintf(&md, "## 农学要点与证据锚点\n\n")
		var cites []int
		for p := ch.StartPage; p <= ch.EndPage; p++ {
			cites = append(cites, p)
		}
		for _, kn := range ch.KeyNotes {
			fmt.Fprintf(&md, "- %s\n", kn)
		}
		drafts = append(drafts, WikiDraftPage{
			Slug:          fmt.Sprintf("%s-chapter-%02d", state.BookID, ch.ChapterIndex),
			Title:         ch.ChapterTitle,
			CategoryPath:  fmt.Sprintf("crops/%s/monographs/%s", crop, state.BookID),
			CropDomain:    crop,
			StartPage:     ch.StartPage,
			EndPage:       ch.EndPage,
			Markdown:      md.String(),
			PageCitations: cites,
			ContentSHA256: state.ContentSHA256,
		})
	}
	return drafts
}

var chapterHeadingRe = regexp.MustCompile(`(?m)^(?:#+\s*|第[一二三四五六七八九十百0-9]+[章节篇]\s*|Chapter\s+\d+[:.\s-]*)(.+)$`)

// HeuristicBackend provides a deterministic zero-network Backend implementation
// for offline monograph distillation and unit/integration verification.
type HeuristicBackend struct{}

// NewHeuristicBackend returns a deterministic Backend.
func NewHeuristicBackend() *HeuristicBackend {
	return &HeuristicBackend{}
}

func (h *HeuristicBackend) ExtractPage(_ context.Context, pageNum int, _ int, pageText string, _ RollingMemoryWindow, _ string) (PageExtraction, error) {
	trimmed := strings.TrimSpace(pageText)
	if trimmed == "" {
		return PageExtraction{HasContent: false}, nil
	}

	chapterTitle := ""
	if m := chapterHeadingRe.FindStringSubmatch(trimmed); len(m) > 1 {
		chapterTitle = strings.TrimSpace(m[0])
		chapterTitle = strings.TrimLeft(chapterTitle, "# ")
	}

	lines := strings.Split(trimmed, "\n")
	var notes []string
	gist := ""
	for _, line := range lines {
		l := strings.TrimSpace(line)
		if l == "" {
			continue
		}
		if gist == "" {
			runes := []rune(l)
			if len(runes) > 120 {
				gist = string(runes[:120])
			} else {
				gist = l
			}
		}
		notes = append(notes, l)
		if len(notes) >= 3 {
			break
		}
	}

	return PageExtraction{
		HasContent:     true,
		ChapterTitle:   chapterTitle,
		PageGist:       fmt.Sprintf("Page %d: %s", pageNum, gist),
		AgronomicNotes: notes,
	}, nil
}

func (h *HeuristicBackend) CompressUnderstanding(_ context.Context, pageNum int, _ int, prev RunningUnderstanding, newNotes []AgronomicNote, _ string) (string, error) {
	var summaryParts []string
	if strings.TrimSpace(prev.Text) != "" {
		summaryParts = append(summaryParts, strings.TrimSpace(prev.Text))
	}
	var batch []string
	for i, n := range newNotes {
		if i >= 6 {
			break
		}
		batch = append(batch, fmt.Sprintf("[p.%d] %s", n.Page, n.Text))
	}
	summaryParts = append(summaryParts, fmt.Sprintf("Compressed through page %d (%d notes): %s", pageNum, len(newNotes), strings.Join(batch, "; ")))
	joined := strings.Join(summaryParts, "\n")
	runes := []rune(joined)
	if len(runes) > MaxUnderstandingRunes {
		joined = string(runes[len(runes)-MaxUnderstandingRunes:])
	}
	return joined, nil
}
