// SPDX-License-Identifier: MIT
// Package verifier implements CropCanon's stable [S1] evidence registry,
// pre-generation evidence coverage gate, post-generation 70-char quote +
// scale-aware numeric + negation verifier, and optional LettuceDetect HTTP hook.
package verifier

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/Tencent/WeKnora/internal/types"
)

// EvidenceEntry binds a stable first-seen citation handle ([S1], [S2], ...)
// to a concrete retrieved chunk and its original document/page/BBox locator.
type EvidenceEntry struct {
	Order             int                  `json:"order"`
	CitationID        string               `json:"citation_id"`  // e.g. "S1"
	Label             string               `json:"label"`        // e.g. "[S1]"
	ChunkID           string               `json:"chunk_id"`     // canonical chunk UUID or fallback key
	KnowledgeID       string               `json:"knowledge_id"` // parent document ID
	KnowledgeBaseID   string               `json:"knowledge_base_id,omitempty"`
	Title             string               `json:"title,omitempty"`
	Page              int                  `json:"page,omitempty"`
	BBox              []float64            `json:"bbox,omitempty"`
	Locators          types.SourceLocators `json:"locators,omitempty"`
	Content           string               `json:"content"`
	NormalizedContent string               `json:"-"`
	Score             float64              `json:"score,omitempty"`
	FromHistory       bool                 `json:"from_history,omitempty"`
}

// EvidenceRegistry maintains deterministic first-seen [S1], [S2], ... numbering
// across multi-turn conversation history and merged retrieval chunks.
type EvidenceRegistry struct {
	mu          sync.RWMutex
	entries     []*EvidenceEntry
	byChunkKey  map[string]*EvidenceEntry
	byCitation  map[string]*EvidenceEntry
	turnChunkID map[string]bool
	maxOrder    int
}

// NewEvidenceRegistry constructs an empty EvidenceRegistry.
func NewEvidenceRegistry() *EvidenceRegistry {
	return &EvidenceRegistry{
		byChunkKey:  make(map[string]*EvidenceEntry),
		byCitation:  make(map[string]*EvidenceEntry),
		turnChunkID: make(map[string]bool),
	}
}

// SeedFromHistory registers prior turns' KnowledgeReferences in chronological
// order so previously cited chunks retain their exact [S1]..[Sn] numbers.
func (r *EvidenceRegistry) SeedFromHistory(history []*types.History) {
	if r == nil || len(history) == 0 {
		return
	}
	for _, h := range history {
		if h == nil {
			continue
		}
		for _, ref := range h.KnowledgeReferences {
			if ref == nil {
				continue
			}
			r.registerOne(ref, true)
		}
	}
}

// RegisterSearchResults registers current-turn SearchResult items (and any
// expanded CitationSources) in deterministic first-seen order.
func (r *EvidenceRegistry) RegisterSearchResults(results []*types.SearchResult) []*EvidenceEntry {
	if r == nil || len(results) == 0 {
		return nil
	}
	out := make([]*EvidenceEntry, 0, len(results))
	seenTurn := make(map[string]struct{}, len(results))
	for _, sr := range results {
		if sr == nil {
			continue
		}
		if len(sr.CitationSources) > 0 {
			for _, sub := range sr.CitationSources {
				if sub == nil {
					continue
				}
				entry := r.registerOne(sub, false)
				if entry != nil {
					if _, dup := seenTurn[entry.CitationID]; !dup {
						seenTurn[entry.CitationID] = struct{}{}
						out = append(out, entry)
					}
				}
			}
			continue
		}
		entry := r.registerOne(sr, false)
		if entry != nil {
			if _, dup := seenTurn[entry.CitationID]; !dup {
				seenTurn[entry.CitationID] = struct{}{}
				out = append(out, entry)
			}
		}
	}
	return out
}

func (r *EvidenceRegistry) registerOne(sr *types.SearchResult, fromHistory bool) *EvidenceEntry {
	key := canonicalResultKey(sr)
	if key == "" {
		return nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	page, bbox := extractPrimaryLocator(sr)
	title := strings.TrimSpace(sr.KnowledgeTitle)
	if title == "" {
		title = strings.TrimSpace(sr.KnowledgeFilename)
	}

	if existing, ok := r.byChunkKey[key]; ok {
		if !fromHistory {
			r.turnChunkID[key] = true
			if sr.Content != "" {
				existing.Content = sr.Content
				existing.NormalizedContent = NormalizeVerificationText(sr.Content)
			}
			if existing.Page == 0 && page > 0 {
				existing.Page = page
			}
			if len(existing.BBox) == 0 && len(bbox) > 0 {
				existing.BBox = bbox
			}
			if len(existing.Locators) == 0 && len(sr.SourceLocators) > 0 {
				existing.Locators = append(types.SourceLocators(nil), sr.SourceLocators...)
			}
		}
		stampSearchResultCitation(sr, existing)
		return existing
	}

	order := r.maxOrder + 1
	// Only server-persisted history may reserve an existing label. Current
	// retrieval metadata must never choose or replace another source's ID.
	if fromHistory {
		label := strings.TrimSpace(sr.Metadata["citation_id"])
		if n, err := strconv.Atoi(strings.TrimPrefix(label, "S")); err == nil && n > 0 && n < 1_000_000 && label == fmt.Sprintf("S%d", n) && r.byCitation[label] == nil {
			order = n
		}
	}
	if order > r.maxOrder {
		r.maxOrder = order
	}
	cid := fmt.Sprintf("S%d", order)
	label := fmt.Sprintf("[%s]", cid)
	entry := &EvidenceEntry{
		Order:             order,
		CitationID:        cid,
		Label:             label,
		ChunkID:           sr.ID,
		KnowledgeID:       sr.KnowledgeID,
		KnowledgeBaseID:   sr.KnowledgeBaseID,
		Title:             title,
		Page:              page,
		BBox:              bbox,
		Locators:          append(types.SourceLocators(nil), sr.SourceLocators...),
		Content:           sr.Content,
		NormalizedContent: NormalizeVerificationText(sr.Content),
		Score:             sr.Score,
		FromHistory:       fromHistory,
	}
	if fromHistory {
		entry.Content, entry.NormalizedContent = "", ""
	}
	r.entries = append(r.entries, entry)
	r.byChunkKey[key] = entry
	r.byCitation[cid] = entry
	if !fromHistory {
		r.turnChunkID[key] = true
	}
	stampSearchResultCitation(sr, entry)
	return entry
}

// Entries returns all registered evidence entries in [S1]..[Sn] order.
func (r *EvidenceRegistry) Entries() []*EvidenceEntry {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*EvidenceEntry, len(r.entries))
	copy(out, r.entries)
	return out
}

// CurrentTurnEntries returns evidence entries active in the current turn.
// History reserves labels only; it never substitutes for current retrieval.
func (r *EvidenceRegistry) CurrentTurnEntries() []*EvidenceEntry {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []*EvidenceEntry
	for _, e := range r.entries {
		if key := r.entryKey(e); r.turnChunkID[key] {
			out = append(out, e)
		}
	}
	return out
}

func (r *EvidenceRegistry) entryKey(entry *EvidenceEntry) string {
	if entry.ChunkID != "" {
		return entry.ChunkID
	}
	for key, candidate := range r.byChunkKey {
		if candidate == entry {
			return key
		}
	}
	return ""
}

// GetByCitationID looks up an entry by "S1" or "[S1]" (case-insensitive).
func (r *EvidenceRegistry) GetByCitationID(id string) (*EvidenceEntry, bool) {
	if r == nil {
		return nil, false
	}
	clean := strings.ToUpper(strings.Trim(strings.TrimSpace(id), "[]"))
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.byCitation[clean]
	return e, ok
}

// GetByChunkID looks up a registered EvidenceEntry by its canonical ChunkID.
func (r *EvidenceRegistry) GetByChunkID(chunkID string) (*EvidenceEntry, bool) {
	if r == nil {
		return nil, false
	}
	clean := strings.TrimSpace(chunkID)
	if clean == "" {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if e, ok := r.byChunkKey[clean]; ok {
		return e, true
	}
	for _, e := range r.entries {
		if e != nil && strings.EqualFold(strings.TrimSpace(e.ChunkID), clean) {
			return e, true
		}
	}
	return nil, false
}

// Clear removes all registered entries (used when abstention clears citations).
func (r *EvidenceRegistry) Clear() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = nil
	r.maxOrder = 0
	r.byChunkKey = make(map[string]*EvidenceEntry)
	r.byCitation = make(map[string]*EvidenceEntry)
	r.turnChunkID = make(map[string]bool)
}

func canonicalResultKey(sr *types.SearchResult) string {
	if sr == nil {
		return ""
	}
	if id := strings.TrimSpace(sr.ID); id != "" {
		return id
	}
	if sr.KnowledgeID != "" {
		page, _ := extractPrimaryLocator(sr)
		return fmt.Sprintf("%s#%d#%d", sr.KnowledgeID, page, sr.ChunkIndex)
	}
	return ""
}

func extractPrimaryLocator(sr *types.SearchResult) (int, []float64) {
	if sr == nil {
		return 0, nil
	}
	for _, loc := range sr.SourceLocators {
		if loc.Page > 0 || len(loc.BBox) > 0 {
			var bbox []float64
			if len(loc.BBox) > 0 {
				bbox = append([]float64(nil), loc.BBox...)
			}
			return loc.Page, bbox
		}
	}
	if sr.Metadata != nil {
		if rawPage := strings.TrimSpace(sr.Metadata["page"]); rawPage != "" {
			if p, err := strconv.Atoi(rawPage); err == nil && p > 0 {
				return p, nil
			}
		}
	}
	return 0, nil
}

func stampSearchResultCitation(sr *types.SearchResult, entry *EvidenceEntry) {
	if sr == nil || entry == nil {
		return
	}
	if sr.Metadata == nil {
		sr.Metadata = make(map[string]string, 4)
	}
	sr.Metadata["citation_id"] = entry.CitationID
	sr.Metadata["citation_label"] = entry.Label
	if entry.Page > 0 {
		sr.Metadata["page"] = strconv.Itoa(entry.Page)
	}
}

var markdownStripPattern = regexp.MustCompile(`[*_|#` + "`" + `~\[\]<>]+`)

// NormalizeVerificationText collapses markdown formatting, punctuation noise,
// and whitespace into a canonical lowercase string for 70-char quote and anchor checks.
func NormalizeVerificationText(s string) string {
	if s == "" {
		return ""
	}
	cleaned := markdownStripPattern.ReplaceAllString(s, " ")
	var b strings.Builder
	b.Grow(len(cleaned))
	lastSpace := false
	for _, r := range cleaned {
		if unicode.IsSpace(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		lastSpace = false
		b.WriteRune(unicode.ToLower(r))
	}
	return strings.TrimSpace(b.String())
}
