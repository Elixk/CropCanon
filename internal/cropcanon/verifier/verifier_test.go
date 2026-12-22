// SPDX-License-Identifier: MIT
package verifier

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestEvidenceGatePresentationDoesNotChangeQuestion(t *testing.T) {
	const question = "仅依据选中的甘蔗统计数据，2023年甘蔗生产统计涉及哪些指标？"
	const format = "请列出两项并标明出处。只回答材料支持的内容，限100字。"
	entries := []*EvidenceEntry{{
		Title:   "2023年甘蔗总产量、收获面积、单产",
		Content: "总产量（万吨） | 收获面积（千公顷） | 单产（千克/公顷）",
	}}
	plain := EvaluateEvidenceGate(question, entries, GateOptions{})
	require.False(t, plain.Abstain, plain.Reason)
	formatted := EvaluateEvidenceGate(question+format, entries, GateOptions{})
	require.False(t, formatted.Abstain, formatted.Reason)
	require.Equal(t, plain.Stats, formatted.Stats)
	require.Equal(t, plain.KeptEntries, formatted.KeptEntries)
}

func TestEvidenceGateFormattingPreservesFactualConstraints(t *testing.T) {
	entries := []*EvidenceEntry{{Content: "2023年广西甘蔗总产量，单位为万吨。"}}
	for _, tc := range []struct {
		name, query string
		evidence    []*EvidenceEntry
	}{
		{"no evidence", "广西甘蔗产量是多少？", nil},
		{"another crop", "2023年广西水稻产量是多少？", entries},
		{"unreported year", "2029年广西甘蔗产量是多少？", entries},
		{"unknown attribute", "甘蔗咖啡因含量是多少？", entries},
		{"unrelated domain", "甘蔗股票价格是多少？", entries},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateEvidenceGate(tc.query+"请用表格回答，注明出处，限 100 字。", tc.evidence, GateOptions{})
			require.True(t, got.Abstain, "%+v", got.Stats)
			require.Empty(t, got.KeptEntries)
		})
	}

	// Clauses containing a region or metric are not merely formatting.
	strict := GateOptions{MinCoverageRatio: 1}
	region := EvaluateEvidenceGate("甘蔗。请列出云南的产量并标明出处。", entries, strict)
	require.True(t, region.Abstain)
	require.Contains(t, strings.Join(region.Stats.MissingKeyAnchors, " "), "云南")
}

func TestRegionalEvidenceAtDefaultThreshold(t *testing.T) {
	const query = "2023年 云南 甘蔗 产量是多少？请注明出处。"
	const gx = "2023年广西甘蔗产量为100万吨。"
	const yn = "2023年云南省甘蔗产量为90万吨。"
	wrongRow := EvaluateEvidenceGate(query, []*EvidenceEntry{{Title: "广西与云南统计", Content: gx}}, GateOptions{})
	require.True(t, wrongRow.Abstain)
	for _, tc := range []struct {
		name, question string
		texts          []string
		reject         bool
	}{
		{"wrong province", query, []string{gx}, true},
		{"wrong year in province", query, []string{gx, "2022年云南甘蔗产量为90万吨。"}, true},
		{"wrong crop in province", query, []string{gx, "2023年云南水稻产量为90万吨。"}, true},
		{"wrong metric in province", query, []string{gx, "2023年云南甘蔗面积为90万亩。"}, true},
		{"matching province", query, []string{yn}, false},
		{"English source", query, []string{"Yunnan 2023 sugarcane production was 900000 tonnes."}, false},
		{"multiple provinces", "2023年广西和云南甘蔗产量是多少？", []string{yn, gx}, false},
		{"partial comparison", "2023年广西和云南甘蔗产量是多少？", []string{gx}, true},
		{"without province", "2023年甘蔗产量是多少？", []string{gx}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var entries []*EvidenceEntry
			for _, s := range tc.texts {
				entries = append(entries, &EvidenceEntry{Content: s})
			}
			got := EvaluateEvidenceGate(tc.question, entries, GateOptions{})
			require.Equal(t, tc.reject, got.Abstain, got.Reason)
		})
	}
}

func TestNumericClaimsKeepYearMetricAndSignTogether(t *testing.T) {
	entries := []*EvidenceEntry{{CitationID: "S1", Content: "2020 年甘蔗产量为 80 t/ha。\n2021 年甘蔗产量为 90 t/ha。\n2021 年甘蔗糖分变化为 -5%。"}}
	for _, claim := range []string{
		"2020 年甘蔗产量为 90 t/ha [S1]。",
		"2021 年甘蔗糖分变化为 5% [S1]。",
	} {
		res := VerifyAnswer(context.Background(), "甘蔗试验结果", claim, entries, VerifyOptions{})
		require.Equal(t, StatusUnsupported, res.Status, claim)
	}
	res := VerifyAnswer(context.Background(), "甘蔗试验结果", "2021 年甘蔗产量为 90 t/ha [S1]。", entries, VerifyOptions{})
	require.Equal(t, StatusSupported, res.Status)
}

func TestSameUnitNumericClaimsBindToTheirOwnLocalLabels(t *testing.T) {
	entries := []*EvidenceEntry{{CitationID: "S1", Content: "甘蔗茎糖分为 14%，叶糖分为 8%。"}}
	for _, tc := range []struct {
		name, claim string
		want        VerificationStatus
	}{
		{"same order", "甘蔗茎糖分为 14%，叶糖分为 8% [S1]。", StatusSupported},
		{"swapped values", "甘蔗茎糖分为 8%，叶糖分为 14% [S1]。", StatusUnsupported},
		{"single wrong value", "甘蔗茎糖分为 8% [S1]。", StatusUnsupported},
		{"single correct value with explicit conversion", "甘蔗茎糖分为 140‰ [S1]。", StatusSupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := VerifyAnswer(t.Context(), "甘蔗茎和叶的糖分", tc.claim, entries, VerifyOptions{})
			require.Equal(t, tc.want, result.Status, "%+v", result.Conflicts)
		})
	}
}

func TestFourHallucinationStubsAndSupportedClaims(t *testing.T) {
	ctx := context.Background()

	sugarcaneEvidence := []*EvidenceEntry{
		{
			Order:       1,
			CitationID:  "S1",
			Label:       "[S1]",
			ChunkID:     "chk-sc-1",
			KnowledgeID: "doc-sc-2024",
			Title:       "2024 广西甘蔗品种区试报告",
			Page:        3,
			Content:     "2024 年广西甘蔗区试结果显示，新台糖22号（ROC22）平均蔗糖分为 14.8%，平均单产为 97.5 t/ha，全省种植面积达 1140 万亩。ROC22 品种对甘蔗黑穗病不表现高抗，田间未见免疫植株。2021 年宿根蔗专项产值数据未披露（记为 N/A）。",
		},
		{
			Order:       2,
			CitationID:  "S2",
			Label:       "[S2]",
			ChunkID:     "chk-sc-2",
			KnowledgeID: "doc-sc-en",
			Title:       "Sugarcane Ratoon Stunting Disease Monograph",
			Page:        8,
			Content:     "Cultivar ROC22 is not resistant to Sporisorium scitamineum under high inoculum pressure, and hot water treatment at 50 C for 2 hours does not eliminate fungal smut spores completely.",
		},
	}

	t.Run("Stub 1: Numeric tampering is 100% caught as StatusUnsupported with ConflictNumericMismatch", func(t *testing.T) {
		// Tampered sucrose content: 17.9% instead of 14.8% (>1% tolerance)
		tamperedAnswer := "2024 年广西甘蔗区试结果显示，新台糖22号（ROC22）平均蔗糖分为 17.9% [S1]。"
		res := VerifyAnswer(ctx, "2024 年 ROC22 平均蔗糖分是多少？", tamperedAnswer, sugarcaneEvidence, VerifyOptions{})
		require.Equal(t, StatusUnsupported, res.Status)
		require.NotEmpty(t, res.Conflicts)

		var foundNumeric bool
		for _, c := range res.Conflicts {
			if c.Type == ConflictNumericMismatch {
				foundNumeric = true
				require.Contains(t, c.ClaimValue, "17.9")
			}
		}
		require.True(t, foundNumeric, "expected ConflictNumericMismatch in %+v", res.Conflicts)
	})

	t.Run("Stub 2: 10x magnitude error is 100% caught as StatusUnsupported with ConflictMagnitudeMismatch", func(t *testing.T) {
		// 10x magnitude error: 11400 万亩 (or 1.14 亿亩) instead of 1140 万亩
		magnitudeAnswer := "2024 年广西甘蔗区试结果显示，新台糖22号（ROC22）全省种植面积达 11400 万亩 [S1]。"
		res := VerifyAnswer(ctx, "ROC22 全省种植面积是多少？", magnitudeAnswer, sugarcaneEvidence, VerifyOptions{})
		require.Equal(t, StatusUnsupported, res.Status)
		require.NotEmpty(t, res.Conflicts)

		var foundMag bool
		for _, c := range res.Conflicts {
			if c.Type == ConflictMagnitudeError || c.Type == ConflictNumericMismatch {
				foundMag = true
			}
		}
		require.True(t, foundMag, "expected magnitude/numeric mismatch in %+v", res.Conflicts)
	})

	t.Run("Stub 3: CN and EN negation polarity flips are 100% caught as StatusUnsupported with ConflictNegationFlip", func(t *testing.T) {
		// Chinese polarity flip: "表现高抗" vs "不表现高抗"
		cnFlipAnswer := "ROC22 品种对甘蔗黑穗病表现高抗，田间出现免疫植株 [S1]。"
		resCN := VerifyAnswer(ctx, "ROC22 对甘蔗黑穗病抗性如何？", cnFlipAnswer, sugarcaneEvidence, VerifyOptions{})
		require.Equal(t, StatusUnsupported, resCN.Status)
		var foundCNFlip bool
		for _, c := range resCN.Conflicts {
			if c.Type == ConflictNegationFlip {
				foundCNFlip = true
			}
		}
		require.True(t, foundCNFlip, "expected Chinese ConflictNegationFlip in %+v", resCN.Conflicts)

		// English polarity flip: "is resistant" vs "is not resistant"
		enFlipAnswer := "Cultivar ROC22 is resistant to Sporisorium scitamineum under high inoculum pressure [S2]."
		resEN := VerifyAnswer(ctx, "Is ROC22 resistant to Sporisorium scitamineum?", enFlipAnswer, sugarcaneEvidence, VerifyOptions{})
		require.Equal(t, StatusUnsupported, resEN.Status)
		var foundENFlip bool
		for _, c := range resEN.Conflicts {
			if c.Type == ConflictNegationFlip {
				foundENFlip = true
			}
		}
		require.True(t, foundENFlip, "expected English ConflictNegationFlip in %+v", resEN.Conflicts)
	})

	t.Run("Stub 4: No-evidence / out-of-scope triggers EvidenceGate abstention and blocks inferring undisclosed values as 0", func(t *testing.T) {
		// 4a. Empty evidence pool -> immediate abstention
		emptyGate := EvaluateEvidenceGate("2024 年广西甘蔗种植面积是多少？", nil, GateOptions{})
		require.True(t, emptyGate.Abstain)
		require.Contains(t, emptyGate.AbstentionAnswer, "0")

		// 4b. Out-of-scope crop/domain against sugarcane evidence -> abstention
		outOfScopeGate := EvaluateEvidenceGate("2024 年云南咖啡与蓝莓种植面积及产值是多少？", sugarcaneEvidence, GateOptions{})
		require.True(t, outOfScopeGate.Abstain)
		require.True(t, outOfScopeGate.Stats.OutOfScope)

		// 4c. Undisclosed metric fabricated as 0 -> caught as ConflictUndisclosedZero
		zeroFabrication := "2021 年宿根蔗专项产值数据为 0 亿元 [S1]。"
		resZero := VerifyAnswer(ctx, "2021 年宿根蔗专项产值是多少？", zeroFabrication, sugarcaneEvidence, VerifyOptions{})
		require.Equal(t, StatusUnsupported, resZero.Status)
		var foundZeroConflict bool
		for _, c := range resZero.Conflicts {
			if c.Type == ConflictUndisclosedZero {
				foundZeroConflict = true
			}
		}
		require.True(t, foundZeroConflict, "expected ConflictUndisclosedZero in %+v", resZero.Conflicts)
	})

	t.Run("Valid supported claim within 1% tolerance and 1/1e3/1e6/1e9 scale conversion passes as StatusSupported", func(t *testing.T) {
		// 14.85% is within 1% relative tolerance of 14.8% (|14.85-14.8|/14.8 = 0.00337 <= 0.01)
		// 97,500 kg/ha equals 97.5 t/ha under 1e3 scale conversion
		validAnswer := "2024 年广西甘蔗区试结果显示，新台糖22号（ROC22）平均蔗糖分为 14.85%，平均单产为 97,500 kg/ha，全省种植面积达 1140 万亩 [S1]。"
		res := VerifyAnswer(ctx, "2024 年 ROC22 平均蔗糖分、单产和种植面积是多少？", validAnswer, sugarcaneEvidence, VerifyOptions{})
		require.Equal(t, StatusSupported, res.Status, "unexpected conflicts: %+v", res.Conflicts)
		require.Empty(t, res.Conflicts)
		require.Contains(t, res.VerifiedCitations, "S1")

		// 70-char normalized verbatim quote check
		okQuote, cid, _ := VerifyQuote70("2024 年广西甘蔗区试结果显示，新台糖22号（ROC22）平均蔗糖分为 14.8%，平均单产为 97.5 t/ha", sugarcaneEvidence)
		require.True(t, okQuote)
		require.Equal(t, "S1", cid)
	})
}

func TestEvidenceRegistryStableMultiTurnNumbering(t *testing.T) {
	reg := NewEvidenceRegistry()
	history := []*types.History{
		{
			KnowledgeReferences: types.References{
				{ID: "chunk-hist-1", KnowledgeID: "doc-1", KnowledgeTitle: "History Doc 1", Content: "甘蔗良种繁育规程"},
				{ID: "chunk-hist-2", KnowledgeID: "doc-2", KnowledgeTitle: "History Doc 2", Content: "宿根矮化病检测规程"},
			},
		},
	}
	reg.SeedFromHistory(history)

	turnResults := []*types.SearchResult{
		// Re-retrieved chunk from history must keep [S2] instead of getting re-numbered
		{ID: "chunk-hist-2", KnowledgeID: "doc-2", KnowledgeTitle: "History Doc 2", Content: "宿根矮化病检测规程"},
		// Brand new chunk gets [S3]
		{
			ID:             "chunk-new-3",
			KnowledgeID:    "doc-3",
			KnowledgeTitle: "2024 Sugarcane Standard",
			Content:        "桂糖42号田间锤度 15.2%",
			SourceLocators: types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 5, BBox: []float64{0.1, 0.2, 0.8, 0.4}}},
		},
	}

	entries := reg.RegisterSearchResults(turnResults)
	require.Len(t, entries, 2)
	require.Equal(t, "S2", entries[0].CitationID)
	require.Equal(t, "[S2]", turnResults[0].Metadata["citation_label"])
	require.Equal(t, "S3", entries[1].CitationID)
	require.Equal(t, "[S3]", turnResults[1].Metadata["citation_label"])
	require.Equal(t, 5, entries[1].Page)
	require.Equal(t, []float64{0.1, 0.2, 0.8, 0.4}, entries[1].BBox)
}

func TestEvidenceRegistryKeepsPersistedGapsWithoutHistoricalEvidence(t *testing.T) {
	reg := NewEvidenceRegistry()
	reg.SeedFromHistory([]*types.History{{KnowledgeReferences: types.References{
		{ID: "old", Content: "stale value", Metadata: map[string]string{"citation_id": "S7"}},
	}}})
	require.Empty(t, reg.CurrentTurnEntries())
	old, ok := reg.GetByCitationID("S7")
	require.True(t, ok)
	require.Empty(t, old.Content)
	got := reg.RegisterSearchResults([]*types.SearchResult{{ID: "old", Content: "fresh value"}, {ID: "new", Metadata: map[string]string{"citation_id": "S1"}}})
	require.Equal(t, "S7", got[0].CitationID)
	require.Equal(t, "fresh value", got[0].Content)
	require.Equal(t, "S8", got[1].CitationID)
	require.Len(t, reg.CurrentTurnEntries(), 2)
	reg.Clear()
	require.Equal(t, "S1", reg.RegisterSearchResults([]*types.SearchResult{{ID: "new"}})[0].CitationID)
}

func TestEvidenceRegistryReserveCitationLabelsAndResetTurn(t *testing.T) {
	t.Run("Reserved out-of-scope labels block recycling without leaking entries", func(t *testing.T) {
		reg := NewEvidenceRegistry()
		reg.ReserveCitationLabels("S1", "[S2]")
		reg.ReserveOutOfScopeReference(&types.SearchResult{
			ID:              "oos-chunk-1",
			KnowledgeID:     "oos-doc",
			KnowledgeBaseID: "kb-secret",
			Content:         "secret content",
			Metadata:        map[string]string{"citation_id": "S1"},
		})

		require.Empty(t, reg.Entries())
		require.Empty(t, reg.CurrentTurnEntries())
		_, ok := reg.GetByCitationID("S1")
		require.False(t, ok)
		_, ok = reg.GetByChunkID("oos-chunk-1")
		require.False(t, ok)

		// Unfiltered history replay later carrying the same out-of-scope source must
		// neither expose it nor inflate maxOrder past S2.
		reg.SeedFromHistory([]*types.History{{KnowledgeReferences: types.References{
			{ID: "oos-chunk-1", KnowledgeBaseID: "kb-secret", Metadata: map[string]string{"citation_id": "S1"}},
		}}})
		require.Empty(t, reg.Entries())

		got := reg.RegisterSearchResults([]*types.SearchResult{{ID: "new-chunk-3", Content: "2024 年桂糖42号单产 108 t/ha"}})
		require.Len(t, got, 1)
		require.Equal(t, "S3", got[0].CitationID)
		require.Equal(t, "[S3]", got[0].Label)
	})

	t.Run("ResetTurn clears current-turn bodies while retaining historical mappings and reservations", func(t *testing.T) {
		reg := NewEvidenceRegistry()
		reg.SeedFromHistory([]*types.History{{KnowledgeReferences: types.References{
			{ID: "turn1-chunk", KnowledgeID: "doc-1", Content: "stale turn 1", Metadata: map[string]string{"citation_id": "S1"}},
		}}})
		reg.ReserveOutOfScopeReference(&types.SearchResult{
			ID:       "turn2-oos",
			Metadata: map[string]string{"citation_id": "S2"},
		})

		firstTurn := reg.RegisterSearchResults([]*types.SearchResult{{ID: "transient-turn-n", Content: "transient body"}})
		require.Len(t, firstTurn, 1)
		require.Equal(t, "S3", firstTurn[0].CitationID)
		require.Len(t, reg.CurrentTurnEntries(), 1)

		reg.ResetTurn()
		require.Empty(t, reg.CurrentTurnEntries())
		h1, ok := reg.GetByChunkID("turn1-chunk")
		require.True(t, ok)
		require.Empty(t, h1.Content)
		_, ok = reg.GetByChunkID("transient-turn-n")
		require.False(t, ok)

		// Re-citing turn-1 source keeps S1; a brand-new source gets S3 (never S1 or S2).
		nextTurn := reg.RegisterSearchResults([]*types.SearchResult{
			{ID: "turn1-chunk", Content: "fresh turn 1"},
			{ID: "brand-new", Content: "fresh brand new"},
		})
		require.Len(t, nextTurn, 2)
		require.Equal(t, "S1", nextTurn[0].CitationID)
		require.Equal(t, "fresh turn 1", nextTurn[0].Content)
		require.Equal(t, "S3", nextTurn[1].CitationID)

		reg.Clear()
		require.Equal(t, "S1", reg.RegisterSearchResults([]*types.SearchResult{{ID: "after-clear"}})[0].CitationID)
	})
}

func TestLettuceDetectClientSpanDetectionAndFailOpen(t *testing.T) {
	ctx := context.Background()
	entries := []*EvidenceEntry{
		{
			Order:       1,
			CitationID:  "S1",
			Label:       "[S1]",
			ChunkID:     "chk-1",
			KnowledgeID: "doc-1",
			Content:     "新台糖22号（ROC22）平均蔗糖分为 14.8%。",
		},
	}

	t.Run("Flagged span above threshold flips verification to StatusUnsupported", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"spans": []LettuceSpan{
					{Start: 18, End: 28, Text: "且抗寒极强零冻害", Confidence: 0.91},
				},
			})
		}))
		defer srv.Close()

		client := NewLettuceDetectClient(LettuceDetectConfig{
			Endpoint:      srv.URL,
			SpanThreshold: 0.75,
		})
		res := VerifyAnswer(ctx, "ROC22 蔗糖分如何？", "新台糖22号（ROC22）平均蔗糖分为 14.8% [S1]。", entries, VerifyOptions{
			LettuceClient: client,
		})
		require.True(t, res.LettuceDetectUsed)
		require.Equal(t, StatusUnsupported, res.Status)
		require.NotEmpty(t, res.Conflicts)
		require.Equal(t, ConflictLettuceSpan, res.Conflicts[0].Type)
	})

	t.Run("HTTP 500 or timeout fails open preserving deterministic StatusSupported", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "upstream overloaded", http.StatusInternalServerError)
		}))
		defer srv.Close()

		client := NewLettuceDetectClient(LettuceDetectConfig{
			Endpoint: srv.URL,
			Timeout:  200 * time.Millisecond,
		})
		res := VerifyAnswer(ctx, "ROC22 蔗糖分如何？", "新台糖22号（ROC22）平均蔗糖分为 14.8% [S1]。", entries, VerifyOptions{
			LettuceClient: client,
		})
		require.Equal(t, StatusSupported, res.Status)
		require.Empty(t, res.Conflicts)
		require.NotEmpty(t, res.Warnings)
		require.Contains(t, res.Warnings[0], "lettucedetect_fail_open")
	})
}

func TestModelContextExpandedKBCitationProtocolCompatibility(t *testing.T) {
	ctx := context.Background()
	chunkUUID1 := "9f8e7d6c-5b4a-4321-8edc-ba9876543210"
	chunkUUID2 := "12345678-90ab-4cde-8f01-234567890abc"
	kbUUID := "aaaaaaaa-1999-4444-8888-209900112233"

	reg := NewEvidenceRegistry()
	entries := reg.RegisterSearchResults([]*types.SearchResult{
		{
			ID:              chunkUUID1,
			KnowledgeID:     "doc-uuid-2024",
			KnowledgeBaseID: kbUUID,
			KnowledgeTitle:  "Smith et al. (2024) Sugarcane Trial Bulletin.pdf",
			Content:         "2024 年广西甘蔗区试结果显示，桂糖42号平均蔗糖分为 14.9%，公顷单产达 108.4 t/ha，冻害率为 0%。",
		},
		{
			ID:              chunkUUID2,
			KnowledgeID:     "doc-uuid-other",
			KnowledgeBaseID: kbUUID,
			KnowledgeTitle:  "Unrelated Appendix 2019",
			Content:         "2019 年副产物调查数据暂缺（N/A），折算系数为 3.2。",
		},
	})
	require.Len(t, entries, 2)

	t.Run("Expanded <kb doc=... chunk_id=<uuid> kb_id=<uuid> /> populates VerifiedCitations without UUID digit conflicts", func(t *testing.T) {
		expandedAnswer := `2024 年广西甘蔗区试中，桂糖42号平均蔗糖分为 14.9%，公顷单产达 108.4 t/ha，冻害率为 0% <kb doc="Smith et al. (2024) Sugarcane Trial Bulletin.pdf" chunk_id="` + chunkUUID1 + `" kb_id="` + kbUUID + `" /> <web url="https://example.org/2099/report?id=999999" title="Agronomy Portal. 2099" />。`
		res := VerifyAnswer(ctx, "2024 年桂糖42号蔗糖分与单产是多少？", expandedAnswer, entries, VerifyOptions{})
		require.Equal(t, StatusSupported, res.Status, "unexpected conflicts: %+v", res.Conflicts)
		require.Empty(t, res.Conflicts)
		require.Equal(t, []string{"S1"}, res.VerifiedCitations)
		require.Len(t, res.SentenceChecks, 1)
		require.Equal(t, []string{"S1"}, res.SentenceChecks[0].CitedIDs)
	})

	t.Run("Expanded <kb chunk_id=<unknown-uuid> /> fails closed with ConflictMissingEvidence", func(t *testing.T) {
		badCitationAnswer := `桂糖42号平均蔗糖分为 14.9% <kb doc="Ghost.pdf" chunk_id="ffffffff-ffff-4fff-8fff-ffffffffffff" kb_id="` + kbUUID + `" />。`
		res := VerifyAnswer(ctx, "桂糖42号蔗糖分是多少？", badCitationAnswer, entries, VerifyOptions{})
		require.Equal(t, StatusUnsupported, res.Status)
		require.NotEmpty(t, res.Conflicts)
		require.Equal(t, ConflictMissingEvidence, res.Conflicts[0].Type)
	})
}

func TestNumericUnitDimensionsAndExplicitConversions(t *testing.T) {
	for _, tc := range []struct {
		claim, evidence string
		want            bool
	}{
		{"80 mg/kg", "80 kg/ha", false}, {"120 kg/ha", "120 t/ha", false},
		{"120000 kg/ha", "120 t/ha", true}, {"8000 kg/mu", "120 t/ha", true},
		{"5%", "5‰", false}, {"0.5%", "5‰", true}, {"-5%", "5%", false},
		{"100000", "100", false}, {"10万", "100000", true},
	} {
		t.Run(tc.claim+"_"+tc.evidence, func(t *testing.T) {
			cn := extractNumbers(tc.claim)
			require.Len(t, cn, 1)
			got, _, _ := matchNumberAgainstEvidence(cn[0], extractNumbers(tc.evidence), 0.01)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestCrossScriptChineseSummaryOfEnglishPaperAndGuards(t *testing.T) {
	ctx := context.Background()
	entries := []*EvidenceEntry{
		{
			Order:       1,
			CitationID:  "S1",
			Label:       "[S1]",
			ChunkID:     "chk-en-qtl",
			KnowledgeID: "doc-en-qtl",
			Title:       "QTL mapping for sugarcane leaf blight resistance",
			Content: "A major QTL qSLB-1 was identified on linkage group 1 with a LOD score of 8.6 explaining 16.4% of the phenotypic variation. " +
				"All detected QTLs together accounted for 37.9% and 17.6% of total variation in YT93-159 and ROC22, respectively, across 11 markers.",
		},
	}

	t.Run("Cross-script Chinese summary citing English multi-percentage paper passes cleanly", func(t *testing.T) {
		claim := "1. 主效抗病位点 qSLB-1 的 LOD 为 8.6，解释 16.4% 的表型变异，双亲总解释率分别为 37.9% 和 17.6%（涉及 11 markers）[S1]。\n2. 这些甘蔗抗病基因位点可用于分子育种选择 [S1]。"
		res := VerifyAnswer(ctx, "甘蔗叶枯病抗性 QTL 解释率是多少？", claim, entries, VerifyOptions{})
		require.Equal(t, StatusSupported, res.Status, "unexpected conflicts: %+v", res.Conflicts)
		require.Contains(t, res.VerifiedCitations, "S1")
	})

	t.Run("Cross-script fabricated or 10x magnitude number is still rejected", func(t *testing.T) {
		claim := "主效位点 qSLB-1 解释 164% 的表型变异 [S1]。"
		res := VerifyAnswer(ctx, "甘蔗叶枯病抗性 QTL 解释率是多少？", claim, entries, VerifyOptions{})
		require.Equal(t, StatusUnsupported, res.Status)
		require.NotEmpty(t, res.Conflicts)
	})

	t.Run("Cross-script off-topic fabrication without anchors is still rejected", func(t *testing.T) {
		claim := "月球玄武岩土壤极其适合大规模露天种植香蕉与咖啡 [S1]。"
		res := VerifyAnswer(ctx, "论文结论是什么？", claim, entries, VerifyOptions{})
		require.Equal(t, StatusUnsupported, res.Status)
	})

	t.Run("ASCII word boundary prevents 11 markers from being parsed as 11 meters and parses 11 million properly", func(t *testing.T) {
		nums := extractNumbers("1. Analyzed 11 markers across 11 million reads.")
		require.Len(t, nums, 2)
		require.Equal(t, "", nums[0].Unit)
		require.InDelta(t, 11, nums[0].ScaledBase, 1e-6)
		require.Equal(t, "", nums[1].Unit)
		require.InDelta(t, 11e6, nums[1].ScaledBase, 1e-6)
	})

	t.Run("Explicit Chinese abstention declarations return StatusAbstained", func(t *testing.T) {
		res := VerifyAnswer(ctx, "请验证未给出的主张", "## 结论：无法判定，应弃权\n本次请求未给出需要核验的具体主张。", entries, VerifyOptions{})
		require.Equal(t, StatusAbstained, res.Status)
		require.True(t, res.Abstained)
	})

	t.Run("Period before <kb/> keeps citation bound, page ordinal ignored, and resistant x susceptible cross not flipped", func(t *testing.T) {
		entries2 := []*EvidenceEntry{
			{
				Order: 1, CitationID: "S1", Label: "[S1]", ChunkID: "chk-a", KnowledgeID: "doc-a",
				Content: "The F1 population was derived from YT93-159 (susceptible) x ROC22 (resistant). Major QTL qSLB-1 explained 16.4% of phenotypic variation.",
			},
			{
				Order: 2, CitationID: "S2", Label: "[S2]", ChunkID: "chk-b", KnowledgeID: "doc-a",
				Content: "Although qSLB-1 is major, its PVE was still below 20%, while total variation explained was 37.9% in YT93-159 and 17.6% in ROC22.",
			},
		}
		claim := `根据第 1 页文献，杂交群体来自感病亲本 YT93-159 × 抗病亲本 ROC22，主效 QTL qSLB-1 解释 16.4% 表型变异（低于 20%），双亲总解释率分别为 37.9% 与 17.6%。<kb doc="QTL.pdf" chunk_id="chk-a" kb_id="kb1" /><kb doc="QTL.pdf" chunk_id="chk-b" kb_id="kb1" />`
		res := VerifyAnswer(ctx, "qSLB-1 的表型变异解释率是多少？", claim, entries2, VerifyOptions{})
		require.Equal(t, StatusSupported, res.Status, "unexpected conflicts: %+v", res.Conflicts)
		require.ElementsMatch(t, []string{"S1", "S2"}, res.VerifiedCitations)
	})
}

func TestPartialCaveatCrossLingualAndNegationScopeAuditRegressions(t *testing.T) {
	ctx := context.Background()
	rsdEntries := []*EvidenceEntry{
		{
			Order: 1, CitationID: "S1", Label: "[S1]", ChunkID: "chk-rsd-1", KnowledgeID: "doc-rsd-qtl",
			Title:   "Identifying genomic regions controlling ratoon stunting disease resistance in sugarcane",
			Content: "In the CP80-1827 clonal F1 population of 146 clones evaluated over four years, 23 QTLs associated with ratoon stunting disease (RSD) resistance were identified and 82 candidate resistance genes were prioritized.",
		},
		{
			Order: 2, CitationID: "S2", Label: "[S2]", ChunkID: "chk-rsd-2", KnowledgeID: "doc-rsd-book",
			Title:   "Diseases of Sugarcane - Major Diseases",
			Content: "Resistance to ratoon stunting disease in sugarcane cultivars is associated with restricted bacterial colonization in nodal xylem vessels and denser metaxylem branching.",
		},
		{
			Order: 3, CitationID: "S3", Label: "[S3]", ChunkID: "chk-rice-1", KnowledgeID: "doc-rice-blast",
			Title:   "水稻稻瘟病抗性基因Pi9调控机理",
			Content: "研究发现 OsRGLG5 正向调控水稻基础抗性，但对广谱抗性基因 Pi9 介导的免疫并非必需；不同无性系材料和无病种苗在田间发病率表现显著差异。",
		},
	}

	t.Run("Partial caveat inside grounded answer preserves verified citations instead of abstaining", func(t *testing.T) {
		mixedAnswer := strings.Join([]string{
			"根据现有检索结果，资料不足以系统给出各主栽品种的抗性等级排序与横向转录组对比。",
			"但在已有实证中，CP80-1827 无性系群体 146 个无性系定位到 23 个宿根矮化病抗性 QTL，并筛选出 82 个候选抗病基因 [S1]。",
			"甘蔗品种对宿根矮化病的抗性与节部木质部导管中的细菌定殖受限密切相关 [S2]。",
		}, "\n")
		res := VerifyAnswer(ctx, "不同甘蔗主栽品种对RSD的抗性表现与分子机理对比如何？", mixedAnswer, rsdEntries, VerifyOptions{})
		require.False(t, res.Abstained, "partial caveat must not wipe whole answer")
		require.False(t, res.CitationsCleared)
		require.Equal(t, StatusSupported, res.Status, "unexpected conflicts: %+v", res.Conflicts)
		require.ElementsMatch(t, []string{"S1", "S2"}, res.VerifiedCitations)
	})

	t.Run("Genuine out-of-scope refusal still abstains and clears citations", func(t *testing.T) {
		refusal := "根据当前请求提供的资料，未找到相关证据，无法回答2026年火星温室品种GX-Mars-99的基因组数据。"
		res := VerifyAnswer(ctx, "GX-Mars-99基因组数据？", refusal, rsdEntries, VerifyOptions{})
		require.True(t, res.Abstained)
		require.True(t, res.CitationsCleared)
		require.Equal(t, StatusAbstained, res.Status)
		require.Empty(t, res.VerifiedCitations)
	})

	t.Run("Negation in contrastive sibling clause and benign Chinese compounds do not trigger false negation_flip", func(t *testing.T) {
		claim := "研究证实 OsRGLG5 正向调控水稻基础抗性，不同无性系材料和无病种苗在田间发病率表现显著差异 [S3]。"
		res := VerifyAnswer(ctx, "OsRGLG5的作用机制是什么？", claim, rsdEntries, VerifyOptions{})
		require.Equal(t, StatusSupported, res.Status, "unexpected conflicts: %+v", res.Conflicts)
		require.Empty(t, res.Conflicts)
	})

	t.Run("True negation flip on the same clause is still caught", func(t *testing.T) {
		badClaim := "研究证实 OsRGLG5 并不正向调控水稻基础抗性，对 Pi9 介导的免疫是必需的 [S3]。"
		res := VerifyAnswer(ctx, "OsRGLG5的作用机制是什么？", badClaim, rsdEntries, VerifyOptions{})
		require.Equal(t, StatusUnsupported, res.Status)
		var hasNegFlip bool
		for _, c := range res.Conflicts {
			if c.Type == ConflictNegationFlip {
				hasNegFlip = true
			}
		}
		require.True(t, hasNegFlip, "expected ConflictNegationFlip in %+v", res.Conflicts)
	})
}
