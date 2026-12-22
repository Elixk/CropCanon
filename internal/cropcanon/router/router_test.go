// SPDX-License-Identifier: MIT
package router

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/cropcanon/quarantine"
	"github.com/stretchr/testify/require"
)

func TestMixedNeutralKBUsesDocumentCropMetadata(t *testing.T) {
	kbs := []KBDescriptor{{ID: "mixed", Name: "实验资料"}, {ID: "named", Name: "甘蔗专库"}}
	docs := []DocDescriptor{
		{ID: "cane", KnowledgeBaseID: "mixed", Metadata: map[string]string{"crop_domain": "sugarcane"}},
		{ID: "rice", KnowledgeBaseID: "mixed", Metadata: map[string]string{"crop_domain": "rice"}},
		{ID: "shared", KnowledgeBaseID: "mixed", Title: "通用实验规程"},
	}
	got := RouteDomain("甘蔗产量", kbs, docs, RouteOptions{})
	require.ElementsMatch(t, []string{"mixed", "named"}, got.SelectedKBIDs)
	require.Equal(t, []string{"rice"}, got.ExcludeKnowledgeIDs)
	compared := RouteDomain("比较甘蔗与水稻产量", kbs, docs, RouteOptions{})
	require.Empty(t, compared.ExcludeKnowledgeIDs)
}

func TestRouteDomainSingleCropIsolationCrossCropBridgeAndExclusions(t *testing.T) {
	kbs := []KBDescriptor{
		{ID: "kb-sugarcane", Name: "广西甘蔗育种与病虫害知识库", CropTag: "sugarcane"},
		{ID: "kb-rice", Name: "水稻遗传育种知识库", CropTag: "rice"},
		{ID: "kb-maize", Name: "玉米栽培知识库", CropTag: "maize"},
		{ID: "kb-public", Name: "公共基础农学与统计年鉴库", IsPublic: true},
	}

	docs := []DocDescriptor{
		{
			ID:              "doc-sc-active",
			KnowledgeBaseID: "kb-sugarcane",
			Title:           "2024 甘蔗宿根矮化病防控技术规程",
			Metadata:        map[string]string{"version_status": "active", "version_year": "2024"},
		},
		{
			ID:              "doc-sc-superseded",
			KnowledgeBaseID: "kb-sugarcane",
			Title:           "2008 甘蔗宿根矮化病旧版废止规程",
			Metadata:        map[string]string{"version_status": "superseded", "version_year": "2008"},
		},
		{
			ID:              "doc-sc-quarantined",
			KnowledgeBaseID: "kb-sugarcane",
			Title:           "扫描缺失甘蔗台账",
			Metadata:        map[string]string{"parse_risk": "true"},
			TagIDs:          []string{quarantine.ParseRiskTagID},
		},
	}

	t.Run("Single-crop sugarcane query isolates sugarcane + public KBs and excludes rice/maize + superseded + ParseRisk", func(t *testing.T) {
		decision := RouteDomain(
			"Saccharum officinarum 宿根矮化病（RSD）温汤脱毒标准是什么？",
			kbs,
			docs,
			RouteOptions{},
		)
		require.Equal(t, RouteModeSingleCropIsolation, decision.Mode)
		require.False(t, decision.IsCrossCropCompare)
		require.Equal(t, []string{"sugarcane"}, decision.TargetCrops)
		require.ElementsMatch(t, []string{"kb-sugarcane", "kb-public"}, decision.SelectedKBIDs)
		require.ElementsMatch(t, []string{"kb-rice", "kb-maize"}, decision.ExcludedKBIDs)
		require.Contains(t, decision.ExcludeTagIDs, quarantine.ParseRiskTagID)
		require.Contains(t, decision.SupersededDocIDs, "doc-sc-superseded")
		require.Contains(t, decision.QuarantinedDocIDs, "doc-sc-quarantined")
		require.ElementsMatch(t, []string{"doc-sc-superseded", "doc-sc-quarantined"}, decision.ExcludeKnowledgeIDs)
	})

	t.Run("Explicit cross-crop comparison query bridges sugarcane and rice while still isolating maize", func(t *testing.T) {
		decision := RouteDomain(
			"对比甘蔗（Saccharum officinarum）与水稻（Oryza sativa）在氮肥利用率与光合通路上的差异",
			kbs,
			docs,
			RouteOptions{},
		)
		require.Equal(t, RouteModeCrossCropBridge, decision.Mode)
		require.True(t, decision.IsCrossCropCompare)
		require.True(t, decision.SuggestMultiHop)
		require.ElementsMatch(t, []string{"sugarcane", "rice"}, decision.TargetCrops)
		require.ElementsMatch(t, []string{"kb-sugarcane", "kb-rice", "kb-public"}, decision.SelectedKBIDs)
		require.Equal(t, []string{"kb-maize"}, decision.ExcludedKBIDs)
	})

	t.Run("AuditMode disables ParseRisk and superseded exclusions for audit inspection", func(t *testing.T) {
		decision := RouteDomain(
			"ROC22 宿根矮化病检测",
			kbs,
			docs,
			RouteOptions{AuditMode: true},
		)
		require.True(t, decision.AuditMode)
		require.Empty(t, decision.ExcludeTagIDs)
		require.Empty(t, decision.QuarantinedDocIDs)
		require.Empty(t, decision.ExcludeKnowledgeIDs)
	})
}

func TestDedicatedSingleCropKBNotWidenedByComparativeDocTitle(t *testing.T) {
	kbs := []KBDescriptor{
		{ID: "kb-rice", Name: "水稻论文 (KB_Rice)"},
		{ID: "kb-sugarcane", Name: "甘蔗论文"},
		{ID: "kb-sugarcane-policy", Name: "甘蔗标准政策专利"},
		{ID: "kb-wheat", Name: "小麦论文 (KB_Wheat)"},
		{ID: "kb-general", Name: "植物学通用论文 (KB_Plant_General)"},
	}
	docs := []DocDescriptor{
		{ID: "doc-sc-rice-title", KnowledgeBaseID: "kb-sugarcane", Title: "Comparative analysis of sugarcane and rice WRKY genes"},
		{ID: "doc-policy-rice-title", KnowledgeBaseID: "kb-sugarcane-policy", Title: "甘蔗与水稻间作栽培技术规程"},
		{ID: "doc-wheat-rice-title", KnowledgeBaseID: "kb-wheat", Title: "Homologs of rice Pi9 blast resistance gene in wheat"},
		{ID: "doc-rice-pi9", KnowledgeBaseID: "kb-rice", Title: "Rice blast resistance gene Pi9 and AvrPi9 interaction"},
	}

	decision := RouteDomain("水稻稻瘟病抗性基因Pi9或Piz-t的作用机制是什么？", kbs, docs, RouteOptions{})
	require.Equal(t, RouteModeSingleCropIsolation, decision.Mode)
	require.Equal(t, []string{"rice"}, decision.TargetCrops)
	require.ElementsMatch(t, []string{"kb-rice", "kb-general"}, decision.SelectedKBIDs)
	require.ElementsMatch(t, []string{"kb-sugarcane", "kb-sugarcane-policy", "kb-wheat"}, decision.ExcludedKBIDs)

	// Explicit cross-crop comparison still bridges sugarcane and rice while excluding wheat.
	compare := RouteDomain("对比水稻与甘蔗在抗病基因家族上的差异", kbs, docs, RouteOptions{})
	require.Equal(t, RouteModeCrossCropBridge, compare.Mode)
	require.ElementsMatch(t, []string{"kb-rice", "kb-sugarcane", "kb-sugarcane-policy", "kb-general"}, compare.SelectedKBIDs)
	require.Equal(t, []string{"kb-wheat"}, compare.ExcludedKBIDs)
}
