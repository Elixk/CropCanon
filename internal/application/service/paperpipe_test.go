package service

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"testing"
	"time"

	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type paperPipeRepoStub struct {
	createKnowledgeFileRepoStub
	rows           []*types.Knowledge
	updatedColumns []string
}

func (r *paperPipeRepoStub) UpdateKnowledgeColumn(_ context.Context, _ string, column string, _ any) error {
	r.updatedColumns = append(r.updatedColumns, column)
	return nil
}

func (r *paperPipeRepoStub) ListPaperPipeCandidates(_ context.Context, tenantID uint64, kbID, hash, digest, doi string) ([]*types.Knowledge, error) {
	if tenantID != 1 || kbID != "kb-1" {
		return nil, fmt.Errorf("unexpected scope: %d %s", tenantID, kbID)
	}
	if r.createdKnowledge != nil {
		return []*types.Knowledge{r.createdKnowledge}, nil
	}
	return r.rows, nil
}

func newPaperPipeTestService(repo *paperPipeRepoStub) *knowledgeService {
	return &knowledgeService{
		repo:      repo,
		kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb-1"}},
		fileSvc:   &createKnowledgeFileServiceStub{},
		task:      &createKnowledgeTaskEnqueuerStub{},
	}
}

type paperPipeStorageSpy struct {
	createKnowledgeFileServiceStub
	name string
}

func (s *paperPipeStorageSpy) SaveFile(ctx context.Context, file *multipart.FileHeader, tenantID uint64, knowledgeID string) (string, error) {
	s.name = file.Filename
	return s.createKnowledgeFileServiceStub.SaveFile(ctx, file, tenantID, knowledgeID)
}

type paperPipeTaskSpy struct {
	createKnowledgeTaskEnqueuerStub
	payload []byte
}

func (s *paperPipeTaskSpy) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	s.payload = task.Payload()
	return s.createKnowledgeTaskEnqueuerStub.Enqueue(task, opts...)
}

func TestPaperPipeDisplayNameDoesNotReachStorageAndParserLogs(t *testing.T) {
	for _, marked := range []bool{true, false} {
		svc := newPaperPipeTestService(&paperPipeRepoStub{})
		storage, task := &paperPipeStorageSpy{}, &paperPipeTaskSpy{}
		svc.fileSvc, svc.task = storage, task
		const name = "source-title.pdf"
		file := newMultipartFileHeader(t, name, paperPipeBody)
		var meta map[string]string
		if marked {
			meta = paperPipeMetadata(paperPipeBody)
		}
		row, err := svc.CreateKnowledgeFromFile(newCreateKnowledgeFileContext(), "kb-1", file, meta, nil, "", nil, "", nil)
		require.NoError(t, err)
		require.Equal(t, name, file.Filename)
		require.Equal(t, name, row.FileName)
		require.Equal(t, name, row.Title)
		want := name
		if marked {
			want = row.ID + ".pdf"
		}
		var payload types.DocumentProcessPayload
		require.NoError(t, json.Unmarshal(task.payload, &payload))
		require.Equal(t, want, storage.name)
		require.Equal(t, want, payload.FileName)
	}
}

func TestPaperPipeConcurrentReplay(t *testing.T) {
	repo := &paperPipeRepoStub{}
	svc := newPaperPipeTestService(repo)
	type result struct {
		row *types.Knowledge
		err error
	}
	const count = 8
	start := make(chan struct{})
	results := make(chan result, count)
	for i := range count {
		file := newMultipartFileHeader(t, fmt.Sprintf("paper-%d.pdf", i), paperPipeBody)
		go func() {
			<-start
			row, err := svc.CreateKnowledgeFromFile(newCreateKnowledgeFileContext(), "kb-1", file,
				paperPipeMetadata(paperPipeBody), nil, "", nil, "", nil)
			results <- result{row, err}
		}()
	}
	close(start)
	var duplicates int
	var rows []*types.Knowledge
	for range count {
		got := <-results
		if got.err != nil {
			var duplicate *types.DuplicateKnowledgeError
			require.ErrorAs(t, got.err, &duplicate)
			duplicates++
		}
		rows = append(rows, got.row)
	}
	require.Equal(t, count-1, duplicates)
	require.Equal(t, 1, repo.createCalls)
	require.Empty(t, repo.updatedColumns)
	require.Equal(t, 1, svc.fileSvc.(*createKnowledgeFileServiceStub).saveCalls)
	require.Equal(t, 1, svc.task.(*createKnowledgeTaskEnqueuerStub).calls)
	for _, row := range rows {
		require.NotNil(t, row)
		require.Equal(t, repo.createdKnowledge.ID, row.ID)
		require.Equal(t, repo.createdKnowledge.CreatedAt, row.CreatedAt)
		require.Equal(t, fmt.Sprintf("%x", md5.Sum([]byte(paperPipeBody))), row.FileHash)
	}
}

func TestPaperPipeExistingReplayPreservesCreatedAt(t *testing.T) {
	createdAt := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	existing := &types.Knowledge{
		ID: "original", TenantID: 1, KnowledgeBaseID: "kb-1", Type: "file",
		FileName: "original.pdf", FileType: "pdf", FileSize: int64(len(paperPipeBody)),
		FileHash:    fmt.Sprintf("%x", md5.Sum([]byte(paperPipeBody))),
		ParseStatus: types.ParseStatusCompleted, CreatedAt: createdAt,
	}
	repo := &paperPipeRepoStub{rows: []*types.Knowledge{existing}}
	svc := newPaperPipeTestService(repo)
	row, err := svc.CreateKnowledgeFromFile(newCreateKnowledgeFileContext(), "kb-1",
		newMultipartFileHeader(t, "renamed.pdf", paperPipeBody), paperPipeMetadata(paperPipeBody),
		nil, "", nil, "", nil)
	var duplicate *types.DuplicateKnowledgeError
	require.ErrorAs(t, err, &duplicate)
	require.NotNil(t, row)
	require.Equal(t, "original", row.ID)
	require.Equal(t, createdAt, row.CreatedAt)
	require.Equal(t, createdAt, existing.CreatedAt)
	require.Empty(t, repo.updatedColumns)
	require.Zero(t, repo.createCalls)
	require.Zero(t, svc.fileSvc.(*createKnowledgeFileServiceStub).saveCalls)
	require.Zero(t, svc.task.(*createKnowledgeTaskEnqueuerStub).calls)
}

func TestPaperPipeRejectsInvalidUploadBeforeStorage(t *testing.T) {
	for _, tc := range []struct{ name, body, hashed string }{
		{"spoof.pdf", "not a PDF", "not a PDF"},
		{"mismatch.pdf", paperPipeBody, "different"},
		{"wrong.txt", paperPipeBody, paperPipeBody},
	} {
		repo := &paperPipeRepoStub{}
		svc := newPaperPipeTestService(repo)
		_, err := svc.CreateKnowledgeFromFile(newCreateKnowledgeFileContext(), "kb-1",
			newMultipartFileHeader(t, tc.name, tc.body), paperPipeMetadata(tc.hashed), nil, "", nil, "", nil)
		var appErr *werrors.AppError
		require.ErrorAs(t, err, &appErr)
		require.Equal(t, 400, appErr.HTTPCode)
		require.Zero(t, svc.fileSvc.(*createKnowledgeFileServiceStub).saveCalls)
		require.Zero(t, repo.createCalls)
	}
}
