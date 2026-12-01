// SPDX-License-Identifier: MIT
// Package quarantine implements CropCanon's ParseRisk document assessment,
// Knowledge.Metadata persistence, deterministic quarantine tag binding, and
// audit-mode retrieval filter helpers (inspired by Quivr's MIT quarantine contract).
package quarantine

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// ParseRiskTagID is the deterministic tag identifier bound onto chunks and
	// vector/BM25 index rows of documents flagged with parse_risk=true.
	ParseRiskTagID = types.DefaultParseRiskTagID

	MetadataKeyParseRisk         = "parse_risk"
	MetadataKeyParseQualityScore = "parse_quality_score"
	MetadataKeyRiskReasons       = "risk_reasons"
	MetadataKeyQuarantineTagID   = "quarantine_tag_id"
	MetadataKeyParseEngine       = "parse_engine"
	MetadataKeySectionStats      = "section_stats"
	MetadataKeyPageClasses       = "page_classes"
	MetadataKeyDOI               = "doi"
	MetadataKeyPMID              = "pmid"
)

// Assessment captures structured parsing quality and quarantine status for one document.
type Assessment struct {
	ParseRisk         bool              `json:"parse_risk"`
	ParseQualityScore float64           `json:"parse_quality_score"`
	RiskReasons       []string          `json:"risk_reasons"`
	QuarantineTagID   string            `json:"quarantine_tag_id,omitempty"`
	ParseEngine       string            `json:"parse_engine,omitempty"`
	DOI               string            `json:"doi,omitempty"`
	PMID              string            `json:"pmid,omitempty"`
	SectionStats      map[string]any    `json:"section_stats,omitempty"`
	PageClasses       map[string]string `json:"page_classes,omitempty"`
}

// EvaluateFromReadMetadata extracts a normalized ParseRisk Assessment from
// DocReader / external parser ReadResult.Metadata strings.
func EvaluateFromReadMetadata(meta map[string]string) Assessment {
	a := Assessment{
		ParseRisk:         false,
		ParseQualityScore: 1.0,
		RiskReasons:       []string{},
	}
	if len(meta) == 0 {
		return a
	}

	if raw := strings.ToLower(strings.TrimSpace(meta[MetadataKeyParseRisk])); raw == "true" || raw == "1" || raw == "yes" {
		a.ParseRisk = true
	}

	if raw := strings.TrimSpace(meta[MetadataKeyRiskReasons]); raw != "" && raw != "[]" {
		a.RiskReasons = parseReasons(raw)
		if len(a.RiskReasons) > 0 && strings.TrimSpace(meta[MetadataKeyParseRisk]) == "" {
			a.ParseRisk = true
		}
	}

	if raw := strings.TrimSpace(meta[MetadataKeyParseQualityScore]); raw != "" {
		if score, err := strconv.ParseFloat(raw, 64); err == nil && !math.IsNaN(score) && !math.IsInf(score, 0) {
			a.ParseQualityScore = clamp01(score)
		}
	} else if a.ParseRisk {
		a.ParseQualityScore = 0.5
	}

	a.ParseEngine = strings.TrimSpace(meta[MetadataKeyParseEngine])
	a.DOI = strings.TrimSpace(meta[MetadataKeyDOI])
	a.PMID = strings.TrimSpace(meta[MetadataKeyPMID])

	if raw := strings.TrimSpace(meta[MetadataKeySectionStats]); raw != "" {
		var stats map[string]any
		if err := json.Unmarshal([]byte(raw), &stats); err == nil && len(stats) > 0 {
			a.SectionStats = stats
		}
	}
	if raw := strings.TrimSpace(meta[MetadataKeyPageClasses]); raw != "" {
		var classes map[string]string
		if err := json.Unmarshal([]byte(raw), &classes); err == nil && len(classes) > 0 {
			a.PageClasses = classes
		}
	}

	if a.ParseRisk {
		a.QuarantineTagID = ParseRiskTagID
	}
	return a
}

// ApplyToKnowledge merges ParseRisk assessment fields into knowledge.Metadata
// without clobbering unrelated ingestion keys (e.g. datasource_id, external_id).
// Returns the deterministic quarantine TagID (ParseRiskTagID when risky, "" otherwise).
func ApplyToKnowledge(knowledge *types.Knowledge, a Assessment) (string, error) {
	if knowledge == nil {
		return "", nil
	}
	existing := make(map[string]any)
	if len(knowledge.Metadata) > 0 {
		if err := json.Unmarshal(knowledge.Metadata, &existing); err != nil {
			existing = make(map[string]any)
		}
	}

	reasons := a.RiskReasons
	if reasons == nil {
		reasons = []string{}
	}
	existing[MetadataKeyParseRisk] = a.ParseRisk
	existing[MetadataKeyParseQualityScore] = math.Round(clamp01(a.ParseQualityScore)*10000) / 10000
	existing[MetadataKeyRiskReasons] = reasons

	tagID := ""
	if a.ParseRisk {
		tagID = a.QuarantineTagID
		if tagID == "" {
			tagID = ParseRiskTagID
		}
		existing[MetadataKeyQuarantineTagID] = tagID
	} else {
		delete(existing, MetadataKeyQuarantineTagID)
	}

	if a.ParseEngine != "" {
		existing[MetadataKeyParseEngine] = a.ParseEngine
	}
	if a.DOI != "" {
		existing[MetadataKeyDOI] = a.DOI
	}
	if a.PMID != "" {
		existing[MetadataKeyPMID] = a.PMID
	}
	if len(a.SectionStats) > 0 {
		existing[MetadataKeySectionStats] = a.SectionStats
	}
	if len(a.PageClasses) > 0 {
		existing[MetadataKeyPageClasses] = a.PageClasses
	}

	encoded, err := json.Marshal(existing)
	if err != nil {
		return "", fmt.Errorf("marshal knowledge parse risk metadata: %w", err)
	}
	knowledge.Metadata = types.JSON(encoded)
	return tagID, nil
}

// ExtractFromKnowledge reads ParseRisk fields back out of knowledge.Metadata.
func ExtractFromKnowledge(knowledge *types.Knowledge) Assessment {
	a := Assessment{
		ParseQualityScore: 1.0,
		RiskReasons:       []string{},
	}
	if knowledge == nil || len(knowledge.Metadata) == 0 {
		return a
	}
	var raw map[string]any
	if err := json.Unmarshal(knowledge.Metadata, &raw); err != nil {
		return a
	}
	if v, ok := raw[MetadataKeyParseRisk]; ok {
		switch b := v.(type) {
		case bool:
			a.ParseRisk = b
		case string:
			a.ParseRisk = strings.EqualFold(strings.TrimSpace(b), "true")
		}
	}
	if v, ok := raw[MetadataKeyParseQualityScore]; ok {
		switch n := v.(type) {
		case float64:
			a.ParseQualityScore = clamp01(n)
		case string:
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil {
				a.ParseQualityScore = clamp01(parsed)
			}
		}
	}
	if v, ok := raw[MetadataKeyRiskReasons]; ok {
		switch list := v.(type) {
		case []any:
			for _, item := range list {
				if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
					a.RiskReasons = append(a.RiskReasons, s)
				}
			}
		case string:
			a.RiskReasons = parseReasons(list)
		}
	}
	if v, ok := raw[MetadataKeyQuarantineTagID].(string); ok {
		a.QuarantineTagID = strings.TrimSpace(v)
	}
	if a.ParseRisk && a.QuarantineTagID == "" {
		a.QuarantineTagID = ParseRiskTagID
	}
	return a
}

// ResolveChunkTagID returns the effective TagID for any chunk or index entry
// belonging to knowledge. Whenever knowledge is marked ParseRisk=true, the
// quarantine TagID ("parse_risk") takes precedence so downstream indexing,
// multimodal child creation, question generation, summary indexing, or chunk
// re-indexing never clears embeddings.tag_id back to "".
func ResolveChunkTagID(knowledge *types.Knowledge, chunkTagID string) string {
	if knowledge != nil {
		if a := ExtractFromKnowledge(knowledge); a.ParseRisk {
			if a.QuarantineTagID != "" {
				return a.QuarantineTagID
			}
			return ParseRiskTagID
		}
	}
	return strings.TrimSpace(chunkTagID)
}

// ApplyRetrievalFilter configures ExcludeTagIDs on params according to auditMode:
//   - auditMode == false: injects ParseRiskTagID into ExcludeTagIDs (SQL WHERE before LIMIT)
//   - auditMode == true:  omits ParseRiskTagID so quarantined documents can be recalled
func ApplyRetrievalFilter(params *types.RetrieveParams, auditMode bool, extraExcludeTagIDs ...string) {
	if params == nil {
		return
	}
	params.AuditMode = auditMode
	for _, id := range extraExcludeTagIDs {
		id = strings.TrimSpace(id)
		if id != "" && !slices.Contains(params.ExcludeTagIDs, id) {
			params.ExcludeTagIDs = append(params.ExcludeTagIDs, id)
		}
	}
	params.ApplyParseRiskFilter(ParseRiskTagID)
}

// AnnotateSearchResult ensures ParseRisk status and risk_reasons are surfaced
// explicitly on a SearchResult's Metadata (especially for audit_mode=true queries).
func AnnotateSearchResult(result *types.SearchResult, knowledge *types.Knowledge) {
	if result == nil || knowledge == nil {
		return
	}
	a := ExtractFromKnowledge(knowledge)
	if !a.ParseRisk && len(a.RiskReasons) == 0 {
		return
	}
	if result.Metadata == nil {
		result.Metadata = map[string]string{}
	}
	result.Metadata[MetadataKeyParseRisk] = strconv.FormatBool(a.ParseRisk)
	result.Metadata[MetadataKeyParseQualityScore] = strconv.FormatFloat(a.ParseQualityScore, 'f', 4, 64)
	if encoded, err := json.Marshal(a.RiskReasons); err == nil {
		result.Metadata[MetadataKeyRiskReasons] = string(encoded)
	}
	if a.QuarantineTagID != "" {
		result.Metadata[MetadataKeyQuarantineTagID] = a.QuarantineTagID
	}
}

// IsParseRiskResult reports whether a hydrated SearchResult carries a ParseRisk
// quarantine marker via Metadata or QuarantineTagID.
func IsParseRiskResult(result *types.SearchResult) bool {
	if result == nil || len(result.Metadata) == 0 {
		return false
	}
	if raw := strings.ToLower(strings.TrimSpace(result.Metadata[MetadataKeyParseRisk])); raw == "true" || raw == "1" || raw == "yes" {
		return true
	}
	if strings.TrimSpace(result.Metadata[MetadataKeyQuarantineTagID]) == ParseRiskTagID {
		return true
	}
	return false
}

func parseReasons(raw string) []string {
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err == nil {
		return cleanReasons(list)
	}
	// Handle legacy Python list repr e.g. "['reason_a', 'reason_b']"
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		inner := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		if inner == "" {
			return []string{}
		}
		parts := strings.Split(inner, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.Trim(strings.TrimSpace(p), `"'`)
			if p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	return cleanReasons(strings.Split(trimmed, ";"))
}

func cleanReasons(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		s := strings.TrimSpace(item)
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
