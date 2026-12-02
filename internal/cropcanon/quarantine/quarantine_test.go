package quarantine

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestEvaluateAndApplyParseRiskMetadata(t *testing.T) {
	a := EvaluateFromReadMetadata(map[string]string{
		"parse_risk":          "true",
		"parse_quality_score": "0.38",
		"risk_reasons":        `["page_2:GARBLED:pua_span_garbled","page_3:SCAN:vlm_unavailable"]`,
		"parse_engine":        "builtin",
		"doi":                 "10.1016/j.fcr.2025.109412",
	})
	require.True(t, a.ParseRisk)
	require.InDelta(t, 0.38, a.ParseQualityScore, 1e-6)
	require.Equal(t, ParseRiskTagID, a.QuarantineTagID)
	require.Equal(t, []string{"page_2:GARBLED:pua_span_garbled", "page_3:SCAN:vlm_unavailable"}, a.RiskReasons)

	knowledge := &types.Knowledge{
		ID:       "doc-scan-1",
		Metadata: types.JSON(`{"datasource_id":"ds-1","external_id":"ext-99"}`),
	}
	tagID, err := ApplyToKnowledge(knowledge, a)
	require.NoError(t, err)
	require.Equal(t, ParseRiskTagID, tagID)

	// Existing metadata preserved alongside ParseRisk fields
	var stored map[string]any
	require.NoError(t, json.Unmarshal(knowledge.Metadata, &stored))
	require.Equal(t, "ds-1", stored["datasource_id"])
	require.Equal(t, true, stored["parse_risk"])
	require.Equal(t, 0.38, stored["parse_quality_score"])
	require.Equal(t, ParseRiskTagID, stored["quarantine_tag_id"])

	roundtrip := ExtractFromKnowledge(knowledge)
	require.True(t, roundtrip.ParseRisk)
	require.Equal(t, a.RiskReasons, roundtrip.RiskReasons)

	// Reparse fixes the document -> quarantine tag is cleared
	cleanTag, err := ApplyToKnowledge(knowledge, EvaluateFromReadMetadata(map[string]string{
		"parse_risk":          "false",
		"parse_quality_score": "0.99",
		"risk_reasons":        "[]",
	}))
	require.NoError(t, err)
	require.Empty(t, cleanTag)
	require.False(t, ExtractFromKnowledge(knowledge).ParseRisk)
}

func TestApplyRetrievalFilterAndAnnotateSearchResult(t *testing.T) {
	// audit_mode=false injects ParseRiskTagID into ExcludeTagIDs
	p := types.RetrieveParams{}
	ApplyRetrievalFilter(&p, false)
	require.False(t, p.AuditMode)
	require.Contains(t, p.ExcludeTagIDs, ParseRiskTagID)

	// audit_mode=true omits ParseRiskTagID while preserving unrelated exclusions
	pAudit := types.RetrieveParams{ExcludeTagIDs: []string{ParseRiskTagID, "custom-excluded"}}
	ApplyRetrievalFilter(&pAudit, true)
	require.True(t, pAudit.AuditMode)
	require.NotContains(t, pAudit.ExcludeTagIDs, ParseRiskTagID)
	require.Contains(t, pAudit.ExcludeTagIDs, "custom-excluded")

	knowledge := &types.Knowledge{
		ID: "doc-risk",
		Metadata: types.JSON(`{
			"parse_risk": true,
			"parse_quality_score": 0.41,
			"risk_reasons": ["page_4:GARBLED:pua_span_garbled"]
		}`),
	}
	sr := &types.SearchResult{ID: "chunk-1", KnowledgeID: "doc-risk"}
	AnnotateSearchResult(sr, knowledge)
	require.Equal(t, "true", sr.Metadata["parse_risk"])
	require.Equal(t, "0.4100", sr.Metadata["parse_quality_score"])
	require.Contains(t, sr.Metadata["risk_reasons"], "page_4:GARBLED:pua_span_garbled")
}

func TestResolveChunkTagIDPrecedence(t *testing.T) {
	quarantined := &types.Knowledge{
		ID:       "doc-risk",
		Metadata: types.JSON(`{"parse_risk":true,"parse_quality_score":0.3}`),
	}
	clean := &types.Knowledge{
		ID:       "doc-clean",
		Metadata: types.JSON(`{"parse_risk":false,"parse_quality_score":0.99}`),
	}

	// Quarantined knowledge always resolves to ParseRiskTagID regardless of empty or other chunk tag.
	require.Equal(t, ParseRiskTagID, ResolveChunkTagID(quarantined, ""))
	require.Equal(t, ParseRiskTagID, ResolveChunkTagID(quarantined, "user-tag"))

	// Clean or nil knowledge preserves the chunk's own TagID.
	require.Equal(t, "user-tag", ResolveChunkTagID(clean, "user-tag"))
	require.Empty(t, ResolveChunkTagID(clean, ""))
	require.Equal(t, "user-tag", ResolveChunkTagID(nil, " user-tag "))
}

func TestLegacyKnowledgeMetadataUsesCanonicalQuarantineOnReadAndReindex(t *testing.T) {
	for _, metadata := range []string{`{"parse_risk":" \tYES "}`, `{"parse_risk":1}`, `{"risk_reasons":["unreadable page"]}`} {
		k := &types.Knowledge{Metadata: types.JSON(metadata)}
		require.True(t, ExtractFromKnowledge(k).ParseRisk)
		require.Equal(t, ParseRiskTagID, ResolveChunkTagID(k, "user-tag"))
	}
	clean := &types.Knowledge{Metadata: types.JSON(`{"parse_risk":false,"risk_reasons":["used recovery route"]}`)}
	require.False(t, ExtractFromKnowledge(clean).ParseRisk)
	require.Equal(t, "user-tag", ResolveChunkTagID(clean, "user-tag"))
}
