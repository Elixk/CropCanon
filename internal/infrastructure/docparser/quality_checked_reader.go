package docparser

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// Native PDF readers share the builtin parser's byte checks and page quality
// classification. Keep one authoritative implementation of the quality rules;
// a native parser's successful HTTP response is not a quality assessment.
type qualityCheckedReader struct{ native, preflight interfaces.DocReader }

func (r *qualityCheckedReader) Read(ctx context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
	if req == nil {
		return nil, fmt.Errorf("document request is required")
	}
	ext := strings.TrimPrefix(strings.ToLower(req.FileType), ".")
	if ext != "pdf" && ext != "caj" && !strings.HasSuffix(strings.ToLower(req.FileName), ".pdf") && !strings.HasSuffix(strings.ToLower(req.FileName), ".caj") {
		return r.native.Read(ctx, req)
	}
	if r.preflight == nil {
		return nil, fmt.Errorf("native PDF parsing requires docreader quality inspection")
	}
	check := *req
	check.ParserEngine = BuiltinEngineName
	check.ParserEngineOverrides = nil
	quality, err := r.preflight.Read(ctx, &check)
	if err != nil {
		return nil, err
	}
	if quality == nil {
		return nil, fmt.Errorf("docreader returned no quality assessment")
	}
	if quality.Error != "" {
		return quality, nil
	}
	if quality.Metadata["parse_risk"] == "" {
		return nil, fmt.Errorf("docreader returned no parse_risk assessment")
	}
	result, err := r.native.Read(ctx, req)
	if err != nil || result == nil || result.Error != "" {
		return result, err
	}
	if result.Metadata == nil {
		result.Metadata = make(map[string]string)
	}
	for _, key := range []string{"parse_risk", "risk_reasons", "page_classes", "page_class_counts", "parse_quality_score"} {
		if value, ok := quality.Metadata[key]; ok {
			result.Metadata[key] = value
		}
	}
	return result, nil
}
