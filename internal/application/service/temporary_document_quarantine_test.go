package service

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type quarantineAttachmentFile struct{ interfaces.FileService }

func (quarantineAttachmentFile) GetFile(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("%PDF-test")), nil
}

type quarantineAttachmentReader struct {
	interfaces.DocumentReader
	result *types.ReadResult
}

func (r quarantineAttachmentReader) Read(context.Context, *types.ReadRequest) (*types.ReadResult, error) {
	return r.result, nil
}

func TestTemporaryDocumentCannotInjectQuarantinedOrFailedParse(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result *types.ReadResult
		want   string
	}{
		{"nil", nil, "no result"},
		{"preflight", &types.ReadResult{MarkdownContent: "unsafe", Error: "ERR_PDF_INVALID_MAGIC"}, "ERR_PDF_INVALID_MAGIC"},
		{"risk", &types.ReadResult{MarkdownContent: "unsafe", Metadata: map[string]string{"parse_risk": "true"}}, "ParseRisk"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &temporaryDocumentService{fileService: quarantineAttachmentFile{}, documentReader: quarantineAttachmentReader{result: tc.result}, requireQualityInspection: true}
			content, images, _, err := s.parse(context.Background(), &types.TemporaryDocument{FileType: "pdf", FileName: "test.pdf"})
			require.ErrorContains(t, err, tc.want)
			require.Empty(t, content)
			require.Empty(t, images)
		})
	}
}
