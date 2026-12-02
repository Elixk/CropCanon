// SPDX-License-Identifier: MIT
package chatpipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/cropcanon/router"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// PluginDomainRoute narrows KnowledgeBaseIDs and SearchTargets by agronomic
// crop domain (isolating single-crop queries while bridging explicit cross-crop
// comparisons) and enforces ParseRisk + version_status=superseded exclusions.
type PluginDomainRoute struct {
	kbService        interfaces.KnowledgeBaseService
	knowledgeService interfaces.KnowledgeService
}

// NewPluginDomainRoute constructs and registers the DOMAIN_ROUTE plugin.
func NewPluginDomainRoute(
	eventManager *EventManager,
	kbService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
) *PluginDomainRoute {
	res := &PluginDomainRoute{
		kbService:        kbService,
		knowledgeService: knowledgeService,
	}
	eventManager.Register(res)
	return res
}

// ActivationEvents returns DOMAIN_ROUTE.
func (p *PluginDomainRoute) ActivationEvents() []types.EventType {
	return []types.EventType{types.DOMAIN_ROUTE}
}

// OnEvent executes multi-crop domain routing and exclusion assembly.
func (p *PluginDomainRoute) OnEvent(
	ctx context.Context,
	eventType types.EventType,
	chatManage *types.ChatManage,
	next func() *PluginError,
) *PluginError {
	if chatManage == nil || !chatManage.NeedsRetrieval() {
		return next()
	}

	candidateKBIDs := collectCandidateKBIDs(chatManage)
	if len(candidateKBIDs) == 0 {
		return next()
	}

	query := strings.TrimSpace(chatManage.RewriteQuery)
	if query == "" {
		query = strings.TrimSpace(chatManage.Query)
	} else if rawQ := strings.TrimSpace(chatManage.Query); rawQ != "" && !strings.EqualFold(rawQ, query) {
		// Combine RewriteQuery + raw Query so neither pronoun resolution nor exact
		// scientific names from the raw user input are lost during crop detection.
		query = rawQ + " " + query
	}

	kbDescs := p.loadKBDescriptors(ctx, candidateKBIDs)
	docDescs := p.loadDocDescriptors(ctx, chatManage, candidateKBIDs)

	decision := router.RouteDomain(query, kbDescs, docDescs, router.RouteOptions{
		CropScope: chatManage.CropScope,
		AuditMode: chatManage.AuditMode,
	})

	selectedSet := make(map[string]struct{}, len(decision.SelectedKBIDs))
	for _, id := range decision.SelectedKBIDs {
		selectedSet[id] = struct{}{}
	}
	excludedDocSet := make(map[string]struct{}, len(decision.ExcludeKnowledgeIDs))
	for _, id := range decision.ExcludeKnowledgeIDs {
		excludedDocSet[id] = struct{}{}
	}

	// Narrow KnowledgeBaseIDs when present.
	if len(chatManage.KnowledgeBaseIDs) > 0 {
		filteredKBs := make([]string, 0, len(chatManage.KnowledgeBaseIDs))
		for _, id := range chatManage.KnowledgeBaseIDs {
			if _, ok := selectedSet[id]; ok {
				filteredKBs = append(filteredKBs, id)
			}
		}
		chatManage.KnowledgeBaseIDs = filteredKBs
	}

	// Narrow SearchTargets and strip excluded superseded/quarantined KnowledgeIDs.
	if len(chatManage.SearchTargets) > 0 {
		filteredTargets := make(types.SearchTargets, 0, len(chatManage.SearchTargets))
		for _, t := range chatManage.SearchTargets {
			if t == nil {
				continue
			}
			if t.KnowledgeBaseID != "" {
				if _, ok := selectedSet[t.KnowledgeBaseID]; !ok {
					continue
				}
			}
			if len(t.KnowledgeIDs) > 0 && len(excludedDocSet) > 0 {
				keptDocs := make([]string, 0, len(t.KnowledgeIDs))
				for _, kid := range t.KnowledgeIDs {
					if _, excluded := excludedDocSet[kid]; !excluded {
						keptDocs = append(keptDocs, kid)
					}
				}
				if len(keptDocs) == 0 {
					continue
				}
				t.KnowledgeIDs = keptDocs
			}
			filteredTargets = append(filteredTargets, t)
		}
		chatManage.SearchTargets = filteredTargets
		chatManage.KnowledgeBaseIDs = filteredTargets.GetAllKnowledgeBaseIDs()
		if len(filteredTargets) == 0 {
			chatManage.KnowledgeIDs = nil
			chatManage.DomainRouteDecision = &decision
			if !chatManage.WebSearchEnabled {
				return ErrSearchNothing
			}
		}
	}

	// Explicit document-only selections must also obey an empty crop route.
	if len(decision.SelectedKBIDs) == 0 && len(candidateKBIDs) > 0 {
		chatManage.KnowledgeIDs = nil
		chatManage.DomainRouteDecision = &decision
		if !chatManage.WebSearchEnabled {
			return ErrSearchNothing
		}
	}

	// Merge ExcludeTagIDs and ExcludeKnowledgeIDs onto ChatManage.
	chatManage.ExcludeTagIDs = mergeUniqueStrings(chatManage.ExcludeTagIDs, decision.ExcludeTagIDs)
	chatManage.ExcludeKnowledgeIDs = mergeUniqueStrings(chatManage.ExcludeKnowledgeIDs, decision.ExcludeKnowledgeIDs)
	if chatManage.AuditMode {
		// AuditMode removes ParseRisk tag exclusion while keeping explicit caller exclusions.
		rp := types.RetrieveParams{
			AuditMode:     true,
			ExcludeTagIDs: chatManage.ExcludeTagIDs,
		}
		rp.ApplyParseRiskFilter()
		chatManage.ExcludeTagIDs = rp.ExcludeTagIDs
	}

	chatManage.DomainRouteDecision = &decision
	chatManage.PipelineTrace = append(
		chatManage.PipelineTrace,
		fmt.Sprintf("domain_route:%s(selected=%d,excluded_kb=%d,excluded_doc=%d)",
			decision.Mode, len(decision.SelectedKBIDs), len(decision.ExcludedKBIDs), len(decision.ExcludeKnowledgeIDs)),
	)

	pipelineInfo(ctx, "DomainRoute", "routed", map[string]interface{}{
		"session_id":        chatManage.SessionID,
		"mode":              string(decision.Mode),
		"target_crops":      decision.TargetCrops,
		"selected_kbs":      decision.SelectedKBIDs,
		"excluded_kbs":      decision.ExcludedKBIDs,
		"excluded_docs":     len(decision.ExcludeKnowledgeIDs),
		"exclude_tags":      chatManage.ExcludeTagIDs,
		"audit_mode":        chatManage.AuditMode,
		"suggest_multi_hop": decision.SuggestMultiHop,
	})
	return next()
}

func collectCandidateKBIDs(chatManage *types.ChatManage) []string {
	var ids []string
	seen := make(map[string]struct{})
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	for _, id := range chatManage.KnowledgeBaseIDs {
		add(id)
	}
	for _, id := range chatManage.SearchTargets.GetAllKnowledgeBaseIDs() {
		add(id)
	}
	return ids
}

func (p *PluginDomainRoute) loadKBDescriptors(ctx context.Context, kbIDs []string) []router.KBDescriptor {
	descs := make([]router.KBDescriptor, 0, len(kbIDs))
	kbByID := make(map[string]*types.KnowledgeBase, len(kbIDs))
	if p.kbService != nil {
		if kbs, err := p.kbService.GetKnowledgeBasesByIDsOnly(ctx, kbIDs); err == nil {
			for _, kb := range kbs {
				if kb != nil {
					kbByID[kb.ID] = kb
				}
			}
		}
	}
	for _, id := range kbIDs {
		if kb, ok := kbByID[id]; ok {
			descs = append(descs, router.KBDescriptor{
				ID:          kb.ID,
				Name:        kb.Name,
				Description: kb.Description,
			})
		} else {
			descs = append(descs, router.KBDescriptor{ID: id, Name: id})
		}
	}
	return descs
}

func (p *PluginDomainRoute) loadDocDescriptors(
	ctx context.Context,
	chatManage *types.ChatManage,
	kbIDs []string,
) []router.DocDescriptor {
	if p.knowledgeService == nil {
		return nil
	}
	repo := p.knowledgeService.GetRepository()
	tenantMap := chatManage.SearchTargets.GetKBTenantMap()

	var docs []router.DocDescriptor
	seen := make(map[string]struct{})
	for _, kbID := range kbIDs {
		var list []*types.Knowledge
		if repo != nil {
			tenantID := tenantMap[kbID]
			if tenantID == 0 {
				tenantID = chatManage.TenantID
			}
			if fetched, err := repo.ListKnowledgeByKnowledgeBaseID(ctx, tenantID, kbID); err == nil {
				list = fetched
			}
		}
		if len(list) == 0 {
			if fetched, err := p.knowledgeService.ListKnowledgeByKnowledgeBaseID(ctx, kbID); err == nil {
				list = fetched
			}
		}
		for _, k := range list {
			if k == nil || k.ID == "" {
				continue
			}
			if _, ok := seen[k.ID]; ok {
				continue
			}
			seen[k.ID] = struct{}{}
			docs = append(docs, router.DocDescriptor{
				ID:              k.ID,
				KnowledgeBaseID: k.KnowledgeBaseID,
				Title:           k.Title,
				Metadata:        cropRoutingMetadata(k),
			})
		}
	}
	return docs
}

// Only routing metadata is merged; parser-owned quality fields cannot be
// overridden by user-editable custom metadata.
func cropRoutingMetadata(k *types.Knowledge) map[string]string {
	metadata := k.GetMetadata()
	if metadata == nil {
		metadata = make(map[string]string)
	}
	var custom map[string]any
	if json.Unmarshal(k.CustomMetadata, &custom) == nil {
		for _, key := range []string{"version_status", "version_year", "publish_year", "crop_domain"} {
			if value, ok := custom[key]; ok {
				metadata[key] = fmt.Sprint(value)
			}
		}
	}
	return metadata
}

func mergeUniqueStrings(base, extra []string) []string {
	if len(extra) == 0 {
		return base
	}
	out := slices.Clone(base)
	for _, item := range extra {
		if item == "" {
			continue
		}
		if !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	return out
}
