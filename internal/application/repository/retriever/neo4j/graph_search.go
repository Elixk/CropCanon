// Package neo4j implements the knowledge graph storage and query adapters.
package neo4j

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

// NewGraphSearchRepository constructs the bounded public-query adapter.
func NewGraphSearchRepository(driver neo4j.Driver) interfaces.GraphSearchRepository {
	return &Neo4jRepository{driver: driver, nodePrefix: "ENTITY"}
}

// graphSearchProjection bounds fields before they cross Bolt. One extra item
// (or character) lets the service report clipping instead of a false total.
func graphSearchProjection(alias string) string {
	return alias + ` {
		id: elementId(` + alias + `),
		name: substring(` + alias + `.name, 0, 513),
		knowledge_id: substring(` + alias + `.kg, 0, 129),
		chunks: [c IN ` + alias + `.chunks[..513] | substring(c, 0, 129)],
		attributes: [a IN ` + alias + `.attributes[..21] | substring(a, 0, 1001)]
	}`
}

// graphSearchLabel quotes every identifier. KB IDs are data, never Cypher,
// including imported/legacy IDs containing punctuation or backticks.
func (n *Neo4jRepository) graphSearchLabel(namespace types.NameSpace) (string, error) {
	if namespace.KnowledgeBase == "" || namespace.Knowledge != "" {
		return "", fmt.Errorf("graph search requires exactly one knowledge base")
	}
	labels := n.Labels(namespace)
	for i, label := range labels {
		labels[i] = "`" + strings.ReplaceAll(label, "`", "``") + "`"
	}
	return strings.Join(labels, ":"), nil
}

type graphSearchRows interface {
	Next(context.Context) bool
	Record() *neo4j.Record
	Err() error
}

func graphSearchSeedCypher(label, query string) (string, map[string]any) {
	cypher := `
			MATCH (n:` + label + `)
			WHERE n.name CONTAINS $query
			WITH n ORDER BY CASE WHEN n.name = $query THEN 0 ELSE 1 END,
				size(n.name), n.name, n.kg, elementId(n)
			LIMIT $probeLimit
			RETURN ` + graphSearchProjection("n") + ` AS n`
	params := map[string]any{
		"query":      query,
		"probeLimit": types.GraphSearchMaxSeeds + 1,
	}
	return cypher, params
}

func graphSearchHop1Cypher(label string, seedIDs []string, maxRows int) (string, map[string]any) {
	cypher := `
			UNWIND range(0, size($seeds) - 1) AS seed_index
			MATCH (n:` + label + `) WHERE elementId(n) = $seeds[seed_index]
			MATCH (n)-[r]-(m:` + label + `)
			WHERE NOT elementId(m) IN $seeds[0..seed_index]
			WITH n, r, m, seed_index ORDER BY seed_index, elementId(r)
			LIMIT $probeLimit
			RETURN ` + graphSearchProjection("n") + ` AS n, ` + graphSearchProjection("m") + ` AS m,
				elementId(r) AS id, elementId(startNode(r)) AS source_id,
				elementId(endNode(r)) AS target_id, substring(type(r), 0, 129) AS type`
	params := map[string]any{
		"seeds":      seedIDs,
		"probeLimit": maxRows + 1,
	}
	return cypher, params
}

func graphSearchHop2Cypher(label string, hop1IDs, seenRelIDs []string, remainingRows int) (string, map[string]any) {
	if remainingRows < 0 {
		remainingRows = 0
	}
	if seenRelIDs == nil {
		seenRelIDs = []string{}
	}
	// Bridge across disjoint per-document kg subgraphs sharing the same entity
	// name within this KB while keeping peer fan-out bounded and prioritizing
	// direct 1-hop node IDs before same-KB peer nodes.
	cypher := `
			UNWIND range(0, size($hop1) - 1) AS hop1_index
			MATCH (m0:` + label + `) WHERE elementId(m0) = $hop1[hop1_index]
			CALL {
				WITH m0
				MATCH (peer:` + label + `)
				WHERE elementId(peer) = elementId(m0) OR (m0.name IS NOT NULL AND peer.name = m0.name)
				WITH peer
				ORDER BY CASE WHEN elementId(peer) = elementId(m0) THEN 0 ELSE 1 END,
					peer.kg, elementId(peer)
				LIMIT $peerLimit
				RETURN peer
			}
			WITH peer AS m,
				min(hop1_index) AS best_hop1_index,
				min(CASE WHEN elementId(peer) = $hop1[hop1_index] THEN 0 ELSE 1 END) AS peer_rank
			ORDER BY best_hop1_index, peer_rank, m.kg, elementId(m)
			LIMIT $maxPeers
			WITH collect(m) AS peers
			UNWIND range(0, size(peers) - 1) AS peer_index
			WITH peers[peer_index] AS m, peers[0..peer_index] AS earlier_peers, peer_index
			MATCH (m)-[r]-(k:` + label + `)
			WHERE NOT elementId(r) IN $seenRels
				AND elementId(k) <> elementId(m)
				AND NOT k IN earlier_peers
			WITH m, r, k, peer_index ORDER BY peer_index, elementId(r)
			LIMIT $probeLimit
			RETURN ` + graphSearchProjection("m") + ` AS m, ` + graphSearchProjection("k") + ` AS k,
				elementId(r) AS id, elementId(startNode(r)) AS source_id,
				elementId(endNode(r)) AS target_id, substring(type(r), 0, 129) AS type`
	params := map[string]any{
		"hop1":       hop1IDs,
		"seenRels":   seenRelIDs,
		"peerLimit":  types.GraphSearchMaxSeeds,
		"maxPeers":   types.GraphSearchMaxSeeds,
		"probeLimit": remainingRows + 1,
	}
	return cypher, params
}

func markGraphSearchTruncation(out *types.GraphSearchCandidates, reason string) {
	if out == nil || reason == "" {
		return
	}
	if !slices.Contains(out.TruncationReasons, reason) {
		out.TruncationReasons = append(out.TruncationReasons, reason)
	}
}

func collectGraphSearchStep(
	ctx context.Context,
	rows graphSearchRows,
	out *types.GraphSearchCandidates,
	srcAlias, dstAlias string,
	seenNodes, seenRels map[string]bool,
	seenRelList *[]string,
	count *int,
	maxRows int,
) ([]string, error) {
	var discovered []string
	for rows.Next(ctx) {
		if *count >= maxRows {
			markGraphSearchTruncation(out, "candidate_relations")
			continue
		}
		record := rows.Record()
		relation := &types.GraphRelation{}
		for field, dest := range map[string]*string{
			"id": &relation.ID, "source_id": &relation.SourceID,
			"target_id": &relation.TargetID, "type": &relation.Type,
		} {
			v, _, err := neo4j.GetRecordValue[string](record, field)
			if err != nil || v == "" {
				return nil, fmt.Errorf("invalid graph relationship field %s", field)
			}
			*dest = v
		}
		if seenRels[relation.ID] {
			continue
		}
		srcNode, err := decodeGraphSearchProjection(record, srcAlias)
		if err != nil {
			return nil, err
		}
		dstNode, err := decodeGraphSearchProjection(record, dstAlias)
		if err != nil {
			return nil, err
		}
		for i, node := range []*types.GraphNode{srcNode, dstNode} {
			if !seenNodes[node.ID] {
				seenNodes[node.ID] = true
				out.Graph.Node = append(out.Graph.Node, node)
				if i == 1 {
					discovered = append(discovered, node.ID)
				}
			}
		}
		if !seenNodes[relation.SourceID] || !seenNodes[relation.TargetID] {
			return nil, fmt.Errorf("graph relationship has an unreturned endpoint")
		}
		seenRels[relation.ID] = true
		if seenRelList != nil {
			*seenRelList = append(*seenRelList, relation.ID)
		}
		out.Graph.Relation = append(out.Graph.Relation, relation)
		*count++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return discovered, nil
}

// SearchGraph returns ranked seed entities and a bounded two-hop neighbourhood.
func (n *Neo4jRepository) SearchGraph(
	ctx context.Context, namespace types.NameSpace, query string,
) (*types.GraphSearchCandidates, error) {
	if n.driver == nil {
		return nil, nil // Distinguished from an available backend with no matches.
	}
	label, err := n.graphSearchLabel(namespace)
	if err != nil {
		return nil, err
	}
	session := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer func() {
		if err := session.Close(ctx); err != nil {
			logger.Warnf(ctx, "Failed to close graph query session: %v", err)
		}
	}()
	value, err := session.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		out := &types.GraphSearchCandidates{Graph: &types.GraphData{}}
		seedQuery, seedParams := graphSearchSeedCypher(label, query)
		seedResult, err := tx.Run(ctx, seedQuery, seedParams)
		if err != nil {
			return nil, err
		}
		seedIDs := []string{}
		seen := map[string]bool{}
		for seedResult.Next(ctx) {
			if len(seedIDs) == types.GraphSearchMaxSeeds {
				markGraphSearchTruncation(out, "candidate_seeds")
				continue
			}
			node, err := decodeGraphSearchProjection(seedResult.Record(), "n")
			if err != nil {
				return nil, err
			}
			seedIDs = append(seedIDs, node.ID)
			seen[node.ID] = true
			out.Graph.Node = append(out.Graph.Node, node)
		}
		if err := seedResult.Err(); err != nil {
			return nil, err
		}
		if len(seedIDs) == 0 {
			return out, nil
		}
		// Keep relation-less seeds, and expand each stored edge only from its
		// earliest seed. Target matches cannot reverse the stored direction or
		// fill the budget twice. Both endpoints must carry the KB label.
		hop1Query, hop1Params := graphSearchHop1Cypher(label, seedIDs, types.GraphSearchMaxRows)
		rows, err := tx.Run(ctx, hop1Query, hop1Params)
		if err != nil {
			return nil, err
		}
		count := 0
		seenRels := map[string]bool{}
		seenRelList := make([]string, 0)
		hop1IDs, err := collectGraphSearchStep(
			ctx, rows, out, "n", "m", seen, seenRels, &seenRelList, &count, types.GraphSearchMaxRows,
		)
		if err != nil {
			return nil, err
		}
		// Bounded 2-hop expansion from the newly discovered 1-hop frontier within
		// the same read transaction and remaining row budget.
		if len(hop1IDs) > 0 && (count < types.GraphSearchMaxRows || !slices.Contains(out.TruncationReasons, "candidate_relations")) {
			remaining := types.GraphSearchMaxRows - count
			hop2Query, hop2Params := graphSearchHop2Cypher(label, hop1IDs, seenRelList, remaining)
			hop2Rows, err := tx.Run(ctx, hop2Query, hop2Params)
			if err != nil {
				return nil, err
			}
			if _, err := collectGraphSearchStep(
				ctx, hop2Rows, out, "m", "k", seen, seenRels, &seenRelList, &count, types.GraphSearchMaxRows,
			); err != nil {
				return nil, err
			}
		}
		return out, nil
	}, neo4j.WithTxTimeout(types.GraphSearchTimeout))
	if err != nil {
		return nil, err
	}
	return value.(*types.GraphSearchCandidates), nil
}

func decodeGraphSearchProjection(record *neo4j.Record, alias string) (*types.GraphNode, error) {
	if record == nil {
		return nil, fmt.Errorf("nil graph search record")
	}
	value, ok := record.Get(alias)
	props, isMap := value.(map[string]any)
	if !ok || !isMap {
		return nil, fmt.Errorf("invalid graph node projection")
	}
	node := &types.GraphNode{}
	for key, dest := range map[string]*string{"id": &node.ID, "name": &node.Name, "knowledge_id": &node.KnowledgeID} {
		value, ok := props[key].(string)
		if !ok || value == "" {
			return nil, fmt.Errorf("graph node has no %s", key)
		}
		*dest = value
	}
	for key, dest := range map[string]*[]string{"chunks": &node.Chunks, "attributes": &node.Attributes} {
		*dest = []string{}
		if props[key] == nil {
			continue
		}
		values, ok := props[key].([]any)
		if !ok {
			return nil, fmt.Errorf("invalid graph node %s", key)
		}
		for _, value := range values {
			text, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("invalid graph node %s item", key)
			}
			*dest = append(*dest, text)
		}
	}
	return node, nil
}
