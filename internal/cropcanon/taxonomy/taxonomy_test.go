// SPDX-License-Identifier: MIT
package taxonomy

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCatalogPlanteomeAndSugarcaneWeightedExpansion(t *testing.T) {
	cat := DefaultCatalog()
	require.NotEmpty(t, cat.Entries())

	t.Run("Planteome trait abbreviation GrLng expands to bilingual grain length without outranking exact term", func(t *testing.T) {
		plan := cat.ExpandQuery("GrLng QTL mapping", 6)
		require.Equal(t, "GrLng QTL mapping", plan.OriginalQuery)
		require.Equal(t, ExactQueryWeight, plan.OriginalWeight)
		require.NotEmpty(t, plan.WeightedVariants)

		all := plan.AllQueriesWithOriginal()
		require.True(t, all[0].IsExact)
		require.Equal(t, ExactQueryWeight, all[0].Weight)

		var foundChinese, foundEnglish bool
		for _, v := range plan.WeightedVariants {
			require.False(t, v.IsExact)
			require.Greater(t, v.Weight, 0.0)
			require.Less(t, v.Weight, ExactQueryWeight)
			require.LessOrEqual(t, v.Weight, MaxExpansionWeight)
			if strings.Contains(v.Query, "粒长") || strings.Contains(v.Query, "谷粒长度") {
				foundChinese = true
			}
			if strings.Contains(strings.ToLower(v.Query), "grain length") {
				foundEnglish = true
			}
		}
		require.True(t, foundChinese, "expected Chinese synonym (粒长/谷粒长度) in expanded variants: %+v", plan.WeightedVariants)
		require.True(t, foundEnglish, "expected English synonym (grain length) in expanded variants: %+v", plan.WeightedVariants)
	})

	t.Run("Sugarcane Latin scientific name Saccharum officinarum and RSD expand to Chinese and English terms", func(t *testing.T) {
		plan := cat.ExpandQuery("Saccharum officinarum RSD control", 8)
		require.Contains(t, plan.DetectedCrops.DirectCrops, "sugarcane")
		require.Contains(t, plan.DetectedCrops.InferredCrops, "sugarcane")
		require.NotEmpty(t, plan.WeightedVariants)

		var hasGanZhe, hasRSDChinese bool
		for _, v := range plan.WeightedVariants {
			require.Less(t, v.Weight, ExactQueryWeight)
			if strings.Contains(v.Query, "甘蔗") {
				hasGanZhe = true
			}
			if strings.Contains(v.Query, "宿根矮化病") || strings.Contains(strings.ToLower(v.Query), "ratoon stunting disease") {
				hasRSDChinese = true
			}
		}
		require.True(t, hasGanZhe, "expected 甘蔗 expansion for Saccharum officinarum")
		require.True(t, hasRSDChinese, "expected 宿根矮化病 / ratoon stunting disease expansion for RSD")
	})

	t.Run("Sugarcane cultivars ROC22 and GT42 and Brix trait infer sugarcane and expand cleanly", func(t *testing.T) {
		plan := cat.ExpandQuery("ROC22 与 GT42 的 Brix 比较", 8)
		require.Contains(t, plan.DetectedCrops.AllCrops, "sugarcane")
		require.NotEmpty(t, plan.WeightedVariants)

		joined := ""
		for _, v := range plan.WeightedVariants {
			require.Less(t, v.Weight, ExactQueryWeight)
			joined += " | " + v.Query
		}
		require.True(t, strings.Contains(joined, "新台糖22号") || strings.Contains(joined, "桂糖42号"), "expected cultivar Chinese alias in %s", joined)
		require.True(t, strings.Contains(joined, "锤度") || strings.Contains(joined, "田间锤度") || strings.Contains(joined, "可溶性固形物"), "expected Brix Chinese alias in %s", joined)
	})

	t.Run("LoadCustomJSON adds custom entry while clamping weight strictly below ExactQueryWeight", func(t *testing.T) {
		customCat := NewCatalog(seededEntries())
		raw := []byte(`[{
			"ontology_id": "CUSTOM:YT93_159",
			"category": "cultivar",
			"crop": "sugarcane",
			"canonical": "粤糖93-159",
			"abbreviations": ["YT93-159"],
			"chinese_terms": ["粤糖93-159"],
			"weight": 1.5
		}]`)
		require.NoError(t, customCat.LoadCustomJSON(raw))
		plan := customCat.ExpandQuery("YT93-159 蔗糖分", 4)
		require.NotEmpty(t, plan.WeightedVariants)
		for _, v := range plan.WeightedVariants {
			require.Less(t, v.Weight, ExactQueryWeight)
		}
	})
}
