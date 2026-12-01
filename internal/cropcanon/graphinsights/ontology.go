// SPDX-License-Identifier: MIT
// Package graphinsights provides CropCanon's directed agronomic knowledge graph
// ontology, Louvain community density and research-gap analysis, and HippoRAG-2
// passage-node Personalized PageRank (PPR) incremental multi-hop retrieval.
package graphinsights

import (
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/cropcanon/taxonomy"
)

// NodeType enumerates the 7 canonical entity node types in CropCanon's
// directed agronomic ontology.
type NodeType string

const (
	NodeTypeCrop             NodeType = "Crop"
	NodeTypeCultivar         NodeType = "Cultivar"
	NodeTypeGeneQTL          NodeType = "GeneQTL"
	NodeTypeTrait            NodeType = "Trait"
	NodeTypePathogenPest     NodeType = "PathogenPest"
	NodeTypeAgronomyPractice NodeType = "AgronomyPractice"
	NodeTypeRegionPolicy     NodeType = "RegionPolicy"
)

// EdgeType enumerates the 6 canonical directed relation edge types in
// CropCanon's agronomic ontology.
type EdgeType string

const (
	EdgeTypeHasTrait            EdgeType = "HAS_TRAIT"
	EdgeTypeConfersResistanceTo EdgeType = "CONFERS_RESISTANCE_TO"
	EdgeTypeAffectsCrop         EdgeType = "AFFECTS_CROP"
	EdgeTypeAppliedTo           EdgeType = "APPLIED_TO"
	EdgeTypeRegulatedIn         EdgeType = "REGULATED_IN"
	EdgeTypeAssociatedWithGene  EdgeType = "ASSOCIATED_WITH_GENE"
)

var canonicalNodeTypes = []NodeType{
	NodeTypeCrop,
	NodeTypeCultivar,
	NodeTypeGeneQTL,
	NodeTypeTrait,
	NodeTypePathogenPest,
	NodeTypeAgronomyPractice,
	NodeTypeRegionPolicy,
}

var canonicalEdgeTypes = []EdgeType{
	EdgeTypeHasTrait,
	EdgeTypeConfersResistanceTo,
	EdgeTypeAffectsCrop,
	EdgeTypeAppliedTo,
	EdgeTypeRegulatedIn,
	EdgeTypeAssociatedWithGene,
}

var nodeTypeLookup = map[string]NodeType{
	"crop":              NodeTypeCrop,
	"species":           NodeTypeCrop,
	"作物":                NodeTypeCrop,
	"cultivar":          NodeTypeCultivar,
	"variety":           NodeTypeCultivar,
	"germplasm":         NodeTypeCultivar,
	"品种":                NodeTypeCultivar,
	"种质":                NodeTypeCultivar,
	"geneqtl":           NodeTypeGeneQTL,
	"gene_qtl":          NodeTypeGeneQTL,
	"gene":              NodeTypeGeneQTL,
	"qtl":               NodeTypeGeneQTL,
	"allele":            NodeTypeGeneQTL,
	"基因":                NodeTypeGeneQTL,
	"trait":             NodeTypeTrait,
	"phenotype":         NodeTypeTrait,
	"性状":                NodeTypeTrait,
	"表型":                NodeTypeTrait,
	"pathogenpest":      NodeTypePathogenPest,
	"pathogen_pest":     NodeTypePathogenPest,
	"pathogen":          NodeTypePathogenPest,
	"pest":              NodeTypePathogenPest,
	"disease":           NodeTypePathogenPest,
	"病虫害":               NodeTypePathogenPest,
	"病原":                NodeTypePathogenPest,
	"病害":                NodeTypePathogenPest,
	"agronomypractice":  NodeTypeAgronomyPractice,
	"agronomy_practice": NodeTypeAgronomyPractice,
	"practice":          NodeTypeAgronomyPractice,
	"management":        NodeTypeAgronomyPractice,
	"fertilization":     NodeTypeAgronomyPractice,
	"农艺措施":              NodeTypeAgronomyPractice,
	"栽培措施":              NodeTypeAgronomyPractice,
	"regionpolicy":      NodeTypeRegionPolicy,
	"region_policy":     NodeTypeRegionPolicy,
	"region":            NodeTypeRegionPolicy,
	"policy":            NodeTypeRegionPolicy,
	"standard":          NodeTypeRegionPolicy,
	"区域政策":              NodeTypeRegionPolicy,
	"政策标准":              NodeTypeRegionPolicy,
}

var edgeTypeLookup = map[string]EdgeType{
	"has_trait":             EdgeTypeHasTrait,
	"hastrait":              EdgeTypeHasTrait,
	"exhibits_trait":        EdgeTypeHasTrait,
	"具有性状":                  EdgeTypeHasTrait,
	"confers_resistance_to": EdgeTypeConfersResistanceTo,
	"resistant_to":          EdgeTypeConfersResistanceTo,
	"resistance_to":         EdgeTypeConfersResistanceTo,
	"抗病虫":                   EdgeTypeConfersResistanceTo,
	"抗性":                    EdgeTypeConfersResistanceTo,
	"affects_crop":          EdgeTypeAffectsCrop,
	"infects":               EdgeTypeAffectsCrop,
	"improves_yield":        EdgeTypeAffectsCrop,
	"impacts_crop":          EdgeTypeAffectsCrop,
	"影响作物":                  EdgeTypeAffectsCrop,
	"侵染":                    EdgeTypeAffectsCrop,
	"applied_to":            EdgeTypeAppliedTo,
	"applied_in":            EdgeTypeAppliedTo,
	"used_on":               EdgeTypeAppliedTo,
	"应用于":                   EdgeTypeAppliedTo,
	"施用于":                   EdgeTypeAppliedTo,
	"regulated_in":          EdgeTypeRegulatedIn,
	"grown_in":              EdgeTypeRegulatedIn,
	"standard_in":           EdgeTypeRegulatedIn,
	"规范于":                   EdgeTypeRegulatedIn,
	"种植区域":                  EdgeTypeRegulatedIn,
	"associated_with_gene":  EdgeTypeAssociatedWithGene,
	"regulates":             EdgeTypeAssociatedWithGene,
	"encoded_by":            EdgeTypeAssociatedWithGene,
	"linked_to_qtl":         EdgeTypeAssociatedWithGene,
	"关联基因":                  EdgeTypeAssociatedWithGene,
	"调控":                    EdgeTypeAssociatedWithGene,
}

// EdgeConstraint defines the allowed source and target node types for each
// directed relation edge type.
type EdgeConstraint struct {
	AllowedSources []NodeType
	AllowedTargets []NodeType
}

var directedEdgeConstraints = map[EdgeType]EdgeConstraint{
	EdgeTypeHasTrait: {
		AllowedSources: []NodeType{NodeTypeCrop, NodeTypeCultivar, NodeTypeGeneQTL},
		AllowedTargets: []NodeType{NodeTypeTrait},
	},
	EdgeTypeConfersResistanceTo: {
		AllowedSources: []NodeType{NodeTypeCrop, NodeTypeCultivar, NodeTypeGeneQTL, NodeTypeTrait, NodeTypeAgronomyPractice},
		AllowedTargets: []NodeType{NodeTypePathogenPest, NodeTypeTrait},
	},
	EdgeTypeAffectsCrop: {
		AllowedSources: []NodeType{NodeTypePathogenPest, NodeTypeAgronomyPractice, NodeTypeTrait, NodeTypeGeneQTL, NodeTypeRegionPolicy, NodeTypeCultivar},
		AllowedTargets: []NodeType{NodeTypeCrop, NodeTypeCultivar, NodeTypeTrait},
	},
	EdgeTypeAppliedTo: {
		AllowedSources: []NodeType{NodeTypeAgronomyPractice, NodeTypeRegionPolicy, NodeTypeCultivar},
		AllowedTargets: []NodeType{NodeTypeCrop, NodeTypeCultivar, NodeTypePathogenPest, NodeTypeTrait, NodeTypeRegionPolicy},
	},
	EdgeTypeRegulatedIn: {
		AllowedSources: []NodeType{NodeTypeCrop, NodeTypeCultivar, NodeTypeAgronomyPractice, NodeTypePathogenPest, NodeTypeTrait, NodeTypeGeneQTL, NodeTypeRegionPolicy},
		AllowedTargets: []NodeType{NodeTypeRegionPolicy, NodeTypeCrop, NodeTypeCultivar, NodeTypeTrait},
	},
	EdgeTypeAssociatedWithGene: {
		AllowedSources: []NodeType{NodeTypeCrop, NodeTypeCultivar, NodeTypeTrait, NodeTypeGeneQTL, NodeTypePathogenPest},
		AllowedTargets: []NodeType{NodeTypeGeneQTL, NodeTypeTrait, NodeTypeCultivar, NodeTypeCrop},
	},
}

// OntologyNode represents a validated entity node in the agronomic graph.
type OntologyNode struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Type        NodeType `json:"type"`
	Description string   `json:"description,omitempty"`
	Crop        string   `json:"crop,omitempty"`
	ChunkIDs    []string `json:"chunk_ids,omitempty"`
	OntologyID  string   `json:"ontology_id,omitempty"`
}

// OntologyEdge represents a validated directed relationship edge in the agronomic graph.
type OntologyEdge struct {
	ID          string   `json:"id"`
	Source      string   `json:"source"`
	Target      string   `json:"target"`
	Type        EdgeType `json:"type"`
	Description string   `json:"description,omitempty"`
	Weight      float64  `json:"weight"`
	Strength    int      `json:"strength"`
	ChunkIDs    []string `json:"chunk_ids,omitempty"`
}

// GraphSnapshot holds a validated directed agronomic graph snapshot for
// community analysis and research-gap detection.
type GraphSnapshot struct {
	Nodes        []OntologyNode `json:"nodes"`
	Edges        []OntologyEdge `json:"edges"`
	DroppedNodes int            `json:"dropped_nodes"`
	DroppedEdges int            `json:"dropped_edges"`
}

// ValidNodeTypes returns a copy of the 7 canonical agronomic entity node types.
func ValidNodeTypes() []NodeType {
	out := make([]NodeType, len(canonicalNodeTypes))
	copy(out, canonicalNodeTypes)
	return out
}

// ValidEdgeTypes returns a copy of the 6 canonical directed relation edge types.
func ValidEdgeTypes() []EdgeType {
	out := make([]EdgeType, len(canonicalEdgeTypes))
	copy(out, canonicalEdgeTypes)
	return out
}

// IsValidNodeType reports whether t is one of the 7 canonical agronomic node types.
func IsValidNodeType(t NodeType) bool {
	for _, valid := range canonicalNodeTypes {
		if valid == t {
			return true
		}
	}
	return false
}

// IsKnownNonAgronomicTag reports whether raw is a general-domain NER label
// (such as Person or Organization) that must be rejected rather than inferred
// into an agronomic node type from surrounding context keywords.
func IsKnownNonAgronomicTag(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "person", "author", "researcher", "organization", "company", "institution",
		"university", "journal", "publisher", "email", "funding", "grant", "website":
		return true
	default:
		return false
	}
}

// IsValidEdgeType reports whether t is one of the 6 canonical directed edge types.
func IsValidEdgeType(t EdgeType) bool {
	for _, valid := range canonicalEdgeTypes {
		if valid == t {
			return true
		}
	}
	return false
}

// NormalizeNodeType maps a raw node type string (or agronomic alias) to one of
// the 7 canonical NodeType values. Returns ("", false) for out-of-ontology types.
func NormalizeNodeType(raw string) (NodeType, bool) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "", false
	}
	if IsValidNodeType(NodeType(cleaned)) {
		return NodeType(cleaned), true
	}
	key := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(cleaned, "-", "_"), " ", "_"))
	if mapped, ok := nodeTypeLookup[key]; ok {
		return mapped, true
	}
	return "", false
}

// NormalizeEdgeType maps a raw relation type string (or documented agronomic
// synonym) to one of the 6 canonical EdgeType values. Returns ("", false) for
// out-of-ontology edge types.
func NormalizeEdgeType(raw string) (EdgeType, bool) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "", false
	}
	upper := EdgeType(strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(cleaned, "-", "_"), " ", "_")))
	if IsValidEdgeType(upper) {
		return upper, true
	}
	key := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(cleaned, "-", "_"), " ", "_"))
	if mapped, ok := edgeTypeLookup[key]; ok {
		return mapped, true
	}
	return "", false
}

// InferNodeTypeFromText attempts to classify an entity whose type was omitted
// by consulting CropCanon's taxonomy catalog and agronomic lexical markers.
// If explicitType is non-empty, it must strictly pass NormalizeNodeType; an
// invalid explicit type is never silently overridden.
func InferNodeTypeFromText(title, explicitType, description string, cat *taxonomy.Catalog) (NodeType, string, bool) {
	if strings.TrimSpace(explicitType) != "" {
		nt, ok := NormalizeNodeType(explicitType)
		if !ok {
			return "", "", false
		}
		ontologyID := ""
		if cat != nil {
			if entries, _ := cat.MatchText(title); len(entries) > 0 {
				ontologyID = entries[0].OntologyID
			}
		}
		return nt, ontologyID, true
	}

	if cat == nil {
		cat = taxonomy.DefaultCatalog()
	}
	if entries, _ := cat.MatchText(title); len(entries) > 0 {
		e := entries[0]
		switch e.Category {
		case taxonomy.CategoryCrop:
			return NodeTypeCrop, e.OntologyID, true
		case taxonomy.CategoryCultivar:
			return NodeTypeCultivar, e.OntologyID, true
		case taxonomy.CategoryGeneQTL:
			return NodeTypeGeneQTL, e.OntologyID, true
		case taxonomy.CategoryTrait:
			return NodeTypeTrait, e.OntologyID, true
		case taxonomy.CategoryDisease:
			return NodeTypePathogenPest, e.OntologyID, true
		}
	}

	combined := strings.ToLower(strings.TrimSpace(title + " " + description))
	switch {
	case containsAny(combined, "qtl", "gene", "allele", "locus", "基因", "等位基因", "启动子"):
		return NodeTypeGeneQTL, "", true
	case containsAny(combined, "cultivar", "variety", "roc22", "gt42", "桂糖", "新台糖", "粤糖", "品种", "品系"):
		return NodeTypeCultivar, "", true
	case containsAny(combined, "smut", "mosaic", "rust", "blight", "borer", "scald", "黑穗病", "花叶病", "宿根矮化", "赤腐病", "螟虫", "病原", "病害"):
		return NodeTypePathogenPest, "", true
	case containsAny(combined, "yield", "sucrose", "brix", "tiller", "drought", "resistance", "糖分", "锤度", "产量", "分蘖", "抗旱", "抗寒", "性状"):
		return NodeTypeTrait, "", true
	case containsAny(combined, "fertiliz", "irrigat", "ratoon", "planting", "intercrop", "施肥", "灌溉", "宿根管理", "地膜", "农艺", "栽培"):
		return NodeTypeAgronomyPractice, "", true
	case containsAny(combined, "gb/t", "ny/t", "iso ", "policy", "province", "subsidy", "标准", "规程", "政策", "产区", "广西", "云南"):
		return NodeTypeRegionPolicy, "", true
	case containsAny(combined, "sugarcane", "saccharum", "rice", "oryza", "wheat", "triticum", "maize", "甘蔗", "水稻", "小麦", "玉米", "木薯"):
		return NodeTypeCrop, "", true
	default:
		return "", "", false
	}
}

// InferEdgeTypeFromText resolves an edge type from an explicit type string or,
// when explicitType is empty, from a natural-language relationship description.
// If explicitType is non-empty and not in the 6-edge ontology, it returns ("", false).
func InferEdgeTypeFromText(explicitType, description string, sourceType, targetType NodeType) (EdgeType, bool) {
	if strings.TrimSpace(explicitType) != "" {
		et, ok := NormalizeEdgeType(explicitType)
		if !ok {
			return "", false
		}
		if err := ValidateDirectedEdge(sourceType, et, targetType); err != nil {
			return "", false
		}
		return et, true
	}

	desc := strings.ToLower(strings.TrimSpace(description))
	if et, ok := NormalizeEdgeType(desc); ok {
		if ValidateDirectedEdge(sourceType, et, targetType) == nil {
			return et, true
		}
	}

	candidates := []struct {
		edge     EdgeType
		keywords []string
	}{
		{EdgeTypeConfersResistanceTo, []string{"resist", "immun", "toleran", "抗", "耐受", "免疫"}},
		{EdgeTypeAssociatedWithGene, []string{"gene", "qtl", "allele", "encode", "regulat", "locus", "基因", "调控", "定位", "连锁"}},
		{EdgeTypeHasTrait, []string{"trait", "phenotype", "brix", "sucrose", "content", "height", "性状", "含糖量", "锤度", "株高", "分蘖", "表现"}},
		{EdgeTypeAppliedTo, []string{"apply", "applied", "fertiliz", "irrigat", "manage", "spray", "施用", "应用", "栽培", "喷施", "管理"}},
		{EdgeTypeRegulatedIn, []string{"standard", "policy", "region", "province", "gb/t", "ny/t", "标准", "规范", "政策", "产区", "推广"}},
		{EdgeTypeAffectsCrop, []string{"affect", "infect", "yield", "damage", "increase", "reduce", "影响", "侵染", "增产", "减产", "危害"}},
	}

	for _, c := range candidates {
		if containsAny(desc, c.keywords...) && ValidateDirectedEdge(sourceType, c.edge, targetType) == nil {
			return c.edge, true
		}
	}

	// Fallback by valid directed domain/range pair when description is generic.
	for _, et := range canonicalEdgeTypes {
		if ValidateDirectedEdge(sourceType, et, targetType) == nil {
			return et, true
		}
	}
	return "", false
}

// ValidateNode verifies that a node has a non-empty title and a valid agronomic NodeType.
func ValidateNode(node OntologyNode) error {
	if strings.TrimSpace(node.Title) == "" {
		return fmt.Errorf("ontology node title cannot be empty")
	}
	if !IsValidNodeType(node.Type) {
		return fmt.Errorf("node %q has out-of-ontology type %q (allowed: %v)", node.Title, node.Type, canonicalNodeTypes)
	}
	return nil
}

// ValidateDirectedEdge verifies that sourceType --[edgeType]--> targetType
// conforms to the 7-node, 6-edge directed agronomic ontology.
func ValidateDirectedEdge(sourceType NodeType, edgeType EdgeType, targetType NodeType) error {
	if !IsValidNodeType(sourceType) {
		return fmt.Errorf("invalid source node type %q", sourceType)
	}
	if !IsValidNodeType(targetType) {
		return fmt.Errorf("invalid target node type %q", targetType)
	}
	if !IsValidEdgeType(edgeType) {
		return fmt.Errorf("out-of-ontology edge type %q (allowed: %v)", edgeType, canonicalEdgeTypes)
	}
	constraint, ok := directedEdgeConstraints[edgeType]
	if !ok {
		return fmt.Errorf("missing constraint definition for edge type %q", edgeType)
	}
	if !containsNodeType(constraint.AllowedSources, sourceType) {
		return fmt.Errorf("edge %s does not allow source node type %s", edgeType, sourceType)
	}
	if !containsNodeType(constraint.AllowedTargets, targetType) {
		return fmt.Errorf("edge %s does not allow target node type %s", edgeType, targetType)
	}
	return nil
}

// BuildValidatedSnapshot filters raw candidate nodes and edges against the
// directed agronomic ontology, dropping any out-of-ontology node or edge.
func BuildValidatedSnapshot(rawNodes []OntologyNode, rawEdges []OntologyEdge) GraphSnapshot {
	snap := GraphSnapshot{
		Nodes: make([]OntologyNode, 0, len(rawNodes)),
		Edges: make([]OntologyEdge, 0, len(rawEdges)),
	}
	nodeByTitle := make(map[string]OntologyNode, len(rawNodes))
	nodeByID := make(map[string]OntologyNode, len(rawNodes))

	for _, n := range rawNodes {
		n.Title = strings.TrimSpace(n.Title)
		if n.Title == "" {
			snap.DroppedNodes++
			continue
		}
		nt, ok := NormalizeNodeType(string(n.Type))
		if !ok {
			snap.DroppedNodes++
			continue
		}
		n.Type = nt
		if n.ID == "" {
			n.ID = n.Title
		}
		if err := ValidateNode(n); err != nil {
			snap.DroppedNodes++
			continue
		}
		if _, exists := nodeByTitle[n.Title]; !exists {
			snap.Nodes = append(snap.Nodes, n)
			nodeByTitle[n.Title] = n
			nodeByID[n.ID] = n
		}
	}

	for _, e := range rawEdges {
		e.Source = strings.TrimSpace(e.Source)
		e.Target = strings.TrimSpace(e.Target)
		if e.Source == "" || e.Target == "" || e.Source == e.Target {
			snap.DroppedEdges++
			continue
		}
		srcNode, okSrc := nodeByTitle[e.Source]
		if !okSrc {
			srcNode, okSrc = nodeByID[e.Source]
		}
		tgtNode, okTgt := nodeByTitle[e.Target]
		if !okTgt {
			tgtNode, okTgt = nodeByID[e.Target]
		}
		if !okSrc || !okTgt {
			snap.DroppedEdges++
			continue
		}
		et, ok := NormalizeEdgeType(string(e.Type))
		if !ok {
			snap.DroppedEdges++
			continue
		}
		if err := ValidateDirectedEdge(srcNode.Type, et, tgtNode.Type); err != nil {
			snap.DroppedEdges++
			continue
		}
		e.Type = et
		e.Source = srcNode.Title
		e.Target = tgtNode.Title
		if e.Weight <= 0 {
			if e.Strength > 0 {
				e.Weight = float64(e.Strength)
			} else {
				e.Weight = 1.0
			}
		}
		if e.ID == "" {
			e.ID = fmt.Sprintf("%s-[%s]->%s", e.Source, e.Type, e.Target)
		}
		snap.Edges = append(snap.Edges, e)
	}

	return snap
}

// AgronomicEntitiesSystemPrompt returns the ontology-constrained entity extraction
// system prompt enforcing the 7 agronomic node types.
func AgronomicEntitiesSystemPrompt() string {
	return `You are CropCanon's agronomic knowledge graph extractor.
Extract ONLY entities belonging to the 7 canonical agronomic node types:
- Crop (e.g., Sugarcane / 甘蔗, Rice / 水稻, Wheat / 小麦)
- Cultivar (e.g., ROC22 / 新台糖22号, GT42 / 桂糖42号)
- GeneQTL (e.g., ScSPS1, qBrix-3A, Badh2)
- Trait (e.g., Sucrose Content / 蔗糖分, Brix / 锤度, Ratoon Stunting Resistance / 宿根矮化病抗性)
- PathogenPest (e.g., Sporisorium scitamineum / 甘蔗黑穗病菌, Leifsonia xyli subsp. xyli)
- AgronomyPractice (e.g., Drip Fertigation / 水肥一体化, Film Mulching / 地膜覆盖)
- RegionPolicy (e.g., Guangxi Chongzuo / 广西崇左主产区, NY/T 1782-2009)

Return ONLY a JSON array of objects with fields: {"title": "...", "type": "<one of 7 types>", "description": "..."}.
Reject non-agronomic entities.`
}

// AgronomicRelationshipsSystemPrompt returns the ontology-constrained directed
// relationship extraction prompt enforcing the 6 canonical edge types.
func AgronomicRelationshipsSystemPrompt() string {
	return `You are CropCanon's agronomic directed relation extractor.
Extract ONLY directed relationships belonging to the 6 canonical edge types:
- HAS_TRAIT (Crop/Cultivar/GeneQTL -> Trait)
- CONFERS_RESISTANCE_TO (Crop/Cultivar/GeneQTL/Trait/AgronomyPractice -> PathogenPest/Trait)
- AFFECTS_CROP (PathogenPest/AgronomyPractice/Trait/GeneQTL/RegionPolicy/Cultivar -> Crop/Cultivar/Trait)
- APPLIED_TO (AgronomyPractice/RegionPolicy/Cultivar -> Crop/Cultivar/PathogenPest/Trait/RegionPolicy)
- REGULATED_IN (Agronomic entity -> RegionPolicy/Crop/Cultivar/Trait)
- ASSOCIATED_WITH_GENE (Crop/Cultivar/Trait/GeneQTL/PathogenPest -> GeneQTL/Trait/Cultivar/Crop)

Return ONLY a JSON array of objects with fields: {"source": "...", "target": "...", "type": "<one of 6 edge types>", "description": "...", "strength": 1-10}.`
}

func containsNodeType(list []NodeType, target NodeType) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func containsAny(haystack string, needles ...string) bool {
	for _, n := range needles {
		if n != "" && strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}
