package verifier

import (
	"context"
	"strings"
	"testing"
)

func TestGradeThresholdPair(t *testing.T) {
	const phrase = "抗旱系数≥80%或抗旱指数≥1"
	for _, text := range []string{phrase, "抗旱系数≥81%或抗旱指数≥1", "抗旱系数≥80或抗旱指数≥1", "抗旱系数≥80%且抗旱指数≥1", "抗旱系数>80%或抗旱指数≥1", "抗旱系数≥80%或抗旱指数≥1%"} {
		v := VerifyAnswer(context.Background(), "何为抗旱品种？", "干旱胁迫后"+text+"的品种 [S1]。", []*EvidenceEntry{{CitationID: "S1", Content: "干旱胁迫后，抗旱系数≥80％或抗旱指数≥1的甘蔗品种。"}}, VerifyOptions{})
		if v.SentenceChecks[0].Supported != (text == phrase) {
			t.Errorf("%s: %+v", text, v.Conflicts)
		}
	}
	if gradeListPrefix.MatchString("**5.3 按伸长期抗旱指数划分**") {
		t.Fatal("chapter removed")
	}
}

func TestGradeTableBindsRowsToCaption(t *testing.T) {
	const header = "抗旱性分级 [S1]\n\n| 级别 | 校正后的干旱存活率（%） | 抗旱性 |\n|---|---|---|\n"
	const row = "| 2 | 66.00～84.99 | 强 |"
	const body = "级别 校正后的干旱存活率 ％ 抗旱性 1 ≥85.00 极强\n2 66.00～84.99 强 3 50.00～65.99 中等"
	for _, tc := range []struct {
		name, answer string
		want         bool
	}{
		{"exact", header + row, true},
		{"slash percent", strings.Replace(header, "校正后的干旱存活率（%）", "校正后干旱存活率/%", 1) + row, true},
		{"wrong boundary", header + strings.Replace(row, "84.99", "84.98", 1), false},
		{"swapped grade", header + strings.Replace(row, "2", "3", 1), false},
		{"wrong label", header + strings.Replace(row, "强", "极强", 1), false},
		{"missing citation", strings.Replace(header, "[S1]", "", 1) + row, false},
		{"wrong source", strings.Replace(header, "[S1]", "[S2]", 1) + row, false},
		{"wrong metric", strings.Replace(header, "校正后的干旱存活率（%）", "抗旱指数", 1) + row, false},
		{"unknown citation", header + row + " [S9]", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := VerifyAnswer(context.Background(), "甘蔗抗旱性分级", tc.answer, []*EvidenceEntry{
				{CitationID: "S1", Content: body}, {CitationID: "S2", Content: "其他表格"},
			}, VerifyOptions{})
			got := v.SentenceChecks[len(v.SentenceChecks)-1]
			if got.Supported != tc.want || (tc.want && got.MatchedCitation != "S1") {
				t.Fatalf("%+v", got)
			}
		})
	}
}
