// SPDX-License-Identifier: MIT
package graphinsights

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
)

// CommunitySummary describes a single Louvain community in the agronomic graph.
type CommunitySummary struct {
	CommunityID       int        `json:"community_id"`
	NodeTitles        []string   `json:"node_titles"`
	NodeTypes         []NodeType `json:"node_types"`
	DominantNodeType  NodeType   `json:"dominant_node_type"`
	NodeCount         int        `json:"node_count"`
	InternalEdges     int        `json:"internal_edges"`
	InternalWeight    float64    `json:"internal_weight"`
	ExternalEdges     int        `json:"external_edges"`
	Density           float64    `json:"density"`
	MeanIntraDegree   float64    `json:"mean_intra_degree"`
}

// BridgeNode identifies a cross-community connector entity that bridges two or
// more agronomic communities.
type BridgeNode struct {
	Title                string   `json:"title"`
	Type                 NodeType `json:"type"`
	HomeCommunityID      int      `json:"home_community_id"`
	ConnectedCommunities []int    `json:"connected_communities"`
	IntraDegree          int      `json:"intra_degree"`
	CrossCommunityDegree int      `json:"cross_community_degree"`
	ParticipationCoeff   float64  `json:"participation_coeff"`
	BridgeScore          float64  `json:"bridge_score"`
}

// ResearchGap represents a sparse or missing cross-community agronomic coupling
// compiled from Louvain topology analysis.
type ResearchGap struct {
	CommunityA          int      `json:"community_a"`
	CommunityB          int      `json:"community_b"`
	FocusNodesA         []string `json:"focus_nodes_a"`
	FocusNodesB         []string `json:"focus_nodes_b"`
	DominantTypeA       NodeType `json:"dominant_type_a"`
	DominantTypeB       NodeType `json:"dominant_type_b"`
	ObservedCrossEdges  int      `json:"observed_cross_edges"`
	CrossDensity        float64  `json:"cross_density"`
	GapScore            float64  `json:"gap_score"`
	SuggestedEdgeType   EdgeType `json:"suggested_edge_type"`
	SuggestedTopic      string   `json:"suggested_topic"`
	ResearchQuestion    string   `json:"research_question"`
}

// LouvainInsightsReport aggregates community density metrics, bridge nodes,
// and sparse knowledge research gaps.
type LouvainInsightsReport struct {
	TotalNodes   int                `json:"total_nodes"`
	TotalEdges   int                `json:"total_edges"`
	Modularity   float64            `json:"modularity"`
	Communities  []CommunitySummary `json:"communities"`
	BridgeNodes  []BridgeNode       `json:"bridge_nodes"`
	ResearchGaps []ResearchGap      `json:"research_gaps"`
}

// AnalyzeLouvainInsights runs clean-room deterministic Louvain community
// detection on a validated GraphSnapshot and compiles community density metrics,
// cross-community bridge nodes, and sparse agronomic research gaps.
func AnalyzeLouvainInsights(snap GraphSnapshot, resolution float64) LouvainInsightsReport {
	resolution = NormalizeLouvainResolution(resolution)
	report := LouvainInsightsReport{
		TotalNodes:   len(snap.Nodes),
		TotalEdges:   len(snap.Edges),
		Communities:  []CommunitySummary{},
		BridgeNodes:  []BridgeNode{},
		ResearchGaps: []ResearchGap{},
	}
	if len(snap.Nodes) == 0 {
		return report
	}

	// Sort nodes deterministically by Title.
	nodes := make([]OntologyNode, len(snap.Nodes))
	copy(nodes, snap.Nodes)
	sort.Slice(nodes, func(i, j int) bool {
		return nodes[i].Title < nodes[j].Title
	})

	n := len(nodes)
	titleToIdx := make(map[string]int, n)
	for i, nd := range nodes {
		titleToIdx[nd.Title] = i
	}

	// Build symmetric weighted adjacency list for modularity optimization
	// while tracking directed edge counts for density metrics.
	adj := make([]map[int]float64, n)
	for i := 0; i < n; i++ {
		adj[i] = make(map[int]float64)
	}
	degWeight := make([]float64, n)
	totalWeight := 0.0
	validEdgeCount := 0

	type indexedEdge struct {
		u      int
		v      int
		weight float64
		etype  EdgeType
	}
	var indexedEdges []indexedEdge

	for _, e := range snap.Edges {
		u, okU := titleToIdx[e.Source]
		v, okV := titleToIdx[e.Target]
		if !okU || !okV || u == v {
			continue
		}
		w := e.Weight
		if w <= 0 {
			w = 1.0
		}
		adj[u][v] += w
		adj[v][u] += w
		degWeight[u] += w
		degWeight[v] += w
		totalWeight += w
		validEdgeCount++
		indexedEdges = append(indexedEdges, indexedEdge{u: u, v: v, weight: w, etype: e.Type})
	}
	report.TotalEdges = validEdgeCount

	// Initialize each node in its own community.
	comm := make([]int, n)
	commTot := make(map[int]float64, n)
	for i := 0; i < n; i++ {
		comm[i] = i
		commTot[i] = degWeight[i]
	}

	if totalWeight > 0 {
		m2 := 2.0 * totalWeight
		const maxPasses = 32
		for pass := 0; pass < maxPasses; pass++ {
			moved := false
			for i := 0; i < n; i++ {
				oldC := comm[i]
				ki := degWeight[i]
				if ki == 0 {
					continue
				}

				// Accumulate edge weights from node i to neighboring communities.
				neighCommWeights := make(map[int]float64)
				neighCommWeights[oldC] = 0
				for nb, w := range adj[i] {
					neighCommWeights[comm[nb]] += w
				}

				// Remove i from oldC temporarily.
				commTot[oldC] -= ki

				// Collect candidate communities in deterministic order.
				candComms := make([]int, 0, len(neighCommWeights))
				for c := range neighCommWeights {
					candComms = append(candComms, c)
				}
				sort.Ints(candComms)

				bestC := oldC
				bestGain := 0.0
				baseLoss := neighCommWeights[oldC] - resolution*(commTot[oldC]*ki)/m2

				for _, candC := range candComms {
					kIn := neighCommWeights[candC]
					sigmaTot := commTot[candC]
					gain := (kIn - resolution*(sigmaTot*ki)/m2) - baseLoss
					if gain > bestGain+1e-9 || (math.Abs(gain-bestGain) <= 1e-9 && candC < bestC && gain > 1e-9) {
						bestGain = gain
						bestC = candC
					}
				}

				comm[i] = bestC
				commTot[bestC] += ki
				if bestC != oldC {
					moved = true
				}
			}
			if !moved {
				break
			}
		}
	}

	// Renumber communities deterministically 0..K-1 by first member index.
	remap := make(map[int]int)
	nextCommID := 0
	for i := 0; i < n; i++ {
		c := comm[i]
		if _, ok := remap[c]; !ok {
			remap[c] = nextCommID
			nextCommID++
		}
		comm[i] = remap[c]
	}
	numComms := nextCommID

	// Compute modularity Q.
	if totalWeight > 0 {
		m2 := 2.0 * totalWeight
		var q float64
		for i := 0; i < n; i++ {
			for j := 0; j < n; j++ {
				if comm[i] != comm[j] {
					continue
				}
				aij := adj[i][j]
				q += aij - resolution*(degWeight[i]*degWeight[j])/m2
			}
		}
		report.Modularity = math.Round((q/m2)*10000) / 10000
	}

	// Group members per community.
	commMembers := make([][]int, numComms)
	for i := 0; i < n; i++ {
		commMembers[comm[i]] = append(commMembers[comm[i]], i)
	}

	// Count internal/external directed edges and cross-community matrix.
	internalEdges := make([]int, numComms)
	internalWeight := make([]float64, numComms)
	externalEdges := make([]int, numComms)
	crossMatrix := make(map[[2]int]int)

	for _, e := range indexedEdges {
		cu := comm[e.u]
		cv := comm[e.v]
		if cu == cv {
			internalEdges[cu]++
			internalWeight[cu] += e.weight
		} else {
			externalEdges[cu]++
			externalEdges[cv]++
			a, b := cu, cv
			if a > b {
				a, b = b, a
			}
			crossMatrix[[2]int{a, b}]++
		}
	}

	// Build CommunitySummary slice.
	for cid := 0; cid < numComms; cid++ {
		members := commMembers[cid]
		titles := make([]string, 0, len(members))
		typeCounts := make(map[NodeType]int)
		var distinctTypes []NodeType

		for _, idx := range members {
			nd := nodes[idx]
			titles = append(titles, nd.Title)
			if typeCounts[nd.Type] == 0 {
				distinctTypes = append(distinctTypes, nd.Type)
			}
			typeCounts[nd.Type]++
		}
		sort.Slice(distinctTypes, func(i, j int) bool {
			if typeCounts[distinctTypes[i]] != typeCounts[distinctTypes[j]] {
				return typeCounts[distinctTypes[i]] > typeCounts[distinctTypes[j]]
			}
			return distinctTypes[i] < distinctTypes[j]
		})
		var dominant NodeType
		if len(distinctTypes) > 0 {
			dominant = distinctTypes[0]
		}

		vCount := len(members)
		intE := internalEdges[cid]
		density := 0.0
		meanIntra := 0.0
		if vCount > 1 {
			// Undirected simple graph density: 2*E / (V*(V-1))
			density = math.Min(1.0, float64(2*intE)/float64(vCount*(vCount-1)))
		} else if vCount == 1 {
			density = 1.0
		}
		if vCount > 0 {
			meanIntra = float64(2*intE) / float64(vCount)
		}

		report.Communities = append(report.Communities, CommunitySummary{
			CommunityID:      cid,
			NodeTitles:       titles,
			NodeTypes:        distinctTypes,
			DominantNodeType: dominant,
			NodeCount:        vCount,
			InternalEdges:    intE,
			InternalWeight:   math.Round(internalWeight[cid]*1000) / 1000,
			ExternalEdges:    externalEdges[cid],
			Density:          math.Round(density*10000) / 10000,
			MeanIntraDegree:  math.Round(meanIntra*10000) / 10000,
		})
	}

	// Identify Cross-Community Bridge Nodes (Guimera & Amaral participation coefficient + cross degree).
	for i := 0; i < n; i++ {
		homeC := comm[i]
		intraDeg := 0
		crossDeg := 0
		degByComm := make(map[int]int)
		connCommsSet := make(map[int]struct{})

		for nb := range adj[i] {
			nbC := comm[nb]
			degByComm[nbC]++
			if nbC == homeC {
				intraDeg++
			} else {
				crossDeg++
				connCommsSet[nbC] = struct{}{}
			}
		}
		if crossDeg == 0 {
			continue
		}
		totalDeg := intraDeg + crossDeg
		sumSq := 0.0
		for _, d := range degByComm {
			ratio := float64(d) / float64(totalDeg)
			sumSq += ratio * ratio
		}
		participation := 1.0 - sumSq
		connComms := make([]int, 0, len(connCommsSet))
		for c := range connCommsSet {
			connComms = append(connComms, c)
		}
		sort.Ints(connComms)

		bridgeScore := float64(crossDeg)*(1.0+participation) + 0.25*float64(intraDeg)
		report.BridgeNodes = append(report.BridgeNodes, BridgeNode{
			Title:                nodes[i].Title,
			Type:                 nodes[i].Type,
			HomeCommunityID:      homeC,
			ConnectedCommunities: connComms,
			IntraDegree:          intraDeg,
			CrossCommunityDegree: crossDeg,
			ParticipationCoeff:   math.Round(participation*10000) / 10000,
			BridgeScore:          math.Round(bridgeScore*10000) / 10000,
		})
	}
	sort.Slice(report.BridgeNodes, func(i, j int) bool {
		if report.BridgeNodes[i].BridgeScore != report.BridgeNodes[j].BridgeScore {
			return report.BridgeNodes[i].BridgeScore > report.BridgeNodes[j].BridgeScore
		}
		return report.BridgeNodes[i].Title < report.BridgeNodes[j].Title
	})

	// Compile Sparse Knowledge Research Gaps between pairs of well-formed communities.
	for a := 0; a < numComms; a++ {
		for b := a + 1; b < numComms; b++ {
			ca := report.Communities[a]
			cb := report.Communities[b]
			possibleCross := ca.NodeCount * cb.NodeCount
			if possibleCross == 0 {
				continue
			}
			obs := crossMatrix[[2]int{a, b}]
			crossDensity := float64(obs) / float64(possibleCross)
			// Sparse coupling threshold: either 0 cross-edges or crossDensity < 0.20
			if obs > 1 && crossDensity >= 0.20 {
				continue
			}

			// Rank higher when internal communities are dense/established but their cross-link is sparse.
			internalMass := float64(ca.InternalEdges+cb.InternalEdges+ca.NodeCount+cb.NodeCount) / 2.0
			sparsityFactor := 1.0 / float64(1+obs)
			gapScore := internalMass * sparsityFactor * (1.0 - crossDensity)

			focusA := topCommunityFocusNodes(commMembers[a], nodes, adj, 3)
			focusB := topCommunityFocusNodes(commMembers[b], nodes, adj, 3)
			suggestedEdge := suggestEdgeBetweenTypes(ca.DominantNodeType, cb.DominantNodeType)
			topic, question := synthesizeResearchGapPrompt(ca, cb, focusA, focusB, suggestedEdge, obs)

			report.ResearchGaps = append(report.ResearchGaps, ResearchGap{
				CommunityA:         a,
				CommunityB:         b,
				FocusNodesA:        focusA,
				FocusNodesB:        focusB,
				DominantTypeA:      ca.DominantNodeType,
				DominantTypeB:      cb.DominantNodeType,
				ObservedCrossEdges: obs,
				CrossDensity:       math.Round(crossDensity*10000) / 10000,
				GapScore:           math.Round(gapScore*10000) / 10000,
				SuggestedEdgeType:  suggestedEdge,
				SuggestedTopic:     topic,
				ResearchQuestion:   question,
			})
		}
	}
	sort.Slice(report.ResearchGaps, func(i, j int) bool {
		if report.ResearchGaps[i].GapScore != report.ResearchGaps[j].GapScore {
			return report.ResearchGaps[i].GapScore > report.ResearchGaps[j].GapScore
		}
		if report.ResearchGaps[i].CommunityA != report.ResearchGaps[j].CommunityA {
			return report.ResearchGaps[i].CommunityA < report.ResearchGaps[j].CommunityA
		}
		return report.ResearchGaps[i].CommunityB < report.ResearchGaps[j].CommunityB
	})

	return report
}

func topCommunityFocusNodes(memberIdxs []int, nodes []OntologyNode, adj []map[int]float64, limit int) []string {
	type ranked struct {
		title string
		deg   int
	}
	list := make([]ranked, 0, len(memberIdxs))
	for _, idx := range memberIdxs {
		list = append(list, ranked{
			title: nodes[idx].Title,
			deg:   len(adj[idx]),
		})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].deg != list[j].deg {
			return list[i].deg > list[j].deg
		}
		return list[i].title < list[j].title
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		out = append(out, item.title)
	}
	return out
}

func suggestEdgeBetweenTypes(typeA, typeB NodeType) EdgeType {
	for _, et := range canonicalEdgeTypes {
		if ValidateDirectedEdge(typeA, et, typeB) == nil {
			return et
		}
		if ValidateDirectedEdge(typeB, et, typeA) == nil {
			return et
		}
	}
	return EdgeTypeAffectsCrop
}

func synthesizeResearchGapPrompt(
	ca, cb CommunitySummary,
	focusA, focusB []string,
	edge EdgeType,
	obs int,
) (string, string) {
	labelA := strings.Join(focusA, "/")
	labelB := strings.Join(focusB, "/")
	if labelA == "" {
		labelA = fmt.Sprintf("Community-%d", ca.CommunityID)
	}
	if labelB == "" {
		labelB = fmt.Sprintf("Community-%d", cb.CommunityID)
	}
	topic := fmt.Sprintf("%s (%s) <-> %s (%s) [%s]",
		labelA, ca.DominantNodeType, labelB, cb.DominantNodeType, edge)
	question := fmt.Sprintf(
		"Investigate potential %s interaction between %s (%s cluster, meanIntraDegree=%.2f) and %s (%s cluster, meanIntraDegree=%.2f) where current cross-community evidence is sparse (observedEdges=%d).",
		edge, labelA, ca.DominantNodeType, ca.MeanIntraDegree, labelB, cb.DominantNodeType, cb.MeanIntraDegree, obs,
	)
	return topic, question
}

// DefaultLouvainCacheCapacity caps cached Louvain community reports per handler/analyzer.
const DefaultLouvainCacheCapacity = 128

// NormalizeLouvainResolution canonicalizes resolution values so default/zero or
// invalid inputs share the canonical resolution of 1.0.
func NormalizeLouvainResolution(resolution float64) float64 {
	if resolution <= 0 || math.IsNaN(resolution) || math.IsInf(resolution, 0) {
		return 1.0
	}
	return resolution
}

// EmptyLouvainReport returns an initialized empty LouvainInsightsReport when
// community analysis is intentionally skipped for incremental PPR requests.
func EmptyLouvainReport() LouvainInsightsReport {
	return LouvainInsightsReport{
		Communities:  []CommunitySummary{},
		BridgeNodes:  []BridgeNode{},
		ResearchGaps: []ResearchGap{},
	}
}

type canonicalFingerprintNode struct {
	Title string   `json:"t"`
	Type  NodeType `json:"y"`
}

type canonicalFingerprintEdge struct {
	Source string   `json:"s"`
	Target string   `json:"d"`
	Type   EdgeType `json:"y"`
	Weight float64  `json:"w"`
}

type canonicalTopologyPayload struct {
	Nodes []canonicalFingerprintNode `json:"n"`
	Edges []canonicalFingerprintEdge `json:"e"`
}

// CanonicalTopologyFingerprint produces a deterministic, order-independent
// SHA-256 digest of the validated snapshot topology used by Louvain clustering.
func CanonicalTopologyFingerprint(snap GraphSnapshot) string {
	nodes := make([]canonicalFingerprintNode, 0, len(snap.Nodes))
	nodeSet := make(map[string]struct{}, len(snap.Nodes))
	for _, n := range snap.Nodes {
		title := strings.TrimSpace(n.Title)
		if title == "" {
			continue
		}
		if _, dup := nodeSet[title]; dup {
			continue
		}
		nodeSet[title] = struct{}{}
		nodes = append(nodes, canonicalFingerprintNode{Title: title, Type: n.Type})
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Title != nodes[j].Title {
			return nodes[i].Title < nodes[j].Title
		}
		return nodes[i].Type < nodes[j].Type
	})

	edges := make([]canonicalFingerprintEdge, 0, len(snap.Edges))
	for _, e := range snap.Edges {
		src := strings.TrimSpace(e.Source)
		dst := strings.TrimSpace(e.Target)
		if src == "" || dst == "" || src == dst {
			continue
		}
		if _, ok := nodeSet[src]; !ok {
			continue
		}
		if _, ok := nodeSet[dst]; !ok {
			continue
		}
		w := e.Weight
		if w <= 0 || math.IsNaN(w) || math.IsInf(w, 0) {
			w = 1.0
		}
		edges = append(edges, canonicalFingerprintEdge{
			Source: src,
			Target: dst,
			Type:   e.Type,
			Weight: w,
		})
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].Source != edges[j].Source {
			return edges[i].Source < edges[j].Source
		}
		if edges[i].Target != edges[j].Target {
			return edges[i].Target < edges[j].Target
		}
		if edges[i].Type != edges[j].Type {
			return edges[i].Type < edges[j].Type
		}
		return edges[i].Weight < edges[j].Weight
	})

	raw, _ := json.Marshal(canonicalTopologyPayload{Nodes: nodes, Edges: edges})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// LouvainCacheKey uniquely identifies a cached Louvain community analysis result.
type LouvainCacheKey struct {
	KBID                string
	TopologyFingerprint string
	Resolution          float64
}

type louvainCall struct {
	wg     sync.WaitGroup
	report LouvainInsightsReport
}

// LouvainCache is a thread-safe bounded LRU cache for Louvain community reports
// keyed by (kbID, CanonicalTopologyFingerprint(snap), normalized resolution).
type LouvainCache struct {
	mu           sync.Mutex
	capacity     int
	entries      map[LouvainCacheKey]LouvainInsightsReport
	order        []LouvainCacheKey
	inflight     map[LouvainCacheKey]*louvainCall
	computeCount int64
	hitCount     int64
	analyzeFn    func(GraphSnapshot, float64) LouvainInsightsReport
}

// NewLouvainCache constructs a bounded Louvain cache. Non-positive capacities
// default to DefaultLouvainCacheCapacity.
func NewLouvainCache(capacity int) *LouvainCache {
	if capacity <= 0 {
		capacity = DefaultLouvainCacheCapacity
	}
	return &LouvainCache{
		capacity: capacity,
		entries:  make(map[LouvainCacheKey]LouvainInsightsReport, capacity),
		order:    make([]LouvainCacheKey, 0, capacity),
		inflight: make(map[LouvainCacheKey]*louvainCall),
	}
}

// WithAnalyzer configures the Louvain computation callback used on cache misses.
func (c *LouvainCache) WithAnalyzer(fn func(GraphSnapshot, float64) LouvainInsightsReport) *LouvainCache {
	c.mu.Lock()
	c.analyzeFn = fn
	c.mu.Unlock()
	return c
}

// ComputeCount returns the total number of cache-miss Louvain computations executed.
func (c *LouvainCache) ComputeCount() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.computeCount
}

// HitCount returns the total number of Louvain cache hits (including coalesced in-flight waits).
func (c *LouvainCache) HitCount() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hitCount
}

// Len returns the current number of cached Louvain entries.
func (c *LouvainCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// GetOrCompute returns a cached LouvainInsightsReport or computes one via the
// configured analyzer (defaulting to AnalyzeLouvainInsights).
func (c *LouvainCache) GetOrCompute(
	kbID string,
	snap GraphSnapshot,
	resolution float64,
) (LouvainInsightsReport, bool) {
	return c.GetOrComputeWith(kbID, snap, resolution, nil)
}

// GetOrComputeWith returns a cached LouvainInsightsReport or computes one on miss
// using analyzeOverride (if non-nil) or the cache's configured analyzer.
func (c *LouvainCache) GetOrComputeWith(
	kbID string,
	snap GraphSnapshot,
	resolution float64,
	analyzeOverride func(GraphSnapshot, float64) LouvainInsightsReport,
) (LouvainInsightsReport, bool) {
	res := NormalizeLouvainResolution(resolution)
	key := LouvainCacheKey{
		KBID:                kbID,
		TopologyFingerprint: CanonicalTopologyFingerprint(snap),
		Resolution:          res,
	}

	c.mu.Lock()
	if cached, ok := c.entries[key]; ok {
		c.touchLocked(key)
		c.hitCount++
		out := cloneLouvainReport(cached)
		c.mu.Unlock()
		return out, true
	}
	if call, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		call.wg.Wait()
		c.mu.Lock()
		c.hitCount++
		out := cloneLouvainReport(call.report)
		c.mu.Unlock()
		return out, true
	}
	call := &louvainCall{}
	call.wg.Add(1)
	c.inflight[key] = call
	fn := analyzeOverride
	if fn == nil {
		fn = c.analyzeFn
	}
	if fn == nil {
		fn = AnalyzeLouvainInsights
	}
	c.mu.Unlock()

	report := fn(snap, res)

	c.mu.Lock()
	delete(c.inflight, key)
	c.storeLocked(key, cloneLouvainReport(report))
	c.computeCount++
	call.report = report
	call.wg.Done()
	out := cloneLouvainReport(report)
	c.mu.Unlock()
	return out, false
}

func (c *LouvainCache) touchLocked(key LouvainCacheKey) {
	for i, k := range c.order {
		if k == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			c.order = append(c.order, key)
			return
		}
	}
}

func (c *LouvainCache) storeLocked(key LouvainCacheKey, report LouvainInsightsReport) {
	if _, exists := c.entries[key]; exists {
		c.entries[key] = report
		c.touchLocked(key)
		return
	}
	if len(c.order) >= c.capacity && c.capacity > 0 {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
	c.entries[key] = report
	c.order = append(c.order, key)
}

func cloneLouvainReport(in LouvainInsightsReport) LouvainInsightsReport {
	out := in
	out.Communities = make([]CommunitySummary, len(in.Communities))
	for i, c := range in.Communities {
		cp := c
		cp.NodeTitles = append([]string{}, c.NodeTitles...)
		cp.NodeTypes = append([]NodeType{}, c.NodeTypes...)
		out.Communities[i] = cp
	}
	out.BridgeNodes = make([]BridgeNode, len(in.BridgeNodes))
	for i, b := range in.BridgeNodes {
		cp := b
		cp.ConnectedCommunities = append([]int{}, b.ConnectedCommunities...)
		out.BridgeNodes[i] = cp
	}
	out.ResearchGaps = make([]ResearchGap, len(in.ResearchGaps))
	for i, g := range in.ResearchGaps {
		cp := g
		cp.FocusNodesA = append([]string{}, g.FocusNodesA...)
		cp.FocusNodesB = append([]string{}, g.FocusNodesB...)
		out.ResearchGaps[i] = cp
	}
	return out
}
