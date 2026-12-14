// SPDX-License-Identifier: MIT
package verifier

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIdentifierGate(t *testing.T) {
	for _, tc := range []struct {
		name, query, title, body string
		missing                  bool
	}{
		{"file notation", "甘蔗抗旱性鉴定标准 DB45/T 2335 的适用范围是什么？", "DB45T+2335-甘蔗抗旱性鉴定技术规程.pdf", "甘蔗抗旱性鉴定技术规程的适用范围。", false},
		{"edition", "甘蔗抗旱性鉴定标准 DB45/T 2335-2021 的适用范围是什么？", "DB45T2335-2021FDIS.pdf", "甘蔗抗旱性鉴定技术规程的适用范围。", false},
		{"wrong edition", "甘蔗标准 DB45/T 2335-2021 的适用范围？", "DB45T2335-2020.pdf", "2021年甘蔗标准的适用范围。", true},
		{"different number", "甘蔗标准 DB45/T 99123 的适用范围？", "DB45T+2335.pdf", "甘蔗标准 DB45/T 991230 的适用范围。", true},
		{"different region", "甘蔗标准 DB45/T 2335 的适用范围？", "DB44T+2335.pdf", "甘蔗标准的适用范围。", true},
		{"part", "甘蔗标准 GB/T 1234.2 的适用范围？", "GBT+1234.21-2021.pdf", "甘蔗标准的适用范围。", true},
		{"part exact", "甘蔗标准 GB/T 1234.2 的适用范围？", "GBT+1234.2—2021.pdf", "甘蔗标准的适用范围。", false},
		{"different class", "甘蔗标准 GB/T 1234 的适用范围？", "GB 1234-2021.pdf", "甘蔗标准的适用范围。", true},
		{"absent cultivar", "甘蔗品种 ZZXQ990017 的蔗糖分是多少？", "", "甘蔗品种 ROC22 的蔗糖分为 14%。", true},
		{"substring", "甘蔗品种 ROC22 的蔗糖分是多少？", "", "甘蔗品种 ROC220 的蔗糖分为 14%。", true},
		{"suffix", "甘蔗品种 ROC22 的蔗糖分是多少？", "", "甘蔗品种 ROC22-1 的蔗糖分为 14%。", true},
		{"spaced cultivar", "甘蔗品种 ROC22 的蔗糖分是多少？", "", "甘蔗品种 ROC 22 的蔗糖分为 14%。", false},
		{"alias", "甘蔗品种 ROC22 的蔗糖分是多少？", "", "甘蔗品种 新台糖22号 的蔗糖分为 14%。", false},
		{"multiple", "比较甘蔗品种 ROC22 与 GT42 的蔗糖分。", "", "甘蔗品种 ROC22 的蔗糖分为 14%。", true},
		{"split id", "甘蔗品种 YT93-159 的蔗糖分是多少？", "YT93", "159 个甘蔗品种的蔗糖分为 14%。", true},
		{"unknown with spaces", "甘蔗品种 ZZXQ 990017 的蔗糖分是多少？", "", "甘蔗品种 ROC22 的蔗糖分为 14%。", true},
		{"unknown Chinese", "甘蔗品种 桂糖990017号 的蔗糖分是多少？", "", "甘蔗品种 桂糖42号 的蔗糖分为 14%。", true},
		{"Chinese alias", "甘蔗品种 新台糖22号 的蔗糖分是多少？", "", "甘蔗品种 ROC22 的蔗糖分为 14%。", false},
		{"fullwidth", "甘蔗标准 ＤＢ４５／Ｔ ２３３５ 的适用范围？", "DB45T+2336.pdf", "甘蔗标准的适用范围。", true},
		{"suffix Chinese", "甘蔗品种 LC05-136 的蔗糖分是多少？", "", "甘蔗品种 柳城05-1360 的蔗糖分为 14%。", true},
		{"preserve year", "2099年甘蔗品种 ROC22 的蔗糖分是多少？", "", "2024年甘蔗品种 ROC22 的蔗糖分为 14%。", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := EvaluateEvidenceGate(tc.query, []*EvidenceEntry{{Title: tc.title, Content: tc.body}}, GateOptions{})
			require.Equal(t, tc.missing, d.Abstain, d.Reason)
			if tc.missing && tc.name != "preserve year" {
				require.True(t, strings.HasPrefix(d.Reason, "missing_identifier:"), d.Reason)
			}
		})
	}
}

func TestIdentifierDoesNotTreatYearAsCultivar(t *testing.T) {
	require.Empty(t, missingIdentifiers("Which sugarcane cultivar in 2024?", nil, nil))
	require.Empty(t, missingIdentifiers("甘蔗品种 Guitang 42", []*EvidenceEntry{{Content: "甘蔗 GT42"}}, nil))
}

func TestSucrosePercentageStaysWithItsMetric(t *testing.T) {
	for _, body := range []string{
		"ROC22 survival was 90% and GT42 had 6% sucrose content.",
		"ROC22 的出苗率为 90%，GT42 的蔗糖分为 6%。",
		"ROC22 的蔗糖分未披露，出苗率为 90%。",
	} {
		require.False(t, HasSucroseMeasurement("ROC22", body))
		v := VerifyAnswer(context.Background(), "ROC22 蔗糖分是多少？", "ROC22 的蔗糖分为 90% [S1]。", []*EvidenceEntry{{CitationID: "S1", Content: body}}, VerifyOptions{})
		require.Equal(t, StatusUnsupported, v.Status, body)
	}
}

func TestIdentifierCitation(t *testing.T) {
	entries := []*EvidenceEntry{{CitationID: "S1", Content: "甘蔗品种 ROC220 的蔗糖分为 14%。"}, {CitationID: "S2", Content: "甘蔗品种 ROC22 的蔗糖分为 14%。"}}
	for _, tc := range []struct {
		ref string
		ok  bool
	}{{"S1", false}, {"S2", true}} {
		v := VerifyAnswer(context.Background(), "甘蔗品种 ROC22 的蔗糖分是多少？", "甘蔗品种 ROC22 的蔗糖分为 14% ["+tc.ref+"]。", entries, VerifyOptions{})
		require.Equal(t, tc.ok, v.Status == StatusSupported)
	}
}

func TestIdentifierNumericRow(t *testing.T) {
	entries := []*EvidenceEntry{{CitationID: "S1", Content: "甘蔗品种 ROC22 仅记录株高。甘蔗品种 ROC220 的蔗糖分为 14%。"}}
	v := VerifyAnswer(context.Background(), "甘蔗品种 ROC22 的蔗糖分是多少？", "甘蔗品种 ROC22 的蔗糖分为 14% [S1]。", entries, VerifyOptions{})
	require.Equal(t, StatusUnsupported, v.Status)
}

func TestStandardCitationFilename(t *testing.T) {
	entries := []*EvidenceEntry{{CitationID: "S1", Title: "DB45T+2335-甘蔗抗旱性鉴定技术规程.pdf", Content: "甘蔗抗旱性鉴定技术规程适用于甘蔗抗旱性鉴定。"}}
	for _, tc := range []struct {
		code string
		ok   bool
	}{{"DB45/T 2335", true}, {"DB45/T 23350", false}, {"DB45/T 2335-2020", false}} {
		v := VerifyAnswer(context.Background(), "甘蔗抗旱性鉴定适用范围？", tc.code+" 甘蔗抗旱性鉴定技术规程适用于甘蔗抗旱性鉴定 [S1]。", entries, VerifyOptions{})
		require.Equal(t, tc.ok, v.Status == StatusSupported, "%s %v", tc.code, v.Conflicts)
	}
}

func TestStandardNumberIsNotAMeasurement(t *testing.T) {
	const line = "按ＤＢ４５／Ｔ ２３３５—２０２１、GB/T 1234.2 和 DB45T+2336，2024 年合格率为 95%。"
	nums := extractNumbers(line)
	require.Len(t, nums, 2)
	require.Equal(t, "2024", nums[0].Raw)
	require.Equal(t, "95", nums[1].Raw)
	require.Equal(t, "%", nums[1].Unit)
	require.Equal(t, strings.Index(line, "95%"), nums[1].start)
	require.Empty(t, extractNumbers("DB45/T 2335"))
}

func TestStandardCitationRetainsFactChecks(t *testing.T) {
	entries := []*EvidenceEntry{{CitationID: "S1", Title: "DB45T+2335-2021.pdf", Content: "根据 DB45/T 2335-2021，2024 年甘蔗合格率为 95%。"}}
	for _, tc := range []struct {
		claim string
		ok    bool
	}{
		{"根据 DB45/T 2335-2021，2024 年甘蔗合格率为 95%", true},
		{"根据 DB45/T 2335-2021，2024 年甘蔗合格率为 82%", false},
		{"根据 DB45/T 2335-2021，2025 年甘蔗合格率为 95%", false},
		{"根据 DB45/T 2335-2020，2024 年甘蔗合格率为 95%", false},
	} {
		v := VerifyAnswer(context.Background(), "甘蔗合格率是多少？", tc.claim+" [S1]。", entries, VerifyOptions{})
		require.Equal(t, tc.ok, v.Status == StatusSupported, "%s %v", tc.claim, v.Conflicts)
	}
}

func TestStandardMeasurementBindsToSource(t *testing.T) {
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{"2024 年甘蔗合格率为 95%。", true},
		{"根据 DB45/T 2336，2024 年甘蔗合格率为 95%。", false},
		{"根据 DB45/T 2335-2020，2024 年甘蔗合格率为 95%。", false},
		{"2024 年甘蔗合格率为 85%。根据 DB45/T 2336，2024 年甘蔗合格率为 95%。", false},
	} {
		entries := []*EvidenceEntry{{CitationID: "S1", Title: "DB45T+2335-2021.pdf", Content: tc.body}}
		v := VerifyAnswer(context.Background(), "甘蔗合格率是多少？", "根据 DB45/T 2335-2021，2024 年甘蔗合格率为 95% [S1]。", entries, VerifyOptions{})
		require.Equal(t, tc.ok, v.Status == StatusSupported, "%s %v", tc.body, v.Conflicts)
	}
}
