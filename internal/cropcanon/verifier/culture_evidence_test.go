package verifier

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCultureEvidenceGate(t *testing.T) {
	const q = "甘蔗组织培养中，体细胞胚胎发生与愈伤组织诱导有什么关系？"
	entries := []*EvidenceEntry{
		{Content: "Sugarcane regenerates via somatic embryogenesis."},
		{Content: "Callus induction in sugarcane requires careful selection of explants."},
	}
	plain := EvaluateEvidenceGate(q, entries, GateOptions{})
	require.False(t, plain.Abstain, plain.Reason)
	require.Equal(t, []string{"组织培养"}, plain.Stats.MissingKeyAnchors)
	withSources := EvaluateEvidenceGate(q+"请依据书籍或论文列出证据和页码。", entries, GateOptions{})
	require.Equal(t, plain.Stats, withSources.Stats)
	require.False(t, withSources.Abstain)
	const concise = "请用两句话回答，每句附英文原文短引和对应来源。"
	short := EvaluateEvidenceGate(q+concise, entries, GateOptions{})
	require.Equal(t, plain.Stats, short.Stats)
	require.False(t, short.Abstain, short.Reason)
	require.True(t, EvaluateEvidenceGate(q+concise, entries[:1], GateOptions{}).Abstain)
	require.True(t, EvaluateEvidenceGate(q+concise+"请用两句话回答广西2029年的甘蔗单产。", entries, GateOptions{}).Abstain)
	for _, bad := range [][]*EvidenceEntry{
		nil, entries[:1], entries[1:],
		{{Content: "Sugarcane tissue culture and somatic embryogenesis."}, {Content: "Callus induction in maize."}},
		{{Content: "Sugarcane tissue culture and somatic embryogenesis with callus inductionless methods."}},
	} {
		d := EvaluateEvidenceGate(q, bad, GateOptions{})
		require.True(t, d.Abstain, "%+v", d.Stats)
	}
	for _, extra := range []string{"2029年广西甘蔗的单产是多少？", "请列出云南的产量。"} {
		require.True(t, EvaluateEvidenceGate(q+extra, entries, GateOptions{}).Abstain)
	}
	require.True(t, EvaluateEvidenceGate("甘蔗组织培养的咖啡因含量是多少？",
		[]*EvidenceEntry{{Content: "Sugarcane tissue culture."}}, GateOptions{}).Abstain)
}

func TestCultureSearchTerms(t *testing.T) {
	const q = "甘蔗愈伤组织诱导与Somatic Embryogenesis、组织培养、induction of embryogenic callus"
	require.Equal(t, []string{"tissue culture", "somatic embryogenesis", "callus induction"}, CultureSearchTerms(q))
	require.Empty(t, CultureSearchTerms("甘蔗愈伤组织及 callus inductionless"))
	for _, tc := range []struct{ term, text string }{
		{"组织培养", "Tissue-cultures"},
		{"somatic embryogenesis", "甘蔗体细胞胚发生"},
		{"INDUCTION OF CALLUS", "诱导胚性愈伤组织"},
		{"愈伤组织诱导", "Induction of embryogenic callus in sugarcane"},
	} {
		require.True(t, MatchesCultureTerm(tc.term, tc.text), tc.term)
	}
	for _, term := range []string{"", "callus", "甘蔗组织培养", "callus inductionless"} {
		require.False(t, MatchesCultureTerm(term, q), term)
	}
	require.False(t, MatchesCultureTerm("callus induction", "callus inductionless"))
}

func TestCultureAliasesBothDirections(t *testing.T) {
	for _, pair := range [][2]string{
		{"甘蔗愈伤组织诱导", "Induction of embryogenic callus in sugarcane."},
		{"Sugarcane somatic embryogenesis", "甘蔗体细胞胚发生。"},
		{"甘蔗组织培养", "Sugarcane tissue culture."},
	} {
		d := EvaluateEvidenceGate(pair[0], []*EvidenceEntry{{Content: pair[1]}}, GateOptions{})
		require.False(t, d.Abstain, "%s: %s", pair[0], d.Reason)
	}
}

func TestTableLabelsAreNotClaims(t *testing.T) {
	const header = "| 途径 | 是否经过愈伤组织 | 说明 |"
	const row = "| 直接 | 否 | 未经愈伤组织 |"
	got := splitClaimSentences(header + "\n| --- | :---: | ---: |\n" + row)
	require.Equal(t, []string{row}, got)
	require.Contains(t, splitClaimSentences(header+"\n"+row), header)
	for _, claim := range []string{"| 产量 | 120 吨 |", "| 结论 | 产量增加 |"} {
		require.Contains(t, splitClaimSentences(claim+"\n| --- | --- |\n"+row), claim)
	}
}

func TestCultureTermsDoNotProveNecessity(t *testing.T) {
	v := VerifyAnswer(context.Background(), "甘蔗组织培养", "所有体细胞胚胎发生都必须先经历愈伤组织诱导 [S1]。",
		[]*EvidenceEntry{{CitationID: "S1", Content: "Both direct and indirect somatic embryogenesis are described. Callus induction was studied."}}, VerifyOptions{})
	require.Equal(t, StatusUnsupported, v.Status)
}
