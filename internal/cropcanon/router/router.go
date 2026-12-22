// SPDX-License-Identifier: MIT
// Package router implements CropCanon's multi-crop knowledge base isolation,
// explicit cross-crop comparison bridging, and default ParseRisk + superseded
// standard exclusions.
package router

import (
	"regexp"
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/cropcanon/quarantine"
	"github.com/Tencent/WeKnora/internal/cropcanon/taxonomy"
)

// RouteMode describes the domain routing strategy selected for a query.
type RouteMode string

const (
	RouteModeGeneral             RouteMode = "general"
	RouteModeSingleCropIsolation RouteMode = "single_crop_isolation"
	RouteModeCrossCropBridge     RouteMode = "cross_crop_bridge"
)

const (
	MetadataKeyVersionStatus = "version_status"
	MetadataKeyVersionYear   = "version_year"
	MetadataKeyCropScope     = "crop"
)

// KBDescriptor provides the minimal KB metadata needed for domain routing.
type KBDescriptor struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	CropTag     string            `json:"crop_tag,omitempty"`
	IsPublic    bool              `json:"is_public,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// DocDescriptor provides per-document metadata used to build database-level
// ExcludeKnowledgeIDs for superseded standards and ParseRisk quarantine.
type DocDescriptor struct {
	ID              string            `json:"id"`
	KnowledgeBaseID string            `json:"knowledge_base_id"`
	Title           string            `json:"title,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
	TagIDs          []string          `json:"tag_ids,omitempty"`
}

// RouteOptions controls optional per-request overrides.
type RouteOptions struct {
	CropScope []string `json:"crop_scope,omitempty"`
	AuditMode bool     `json:"audit_mode,omitempty"`
	Catalog   *taxonomy.Catalog
}

// RouteDecision captures the resolved retrieval scope and exclusion filters.
type RouteDecision struct {
	Mode                RouteMode `json:"mode"`
	TargetCrops         []string  `json:"target_crops,omitempty"`
	IsCrossCropCompare  bool      `json:"is_cross_crop_compare"`
	SuggestMultiHop     bool      `json:"suggest_multi_hop"`
	SelectedKBIDs       []string  `json:"selected_kb_ids"`
	ExcludedKBIDs       []string  `json:"excluded_kb_ids,omitempty"`
	ExcludeTagIDs       []string  `json:"exclude_tag_ids,omitempty"`
	ExcludeKnowledgeIDs []string  `json:"exclude_knowledge_ids,omitempty"`
	SupersededDocIDs    []string  `json:"superseded_doc_ids,omitempty"`
	QuarantinedDocIDs   []string  `json:"quarantined_doc_ids,omitempty"`
	AuditMode           bool      `json:"audit_mode"`
}

var (
	comparisonCuePattern = regexp.MustCompile(
		`(?i)(对比|比较|相比|相较|异同|差异|区别|优劣|不同点|共同点|\bvs\.?\b|\bversus\b|\bcompare\b|\bcomparison\b|\bdifference\b|\bdiffer\b|\bbetween\b)`,
	)
	multiHopCuePattern = regexp.MustCompile(
		`(?i)(为什么|机理|机制|调控通路|因果|通过什么|桥梁|关联机制|\bmechanism\b|\bpathway\b|\bhow\s+does\b|\bmediates?\b)`,
	)
	publicKBMarkers = []string{
		"公共", "通用", "综合", "基础农学", "通识", "植物生理", "统计年鉴", "农业标准通则",
		"public", "general", "shared", "common", "agronomy-core", "cross-crop",
	}
)

// IsSupersededStatus reports whether a version_status string marks an obsolete,
// superseded, withdrawn, or deprecated standard/document.
func IsSupersededStatus(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "superseded", "obsolete", "deprecated", "withdrawn", "abolished", "废止", "已废止", "旧版":
		return true
	default:
		return false
	}
}

// ClassifyKB inspects a KB's explicit metadata, name, and description to
// return its canonical crop tags (empty if none) and whether it is a shared
// general/public agronomy KB.
func ClassifyKB(kb KBDescriptor, cat *taxonomy.Catalog) (crops []string, isGeneralPublic bool) {
	if cat == nil {
		cat = taxonomy.DefaultCatalog()
	}
	if kb.IsPublic {
		isGeneralPublic = true
	}
	cropSet := make(map[string]struct{})
	addCrop := func(raw string) {
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
			return r == ',' || r == ';' || r == '|' || r == '/' || r == ' '
		}) {
			c := strings.ToLower(strings.TrimSpace(part))
			if c == "" {
				continue
			}
			if c == "public" || c == "general" || c == "shared" || c == "common" {
				isGeneralPublic = true
				continue
			}
			cropSet[c] = struct{}{}
		}
	}

	if kb.CropTag != "" {
		addCrop(kb.CropTag)
	}
	if kb.Metadata != nil {
		addCrop(kb.Metadata[MetadataKeyCropScope])
		if strings.EqualFold(strings.TrimSpace(kb.Metadata["kb_scope"]), "public") ||
			strings.EqualFold(strings.TrimSpace(kb.Metadata["kb_scope"]), "general") {
			isGeneralPublic = true
		}
	}

	combined := strings.TrimSpace(kb.Name + " " + kb.Description + " " + kb.ID)
	lowerCombined := strings.ToLower(combined)
	for _, marker := range publicKBMarkers {
		if strings.Contains(lowerCombined, marker) {
			isGeneralPublic = true
			break
		}
	}

	det := cat.DetectCrops(combined)
	for _, c := range det.AllCrops {
		cropSet[c] = struct{}{}
	}

	out := make([]string, 0, len(cropSet))
	for c := range cropSet {
		out = append(out, c)
	}
	slices.Sort(out)
	return out, isGeneralPublic
}

// IsCrossCropComparison reports whether query expresses an explicit comparison
// across 2 or more crops.
func IsCrossCropComparison(query string, detectedCrops []string) bool {
	if len(detectedCrops) < 2 {
		return false
	}
	return comparisonCuePattern.MatchString(query)
}

// ShouldTriggerMultiHop reports whether a query warrants on-demand SAG2
// multi-hop expansion (explicit cross-crop comparison or multi-entity causal/pathway query).
func ShouldTriggerMultiHop(query string, decision RouteDecision) bool {
	if decision.IsCrossCropCompare && len(decision.TargetCrops) >= 2 {
		return true
	}
	if len(decision.TargetCrops) >= 1 && multiHopCuePattern.MatchString(query) && len([]rune(strings.TrimSpace(query))) >= 14 {
		return true
	}
	return false
}

// RouteDomain resolves the target crop scope, isolates single-crop KBs or
// bridges explicit cross-crop KBs, and builds ParseRisk + superseded exclusions.
func RouteDomain(
	query string,
	kbs []KBDescriptor,
	docs []DocDescriptor,
	opts RouteOptions,
) RouteDecision {
	cat := opts.Catalog
	if cat == nil {
		cat = taxonomy.DefaultCatalog()
	}

	// 1. Resolve target crops from explicit CropScope + query detection.
	targetCrops := normalizeCropList(opts.CropScope)
	explicitMultiCrop := len(targetCrops) >= 2
	det := cat.DetectCrops(query)
	if len(targetCrops) == 0 {
		// Prefer direct species/common crop mentions; fall back to inferred crop
		// (e.g. "RSD", "ROC22", "GrLng") when unambiguous.
		if len(det.DirectCrops) > 0 {
			targetCrops = append(targetCrops, det.DirectCrops...)
			// Also include inferred crops when explicit comparison cue is present
			// (e.g. "对比 ROC22 与 水稻 的氮肥利用率").
			if comparisonCuePattern.MatchString(query) {
				for _, inf := range det.InferredCrops {
					if !slices.Contains(targetCrops, inf) {
						targetCrops = append(targetCrops, inf)
					}
				}
			}
		} else if len(det.InferredCrops) > 0 {
			targetCrops = append(targetCrops, det.InferredCrops...)
		}
	}

	isCompare := explicitMultiCrop || IsCrossCropComparison(query, targetCrops)
	mode := RouteModeGeneral
	switch {
	case len(targetCrops) == 0:
		mode = RouteModeGeneral
	case len(targetCrops) >= 2 && isCompare:
		mode = RouteModeCrossCropBridge
	default:
		// If 2 crops were mentioned incidentally without comparison intent,
		// isolate to the primary (first direct) crop to prevent cross-crop noise.
		if len(targetCrops) > 1 && !isCompare {
			targetCrops = targetCrops[:1]
		}
		mode = RouteModeSingleCropIsolation
	}

	targetSet := make(map[string]struct{}, len(targetCrops))
	for _, c := range targetCrops {
		targetSet[c] = struct{}{}
	}

	docCropsByID := make(map[string][]string, len(docs))
	docCropsByKB := map[string][]string{}
	for _, doc := range docs {
		crops := documentCrops(doc, cat)
		docCropsByID[doc.ID] = crops
		for _, crop := range crops {
			if !slices.Contains(docCropsByKB[doc.KnowledgeBaseID], crop) {
				docCropsByKB[doc.KnowledgeBaseID] = append(docCropsByKB[doc.KnowledgeBaseID], crop)
			}
		}
	}

	// 2. Filter candidate KBs according to routing mode.
	var selectedKBIDs []string
	var excludedKBIDs []string
	var neutralUnclassifiedKBIDs []string
	explicitTargetKBSet := make(map[string]struct{})
	matchedAnyTargetCropKB := false

	for _, kb := range kbs {
		if strings.TrimSpace(kb.ID) == "" {
			continue
		}
		if mode == RouteModeGeneral {
			selectedKBIDs = append(selectedKBIDs, kb.ID)
			continue
		}

		kbCrops, isPublic := ClassifyKB(kb, cat)
		// Only infer KB-level crop membership from contained documents when the KB
		// itself is neutral/unclassified (no explicit crop name/tag and not public).
		// Dedicated single-crop KBs (e.g. 甘蔗论文) must never be widened into foreign
		// crop routes merely because one comparative paper title mentions another crop.
		explicitlyTypedKB := len(kbCrops) > 0
		if !explicitlyTypedKB && !isPublic {
			for _, crop := range docCropsByKB[kb.ID] {
				if !slices.Contains(kbCrops, crop) {
					kbCrops = append(kbCrops, crop)
				}
			}
		}
		matchesTarget := false
		matchesForeignCrop := false
		for _, kc := range kbCrops {
			if _, ok := targetSet[kc]; ok {
				matchesTarget = true
			} else {
				matchesForeignCrop = true
			}
		}

		switch {
		case matchesTarget:
			selectedKBIDs = append(selectedKBIDs, kb.ID)
			matchedAnyTargetCropKB = true
			if explicitlyTypedKB && !matchesForeignCrop {
				explicitTargetKBSet[kb.ID] = struct{}{}
			}
		case isPublic && !matchesForeignCrop:
			selectedKBIDs = append(selectedKBIDs, kb.ID)
		case matchesForeignCrop:
			// Hard-exclude KBs dedicated to other crops (e.g. rice/maize KB on a sugarcane query).
			excludedKBIDs = append(excludedKBIDs, kb.ID)
		default:
			// Unclassified KB with no crop markers at all (e.g. generic workspace KB).
			neutralUnclassifiedKBIDs = append(neutralUnclassifiedKBIDs, kb.ID)
		}
	}

	// If no KB in the workspace carried crop-specific naming/tags, retain neutral
	// unclassified KBs so generic non-partitioned KBs remain searchable while
	// still hard-excluding any foreign-crop KBs.
	if mode != RouteModeGeneral && !matchedAnyTargetCropKB && len(neutralUnclassifiedKBIDs) > 0 {
		selectedKBIDs = append(selectedKBIDs, neutralUnclassifiedKBIDs...)
	} else if mode != RouteModeGeneral && matchedAnyTargetCropKB && len(neutralUnclassifiedKBIDs) > 0 {
		excludedKBIDs = append(excludedKBIDs, neutralUnclassifiedKBIDs...)
	}

	selectedKBSet := make(map[string]struct{}, len(selectedKBIDs))
	for _, id := range selectedKBIDs {
		selectedKBSet[id] = struct{}{}
	}

	// 3. Build ParseRisk tag exclusion and superseded/quarantined document exclusions.
	var excludeTagIDs []string
	var excludeDocIDs []string
	var supersededDocIDs []string
	var quarantinedDocIDs []string

	if !opts.AuditMode {
		excludeTagIDs = append(excludeTagIDs, quarantine.ParseRiskTagID)
	}

	seenExcludedDoc := make(map[string]struct{})
	addExcludedDoc := func(id string) {
		if id == "" {
			return
		}
		if _, ok := seenExcludedDoc[id]; !ok {
			seenExcludedDoc[id] = struct{}{}
			excludeDocIDs = append(excludeDocIDs, id)
		}
	}

	for _, doc := range docs {
		if doc.ID == "" {
			continue
		}
		if doc.KnowledgeBaseID != "" && len(selectedKBSet) > 0 {
			if _, inScope := selectedKBSet[doc.KnowledgeBaseID]; !inScope {
				continue
			}
		}
		versionStatus := ""
		if len(targetSet) > 0 {
			// Inside a dedicated target-crop KB, only an explicit foreign crop_domain
			// metadata override excludes a document (preventing comparative titles inside
			// a sugarcane KB from being dropped on sugarcane queries). In neutral/public
			// KBs, title-inferred foreign crops are still excluded.
			var crops []string
			if _, dedicatedTargetKB := explicitTargetKBSet[doc.KnowledgeBaseID]; dedicatedTargetKB {
				if explicit := strings.TrimSpace(doc.Metadata["crop_domain"] + " " + doc.Metadata[MetadataKeyCropScope]); explicit != "" {
					crops = normalizeCropList([]string{explicit})
				}
			} else {
				crops = docCropsByID[doc.ID]
			}
			matched := false
			for _, crop := range crops {
				if _, ok := targetSet[crop]; ok {
					matched = true
					break
				}
			}
			if len(crops) > 0 && !matched {
				addExcludedDoc(doc.ID)
			}
		}
		parseRisk := false
		if doc.Metadata != nil {
			versionStatus = doc.Metadata[MetadataKeyVersionStatus]
			if rawPR := strings.ToLower(strings.TrimSpace(doc.Metadata[quarantine.MetadataKeyParseRisk])); rawPR == "true" || rawPR == "1" {
				parseRisk = true
			}
		}
		for _, t := range doc.TagIDs {
			if t == quarantine.ParseRiskTagID {
				parseRisk = true
			}
		}

		if IsSupersededStatus(versionStatus) && !opts.AuditMode {
			supersededDocIDs = append(supersededDocIDs, doc.ID)
			addExcludedDoc(doc.ID)
		}
		if parseRisk && !opts.AuditMode {
			quarantinedDocIDs = append(quarantinedDocIDs, doc.ID)
			addExcludedDoc(doc.ID)
		}
	}

	decision := RouteDecision{
		Mode:                mode,
		TargetCrops:         targetCrops,
		IsCrossCropCompare:  isCompare && len(targetCrops) >= 2,
		SelectedKBIDs:       selectedKBIDs,
		ExcludedKBIDs:       excludedKBIDs,
		ExcludeTagIDs:       excludeTagIDs,
		ExcludeKnowledgeIDs: excludeDocIDs,
		SupersededDocIDs:    supersededDocIDs,
		QuarantinedDocIDs:   quarantinedDocIDs,
		AuditMode:           opts.AuditMode,
	}
	decision.SuggestMultiHop = ShouldTriggerMultiHop(query, decision)
	return decision
}

func documentCrops(doc DocDescriptor, cat *taxonomy.Catalog) []string {
	if explicit := strings.TrimSpace(doc.Metadata["crop_domain"] + " " + doc.Metadata[MetadataKeyCropScope]); explicit != "" {
		return normalizeCropList([]string{explicit})
	}
	return cat.DetectCrops(doc.Title).AllCrops
}

func normalizeCropList(raw []string) []string {
	var out []string
	seen := make(map[string]struct{}, len(raw))
	cat := taxonomy.DefaultCatalog()
	for _, item := range raw {
		s := strings.ToLower(strings.TrimSpace(item))
		if s == "" {
			continue
		}
		det := cat.DetectCrops(s)
		if len(det.AllCrops) > 0 {
			for _, c := range det.AllCrops {
				if _, ok := seen[c]; !ok {
					seen[c] = struct{}{}
					out = append(out, c)
				}
			}
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}
