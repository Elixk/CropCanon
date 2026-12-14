// SPDX-License-Identifier: MIT
package verifier

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNumericCitationRegionBinding(t *testing.T) {
	const claim = "2023 年云南甘蔗产量为 90 万吨 [S1]。"
	const gx = "2023 年广西甘蔗产量为 90 万吨。"
	const yn = "2023 年云南甘蔗产量为 90 万吨。"
	for _, tc := range []struct {
		name, title, source, answer string
		supported                   bool
	}{
		{"same number wrong province", "", gx, claim, false},
		{"title cannot override row", "广西与云南甘蔗统计", gx, claim, false},
		{"province and year on different rows", "", gx + "\n2022 年云南甘蔗产量为 90 万吨。", claim, false},
		{"matching row", "", gx + "\n" + yn, claim, true},
		{"scoped title", "云南甘蔗统计", "2023 年甘蔗产量为 90 万吨。", claim, true},
		{"ambiguous title", "广西与云南甘蔗统计", "2023 年甘蔗产量为 90 万吨。", claim, false},
		{"English name", "", "2023 年 Yunnan 甘蔗产量为 90 万吨。", claim, true},
		{"no regional assertion", "", gx, "2023 年甘蔗产量为 90 万吨 [S1]。", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := []*EvidenceEntry{{CitationID: "S1", Title: tc.title, Content: tc.source}}
			got := VerifyAnswer(context.Background(), "甘蔗产量", tc.answer, entries, VerifyOptions{})
			if tc.supported {
				require.Equal(t, StatusSupported, got.Status)
			} else {
				require.Equal(t, StatusUnsupported, got.Status)
			}
		})
	}
}
