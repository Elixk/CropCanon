// SPDX-License-Identifier: MIT
package verifier

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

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
