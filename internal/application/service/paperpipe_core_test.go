package service

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"fmt"
	"mime/multipart"
	"strings"
	"testing"

	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

const paperPipeBody = "%PDF-1.7\nsynthetic\n%%EOF"

func paperPipeMetadata(body string) map[string]string {
	return map[string]string{
		"paperpipe_canonical_id": "sample",
		"paperpipe_topic":        "test",
		"paperpipe_sha256":       fmt.Sprintf("%x", sha256.Sum256([]byte(body))),
	}
}

func TestPaperPipeVerifyPDF(t *testing.T) {
	for _, body := range []string{paperPipeBody, "not a PDF"} {
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		part, err := writer.CreateFormFile("file", "paper.pdf")
		require.NoError(t, err)
		_, err = part.Write([]byte(body))
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		form, err := multipart.NewReader(&buf, writer.Boundary()).ReadForm(1024)
		require.NoError(t, err)
		file := form.File["file"][0]
		meta := paperPipeMetadata(body)
		hash, digest, err := verifyPaperPipePDF(file, "paper.PDF", meta)
		if body != paperPipeBody {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, fmt.Sprintf("%x", md5.Sum([]byte(body))), hash)
		require.Equal(t, meta["paperpipe_sha256"], digest)
		_, _, err = verifyPaperPipePDF(file, "paper.txt", meta)
		require.Error(t, err)
		_, _, err = verifyPaperPipePDF(file, "paper.pdf", paperPipeMetadata("different"))
		require.Error(t, err)
	}
}

func TestPaperPipeLegacyReplayAndDOIReview(t *testing.T) {
	metadata := paperPipeMetadata(paperPipeBody)
	digest := metadata["paperpipe_sha256"]
	hash := fmt.Sprintf("%x", md5.Sum([]byte(paperPipeBody)))
	legacy := types.Knowledge{
		ID: "legacy", TenantID: 1, KnowledgeBaseID: "kb-1", Type: "file", FileType: "PDF",
		FileSize: int64(len(paperPipeBody)), FileHash: hash, ParseStatus: types.ParseStatusFailed,
		Metadata: types.JSON(fmt.Sprintf(`{"p0_sha256":"%s","doi":"DOI: 10.1234/ABC"}`, digest)),
	}
	rows := []*types.Knowledge{&legacy}
	upload := func(body string) (*types.Knowledge, error) {
		return matchPaperPipeReplay(rows, 1, "kb-1", fmt.Sprintf("%x", md5.Sum([]byte(body))),
			fmt.Sprintf("%x", sha256.Sum256([]byte(body))), int64(len(body)), paperPipeDOI("https://doi.org/10.1234/abc"))
	}
	var duplicate *types.DuplicateKnowledgeError
	for _, status := range []string{types.ParseStatusFailed, types.ParseStatusDeleting, types.ParseStatusCancelled} {
		legacy.ParseStatus = status
		row, err := upload(paperPipeBody)
		require.ErrorAs(t, err, &duplicate)
		require.Equal(t, legacy.ID, row.ID)
		require.Equal(t, status, row.ParseStatus)
	}
	_, err := upload(paperPipeBody + "v2")
	var conflict *werrors.AppError
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, 409, conflict.HTTPCode)
	require.Contains(t, conflict.Message, "DOI")
	active := legacy
	active.ID, active.ParseStatus = "active", types.ParseStatusCompleted
	rows = append(rows, &active)
	row, err := upload(paperPipeBody)
	require.ErrorAs(t, err, &duplicate)
	require.Equal(t, active.ID, row.ID)
	rows = rows[:1]
	legacy.FileHash = strings.Repeat("0", 32)
	_, err = upload(paperPipeBody)
	require.ErrorAs(t, err, &conflict)
	require.Contains(t, conflict.Message, "指纹")
	legacy.TenantID = 2
	row, err = upload(paperPipeBody)
	require.NoError(t, err)
	require.Nil(t, row)
	legacy.TenantID, legacy.KnowledgeBaseID = 1, "other"
	row, err = upload(paperPipeBody)
	require.NoError(t, err)
	require.Nil(t, row)
}
