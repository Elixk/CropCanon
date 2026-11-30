// SPDX-License-Identifier: MIT
package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

type agronomicMockChat struct{}

func (agronomicMockChat) Chat(_ context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	if len(messages) == 0 {
		return &types.ChatResponse{Content: "[]"}, nil
	}
	sys := messages[0].Content
	user := messages[len(messages)-1].Content

	if strings.Contains(sys, "directed relation") || strings.HasPrefix(user, "Entities:") {
		return &types.ChatResponse{
			Content: `[
				{"source": "新台糖22号", "target": "蔗糖分", "type": "HAS_TRAIT", "description": "新台糖22号具有高蔗糖分性状", "strength": 9},
				{"source": "新台糖22号", "target": "ScSPS1", "type": "ASSOCIATED_WITH_GENE", "description": "ScSPS1调控新台糖22号蔗糖合成", "strength": 8},
				{"source": "甘蔗黑穗病菌", "target": "甘蔗", "type": "AFFECTS_CROP", "description": "黑穗病菌侵染甘蔗", "strength": 9},
				{"source": "水肥一体化滴灌", "target": "广西崇左主产区", "type": "APPLIED_TO", "description": "滴灌技术应用于崇左蔗区", "strength": 8},
				{"source": "新台糖22号", "target": "甘蔗", "type": "WORKS_AT", "description": "非法非农学边", "strength": 5}
			]`,
		}, nil
	}

	return &types.ChatResponse{
		Content: `[
			{"title": "甘蔗", "type": "Crop", "description": "糖料作物甘蔗"},
			{"title": "新台糖22号", "type": "Cultivar", "description": "高糖主栽甘蔗品种 ROC22"},
			{"title": "ScSPS1", "type": "GeneQTL", "description": "蔗糖磷酸合成酶关键基因"},
			{"title": "蔗糖分", "type": "Trait", "description": "甘蔗茎秆蔗糖含量性状"},
			{"title": "甘蔗黑穗病菌", "type": "PathogenPest", "description": "Sporisorium scitamineum 病原真菌"},
			{"title": "水肥一体化滴灌", "type": "AgronomyPractice", "description": "精准水肥耦合农艺措施"},
			{"title": "广西崇左主产区", "type": "RegionPolicy", "description": "广西甘蔗优势主产区与高产规程"},
			{"title": "李四", "type": "Person", "description": "非农学人物节点应被过滤"}
		]`,
	}, nil
}

func (agronomicMockChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not implemented")
}
func (agronomicMockChat) GetModelName() string { return "agronomic-mock" }
func (agronomicMockChat) GetModelID() string   { return "agronomic-mock" }

func TestGraphBuilder_AgronomicOntologyLouvainAndIncrementalPPR(t *testing.T) {
	cfg := &config.Config{
		Conversation: &config.ConversationConfig{},
	}
	gb := NewGraphBuilder(cfg, agronomicMockChat{}).(*graphBuilder)

	chunks := []*types.Chunk{
		{
			ID:          "chunk-1",
			KnowledgeID: "doc-1",
			Content:     "新台糖22号甘蔗在ScSPS1基因调控下表现高蔗糖分性状，需防控甘蔗黑穗病菌；广西崇左主产区推广水肥一体化滴灌。",
		},
	}

	if err := gb.BuildGraph(context.Background(), chunks); err != nil {
		t.Fatalf("BuildGraph error: %v", err)
	}

	entities := gb.GetAllEntities()
	if len(entities) != 7 {
		t.Fatalf("expected 7 valid agronomic entities (filtering out Person), got %d", len(entities))
	}
	for _, e := range entities {
		if e.Title == "李四" || e.Type == "Person" {
			t.Fatalf("out-of-ontology entity should have been filtered out: %+v", e)
		}
	}

	rels := gb.GetAllRelationships()
	if len(rels) != 4 {
		t.Fatalf("expected 4 valid directed agronomic relationships (filtering out WORKS_AT), got %d", len(rels))
	}

	insights := gb.AnalyzeAgronomicInsights(1.0)
	if len(insights.Communities) < 2 {
		t.Fatalf("expected at least 2 communities in insights report, got %d", len(insights.Communities))
	}
	if len(insights.ResearchGaps) == 0 {
		t.Fatalf("expected sparse cross-community ResearchGaps to be reported")
	}

	// Incrementally add a new document chunk mentioning English cultivar synonym "ROC22"
	// and linking "ScSPS1" to "水肥一体化滴灌" without rebuilding the whole graph.
	newChunk := &types.Chunk{
		ID:          "chunk-2",
		KnowledgeID: "doc-2",
		Content:     "In cultivar ROC22, drip fertigation (水肥一体化滴灌) enhances ScSPS1 expression and sucrose content.",
	}
	err := gb.AddPassageIncremental(newChunk, []*types.Entity{
		{ID: "e-roc22", Title: "ROC22", Type: "Cultivar", Description: "Sugarcane cultivar ROC22", ChunkIDs: []string{"chunk-2"}},
		{ID: "e-scsps1", Title: "ScSPS1", Type: "GeneQTL", Description: "Sucrose phosphate synthase gene", ChunkIDs: []string{"chunk-2"}},
		{ID: "e-drip", Title: "水肥一体化滴灌", Type: "AgronomyPractice", Description: "Drip fertigation", ChunkIDs: []string{"chunk-2"}},
	}, []*types.Relationship{
		{ID: "r-new", Source: "水肥一体化滴灌", Target: "ROC22", Type: "APPLIED_TO", Strength: 9, ChunkIDs: []string{"chunk-2"}},
	})
	if err != nil {
		t.Fatalf("AddPassageIncremental error: %v", err)
	}

	ppr := gb.QueryPassagePPR("新台糖22号 滴灌农艺调控", 5)
	if len(ppr.Passages) < 2 {
		t.Fatalf("expected both chunk-1 and incrementally added chunk-2 recalled via PPR, got %+v", ppr.Passages)
	}

	// Also verify SanitizeAgronomicGraphData filters out-of-ontology nodes/edges for Neo4j writes.
	sanitized := SanitizeAgronomicGraphData(&types.GraphData{
		Node: []*types.GraphNode{
			{Name: "ROC22", Attributes: []string{"type:Cultivar"}},
			{Name: "蔗糖分", Attributes: []string{"type:Trait"}},
			{Name: "UnknownPerson", Attributes: []string{"type:Person"}},
		},
		Relation: []*types.GraphRelation{
			{Node1: "ROC22", Node2: "蔗糖分", Type: "HAS_TRAIT"},
			{Node1: "ROC22", Node2: "蔗糖分", Type: "FRIEND_OF"},
		},
	})
	if len(sanitized.Node) != 2 || len(sanitized.Relation) != 1 {
		t.Fatalf("expected 2 valid nodes and 1 valid relation after SanitizeAgronomicGraphData, got nodes=%d rels=%d",
			len(sanitized.Node), len(sanitized.Relation))
	}
}
