package docparser

import (
	"context"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"testing"
)

type qualityReaderFunc struct {
	interfaces.DocReader
	read func(*types.ReadRequest) *types.ReadResult
}

func (f qualityReaderFunc) Read(_ context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
	return f.read(req), nil
}
func TestQualityCheckedNativeReader(t *testing.T) {
	calls := 0
	native := qualityReaderFunc{read: func(*types.ReadRequest) *types.ReadResult {
		calls++
		return &types.ReadResult{MarkdownContent: "native", Metadata: map[string]string{"parse_risk": "false"}}
	}}
	for _, reject := range []string{"ERR_PDF_INVALID_MAGIC", "ERR_CNKI_CAJ_UNSUPPORTED"} {
		reader := &qualityCheckedReader{native: native, preflight: qualityReaderFunc{read: func(req *types.ReadRequest) *types.ReadResult {
			require.Equal(t, BuiltinEngineName, req.ParserEngine)
			require.Nil(t, req.ParserEngineOverrides)
			return &types.ReadResult{Error: reject}
		}}}
		result, err := reader.Read(context.Background(), &types.ReadRequest{FileType: "pdf"})
		require.NoError(t, err)
		require.Equal(t, reject, result.Error)
		require.Zero(t, calls)
	}
	reader := &qualityCheckedReader{native: native, preflight: qualityReaderFunc{read: func(*types.ReadRequest) *types.ReadResult {
		return &types.ReadResult{Metadata: map[string]string{"parse_risk": "true", "page_classes": `{"1":"SCAN"}`}}
	}}}
	result, err := reader.Read(context.Background(), &types.ReadRequest{FileType: "pdf"})
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.Equal(t, "native", result.MarkdownContent)
	require.Equal(t, "true", result.Metadata["parse_risk"])
	reader.preflight = nil
	_, err = reader.Read(context.Background(), &types.ReadRequest{FileType: "pdf"})
	require.Error(t, err)
	require.Equal(t, 1, calls)
}
