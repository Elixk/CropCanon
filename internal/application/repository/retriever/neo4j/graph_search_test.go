package neo4j

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGraphSearchLabelAndDisabledBackend(t *testing.T) {
	repo := &Neo4jRepository{nodePrefix: "ENTITY"}
	label, err := repo.graphSearchLabel(types.NameSpace{KnowledgeBase: "kb-`):MATCH (x)"})
	require.NoError(t, err)
	require.Equal(t, "`ENTITYkb_``):MATCH (x)`", label)
	_, err = repo.graphSearchLabel(types.NameSpace{})
	require.Error(t, err)
	_, err = repo.graphSearchLabel(types.NameSpace{KnowledgeBase: "kb", Knowledge: "doc"})
	require.Error(t, err)
	result, err := repo.SearchGraph(context.Background(), types.NameSpace{KnowledgeBase: "kb"}, "Acme")
	require.NoError(t, err)
	require.Nil(t, result)
}

func TestGraphSearchProjectionValidation(t *testing.T) {
	valid := map[string]any{
		"id": "n", "name": "Acme", "knowledge_id": "doc",
		"chunks": []any{"c1"}, "attributes": []any{"attr"},
	}
	record := &neo4j.Record{Keys: []string{"n"}, Values: []any{valid}}
	node, err := decodeGraphSearchProjection(record, "n")
	require.NoError(t, err)
	require.Equal(t, []string{"c1"}, node.Chunks)
	_, err = decodeGraphSearchProjection(nil, "n")
	require.Error(t, err)
	for _, key := range []string{"id", "name", "knowledge_id", "chunks", "attributes"} {
		props := map[string]any{}
		for k, v := range valid {
			props[k] = v
		}
		props[key] = 17
		_, err = decodeGraphSearchProjection(&neo4j.Record{Keys: []string{"n"}, Values: []any{props}}, "n")
		require.Error(t, err, key)
	}
}

func TestGraphSearchIntegration(t *testing.T) {
	uri := os.Getenv("WEKNORA_NEO4J_TEST_URI")
	if uri == "" {
		t.Skip("set WEKNORA_NEO4J_TEST_URI to run the live public graph-query regression")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	driver, err := neo4j.NewDriver(uri, neo4j.NoAuth())
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, driver.Close(context.Background())) })
	require.NoError(t, driver.VerifyConnectivity(ctx))
	repo := NewGraphSearchRepository(driver).(*Neo4jRepository)
	// Exercise escaping against a real engine, not only a string assertion.
	ns := types.NameSpace{KnowledgeBase: fmt.Sprintf("public_graph_%d_`", time.Now().UnixNano())}
	label, err := repo.graphSearchLabel(ns)
	require.NoError(t, err)
	outsideLabel, err := repo.graphSearchLabel(types.NameSpace{KnowledgeBase: ns.KnowledgeBase + "_outside"})
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_, err := neo4j.ExecuteQuery(cleanupCtx, driver, "MATCH (n:"+label+") DETACH DELETE n",
			nil, neo4j.EagerResultTransformer)
		assert.NoError(t, err)
	})
	_, err = neo4j.ExecuteQuery(ctx, driver, `
		CREATE (a:`+label+` {name:'Acme', kg:'doc1', chunks:['c1'], attributes:['attr1']}),
		       (b:`+label+` {name:'Acme Shanghai', kg:'doc1', chunks:['c1'], attributes:[]}),
		       (a2:`+label+` {name:'Acme', kg:'doc2', chunks:['c2'], attributes:['attr2']}),
		       (b2:`+label+` {name:'Acme Shanghai', kg:'doc2', chunks:['c2'], attributes:[]}),
		       (isolated:`+label+` {name:'Isolated', kg:'doc1', chunks:['c1'], attributes:[]}),
		       (outside:`+outsideLabel+` {name:'Outside', kg:'secret', chunks:['secret']}),
		       (a)-[:HEADQUARTERED_IN]->(b), (b)-[:RELATED_TO]->(a), (a)-[:SELF]->(a),
		       (a2)-[:HAS_BRANCH_IN]->(b2), (a)-[:MUST_NOT_LEAK]->(outside)
	`, nil, neo4j.EagerResultTransformer)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := neo4j.ExecuteQuery(context.Background(), driver,
			"MATCH (n:"+outsideLabel+") DETACH DELETE n", nil, neo4j.EagerResultTransformer)
		assert.NoError(t, err)
	})
	for _, query := range []string{"Acme", "Shanghai"} {
		result, err := repo.SearchGraph(ctx, ns, query)
		require.NoError(t, err)
		require.Len(t, result.Graph.Node, 4)
		expectedRelations := 4
		if query == "Shanghai" {
			expectedRelations = 3 // Self-loop is outside this one-hop neighbourhood.
		}
		require.Len(t, result.Graph.Relation, expectedRelations)
		names := map[string]string{}
		for _, node := range result.Graph.Node {
			names[node.ID] = node.Name
		}
		for _, relation := range result.Graph.Relation {
			require.NotEqual(t, "MUST_NOT_LEAK", relation.Type)
			if relation.Type == "HEADQUARTERED_IN" {
				require.Equal(t, "Acme", names[relation.SourceID])
				require.Equal(t, "Acme Shanghai", names[relation.TargetID])
			}
		}
		require.Empty(t, result.TruncationReasons)
	}
	isolated, err := repo.SearchGraph(ctx, ns, "Isolated")
	require.NoError(t, err)
	require.Len(t, isolated.Graph.Node, 1)
	require.Empty(t, isolated.Graph.Relation)
	empty, err := repo.SearchGraph(ctx, ns, "no match")
	require.NoError(t, err)
	require.Empty(t, empty.Graph.Node)
	// Full query text remains a parameter, including a Cypher-looking payload.
	empty, err = repo.SearchGraph(ctx, ns, "' RETURN 1 //")
	require.NoError(t, err)
	require.Empty(t, empty.Graph.Node)

	t.Run("seed cap and exact-name priority", func(t *testing.T) {
		_, err := neo4j.ExecuteQuery(ctx, driver, `
			UNWIND range(0, 104) AS i CREATE (n:`+label+`
				{name:'Cap '+toString(i), kg:'doc', chunks:['c1'], attributes:[]})
			WITH count(*) AS created
			CREATE (exact:`+label+` {name:'Cap', kg:'doc', chunks:['c1'], attributes:[]})`,
			nil, neo4j.EagerResultTransformer)
		require.NoError(t, err)
		result, err := repo.SearchGraph(ctx, ns, "Cap")
		require.NoError(t, err)
		require.Len(t, result.Graph.Node, types.GraphSearchMaxSeeds)
		require.Equal(t, "Cap", result.Graph.Node[0].Name)
		require.Contains(t, result.TruncationReasons, "candidate_seeds")
	})
	t.Run("row cap without duplicate edge expansion", func(t *testing.T) {
		_, err := neo4j.ExecuteQuery(ctx, driver, `
			CREATE (hub:`+label+` {name:'Hub', kg:'doc', chunks:['c1'], attributes:[]})
			WITH hub UNWIND range(0, 512) AS i
			CREATE (leaf:`+label+` {name:'Leaf '+toString(i), kg:'doc', chunks:['c1'], attributes:[]}),
			       (hub)-[:CONNECTS]->(leaf)`,
			nil, neo4j.EagerResultTransformer)
		require.NoError(t, err)
		result, err := repo.SearchGraph(ctx, ns, "Hub")
		require.NoError(t, err)
		require.Len(t, result.Graph.Relation, types.GraphSearchMaxRows)
		require.Contains(t, result.TruncationReasons, "candidate_relations")
	})
	t.Run("field projections are bounded before Bolt", func(t *testing.T) {
		_, err := neo4j.ExecuteQuery(ctx, driver, `
			CREATE (n:`+label+` {name:'Large', kg:'doc', chunks:$chunks, attributes:$attributes})`,
			map[string]any{
				"chunks":     strings.Split(strings.Repeat("c,", 600), ","),
				"attributes": []string{strings.Repeat("中", 3000)},
			}, neo4j.EagerResultTransformer)
		require.NoError(t, err)
		result, err := repo.SearchGraph(ctx, ns, "Large")
		require.NoError(t, err)
		require.Len(t, result.Graph.Node, 1)
		require.Len(t, result.Graph.Node[0].Chunks, 513)
		require.Len(t, []rune(result.Graph.Node[0].Attributes[0]), 1001)
	})
	t.Run("bounded two-hop expansion recalls new doc entity with KB isolation and row cap", func(t *testing.T) {
		hop2NS := types.NameSpace{KnowledgeBase: fmt.Sprintf("public_graph_hop2_%d", time.Now().UnixNano())}
		hop2Label, err := repo.graphSearchLabel(hop2NS)
		require.NoError(t, err)
		t.Cleanup(func() {
			cleanupCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			_, err := neo4j.ExecuteQuery(cleanupCtx, driver, "MATCH (n:"+hop2Label+") DETACH DELETE n",
				nil, neo4j.EagerResultTransformer)
			assert.NoError(t, err)
		})
		require.NoError(t, repo.AddGraph(
			ctx,
			types.NameSpace{KnowledgeBase: hop2NS.KnowledgeBase, Knowledge: "hop2-doc1"},
			[]*types.GraphData{{
				Node: []*types.GraphNode{
					{Name: "Hop2SeedROC22", Chunks: []string{"c1"}, Attributes: []string{"type:Cultivar"}},
					{Name: "Hop2BridgeGene", Chunks: []string{"c1"}, Attributes: []string{"type:GeneQTL"}},
				},
				Relation: []*types.GraphRelation{
					{Node1: "Hop2SeedROC22", Node2: "Hop2BridgeGene", Type: "ASSOCIATED_WITH_GENE"},
				},
			}},
		))
		require.NoError(t, repo.AddGraph(
			ctx,
			types.NameSpace{KnowledgeBase: hop2NS.KnowledgeBase, Knowledge: "hop2-doc2"},
			[]*types.GraphData{{
				Node: []*types.GraphNode{
					{Name: "Hop2BridgeGene", Chunks: []string{"c2"}, Attributes: []string{"type:GeneQTL"}},
					{Name: "蔗糖分", Chunks: []string{"c2"}, Attributes: []string{"type:Trait"}},
				},
				Relation: []*types.GraphRelation{
					{Node1: "Hop2BridgeGene", Node2: "蔗糖分", Type: "HAS_TRAIT"},
				},
			}},
		))
		require.NoError(t, repo.AddGraph(
			ctx,
			types.NameSpace{KnowledgeBase: hop2NS.KnowledgeBase, Knowledge: "hop2-doc3"},
			[]*types.GraphData{{
				Node: []*types.GraphNode{
					{Name: "Hop2NewDocPractice", Chunks: []string{"c3"}, Attributes: []string{"type:AgronomyPractice"}},
					{Name: "Hop2BridgeGene", Chunks: []string{"c3"}, Attributes: []string{"type:GeneQTL"}},
				},
				Relation: []*types.GraphRelation{
					{Node1: "Hop2NewDocPractice", Node2: "Hop2BridgeGene", Type: "APPLIED_TO"},
				},
			}},
		))
		// Cross-KB edge from Hop2BridgeGene to an outside-KB node must remain strictly isolated.
		_, err = neo4j.ExecuteQuery(ctx, driver, `
			MATCH (mid:`+hop2Label+` {name:'Hop2BridgeGene', kg:'hop2-doc1'}), (outside:`+outsideLabel+` {name:'Outside'})
			CREATE (mid)-[:MUST_NOT_LEAK_HOP2]->(outside)`,
			nil, neo4j.EagerResultTransformer)
		require.NoError(t, err)

		result, err := repo.SearchGraph(ctx, hop2NS, "Hop2SeedROC22")
		require.NoError(t, err)
		names := map[string]string{}
		docs := map[string]string{}
		var gotNames []string
		for _, node := range result.Graph.Node {
			names[node.ID] = node.Name
			docs[node.ID] = node.KnowledgeID
			gotNames = append(gotNames, node.Name)
		}
		require.Contains(t, gotNames, "Hop2SeedROC22")
		require.Contains(t, gotNames, "Hop2BridgeGene")
		require.Contains(t, gotNames, "蔗糖分")
		require.Contains(t, gotNames, "Hop2NewDocPractice")
		require.NotContains(t, gotNames, "Outside")
		require.Len(t, result.Graph.Relation, 3)
		for _, rel := range result.Graph.Relation {
			require.NotEqual(t, "MUST_NOT_LEAK_HOP2", rel.Type)
			switch rel.Type {
			case "ASSOCIATED_WITH_GENE":
				require.Equal(t, "Hop2SeedROC22", names[rel.SourceID])
				require.Equal(t, "Hop2BridgeGene", names[rel.TargetID])
				require.Equal(t, "hop2-doc1", docs[rel.SourceID])
				require.Equal(t, "hop2-doc1", docs[rel.TargetID])
			case "HAS_TRAIT":
				require.Equal(t, "Hop2BridgeGene", names[rel.SourceID])
				require.Equal(t, "蔗糖分", names[rel.TargetID])
				require.Equal(t, "hop2-doc2", docs[rel.SourceID])
				require.Equal(t, "hop2-doc2", docs[rel.TargetID])
			case "APPLIED_TO":
				require.Equal(t, "Hop2NewDocPractice", names[rel.SourceID])
				require.Equal(t, "Hop2BridgeGene", names[rel.TargetID])
				require.Equal(t, "hop2-doc3", docs[rel.SourceID])
				require.Equal(t, "hop2-doc3", docs[rel.TargetID])
			}
		}

		// Row budget applies across hop1 + hop2 combined.
		_, err = neo4j.ExecuteQuery(ctx, driver, `
			CREATE (s:`+label+` {name:'Hop2BudgetSeed', kg:'doc1', chunks:['c1'], attributes:[]}),
			       (m:`+label+` {name:'Hop2BudgetMid', kg:'doc1', chunks:['c1'], attributes:[]}),
			       (s)-[:LINK1]->(m)
			WITH m UNWIND range(0, 520) AS i
			CREATE (k:`+label+` {name:'Hop2Leaf '+toString(i), kg:'doc2', chunks:['c2'], attributes:[]}),
			       (m)-[:LINK2]->(k)`,
			nil, neo4j.EagerResultTransformer)
		require.NoError(t, err)
		capped, err := repo.SearchGraph(ctx, ns, "Hop2BudgetSeed")
		require.NoError(t, err)
		require.Len(t, capped.Graph.Relation, types.GraphSearchMaxRows)
		require.Contains(t, capped.TruncationReasons, "candidate_relations")
	})
}

func graphSearchProjectionMap(id, name, doc, chunk string, attrs ...string) map[string]any {
	attrAny := make([]any, len(attrs))
	for i, a := range attrs {
		attrAny[i] = a
	}
	return map[string]any{
		"id":           id,
		"name":         name,
		"knowledge_id": doc,
		"chunks":       []any{chunk},
		"attributes":   attrAny,
	}
}

func graphSearchStepRecord(
	srcAlias, dstAlias string,
	src, dst map[string]any,
	relID, sourceID, targetID, relType string,
) *neo4j.Record {
	return &neo4j.Record{
		Keys:   []string{srcAlias, dstAlias, "id", "source_id", "target_id", "type"},
		Values: []any{src, dst, relID, sourceID, targetID, relType},
	}
}

func TestGraphSearchTwoHopCypherBuildersAndStepCollection(t *testing.T) {
	seedCypher, seedParams := graphSearchSeedCypher("`ENTITY_kb`", "ROC22")
	require.Contains(t, seedCypher, "MATCH (n:`ENTITY_kb`)")
	require.Contains(t, seedCypher, "WHERE n.name CONTAINS $query")
	require.Equal(t, types.GraphSearchMaxSeeds+1, seedParams["probeLimit"])

	hop1Cypher, hop1Params := graphSearchHop1Cypher("`ENTITY_kb`", []string{"s1"}, types.GraphSearchMaxRows)
	require.Contains(t, hop1Cypher, "MATCH (n:`ENTITY_kb`)")
	require.Contains(t, hop1Cypher, "MATCH (n)-[r]-(m:`ENTITY_kb`)")
	require.Equal(t, types.GraphSearchMaxRows+1, hop1Params["probeLimit"])

	hop2Cypher, hop2Params := graphSearchHop2Cypher("`ENTITY_kb`", []string{"m1", "m2"}, []string{"r1"}, 12)
	require.Contains(t, hop2Cypher, "MATCH (m0:`ENTITY_kb`) WHERE elementId(m0) = $hop1[hop1_index]")
	require.Contains(t, hop2Cypher, "WHERE elementId(peer) = elementId(m0) OR (m0.name IS NOT NULL AND peer.name = m0.name)")
	require.Contains(t, hop2Cypher, "LIMIT $peerLimit")
	require.Contains(t, hop2Cypher, "LIMIT $maxPeers")
	require.Contains(t, hop2Cypher, "MATCH (m)-[r]-(k:`ENTITY_kb`)")
	require.Contains(t, hop2Cypher, "WHERE NOT elementId(r) IN $seenRels")
	require.Contains(t, hop2Cypher, "AND elementId(k) <> elementId(m)")
	require.Contains(t, hop2Cypher, "AND NOT k IN earlier_peers")
	require.Contains(t, hop2Cypher, "elementId(startNode(r)) AS source_id")
	require.Contains(t, hop2Cypher, "elementId(endNode(r)) AS target_id")
	require.Equal(t, 13, hop2Params["probeLimit"])
	require.Equal(t, types.GraphSearchMaxSeeds, hop2Params["peerLimit"])
	require.Equal(t, types.GraphSearchMaxSeeds, hop2Params["maxPeers"])
	require.Equal(t, []string{"m1", "m2"}, hop2Params["hop1"])
	require.Equal(t, []string{"r1"}, hop2Params["seenRels"])

	// Simulate disjoint per-kg AddGraph components:
	// doc1: ROC22 -> ScSPS1; doc2: ScSPS1 -> 蔗糖分; doc3: 水肥一体化滴灌 -> ScSPS1.
	seed := graphSearchProjectionMap("s1", "ROC22", "doc1", "c1", "type:Cultivar")
	midDoc1 := graphSearchProjectionMap("m1", "ScSPS1", "doc1", "c1", "type:GeneQTL")
	midDoc2 := graphSearchProjectionMap("m2", "ScSPS1", "doc2", "c2", "type:GeneQTL")
	midDoc3 := graphSearchProjectionMap("m3", "ScSPS1", "doc3", "c3", "type:GeneQTL")
	newDoc := graphSearchProjectionMap("k1", "蔗糖分", "doc2", "c2", "type:Trait")
	newDocRev := graphSearchProjectionMap("k2", "水肥一体化滴灌", "doc3", "c3", "type:AgronomyPractice")
	cappedExtra := graphSearchProjectionMap("k3", "ExtraDropped", "doc4", "c4", "type:Trait")

	out := &types.GraphSearchCandidates{
		Graph: &types.GraphData{
			Node: []*types.GraphNode{{ID: "s1", Name: "ROC22", KnowledgeID: "doc1", Chunks: []string{"c1"}}},
		},
	}
	seenNodes := map[string]bool{"s1": true}
	seenRels := map[string]bool{}
	var seenRelList []string
	count := 0

	hop1Rows := &graphRecordResult{
		records: []*neo4j.Record{
			graphSearchStepRecord("n", "m", seed, midDoc1, "r1", "s1", "m1", "ASSOCIATED_WITH_GENE"),
		},
	}
	hop1IDs, err := collectGraphSearchStep(
		context.Background(), hop1Rows, out, "n", "m", seenNodes, seenRels, &seenRelList, &count, 3,
	)
	require.NoError(t, err)
	require.Equal(t, []string{"m1"}, hop1IDs)
	require.Equal(t, 1, count)

	hop2Rows := &graphRecordResult{
		records: []*neo4j.Record{
			// Duplicate 1-hop edge must be skipped without consuming budget.
			graphSearchStepRecord("m", "k", midDoc1, seed, "r1", "s1", "m1", "ASSOCIATED_WITH_GENE"),
			// Forward cross-kg bridged 2-hop edge inside doc2.
			graphSearchStepRecord("m", "k", midDoc2, newDoc, "r2", "m2", "k1", "HAS_TRAIT"),
			// Reverse-directed cross-kg bridged 2-hop edge inside doc3 must keep source=k2, target=m3.
			graphSearchStepRecord("m", "k", midDoc3, newDocRev, "r3", "k2", "m3", "APPLIED_TO"),
			// 4th edge exceeds maxRows=3 and triggers candidate_relations without adding k3.
			graphSearchStepRecord("m", "k", midDoc1, cappedExtra, "r4", "m1", "k3", "HAS_TRAIT"),
		},
	}
	_, err = collectGraphSearchStep(
		context.Background(), hop2Rows, out, "m", "k", seenNodes, seenRels, &seenRelList, &count, 3,
	)
	require.NoError(t, err)
	require.Equal(t, 3, count)
	require.Len(t, out.Graph.Node, 6)
	require.False(t, seenNodes["k3"])
	require.Len(t, out.Graph.Relation, 3)
	require.Equal(t, "k2", out.Graph.Relation[2].SourceID)
	require.Equal(t, "m3", out.Graph.Relation[2].TargetID)
	require.Equal(t, []string{"candidate_relations"}, out.TruncationReasons)
}
