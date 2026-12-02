// SPDX-License-Identifier: MIT
package graphinsights

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/cropcanon/taxonomy"
)

func TestDirectedAgronomicOntology_Validates7NodesAnd6Edges(t *testing.T) {
	nodeTypes := ValidNodeTypes()
	if len(nodeTypes) != 7 {
		t.Fatalf("expected exactly 7 node types, got %d: %v", len(nodeTypes), nodeTypes)
	}
	edgeTypes := ValidEdgeTypes()
	if len(edgeTypes) != 6 {
		t.Fatalf("expected exactly 6 edge types, got %d: %v", len(edgeTypes), edgeTypes)
	}

	rawNodes := []OntologyNode{
		{ID: "n1", Title: "甘蔗", Type: NodeTypeCrop},
		{ID: "n2", Title: "ROC22", Type: NodeTypeCultivar},
		{ID: "n3", Title: "ScSPS1", Type: NodeTypeGeneQTL},
		{ID: "n4", Title: "蔗糖分", Type: NodeTypeTrait},
		{ID: "n5", Title: "甘蔗黑穗病菌", Type: NodeTypePathogenPest},
		{ID: "n6", Title: "水肥一体化滴灌", Type: NodeTypeAgronomyPractice},
		{ID: "n7", Title: "广西崇左蔗区标准", Type: NodeTypeRegionPolicy},
		// Out-of-ontology nodes that MUST be rejected/dropped
		{ID: "bad1", Title: "张三", Type: NodeType("Person")},
		{ID: "bad2", Title: "某互联网公司", Type: NodeType("Organization")},
	}

	rawEdges := []OntologyEdge{
		{Source: "ROC22", Target: "蔗糖分", Type: EdgeTypeHasTrait, Weight: 2.0},
		{Source: "ROC22", Target: "甘蔗黑穗病菌", Type: EdgeTypeConfersResistanceTo, Weight: 2.5},
		{Source: "甘蔗黑穗病菌", Target: "甘蔗", Type: EdgeTypeAffectsCrop, Weight: 3.0},
		{Source: "水肥一体化滴灌", Target: "ROC22", Type: EdgeTypeAppliedTo, Weight: 1.8},
		{Source: "ROC22", Target: "广西崇左蔗区标准", Type: EdgeTypeRegulatedIn, Weight: 1.5},
		{Source: "蔗糖分", Target: "ScSPS1", Type: EdgeTypeAssociatedWithGene, Weight: 2.2},
		// Out-of-ontology edge type and invalid domain->range direction that MUST be dropped
		{Source: "ROC22", Target: "甘蔗", Type: EdgeType("WORKS_AT"), Weight: 1.0},
		{Source: "广西崇左蔗区标准", Target: "ScSPS1", Type: EdgeTypeHasTrait, Weight: 1.0},
		{Source: "张三", Target: "ROC22", Type: EdgeTypeAppliedTo, Weight: 1.0},
	}

	snap := BuildValidatedSnapshot(rawNodes, rawEdges)
	if len(snap.Nodes) != 7 {
		t.Fatalf("expected 7 valid agronomic nodes, got %d (dropped=%d)", len(snap.Nodes), snap.DroppedNodes)
	}
	if snap.DroppedNodes != 2 {
		t.Fatalf("expected 2 dropped out-of-ontology nodes, got %d", snap.DroppedNodes)
	}
	if len(snap.Edges) != 6 {
		t.Fatalf("expected 6 valid directed agronomic edges, got %d (dropped=%d)", len(snap.Edges), snap.DroppedEdges)
	}
	if snap.DroppedEdges != 3 {
		t.Fatalf("expected 3 dropped invalid edges, got %d", snap.DroppedEdges)
	}
}

func TestAnalyzeLouvainInsights_CommunityDensityBridgeAndResearchGaps(t *testing.T) {
	// Construct two dense agronomic clusters connected by a single bridge cultivar (ROC22)
	// plus an unconnected sparse policy/practice cluster to trigger Research Gaps.
	nodes := []OntologyNode{
		// Cluster 1: Sugarcane genetics & sucrose trait
		{Title: "甘蔗", Type: NodeTypeCrop},
		{Title: "ROC22", Type: NodeTypeCultivar},
		{Title: "ScSPS1", Type: NodeTypeGeneQTL},
		{Title: "蔗糖分", Type: NodeTypeTrait},
		// Cluster 2: Ratoon management & pathogen defense
		{Title: "甘蔗黑穗病菌", Type: NodeTypePathogenPest},
		{Title: "宿根矮化病菌", Type: NodeTypePathogenPest},
		{Title: "温汤浸种脱毒", Type: NodeTypeAgronomyPractice},
		{Title: "抗黑穗病性状", Type: NodeTypeTrait},
		// Cluster 3: Disconnected regional standard & fertigation cluster
		{Title: "水肥一体化滴灌", Type: NodeTypeAgronomyPractice},
		{Title: "广西甘蔗高产规程", Type: NodeTypeRegionPolicy},
		{Title: "桂糖42号", Type: NodeTypeCultivar},
	}

	edges := []OntologyEdge{
		// Dense internal edges in Cluster 1
		{Source: "甘蔗", Target: "蔗糖分", Type: EdgeTypeHasTrait, Weight: 4.0},
		{Source: "ROC22", Target: "蔗糖分", Type: EdgeTypeHasTrait, Weight: 4.0},
		{Source: "ScSPS1", Target: "蔗糖分", Type: EdgeTypeHasTrait, Weight: 4.0},
		{Source: "ROC22", Target: "ScSPS1", Type: EdgeTypeAssociatedWithGene, Weight: 4.0},
		{Source: "甘蔗", Target: "ScSPS1", Type: EdgeTypeAssociatedWithGene, Weight: 3.5},

		// Dense internal edges in Cluster 2
		{Source: "温汤浸种脱毒", Target: "甘蔗黑穗病菌", Type: EdgeTypeConfersResistanceTo, Weight: 4.0},
		{Source: "温汤浸种脱毒", Target: "宿根矮化病菌", Type: EdgeTypeConfersResistanceTo, Weight: 4.0},
		{Source: "温汤浸种脱毒", Target: "抗黑穗病性状", Type: EdgeTypeConfersResistanceTo, Weight: 3.5},
		{Source: "甘蔗黑穗病菌", Target: "抗黑穗病性状", Type: EdgeTypeAffectsCrop, Weight: 3.5},
		{Source: "宿根矮化病菌", Target: "抗黑穗病性状", Type: EdgeTypeAffectsCrop, Weight: 3.5},

		// Single cross-community bridge edge from ROC22 (Cluster 1) to 甘蔗黑穗病菌 (Cluster 2)
		{Source: "ROC22", Target: "甘蔗黑穗病菌", Type: EdgeTypeConfersResistanceTo, Weight: 0.5},

		// Dense internal edges in Cluster 3 (0 cross edges to Cluster 1 or 2)
		{Source: "水肥一体化滴灌", Target: "桂糖42号", Type: EdgeTypeAppliedTo, Weight: 4.0},
		{Source: "水肥一体化滴灌", Target: "广西甘蔗高产规程", Type: EdgeTypeAppliedTo, Weight: 4.0},
		{Source: "桂糖42号", Target: "广西甘蔗高产规程", Type: EdgeTypeRegulatedIn, Weight: 4.0},
	}

	snap := BuildValidatedSnapshot(nodes, edges)
	report := AnalyzeLouvainInsights(snap, 1.0)

	if len(report.Communities) < 3 {
		t.Fatalf("expected at least 3 Louvain communities, got %d", len(report.Communities))
	}
	for _, c := range report.Communities {
		if c.Density <= 0 || c.MeanIntraDegree <= 0 {
			t.Fatalf("community %d expected positive density and meanIntraDegree, got density=%f meanIntra=%f",
				c.CommunityID, c.Density, c.MeanIntraDegree)
		}
	}
	if len(report.BridgeNodes) == 0 {
		t.Fatalf("expected cross-community bridge nodes to be detected")
	}
	foundROC22Bridge := false
	for _, b := range report.BridgeNodes {
		if b.Title == "ROC22" || b.Title == "甘蔗黑穗病菌" {
			foundROC22Bridge = true
			break
		}
	}
	if !foundROC22Bridge {
		t.Fatalf("expected ROC22 or 甘蔗黑穗病菌 among bridge nodes, got %+v", report.BridgeNodes)
	}
	if len(report.ResearchGaps) == 0 {
		t.Fatalf("expected sparse cross-community ResearchGaps to be compiled")
	}
	topGap := report.ResearchGaps[0]
	if topGap.GapScore <= 0 || topGap.SuggestedTopic == "" || topGap.ResearchQuestion == "" {
		t.Fatalf("unexpected research gap entry: %+v", topGap)
	}
}

func TestPassageGraphIndex_IncrementalAddAndSynonymMultiHopPPR(t *testing.T) {
	idx := NewPassageGraphIndex(taxonomy.DefaultCatalog())

	// Initial corpus: Doc 1 connects cultivar "新台糖22号" (Chinese name of ROC22) to gene "ScSPS1".
	err := idx.AddDocumentIncremental(PassageDocument{
		PassageID:  "pas-1",
		DocumentID: "doc-1",
		Content:    "新台糖22号（ROC22）高糖性状受蔗糖磷酸合成酶基因 ScSPS1 显著调控。",
		Crop:       "sugarcane",
		Entities: []OntologyNode{
			{Title: "新台糖22号", Type: NodeTypeCultivar},
			{Title: "ScSPS1", Type: NodeTypeGeneQTL},
		},
		Relations: []OntologyEdge{
			{Source: "新台糖22号", Target: "ScSPS1", Type: EdgeTypeAssociatedWithGene, Weight: 2.0},
		},
	})
	if err != nil {
		t.Fatalf("AddDocumentIncremental doc-1: %v", err)
	}

	// Doc 2 connects gene "ScSPS1" to trait "蔗糖分".
	err = idx.AddDocumentIncremental(PassageDocument{
		PassageID:  "pas-2",
		DocumentID: "doc-2",
		Content:    "ScSPS1 过表达可显著提高成熟期甘蔗茎秆蔗糖分积累。",
		Crop:       "sugarcane",
		Entities: []OntologyNode{
			{Title: "ScSPS1", Type: NodeTypeGeneQTL},
			{Title: "蔗糖分", Type: NodeTypeTrait},
		},
		Relations: []OntologyEdge{
			{Source: "ScSPS1", Target: "蔗糖分", Type: EdgeTypeHasTrait, Weight: 2.2},
		},
	})
	if err != nil {
		t.Fatalf("AddDocumentIncremental doc-2: %v", err)
	}

	// Run initial global Louvain community summarization once (recompute count = 1).
	_ = idx.RecomputeCommunities(1.0)
	if idx.CommunityRecomputeCount() != 1 {
		t.Fatalf("expected CommunityRecomputeCount=1, got %d", idx.CommunityRecomputeCount())
	}

	// Now incrementally add a single new paper (Doc 3) written in English using "ROC22"
	// (synonym of 新台糖22号 via taxonomy!) and connecting "蔗糖分" to "水肥一体化滴灌".
	err = idx.AddDocumentIncremental(PassageDocument{
		PassageID:  "pas-3",
		DocumentID: "doc-3",
		Content:    "Drip fertigation (水肥一体化滴灌) combined with ScSPS1 activation boosts sucrose content (蔗糖分) and ratoon yield in ROC22.",
		Crop:       "sugarcane",
		Entities: []OntologyNode{
			{Title: "ROC22", Type: NodeTypeCultivar},
			{Title: "蔗糖分", Type: NodeTypeTrait},
			{Title: "水肥一体化滴灌", Type: NodeTypeAgronomyPractice},
		},
		Relations: []OntologyEdge{
			{Source: "水肥一体化滴灌", Target: "蔗糖分", Type: EdgeTypeAffectsCrop, Weight: 2.5},
			{Source: "水肥一体化滴灌", Target: "ROC22", Type: EdgeTypeAppliedTo, Weight: 2.0},
		},
	})
	if err != nil {
		t.Fatalf("AddDocumentIncremental doc-3: %v", err)
	}

	// Verify that adding Doc 3 did NOT trigger global community re-summarization!
	if idx.CommunityRecomputeCount() != 1 {
		t.Fatalf("incremental document addition must not recompute global communities: got count=%d", idx.CommunityRecomputeCount())
	}

	// Query using "新台糖22号" — PPR must traverse synonym edge (新台糖22号 <-> ROC22)
	// and multi-hop fact edges (新台糖22号 -> ScSPS1 -> 蔗糖分 -> 水肥一体化滴灌) to recall all 3 passages including newly added pas-3!
	pprRes := idx.QueryPPR("新台糖22号 蔗糖调控与滴灌措施", 5)
	if !pprRes.Converged {
		t.Fatalf("expected PPR to converge, iterations=%d", pprRes.Iterations)
	}
	if pprRes.TotalSynonymEdges == 0 {
		t.Fatalf("expected taxonomy synonym edges (新台糖22号 <-> ROC22) to be wired")
	}
	if len(pprRes.Passages) < 3 {
		t.Fatalf("expected all 3 multi-hop passages recalled, got %d: %+v", len(pprRes.Passages), pprRes.Passages)
	}

	foundPas3 := false
	for _, p := range pprRes.Passages {
		if p.PassageID == "pas-3" {
			foundPas3 = true
			if p.PPRScore <= 0 || len(p.MultiHopPath) == 0 {
				t.Fatalf("expected positive PPRScore and non-empty MultiHopPath for pas-3, got %+v", p)
			}
		}
	}
	if !foundPas3 {
		t.Fatalf("expected newly added passage pas-3 to be recalled via multi-hop PPR")
	}

	// Verify prompts contain all 7 node types and 6 edge types.
	entPrompt := AgronomicEntitiesSystemPrompt()
	for _, nt := range ValidNodeTypes() {
		if !strings.Contains(entPrompt, string(nt)) {
			t.Fatalf("AgronomicEntitiesSystemPrompt missing node type %s", nt)
		}
	}
	relPrompt := AgronomicRelationshipsSystemPrompt()
	for _, et := range ValidEdgeTypes() {
		if !strings.Contains(relPrompt, string(et)) {
			t.Fatalf("AgronomicRelationshipsSystemPrompt missing edge type %s", et)
		}
	}
}

func TestLouvainCache_FingerprintCoalescingEvictionAndConcurrency(t *testing.T) {
	snapA := BuildValidatedSnapshot(
		[]OntologyNode{
			{Title: "ROC22", Type: NodeTypeCultivar},
			{Title: "ScSPS1", Type: NodeTypeGeneQTL},
			{Title: "蔗糖分", Type: NodeTypeTrait},
		},
		[]OntologyEdge{
			{Source: "ROC22", Target: "ScSPS1", Type: EdgeTypeAssociatedWithGene, Weight: 2.0},
			{Source: "ScSPS1", Target: "蔗糖分", Type: EdgeTypeHasTrait, Weight: 1.5},
		},
	)
	// Reordered inputs must produce the exact same canonical topology fingerprint.
	snapReordered := BuildValidatedSnapshot(
		[]OntologyNode{
			{Title: "蔗糖分", Type: NodeTypeTrait},
			{Title: "ScSPS1", Type: NodeTypeGeneQTL},
			{Title: "ROC22", Type: NodeTypeCultivar},
		},
		[]OntologyEdge{
			{Source: "ScSPS1", Target: "蔗糖分", Type: EdgeTypeHasTrait, Weight: 1.5},
			{Source: "ROC22", Target: "ScSPS1", Type: EdgeTypeAssociatedWithGene, Weight: 2.0},
		},
	)
	if CanonicalTopologyFingerprint(snapA) != CanonicalTopologyFingerprint(snapReordered) {
		t.Fatalf("expected order-independent topology fingerprint")
	}

	snapChanged := BuildValidatedSnapshot(
		[]OntologyNode{
			{Title: "ROC22", Type: NodeTypeCultivar},
			{Title: "ScSPS1", Type: NodeTypeGeneQTL},
			{Title: "蔗糖分", Type: NodeTypeTrait},
			{Title: "水肥一体化滴灌", Type: NodeTypeAgronomyPractice},
		},
		[]OntologyEdge{
			{Source: "ROC22", Target: "ScSPS1", Type: EdgeTypeAssociatedWithGene, Weight: 2.0},
			{Source: "ScSPS1", Target: "蔗糖分", Type: EdgeTypeHasTrait, Weight: 1.5},
			{Source: "水肥一体化滴灌", Target: "蔗糖分", Type: EdgeTypeAffectsCrop, Weight: 2.0},
		},
	)
	if CanonicalTopologyFingerprint(snapA) == CanonicalTopologyFingerprint(snapChanged) {
		t.Fatalf("expected changed topology to yield distinct fingerprint")
	}

	var calls atomic.Int64
	cache := NewLouvainCache(2).WithAnalyzer(func(s GraphSnapshot, res float64) LouvainInsightsReport {
		calls.Add(1)
		return AnalyzeLouvainInsights(s, res)
	})

	// Concurrent requests on the exact same uncached snapshot/resolution must compute once.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res := 0.0
			if idx%2 == 1 {
				res = 1.0 // 0.0 and 1.0 normalize to the same canonical resolution
			}
			rep, _ := cache.GetOrCompute("kb-1", snapA, res)
			if rep.TotalNodes != 3 {
				t.Errorf("unexpected total nodes: %d", rep.TotalNodes)
			}
		}(i)
	}
	wg.Wait()
	if calls.Load() != 1 || cache.ComputeCount() != 1 {
		t.Fatalf("expected exactly 1 Louvain compute under concurrent identical requests, got calls=%d computeCount=%d",
			calls.Load(), cache.ComputeCount())
	}

	// Changing resolution invalidates cache; changing topology invalidates cache; capacity=2 evicts oldest.
	_, hit := cache.GetOrCompute("kb-1", snapA, 1.5)
	if hit || cache.ComputeCount() != 2 {
		t.Fatalf("expected cache miss on new resolution, got hit=%v count=%d", hit, cache.ComputeCount())
	}
	_, hit = cache.GetOrCompute("kb-1", snapChanged, 1.0)
	if hit || cache.ComputeCount() != 3 || cache.Len() != 2 {
		t.Fatalf("expected bounded eviction keeping Len=2, got hit=%v count=%d len=%d", hit, cache.ComputeCount(), cache.Len())
	}
	// Oldest (snapA, 1.0) should have been evicted, while (snapA, 1.5) & (snapChanged, 1.0) remain cached.
	_, hit = cache.GetOrCompute("kb-1", snapChanged, 1.0)
	if !hit || cache.ComputeCount() != 3 {
		t.Fatalf("expected cache hit on recent entry, got hit=%v count=%d", hit, cache.ComputeCount())
	}
	_ = fmt.Sprintf("hits=%d", cache.HitCount())
}

func TestPassageGraphIndex_SeedGraphSnapshotRecallsTwoHopNewDocWithoutCommunityRecompute(t *testing.T) {
	snap := BuildValidatedSnapshot(
		[]OntologyNode{
			{Title: "ROC22", Type: NodeTypeCultivar},
			{Title: "ScSPS1", Type: NodeTypeGeneQTL},
			{Title: "蔗糖分", Type: NodeTypeTrait},
		},
		[]OntologyEdge{
			{Source: "ROC22", Target: "ScSPS1", Type: EdgeTypeAssociatedWithGene, Weight: 2.0},
			{Source: "ScSPS1", Target: "蔗糖分", Type: EdgeTypeHasTrait, Weight: 2.0},
		},
	)

	idx := NewPassageGraphIndex(taxonomy.DefaultCatalog())
	idx.SeedGraphSnapshot(snap)
	if idx.CommunityRecomputeCount() != 0 {
		t.Fatalf("SeedGraphSnapshot must not recompute communities")
	}

	if err := idx.AddDocumentIncremental(PassageDocument{
		PassageID:  "pas-seed",
		DocumentID: "doc-1",
		Content:    "ROC22 cultivar exhibits high sugar accumulation.",
		Entities:   []OntologyNode{{Title: "ROC22", Type: NodeTypeCultivar}},
	}); err != nil {
		t.Fatalf("AddDocumentIncremental pas-seed: %v", err)
	}
	if err := idx.AddDocumentIncremental(PassageDocument{
		PassageID:  "pas-2hop",
		DocumentID: "doc-2",
		Content:    "Field measurements of sucrose trait.",
		Entities:   []OntologyNode{{Title: "蔗糖分", Type: NodeTypeTrait}},
	}); err != nil {
		t.Fatalf("AddDocumentIncremental pas-2hop: %v", err)
	}

	ppr := idx.QueryPPR("ROC22", 5)
	if ppr.CommunityRecomputes != 0 {
		t.Fatalf("expected 0 community recomputes, got %d", ppr.CommunityRecomputes)
	}
	var found2Hop bool
	for _, p := range ppr.Passages {
		if p.PassageID == "pas-2hop" {
			found2Hop = true
			if p.PPRScore <= 0 || p.HopCount < 3 {
				t.Fatalf("expected multi-hop path through ScSPS1 -> 蔗糖分 -> pas-2hop, got %+v", p)
			}
		}
	}
	if !found2Hop {
		t.Fatalf("expected 2-hop passage pas-2hop to be recalled via snapshot edges, got %+v", ppr.Passages)
	}
}
