// SPDX-License-Identifier: MIT
package bookdistill

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestPagesDigestBindsPageBoundaries(t *testing.T) {
	// These distinct page arrays collide under the former delimiter encoding.
	a := []string{"first\n===PAGE:2===\nsecond"}
	b := []string{"first", "second"}
	require.NotEqual(t, ComputePagesSHA256(a), ComputePagesSHA256(b))
	require.Equal(t, ComputePagesSHA256(b), ComputePagesSHA256(append([]string(nil), b...)))
}

type recordingBackend struct {
	mu               sync.Mutex
	inner            Backend
	extractedPages   []int
	compressedAtPage []int
	lastWindows      map[int]RollingMemoryWindow
}

func newRecordingBackend() *recordingBackend {
	return &recordingBackend{
		inner:       NewHeuristicBackend(),
		lastWindows: make(map[int]RollingMemoryWindow),
	}
}

func (r *recordingBackend) ExtractPage(ctx context.Context, pageNum int, totalPages int, pageText string, window RollingMemoryWindow, prompt string) (PageExtraction, error) {
	r.mu.Lock()
	r.extractedPages = append(r.extractedPages, pageNum)
	r.lastWindows[pageNum] = window
	r.mu.Unlock()
	return r.inner.ExtractPage(ctx, pageNum, totalPages, pageText, window, prompt)
}

func (r *recordingBackend) CompressUnderstanding(ctx context.Context, pageNum int, totalPages int, prev RunningUnderstanding, newNotes []AgronomicNote, prompt string) (string, error) {
	r.mu.Lock()
	r.compressedAtPage = append(r.compressedAtPage, pageNum)
	r.mu.Unlock()
	return r.inner.CompressUnderstanding(ctx, pageNum, totalPages, prev, newNotes, prompt)
}

func buildSyntheticAgronomyMonograph(pageCount int) []string {
	pages := make([]string, pageCount)
	longTailPadding := strings.Repeat("甘蔗高产栽培与宿根管理生理机制研究记录。", 35) // > 700 runes
	for i := 0; i < pageCount; i++ {
		pageNum := i + 1
		chapterNum := (i / 15) + 1
		heading := ""
		if i%15 == 0 {
			heading = fmt.Sprintf("# 第%d章 甘蔗宿根矮化病与抗逆育种机制 (Chapter %d)\n", chapterNum, chapterNum)
		}
		pages[i] = fmt.Sprintf(
			"%s第 %d 页：桂柳05-136与ROC22在第%d试验小区的宿根蔗理论蔗糖分达 %.2f%%，亩产 %.2f 吨。\n%s [END_PAGE_%d]",
			heading,
			pageNum,
			pageNum,
			14.10+float64(pageNum)*0.02,
			6.10+float64(pageNum)*0.03,
			longTailPadding,
			pageNum,
		)
	}
	return pages
}

func TestRollingMemoryWindowBoundsAndEvery20PageCompression(t *testing.T) {
	checkpointDir := t.TempDir()
	rec := newRecordingBackend()
	distiller := NewDistiller(rec, checkpointDir)

	pages := buildSyntheticAgronomyMonograph(45)

	// 1. Simulate interruption mid-book after page 22
	_, err := distiller.Distill(context.Background(), DistillRequest{
		BookID:        "sugarcane-monograph-45p",
		BookTitle:     "现代甘蔗遗传育种与高产栽培学",
		CropDomain:    "sugarcane",
		Pages:         pages,
		CheckpointDir: checkpointDir,
		StopAfterPage: 22,
	})
	require.ErrorIs(t, err, ErrInterrupted)

	// Verify pages 1..22 were called exactly once and compression ran at page 20
	require.Len(t, rec.extractedPages, 22)
	require.Equal(t, 1, rec.extractedPages[0])
	require.Equal(t, 22, rec.extractedPages[21])
	require.Equal(t, []int{20}, rec.compressedAtPage)

	// Check rolling memory bounds on page 21 (right after page 20 compression):
	w21 := rec.lastWindows[21]
	require.Equal(t, PrevTailRunes, utf8.RuneCountInString(w21.PrevTail600), "previous page tail must be capped at 600 runes")
	require.True(t, strings.HasSuffix(w21.PrevTail600, "[END_PAGE_20]"))
	require.Len(t, w21.RecentGists, RecentGistsWindow, "recent gists window must hold last 5 pages")
	require.Equal(t, 16, w21.RecentGists[0].Page)
	require.Equal(t, 20, w21.RecentGists[4].Page)
	require.Len(t, w21.RecentNotes, RecentNotesWindow, "recent notes window must hold last 8 notes")
	require.Equal(t, 20, w21.RunningUnderstanding.ThroughPage, "running_understanding must be compressed at page 20")
	require.Equal(t, 1, w21.RunningUnderstanding.CompressionCount)
	require.NotEmpty(t, w21.RunningUnderstanding.Text)

	// 2. Verify SHA-256 tamper protection rejects modified content on resume
	tamperedPages := append([]string(nil), pages...)
	tamperedPages[10] = tamperedPages[10] + " TAMPERED"
	_, err = distiller.Distill(context.Background(), DistillRequest{
		BookID:        "sugarcane-monograph-45p",
		BookTitle:     "现代甘蔗遗传育种与高产栽培学",
		CropDomain:    "sugarcane",
		Pages:         tamperedPages,
		CheckpointDir: checkpointDir,
	})
	require.ErrorIs(t, err, ErrSHA256Mismatch)

	// 3. Resume with intact SHA-256: must skip pages 1..22 and process only pages 23..45
	recResume := newRecordingBackend()
	distillerResume := NewDistiller(recResume, checkpointDir)

	res, err := distillerResume.Distill(context.Background(), DistillRequest{
		BookID:        "sugarcane-monograph-45p",
		BookTitle:     "现代甘蔗遗传育种与高产栽培学",
		CropDomain:    "sugarcane",
		Pages:         pages,
		CheckpointDir: checkpointDir,
	})
	require.NoError(t, err)
	require.Equal(t, 22, res.ResumedFromPage)
	require.Equal(t, 45, res.ProcessedPages)
	require.Equal(t, 23, res.RunPageLLMCalls, "resume run must only invoke LLM for remaining 23 pages (23..45)")
	require.Equal(t, 45, res.TotalPageLLMCalls, "cumulative page LLM calls across interrupt + resume must equal total pages (45)")
	require.Equal(t, 23, recResume.extractedPages[0], "first page processed on resume must be page 23")
	require.Equal(t, 45, recResume.extractedPages[len(recResume.extractedPages)-1])

	// Compression must have triggered at page 40 plus final trailing fold at page 45
	require.Contains(t, recResume.compressedAtPage, 40)
	require.Equal(t, 45, res.RunningUnderstanding.ThroughPage)
	require.GreaterOrEqual(t, res.RunningUnderstanding.CompressionCount, 2)

	// Verify chapter outline summaries and Wiki draft pages
	require.Len(t, res.ChapterOutlines, 3)
	require.Equal(t, 1, res.ChapterOutlines[0].StartPage)
	require.Equal(t, 15, res.ChapterOutlines[0].EndPage)
	require.Equal(t, 16, res.ChapterOutlines[1].StartPage)
	require.Equal(t, 30, res.ChapterOutlines[1].EndPage)
	require.Equal(t, 31, res.ChapterOutlines[2].StartPage)
	require.Equal(t, 45, res.ChapterOutlines[2].EndPage)

	require.Len(t, res.WikiDraftPages, 4, "1 overview Wiki draft + 3 chapter Wiki drafts")
	for _, draft := range res.WikiDraftPages {
		require.Equal(t, res.ContentSHA256, draft.ContentSHA256)
		require.NotEmpty(t, draft.Markdown)
		require.NotEmpty(t, draft.PageCitations)
	}
	require.False(t, errors.Is(err, ErrInterrupted))
}

func TestDistillerMultiTenantIsolationAndPathConfinement(t *testing.T) {
	baseDir := t.TempDir()
	distiller := NewDistiller(NewHeuristicBackend(), baseDir)

	// 1. Same book_id across Tenant 101 and Tenant 202 with different content: zero SHA-256 collision, separate tenant_<id> dirs
	resA, err := distiller.Distill(context.Background(), DistillRequest{
		TenantID:   101,
		BookID:     "shared-sugarcane-handbook",
		BookTitle:  "Tenant A Sugarcane Handbook",
		CropDomain: "sugarcane",
		Pages:      []string{"# 第一章 桂糖42号\n亩产 6.80 吨。"},
	})
	require.NoError(t, err)

	resB, err := distiller.Distill(context.Background(), DistillRequest{
		TenantID:   202,
		BookID:     "shared-sugarcane-handbook",
		BookTitle:  "Tenant B Rice Handbook",
		CropDomain: "rice",
		Pages:      []string{"# 第一章 野香优莉丝\n亩产 0.58 吨。"},
	})
	require.NoError(t, err)
	require.NotEqual(t, resA.ContentSHA256, resB.ContentSHA256)
	require.Contains(t, resA.CheckpointPath, filepath.Join("tenant_101", "shared-sugarcane-handbook.checkpoint.json"))
	require.Contains(t, resB.CheckpointPath, filepath.Join("tenant_202", "shared-sugarcane-handbook.checkpoint.json"))

	// Tenant 303 has no checkpoint for shared-sugarcane-handbook
	_, err = distiller.LoadCheckpoint(303, "shared-sugarcane-handbook", baseDir)
	require.ErrorIs(t, err, os.ErrNotExist)

	// Fail-closed tenant_id verification if a checkpoint file belongs to another tenant
	rawCheckpointA, err := os.ReadFile(resA.CheckpointPath)
	require.NoError(t, err)
	tenant303Dir := filepath.Join(baseDir, "tenant_303")
	require.NoError(t, os.MkdirAll(tenant303Dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tenant303Dir, "shared-sugarcane-handbook.checkpoint.json"), rawCheckpointA, 0o600))

	_, err = distiller.LoadCheckpoint(303, "shared-sugarcane-handbook", baseDir)
	require.ErrorIs(t, err, ErrTenantMismatch)

	_, err = distiller.Distill(context.Background(), DistillRequest{
		TenantID: 303,
		BookID:   "shared-sugarcane-handbook",
		Pages:    []string{"# 第一章 桂糖42号\n亩产 6.80 吨。"},
	})
	require.ErrorIs(t, err, ErrTenantMismatch)

	// 2. Traversal book_id ("../../escape") stays strictly confined inside <base>/tenant_101/
	resTraversal, err := distiller.Distill(context.Background(), DistillRequest{
		TenantID:   101,
		BookID:     "../../escape",
		BookTitle:  "Traversal Attempt",
		CropDomain: "sugarcane",
		Pages:      []string{"Safe page text"},
	})
	require.NoError(t, err)

	absTenant101, err := filepath.Abs(filepath.Join(baseDir, "tenant_101"))
	require.NoError(t, err)
	rel, err := filepath.Rel(absTenant101, resTraversal.CheckpointPath)
	require.NoError(t, err)
	require.Equal(t, "escape.checkpoint.json", rel)
	_, statOutsideErr := os.Stat(filepath.Join(baseDir, "escape.checkpoint.json"))
	require.ErrorIs(t, statOutsideErr, os.ErrNotExist)

	// Direct confinement guard rejects escaping paths
	_, err = verifyPathConfinement(absTenant101, filepath.Join(absTenant101, "..", "escape.checkpoint.json"), true)
	require.ErrorIs(t, err, ErrInvalidBookPath)
}

type concurrencyAndFaultBackend struct {
	mu                  sync.Mutex
	inner               Backend
	activeInFlight      int
	maxConcurrentSeen   int
	failCompressOnceAt  int
	failedCompressCount int
	extractedPages      []int
}

func (b *concurrencyAndFaultBackend) ExtractPage(ctx context.Context, pageNum int, totalPages int, pageText string, window RollingMemoryWindow, prompt string) (PageExtraction, error) {
	b.mu.Lock()
	b.activeInFlight++
	if b.activeInFlight > b.maxConcurrentSeen {
		b.maxConcurrentSeen = b.activeInFlight
	}
	b.extractedPages = append(b.extractedPages, pageNum)
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		b.activeInFlight--
		b.mu.Unlock()
	}()
	return b.inner.ExtractPage(ctx, pageNum, totalPages, pageText, window, prompt)
}

func (b *concurrencyAndFaultBackend) CompressUnderstanding(ctx context.Context, pageNum int, totalPages int, prev RunningUnderstanding, newNotes []AgronomicNote, prompt string) (string, error) {
	b.mu.Lock()
	shouldFail := b.failCompressOnceAt == pageNum && b.failedCompressCount == 0
	if shouldFail {
		b.failedCompressCount++
	}
	b.mu.Unlock()
	if shouldFail {
		return "", errors.New("transient compression failure")
	}
	return b.inner.CompressUnderstanding(ctx, pageNum, totalPages, prev, newNotes, prompt)
}

func TestDistillerConcurrentSerializationAndCompressionFaultCheckpoint(t *testing.T) {
	baseDir := t.TempDir()
	backend := &concurrencyAndFaultBackend{
		inner:              NewHeuristicBackend(),
		failCompressOnceAt: 20,
	}
	distiller := NewDistiller(backend, baseDir)
	pages21 := buildSyntheticAgronomyMonograph(21)

	// 1. Page 20 compression fails once, but page 20 extraction MUST already be saved in checkpoint!
	_, err := distiller.Distill(context.Background(), DistillRequest{
		TenantID:   77,
		BookID:     "fault-tolerant-book",
		BookTitle:  "甘蔗病理学专著",
		CropDomain: "sugarcane",
		Pages:      pages21,
	})
	require.ErrorContains(t, err, "transient compression failure")

	cpState, err := distiller.LoadCheckpoint(77, "fault-tolerant-book", baseDir)
	require.NoError(t, err)
	require.Equal(t, 20, cpState.LastCompletedPage)
	require.Len(t, cpState.Pages, 20)
	require.NotEmpty(t, cpState.NotesSinceCompress)

	// 2. Resume completes pending page-20 compression + extracts ONLY page 21 + trailing fold
	res, err := distiller.Distill(context.Background(), DistillRequest{
		TenantID:   77,
		BookID:     "fault-tolerant-book",
		BookTitle:  "甘蔗病理学专著",
		CropDomain: "sugarcane",
		Pages:      pages21,
	})
	require.NoError(t, err)
	require.Equal(t, 20, res.ResumedFromPage)
	require.Equal(t, 1, res.RunPageLLMCalls, "pages 1..20 must not be re-extracted after compression failure")
	require.Equal(t, 21, res.ProcessedPages)
	require.Equal(t, 21, res.RunningUnderstanding.ThroughPage)

	// 3. Concurrent Distill calls on the same (tenantID, bookID) serialize cleanly without tmp file collisions
	concBackend := &concurrencyAndFaultBackend{inner: NewHeuristicBackend()}
	concDistiller := NewDistiller(concBackend, baseDir)
	shortPages := buildSyntheticAgronomyMonograph(8)

	var wg sync.WaitGroup
	errs := make([]error, 4)
	for g := 0; g < 4; g++ {
		idx := g
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[idx] = concDistiller.Distill(context.Background(), DistillRequest{
				TenantID:   88,
				BookID:     "concurrent-monograph",
				BookTitle:  "并发安全测试专著",
				CropDomain: "sugarcane",
				Pages:      shortPages,
				Reset:      idx == 0,
			})
		}()
	}
	wg.Wait()
	for _, e := range errs {
		require.NoError(t, e)
	}
	require.Equal(t, 1, concBackend.maxConcurrentSeen, "same (tenantID, bookID) Distill runs must never overlap")

	entries, err := os.ReadDir(filepath.Join(baseDir, "tenant_88"))
	require.NoError(t, err)
	for _, ent := range entries {
		require.False(t, strings.HasSuffix(ent.Name(), ".tmp"), "no leftover .tmp files should remain")
	}
}

func TestNoImplicitHeuristicAndCheckpointLockHonorsCancellation(t *testing.T) {
	dir := t.TempDir()
	_, err := NewDistiller(nil, dir).Distill(context.Background(), DistillRequest{BookID: "book", Pages: []string{"text"}})
	require.ErrorContains(t, err, "no model backend")
	path := filepath.Join(dir, "book.json")
	unlock, err := lockCheckpoint(context.Background(), path)
	require.NoError(t, err)
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err = lockCheckpoint(ctx, path)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}
