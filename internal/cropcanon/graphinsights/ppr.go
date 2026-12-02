// SPDX-License-Identifier: MIT
package graphinsights

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/cropcanon/taxonomy"
)

const (
	DefaultPPRDampingFactor     = 0.85
	DefaultPassageEdgeWeight    = 0.65
	DefaultFactEdgeBaseWeight   = 1.20
	DefaultPPRMaxIterations     = 50
	DefaultPPRConvergenceTol    = 1e-6
)

// PassageDocument represents a document chunk/passage and its extracted
// agronomic entities and directed relationships for HippoRAG-2 indexing.
type PassageDocument struct {
	PassageID  string         `json:"passage_id"`
	DocumentID string         `json:"document_id"`
	Content    string         `json:"content"`
	Crop       string         `json:"crop,omitempty"`
	Entities   []OntologyNode `json:"entities,omitempty"`
	Relations  []OntologyEdge `json:"relations,omitempty"`
}

// RankedPassage holds the Personalized PageRank score and multi-hop provenance
// path for a recalled passage node.
type RankedPassage struct {
	PassageID       string   `json:"passage_id"`
	DocumentID      string   `json:"document_id"`
	Content         string   `json:"content"`
	Crop            string   `json:"crop,omitempty"`
	PPRScore        float64  `json:"ppr_score"`
	MatchedEntities []string `json:"matched_entities"`
	MultiHopPath    []string `json:"multi_hop_path,omitempty"`
	HopCount        int      `json:"hop_count"`
}

// PPRQueryResult summarizes the outcome of a HippoRAG-2 passage-node PPR query.
type PPRQueryResult struct {
	Query                 string          `json:"query"`
	SeedEntities          []string        `json:"seed_entities"`
	Iterations            int             `json:"iterations"`
	Converged             bool            `json:"converged"`
	CommunityRecomputes   int             `json:"community_recomputes"`
	TotalEntityNodes      int             `json:"total_entity_nodes"`
	TotalPassageNodes     int             `json:"total_passage_nodes"`
	TotalSynonymEdges     int             `json:"total_synonym_edges"`
	Passages              []RankedPassage `json:"passages"`
}

// PassageGraphIndex implements a HippoRAG-2-inspired heterogeneous graph of
// agronomic Entity nodes, Passage nodes, Fact edges, and Taxonomy Synonym edges
// supporting incremental document addition without recomputing global Louvain
// community summaries.
type PassageGraphIndex struct {
	mu                  sync.RWMutex
	catalog             *taxonomy.Catalog
	dampingFactor       float64
	passageEdgeWeight   float64
	passages            map[string]PassageDocument
	entities            map[string]OntologyNode // normEntityKey -> OntologyNode
	ontologyGroups      map[string][]string     // ontologyID -> []normEntityKey
	adj                 map[string]map[string]float64
	edgeLabels          map[[2]string]string
	passageEntities     map[string][]string // passageID -> []normEntityKey
	synonymEdgeCount    int
	communityRecomputes int
	cachedLouvain       *LouvainInsightsReport
}

// NewPassageGraphIndex constructs a new HippoRAG-2 passage and entity PPR index.
func NewPassageGraphIndex(cat *taxonomy.Catalog) *PassageGraphIndex {
	if cat == nil {
		cat = taxonomy.DefaultCatalog()
	}
	return &PassageGraphIndex{
		catalog:           cat,
		dampingFactor:     DefaultPPRDampingFactor,
		passageEdgeWeight: DefaultPassageEdgeWeight,
		passages:          make(map[string]PassageDocument),
		entities:          make(map[string]OntologyNode),
		ontologyGroups:    make(map[string][]string),
		adj:               make(map[string]map[string]float64),
		edgeLabels:        make(map[[2]string]string),
		passageEntities:   make(map[string][]string),
	}
}

// RecomputeCommunities explicitly runs global Louvain community detection and
// increments the community recompute counter. Incremental document additions via
// AddDocumentIncremental NEVER call this method.
func (idx *PassageGraphIndex) RecomputeCommunities(resolution float64) LouvainInsightsReport {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	snap := idx.snapshotLocked()
	report := AnalyzeLouvainInsights(snap, resolution)
	idx.cachedLouvain = &report
	idx.communityRecomputes++
	return report
}

// CommunityRecomputeCount returns how many times global community summaries
// have been computed.
func (idx *PassageGraphIndex) CommunityRecomputeCount() int {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.communityRecomputes
}

// SeedGraphSnapshot registers validated ontology entities, taxonomy synonym
// edges, and directed fact edges into the PPR graph without adding passage
// nodes or recomputing Louvain communities. Multi-hop edges from the snapshot
// therefore participate in PPR random walks without fabricating passage links.
func (idx *PassageGraphIndex) SeedGraphSnapshot(snap GraphSnapshot) {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	for _, ent := range snap.Nodes {
		idx.registerEntityLocked(ent, "")
	}
	for _, rel := range snap.Edges {
		idx.addFactEdgeLocked(rel, "")
	}
}

// AddDocumentIncremental incrementally inserts a single passage document, its
// validated agronomic entities, directed fact edges, passage-containment edges,
// and taxonomy-driven synonym edges into the PPR graph without recomputing
// global Louvain community summaries.
func (idx *PassageGraphIndex) AddDocumentIncremental(doc PassageDocument) error {
	pid := strings.TrimSpace(doc.PassageID)
	if pid == "" {
		return fmt.Errorf("passage_id cannot be empty")
	}
	if strings.TrimSpace(doc.DocumentID) == "" {
		doc.DocumentID = pid
	}

	idx.mu.Lock()
	defer idx.mu.Unlock()

	pVertex := passageVertexKey(pid)
	idx.ensureVertexLocked(pVertex)

	// Collect and validate entities from explicit list + automatic taxonomy scan on content.
	docEntityKeys := make([]string, 0, len(doc.Entities)+4)
	seenInDoc := make(map[string]struct{})
	recordDocEntity := func(eKey string) {
		if _, seen := seenInDoc[eKey]; !seen {
			seenInDoc[eKey] = struct{}{}
			docEntityKeys = append(docEntityKeys, eKey)
		}
	}

	validDocEntities := make([]OntologyNode, 0, len(doc.Entities))
	for _, ent := range doc.Entities {
		if eKey, validated, ok := idx.registerEntityLocked(ent, pVertex); ok {
			recordDocEntity(eKey)
			validDocEntities = append(validDocEntities, validated)
		}
	}

	// Also match taxonomy terms in passage content to ensure synonym bridge nodes are indexed.
	if idx.catalog != nil && strings.TrimSpace(doc.Content) != "" {
		entries, surfaces := idx.catalog.MatchText(doc.Content)
		for i, entry := range entries {
			surface := surfaces[i]
			nt := categoryToNodeType(entry.Category)
			if nt == "" {
				continue
			}
			eKey, validated, ok := idx.registerEntityLocked(OntologyNode{
				ID:         surface,
				Title:      surface,
				Type:       nt,
				Crop:       entry.Crop,
				OntologyID: entry.OntologyID,
			}, pVertex)
			if ok {
				recordDocEntity(eKey)
				validDocEntities = append(validDocEntities, validated)
			}
		}
	}

	// Link content mentions of pre-registered snapshot entities when passage had no
	// explicit entity mapping for them.
	if strings.TrimSpace(doc.Content) != "" && len(idx.entities) > 0 {
		lowerContent := strings.ToLower(doc.Content)
		entityKeys := make([]string, 0, len(idx.entities))
		for k := range idx.entities {
			entityKeys = append(entityKeys, k)
		}
		sort.Strings(entityKeys)
		for _, eKey := range entityKeys {
			if _, seen := seenInDoc[eKey]; seen || utf8.RuneCountInString(eKey) < 2 {
				continue
			}
			if strings.Contains(lowerContent, eKey) {
				ent := idx.entities[eKey]
				if _, validated, ok := idx.registerEntityLocked(ent, pVertex); ok {
					recordDocEntity(eKey)
					validDocEntities = append(validDocEntities, validated)
				}
			}
		}
	}

	// Validate and insert directed fact edges.
	validDocRelations := make([]OntologyEdge, 0, len(doc.Relations))
	for _, rel := range doc.Relations {
		if validated, ok := idx.addFactEdgeLocked(rel, pVertex); ok {
			validDocRelations = append(validDocRelations, validated)
			recordDocEntity(normalizeEntityKey(validated.Source))
			recordDocEntity(normalizeEntityKey(validated.Target))
		}
	}

	doc.Entities = validDocEntities
	doc.Relations = validDocRelations
	idx.passages[pid] = doc
	idx.passageEntities[pid] = docEntityKeys
	return nil
}

func (idx *PassageGraphIndex) registerEntityLocked(raw OntologyNode, pVertex string) (string, OntologyNode, bool) {
	title := strings.TrimSpace(raw.Title)
	if title == "" {
		return "", OntologyNode{}, false
	}
	nt, ontoID, ok := InferNodeTypeFromText(title, string(raw.Type), raw.Description, idx.catalog)
	if !ok {
		return "", OntologyNode{}, false
	}
	raw.Title = title
	raw.Type = nt
	if raw.OntologyID == "" {
		raw.OntologyID = ontoID
	}
	if raw.ID == "" {
		raw.ID = title
	}
	eKey := normalizeEntityKey(title)
	existing, exists := idx.entities[eKey]
	if !exists {
		idx.entities[eKey] = raw
		existing = raw
	} else if existing.OntologyID == "" && raw.OntologyID != "" {
		existing.OntologyID = raw.OntologyID
		idx.entities[eKey] = existing
	}

	eVertex := entityVertexKey(eKey)
	idx.ensureVertexLocked(eVertex)
	if pVertex != "" {
		idx.addUndirectedEdgeLocked(pVertex, eVertex, idx.passageEdgeWeight, "PASSAGE_CONTAINS")
	}
	idx.wireSynonymEdgesForEntityLocked(eKey, existing)
	return eKey, existing, true
}

func (idx *PassageGraphIndex) addFactEdgeLocked(rel OntologyEdge, pVertex string) (OntologyEdge, bool) {
	srcTitle := strings.TrimSpace(rel.Source)
	tgtTitle := strings.TrimSpace(rel.Target)
	if srcTitle == "" || tgtTitle == "" || strings.EqualFold(srcTitle, tgtTitle) {
		return OntologyEdge{}, false
	}
	srcKey := normalizeEntityKey(srcTitle)
	tgtKey := normalizeEntityKey(tgtTitle)
	srcEnt, okSrc := idx.entities[srcKey]
	tgtEnt, okTgt := idx.entities[tgtKey]
	if !okSrc || !okTgt {
		return OntologyEdge{}, false
	}
	et, ok := InferEdgeTypeFromText(string(rel.Type), rel.Description, srcEnt.Type, tgtEnt.Type)
	if !ok {
		return OntologyEdge{}, false
	}
	rel.Type = et
	rel.Source = srcEnt.Title
	rel.Target = tgtEnt.Title
	weight := rel.Weight
	if weight <= 0 {
		if rel.Strength > 0 {
			weight = DefaultFactEdgeBaseWeight * (1.0 + float64(rel.Strength)/10.0)
		} else {
			weight = DefaultFactEdgeBaseWeight
		}
	}
	rel.Weight = weight

	srcV := entityVertexKey(srcKey)
	tgtV := entityVertexKey(tgtKey)
	idx.addUndirectedEdgeLocked(srcV, tgtV, weight, string(et))
	if pVertex != "" {
		idx.addUndirectedEdgeLocked(pVertex, srcV, idx.passageEdgeWeight, "PASSAGE_CONTAINS")
		idx.addUndirectedEdgeLocked(pVertex, tgtV, idx.passageEdgeWeight, "PASSAGE_CONTAINS")
	}
	return rel, true
}

// QueryPPR executes Personalized PageRank over the heterogeneous entity +
// passage + synonym graph to recall multi-hop relevant passages without
// requiring global community re-summarization.
func (idx *PassageGraphIndex) QueryPPR(query string, topK int) PPRQueryResult {
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	if topK <= 0 {
		topK = 5
	}
	res := PPRQueryResult{
		Query:               query,
		SeedEntities:        []string{},
		CommunityRecomputes: idx.communityRecomputes,
		TotalEntityNodes:    len(idx.entities),
		TotalPassageNodes:   len(idx.passages),
		TotalSynonymEdges:   idx.synonymEdgeCount,
		Passages:            []RankedPassage{},
	}
	if len(idx.passages) == 0 || strings.TrimSpace(query) == "" {
		return res
	}

	// Step 1: Identify seed entity vertices and personalization weights.
	seedWeights := make(map[string]float64)
	seedEntityKeys := make([]string, 0)
	seenSeedEntity := make(map[string]struct{})

	lowerQuery := strings.ToLower(strings.TrimSpace(query))
	queryTokens := splitPPRQueryTokens(lowerQuery)

	// 1a. Direct lexical match against indexed entity titles, plus partial token
	// match (lower weight) when an entity name extends a query term.
	for eKey, ent := range idx.entities {
		lowerTitle := strings.ToLower(ent.Title)
		if strings.Contains(lowerQuery, lowerTitle) {
			v := entityVertexKey(eKey)
			seedWeights[v] = math.Max(seedWeights[v], taxonomy.ExactQueryWeight)
			if _, ok := seenSeedEntity[eKey]; !ok {
				seenSeedEntity[eKey] = struct{}{}
				seedEntityKeys = append(seedEntityKeys, eKey)
			}
			continue
		}
		for _, tok := range queryTokens {
			if utf8.RuneCountInString(tok) >= 2 && strings.Contains(eKey, tok) {
				v := entityVertexKey(eKey)
				seedWeights[v] = math.Max(seedWeights[v], taxonomy.DefaultAliasWeight)
				if _, ok := seenSeedEntity[eKey]; !ok {
					seenSeedEntity[eKey] = struct{}{}
					seedEntityKeys = append(seedEntityKeys, eKey)
				}
				break
			}
		}
	}

	// 1b. Taxonomy match: matches query terms and seeds both exact surface forms
	// and synonym-grouped entities in the graph.
	if idx.catalog != nil {
		matchedEntries, hitForms := idx.catalog.MatchText(query)
		for i, entry := range matchedEntries {
			hitLower := strings.ToLower(strings.TrimSpace(hitForms[i]))
			for _, eKey := range idx.ontologyGroups[entry.OntologyID] {
				v := entityVertexKey(eKey)
				w := entry.EffectiveWeight()
				if eKey == hitLower {
					w = taxonomy.ExactQueryWeight
				}
				if w > seedWeights[v] {
					seedWeights[v] = w
				}
				if _, ok := seenSeedEntity[eKey]; !ok {
					seenSeedEntity[eKey] = struct{}{}
					seedEntityKeys = append(seedEntityKeys, eKey)
				}
			}
			// Also check any indexed entity matching any surface form of this taxonomy entry.
			for _, sf := range entry.AllSurfaceForms() {
				sfKey := normalizeEntityKey(sf)
				if _, exists := idx.entities[sfKey]; exists {
					v := entityVertexKey(sfKey)
					w := entry.EffectiveWeight()
					if sfKey == hitLower {
						w = taxonomy.ExactQueryWeight
					}
					if w > seedWeights[v] {
						seedWeights[v] = w
					}
					if _, ok := seenSeedEntity[sfKey]; !ok {
						seenSeedEntity[sfKey] = struct{}{}
						seedEntityKeys = append(seedEntityKeys, sfKey)
					}
				}
			}
		}
	}

	// 1c. Fallback token match if no entity matched directly.
	if len(seedWeights) == 0 {
		for pid, pdoc := range idx.passages {
			lowerContent := strings.ToLower(pdoc.Content)
			matched := strings.Contains(lowerContent, lowerQuery)
			if !matched {
				for _, tok := range queryTokens {
					if utf8.RuneCountInString(tok) >= 2 && strings.Contains(lowerContent, tok) {
						matched = true
						break
					}
				}
			}
			if matched {
				seedWeights[passageVertexKey(pid)] = 0.25
			}
		}
	}

	if len(seedWeights) == 0 {
		return res
	}

	sort.Strings(seedEntityKeys)
	for _, eKey := range seedEntityKeys {
		res.SeedEntities = append(res.SeedEntities, idx.entities[eKey].Title)
	}

	// Collect all vertices in deterministic order.
	vertices := make([]string, 0, len(idx.adj))
	for v := range idx.adj {
		vertices = append(vertices, v)
	}
	sort.Strings(vertices)
	vCount := len(vertices)
	vIndex := make(map[string]int, vCount)
	for i, v := range vertices {
		vIndex[v] = i
	}

	// Normalize personalization vector p.
	p := make([]float64, vCount)
	var sumP float64
	for v, w := range seedWeights {
		if i, ok := vIndex[v]; ok && w > 0 {
			p[i] = w
			sumP += w
		}
	}
	if sumP == 0 {
		return res
	}
	for i := range p {
		p[i] /= sumP
	}

	// Precompute outgoing total weight per vertex.
	outWeight := make([]float64, vCount)
	for i, u := range vertices {
		var s float64
		for _, w := range idx.adj[u] {
			s += w
		}
		outWeight[i] = s
	}

	// Power iteration: r = (1 - alpha) * p + alpha * M^T * r
	alpha := idx.dampingFactor
	r := make([]float64, vCount)
	copy(r, p)
	nextR := make([]float64, vCount)

	converged := false
	iterations := 0
	for iter := 1; iter <= DefaultPPRMaxIterations; iter++ {
		iterations = iter
		var danglingMass float64
		for i := 0; i < vCount; i++ {
			nextR[i] = (1.0 - alpha) * p[i]
			if outWeight[i] == 0 {
				danglingMass += r[i]
			}
		}
		if danglingMass > 0 {
			for i := 0; i < vCount; i++ {
				nextR[i] += alpha * danglingMass * p[i]
			}
		}
		for i, u := range vertices {
			if outWeight[i] == 0 || r[i] == 0 {
				continue
			}
			contrib := alpha * r[i] / outWeight[i]
			for nb, w := range idx.adj[u] {
				j := vIndex[nb]
				nextR[j] += contrib * w
			}
		}

		var diff float64
		for i := 0; i < vCount; i++ {
			diff += math.Abs(nextR[i] - r[i])
			r[i] = nextR[i]
		}
		if diff < DefaultPPRConvergenceTol {
			converged = true
			break
		}
	}

	res.Iterations = iterations
	res.Converged = converged

	// Score and rank passage nodes.
	ranked := make([]RankedPassage, 0, len(idx.passages))
	for pid, pdoc := range idx.passages {
		pV := passageVertexKey(pid)
		pi, ok := vIndex[pV]
		if !ok {
			continue
		}
		score := r[pi]
		if score <= 0 {
			continue
		}
		path, hops := idx.reconstructBestPathLocked(seedEntityKeys, pV)
		var matchedEnts []string
		for _, eKey := range idx.passageEntities[pid] {
			if ent, ok := idx.entities[eKey]; ok {
				matchedEnts = append(matchedEnts, ent.Title)
			}
		}
		sort.Strings(matchedEnts)

		ranked = append(ranked, RankedPassage{
			PassageID:       pid,
			DocumentID:      pdoc.DocumentID,
			Content:         pdoc.Content,
			Crop:            pdoc.Crop,
			PPRScore:        math.Round(score*1e6) / 1e6,
			MatchedEntities: matchedEnts,
			MultiHopPath:    path,
			HopCount:        hops,
		})
	}

	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].PPRScore != ranked[j].PPRScore {
			return ranked[i].PPRScore > ranked[j].PPRScore
		}
		return ranked[i].PassageID < ranked[j].PassageID
	})
	if len(ranked) > topK {
		ranked = ranked[:topK]
	}
	res.Passages = ranked
	return res
}

func (idx *PassageGraphIndex) wireSynonymEdgesForEntityLocked(eKey string, ent OntologyNode) {
	if idx.catalog == nil {
		return
	}
	matchedEntries, _ := idx.catalog.MatchText(ent.Title)
	if ent.OntologyID != "" && len(matchedEntries) == 0 {
		for _, ce := range idx.catalog.Entries() {
			if ce.OntologyID == ent.OntologyID {
				matchedEntries = append(matchedEntries, ce)
				break
			}
		}
	}

	eVertex := entityVertexKey(eKey)
	for _, entry := range matchedEntries {
		oid := entry.OntologyID
		if oid == "" {
			oid = "canon:" + strings.ToLower(entry.Canonical)
		}
		group := idx.ontologyGroups[oid]
		alreadyInGroup := false
		for _, peerKey := range group {
			if peerKey == eKey {
				alreadyInGroup = true
				continue
			}
			peerVertex := entityVertexKey(peerKey)
			isNew := idx.addUndirectedEdgeLocked(eVertex, peerVertex, entry.EffectiveWeight(), "SYNONYM_OF")
			if isNew {
				idx.synonymEdgeCount++
			}
		}
		if !alreadyInGroup {
			idx.ontologyGroups[oid] = append(group, eKey)
		}
	}
}

func (idx *PassageGraphIndex) reconstructBestPathLocked(seedEntityKeys []string, targetPassageVertex string) ([]string, int) {
	if len(seedEntityKeys) == 0 {
		return nil, 0
	}
	type bfsState struct {
		vertex string
		path   []string
		hops   int
	}
	visited := make(map[string]bool)
	queue := make([]bfsState, 0, len(seedEntityKeys))
	for _, eKey := range seedEntityKeys {
		v := entityVertexKey(eKey)
		title := idx.vertexDisplayLabelLocked(v)
		visited[v] = true
		queue = append(queue, bfsState{
			vertex: v,
			path:   []string{title},
			hops:   0,
		})
	}

	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		if curr.vertex == targetPassageVertex {
			return curr.path, curr.hops
		}
		if curr.hops >= 5 {
			continue
		}

		// Sort neighbors by edge weight descending for deterministic highest-strength path.
		type nbItem struct {
			v string
			w float64
		}
		nbs := make([]nbItem, 0, len(idx.adj[curr.vertex]))
		for nb, w := range idx.adj[curr.vertex] {
			// Traverse through entity nodes to reach the target passage node;
			// avoid hopping through unrelated intermediate passage nodes if entity paths exist.
			if strings.HasPrefix(nb, "pas:") && nb != targetPassageVertex {
				continue
			}
			nbs = append(nbs, nbItem{v: nb, w: w})
		}
		sort.Slice(nbs, func(i, j int) bool {
			if nbs[i].w != nbs[j].w {
				return nbs[i].w > nbs[j].w
			}
			return nbs[i].v < nbs[j].v
		})

		for _, nb := range nbs {
			if visited[nb.v] {
				continue
			}
			visited[nb.v] = true
			label := idx.edgeLabels[[2]string{curr.vertex, nb.v}]
			if label == "" {
				label = "RELATED"
			}
			nextPath := make([]string, len(curr.path)+1)
			copy(nextPath, curr.path)
			nextPath[len(curr.path)] = fmt.Sprintf("--[%s]--> %s", label, idx.vertexDisplayLabelLocked(nb.v))
			queue = append(queue, bfsState{
				vertex: nb.v,
				path:   nextPath,
				hops:   curr.hops + 1,
			})
		}
	}
	return nil, 0
}

func (idx *PassageGraphIndex) vertexDisplayLabelLocked(v string) string {
	if strings.HasPrefix(v, "ent:") {
		key := strings.TrimPrefix(v, "ent:")
		if ent, ok := idx.entities[key]; ok {
			return fmt.Sprintf("%s (%s)", ent.Title, ent.Type)
		}
		return key
	}
	if strings.HasPrefix(v, "pas:") {
		return "Passage:" + strings.TrimPrefix(v, "pas:")
	}
	return v
}

func (idx *PassageGraphIndex) snapshotLocked() GraphSnapshot {
	nodes := make([]OntologyNode, 0, len(idx.entities))
	for _, ent := range idx.entities {
		nodes = append(nodes, ent)
	}
	var edges []OntologyEdge
	for _, pdoc := range idx.passages {
		edges = append(edges, pdoc.Relations...)
	}
	return BuildValidatedSnapshot(nodes, edges)
}

func (idx *PassageGraphIndex) ensureVertexLocked(v string) {
	if _, ok := idx.adj[v]; !ok {
		idx.adj[v] = make(map[string]float64)
	}
}

func (idx *PassageGraphIndex) addUndirectedEdgeLocked(u, v string, weight float64, label string) bool {
	if u == v || weight <= 0 {
		return false
	}
	idx.ensureVertexLocked(u)
	idx.ensureVertexLocked(v)
	_, existed := idx.adj[u][v]
	if weight > idx.adj[u][v] {
		idx.adj[u][v] = weight
	}
	if weight > idx.adj[v][u] {
		idx.adj[v][u] = weight
	}
	if label != "" {
		if _, ok := idx.edgeLabels[[2]string{u, v}]; !ok || label == "SYNONYM_OF" {
			idx.edgeLabels[[2]string{u, v}] = label
			idx.edgeLabels[[2]string{v, u}] = label
		}
	}
	return !existed
}

func normalizeEntityKey(title string) string {
	return strings.ToLower(strings.TrimSpace(title))
}

func entityVertexKey(normKey string) string {
	return "ent:" + normKey
}

func passageVertexKey(passageID string) string {
	return "pas:" + passageID
}

func categoryToNodeType(cat taxonomy.Category) NodeType {
	switch cat {
	case taxonomy.CategoryCrop:
		return NodeTypeCrop
	case taxonomy.CategoryCultivar:
		return NodeTypeCultivar
	case taxonomy.CategoryGeneQTL:
		return NodeTypeGeneQTL
	case taxonomy.CategoryTrait:
		return NodeTypeTrait
	case taxonomy.CategoryDisease:
		return NodeTypePathogenPest
	default:
		return ""
	}
}

func splitPPRQueryTokens(lowerQuery string) []string {
	fields := strings.FieldsFunc(lowerQuery, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r)
	})
	seen := make(map[string]struct{}, len(fields))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}
