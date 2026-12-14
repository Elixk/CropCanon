package service

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type visionDocReaderFunc func(context.Context, *types.ReadRequest) (*types.ReadResult, error)

func (f visionDocReaderFunc) Read(ctx context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
	return f(ctx, req)
}

func TestCropCanonRenderPDFPageChecksRenderedPageAndGeometry(t *testing.T) {
	var encoded bytes.Buffer
	require.NoError(t, jpeg.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 32, 16)), nil))
	called := 0
	getFile := func(_ context.Context, id string) (io.ReadCloser, string, error) {
		require.Equal(t, "doc1", id)
		return io.NopCloser(bytes.NewBufferString("original PDF bytes")), "original.pdf", nil
	}
	marker := "3"
	reader := visionDocReaderFunc(func(_ context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
		called++
		require.Equal(t, cropCanonPDFPageFileType, req.FileType)
		require.Equal(t, "3", req.ParserEngineOverrides["page"])
		require.Equal(t, "original PDF bytes", string(req.FileContent))
		require.Empty(t, req.URL)
		return &types.ReadResult{Metadata: map[string]string{"cropcanon_rendered_page": marker},
			ImageRefs: []types.ImageRef{{MimeType: "image/jpeg", ImageData: encoded.Bytes()}}}, nil
	})
	img, err := renderCropCanonPDFPage(t.Context(), getFile, reader, "doc1", 3)
	require.NoError(t, err)
	require.Equal(t, encoded.Bytes(), img)
	marker = "1"
	_, err = renderCropCanonPDFPage(t.Context(), getFile, reader, "doc1", 3)
	require.ErrorContains(t, err, "requested PDF page")
	marker = "3"
	encoded.Reset()
	encoded.WriteString("not a JPEG")
	_, err = renderCropCanonPDFPage(t.Context(), getFile, reader, "doc1", 3)
	require.ErrorContains(t, err, "invalid PDF page geometry")
	require.Equal(t, 3, called)
}

type visionPageReaderFunc func(context.Context, string, int) ([]byte, error)

func (f visionPageReaderFunc) RenderCropCanonPDFPage(ctx context.Context, id string, page int) ([]byte, error) {
	return f(ctx, id, page)
}

type callerScopedVisionModels struct {
	interfaces.ModelService
	t *testing.T
	m vlm.VLM
}

func (m callerScopedVisionModels) GetVLMModel(ctx context.Context, id string) (vlm.VLM, error) {
	require.EqualValues(m.t, 11, types.MustTenantIDFromContext(ctx))
	require.Equal(m.t, "tenant-vision", id)
	return m.m, nil
}

type visionPrediction struct {
	vlm.VLM
	t *testing.T
}

func (p visionPrediction) PredictWithOptions(ctx context.Context, images [][]byte, prompt string, opts *vlm.PredictOptions) (string, error) {
	require.EqualValues(p.t, 11, types.MustTenantIDFromContext(ctx))
	require.Equal(p.t, [][]byte{[]byte("page pixels")}, images)
	require.Contains(p.t, prompt, "Read Table 2")
	require.False(p.t, *opts.Thinking)
	return "Table 2 is visible; the third column is unreadable.", nil
}

func TestCropCanonVisionInspectorUsesCallerModelAndSourceOwnerStorage(t *testing.T) {
	s := &agentService{modelService: callerScopedVisionModels{t: t, m: visionPrediction{t: t}}}
	called := false
	reader := visionPageReaderFunc(func(ctx context.Context, id string, page int) ([]byte, error) {
		called = true
		require.EqualValues(t, 22, types.MustTenantIDFromContext(ctx))
		require.Equal(t, "doc1", id)
		require.Equal(t, 5, page)
		return []byte("page pixels"), nil
	})
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(11))
	result, err := s.cropCanonVisionInspector(reader, &types.AgentConfig{VLMModelID: "tenant-vision"}).InspectPage(ctx,
		tools.PageVisionRequest{KnowledgeID: "doc1", TenantID: 22, Page: 5, Question: "Read Table 2"})
	require.NoError(t, err)
	require.True(t, called)
	require.Contains(t, result.VisionSummary, "unreadable")
	badReader := visionPageReaderFunc(func(context.Context, string, int) ([]byte, error) { return nil, fmt.Errorf("missing PDF") })
	_, err = s.cropCanonVisionInspector(badReader, &types.AgentConfig{VLMModelID: "tenant-vision"}).InspectPage(ctx,
		tools.PageVisionRequest{KnowledgeID: "doc1", TenantID: 22, Page: 5})
	require.ErrorContains(t, err, "missing PDF")
}

type countingVisionPrediction struct {
	vlm.VLM
	calls int
}

func (p *countingVisionPrediction) PredictWithOptions(context.Context, [][]byte, string, *vlm.PredictOptions) (string, error) {
	p.calls++
	if p.calls == 1 {
		return "", fmt.Errorf("unavailable")
	}
	return fmt.Sprintf("result %d", p.calls), nil
}

func TestCropCanonVisionCacheScopeAndRetry(t *testing.T) {
	model := &countingVisionPrediction{}
	s := &agentService{modelService: callerScopedVisionModels{t: t, m: model}}
	image := "pixels"
	reader := visionPageReaderFunc(func(_ context.Context, _ string, _ int) ([]byte, error) {
		if image == "" {
			return nil, fmt.Errorf("access denied")
		}
		return []byte(image), nil
	})
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(11))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "a")
	request := tools.PageVisionRequest{KnowledgeID: "d", TenantID: 22, Page: 5, Question: "图中单位"}
	inspect := func(want int) {
		result, err := s.cropCanonVisionInspector(reader, &types.AgentConfig{VLMModelID: "tenant-vision"}).InspectPage(ctx, request)
		if want == 0 {
			require.Error(t, err)
			return
		}
		require.NoError(t, err)
		require.Equal(t, request.Page, result.Page)
		require.Equal(t, fmt.Sprintf("result %d", want), result.VisionSummary)
	}
	inspect(0)
	inspect(2)
	inspect(2)
	image = ""
	inspect(0)
	image = "new pixels"
	inspect(3)
	request.Question = "图中数值"
	inspect(4)
	request.Page++
	inspect(5)
	request.TenantID++
	inspect(6)
	ctx = context.WithValue(ctx, types.UserIDContextKey, "b")
	inspect(7)
	inspect(7)
	require.Equal(t, 7, model.calls)
}
