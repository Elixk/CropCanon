package chatpipeline

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/cropcanon/verifier"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

const cultivarQuestion = "甘蔗品种 新台糖22号 的蔗糖分是多少？"
const cultivarPassage = "Sugarcane genotype ROC22 (with average 15% sucrose content) and a low-sugar genotype GT 86 to 887 (with average 6% sucrose content) were compared."

func TestCultivarAliasReplay(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  verifier.VerificationStatus
	}{{"15%", verifier.StatusSupported}, {"6%", verifier.StatusUnsupported}} {
		cm := cultureRequest(cultivarQuestion)
		cm.RerankTopK = 2
		kb := &cultureKB{original: []*types.SearchResult{
			cultureDoc("a", "甘蔗品种的蔗糖分统计。"), cultureDoc("b", "Sugarcane genotype ROC22 in field trials.")},
			supplement: []*types.SearchResult{cultureDoc("c", cultivarPassage)}}
		runCultureReplay(t, cm, kb, []float64{.98, .88, .45}, "ROC22 的平均蔗糖分为 "+tc.value+" [S2]。")
		require.Len(t, kb.params, 2)
		require.Equal(t, "甘蔗品种 ROC22 的蔗糖分是多少？ sucrose content", kb.params[1].QueryText)
		require.Equal(t, cultivarQuestion, cm.RewriteQuery)
		require.False(t, cm.VerificationAbstained)
		require.Contains(t, cm.RenderedContexts, cultivarPassage)
		require.Equal(t, tc.want, cm.VerificationResult.(*verifier.VerificationResult).Status)
	}
}

func TestCultivarNoRedundantLookup(t *testing.T) {
	for _, q := range []string{cultivarQuestion, "甘蔗品种 ROC220 的蔗糖分是多少？", "甘蔗 ROC22 和 GT42 的蔗糖分差异？", "甘蔗品种 ROC22 的产量是多少？"} {
		cm := cultureRequest(q)
		kb := &cultureKB{original: []*types.SearchResult{cultureDoc("a", cultivarPassage)}}
		if q != cultivarQuestion {
			kb.original = nil
		}
		_, err := (&PluginSearch{knowledgeBaseService: kb}).searchByTargets(context.Background(), cm)
		require.NoError(t, err)
		require.Len(t, kb.params, 1, q)
	}
}

func TestCultivarChineseAnswer(t *testing.T) {
	entries := []*verifier.EvidenceEntry{{CitationID: "S1", Content: cultivarPassage}}
	for _, name := range []string{"新台糖22号", "ROC 22", "ROC-22", "ROC22"} {
		for _, value := range []string{"15%", "6%"} {
			v := verifier.VerifyAnswer(context.Background(), cultivarQuestion, name+" 的平均蔗糖分为 "+value+" [S1]。", entries, verifier.VerifyOptions{})
			require.Equal(t, value == "15%", v.Status == verifier.StatusSupported, "%s %s: %v", name, value, v.Conflicts)
		}
	}
}
