package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/cropcanon/taxonomy"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

// wikiTaxonomyItem is one entity/concept page to be filed into the directory.
type wikiTaxonomyItem struct {
	slug     string
	title    string
	pageType string
	about    string
}

// planBatchTaxonomy assigns a directory path to every entity/concept slug in the
// batch in ONE planning pass (chunked for large batches), so the whole set lands
// on a single coherent tree that reuses existing folders. This replaces per-page,
// parallel CATEGORY invention — which couldn't converge, worst of all on the
// founding batch when the KB has no folders to anchor on. The returned map is
// keyed by slug; an entry may be an empty slice when the item is unclassifiable.
// Reduce applies these only to pages that don't already have a category.
func (s *wikiIngestService) planBatchTaxonomy(
	ctx context.Context,
	chatModel chat.Chat,
	kb *types.KnowledgeBase,
	slugUpdates map[string][]SlugUpdate,
	lang string,
) map[string][]string {
	if kb == nil {
		return nil
	}
	items := collectTaxonomyItems(slugUpdates)
	if len(items) == 0 {
		return nil
	}

	// Existing folders anchor reuse. Errors (e.g. a dialect without the query)
	// just mean the plan designs a fresh tree — no fatal dependency.
	var pool [][]string
	if s.wikiService != nil {
		paths, err := s.wikiService.ListDistinctCategoryPaths(ctx, kb.ID, wikiTaxonomyFolderPoolMax)
		if err != nil {
			logger.Warnf(ctx, "wiki ingest: list category paths for plan failed: %v", err)
		} else {
			pool = paths
		}
	}
	if len(pool) == 0 {
		pool = AgronomicWikiTaxonomySkeleton(lang)
	}

	// Preprocess the pool down to the folders relevant to THIS batch, so the
	// planner reuses established folders without every prompt carrying the whole
	// directory. Small/healthy taxonomies are fed whole (best recall, no cost).
	existing := s.selectRelevantFolders(ctx, kb, items, pool)

	result := make(map[string][]string, len(items))
	for start := 0; start < len(items); start += wikiTaxonomyPlanChunkSize {
		end := start + wikiTaxonomyPlanChunkSize
		if end > len(items) {
			end = len(items)
		}
		chunk := items[start:end]

		if chatModel != nil {
			tree := formatExistingTaxonomyForPrompt(existing)
			if strings.TrimSpace(tree) == "" {
				tree = wikiTaxonomyEmptyTreeHint
			}

			var itemsBlock strings.Builder
			for _, it := range chunk {
				fmt.Fprintf(&itemsBlock, "- slug: %s | title: %s | type: %s | about: %s\n",
					it.slug, it.title, it.pageType, previewText(it.about, 120))
			}

			raw, err := s.generateWithTemplate(ctx, chatModel, agent.WikiTaxonomyPlanPrompt, map[string]string{
				"ExistingTaxonomy": tree,
				"Items":            itemsBlock.String(),
				"Language":         lang,
			})
			if err != nil {
				logger.Warnf(ctx, "wiki ingest: taxonomy plan call failed (%d items): %v", len(chunk), err)
			} else {
				for slug, path := range parseTaxonomyAssignments(raw) {
					clean := types.CleanWikiCategoryPath(path)
					result[slug] = clean
					if len(clean) > 0 {
						existing = append(existing, clean) // feed forward so later chunks converge
					}
				}
			}
		}

		// Anchor unassigned agronomic items deterministically via Planteome / CropCanon taxonomy skeleton.
		for _, it := range chunk {
			if len(result[it.slug]) == 0 {
				if anchored, ok := ClassifyAgronomicWikiTaxonomyPath(it.title, it.about, lang); ok {
					clean := types.CleanWikiCategoryPath(anchored)
					result[it.slug] = clean
				}
			}
		}
	}
	return result
}

// resolvePlannedFolders reifies the planner's per-slug paths into real
// wiki_folders rows and returns a slug -> folder id map. Folder creation is
// done here, sequentially and before the parallel reduce phase, so reduce only
// assigns pre-resolved ids and never races two goroutines into creating the
// same folder. Distinct paths are resolved once and cached. Blank paths (and
// any resolution failure) map to the root and are simply omitted.
func (s *wikiIngestService) resolvePlannedFolders(
	ctx context.Context, kb *types.KnowledgeBase, planned map[string][]string,
) map[string]string {
	if kb == nil || len(planned) == 0 || s.wikiService == nil {
		return nil
	}
	pathCache := make(map[string]string) // "a/b" -> folder id
	out := make(map[string]string, len(planned))
	for slug, path := range planned {
		clean := types.CleanWikiCategoryPath(path)
		if len(clean) == 0 {
			continue
		}
		key := strings.Join(clean, "/")
		fid, ok := pathCache[key]
		if !ok {
			resolved, _, err := s.wikiService.FindOrCreateFolderPath(ctx, kb.ID, kb.TenantID, clean)
			if err != nil {
				logger.Warnf(ctx, "wiki ingest: resolve folder %q failed: %v", key, err)
				pathCache[key] = "" // negative-cache so we don't retry per slug
				continue
			}
			fid = resolved
			pathCache[key] = fid
		}
		if fid != "" {
			out[slug] = fid
		}
	}
	return out
}

// selectRelevantFolders narrows the existing folder pool to the subset worth
// showing the planner for THIS batch. A healthy navigation directory is small,
// so it is fed whole (perfect reuse recall, no embedding cost). Only once folders
// are numerous does similarity preprocessing kick in: all level-1 folders are
// always kept as coarse anchors, and each item pulls in its nearest deeper
// folders by embedding similarity. KBs without an embedding model (wiki-only)
// fall back to a capped feed-all.
func (s *wikiIngestService) selectRelevantFolders(
	ctx context.Context, kb *types.KnowledgeBase, items []wikiTaxonomyItem, pool [][]string,
) [][]string {
	if len(pool) <= wikiTaxonomyFeedAllMaxFolders {
		return pool
	}

	// Split into always-kept level-1 anchors and the deeper candidate folders
	// that similarity selects among.
	l1Seen := make(map[string]struct{})
	var l1Paths, deeper [][]string
	for _, p := range pool {
		if len(p) == 0 {
			continue
		}
		if _, ok := l1Seen[p[0]]; !ok {
			l1Seen[p[0]] = struct{}{}
			l1Paths = append(l1Paths, []string{p[0]})
		}
		if len(p) >= 2 {
			deeper = append(deeper, p)
		}
	}

	// Gate purely on whether an embedding model is configured — NOT on
	// NeedsEmbeddingModel(), which is false for wiki-only KBs that may still
	// opt into an embedding model purely for directory/taxonomy similarity.
	if strings.TrimSpace(kb.EmbeddingModelID) == "" || len(deeper) == 0 {
		return capFolders(pool, wikiTaxonomyPromptMaxPaths)
	}

	embedder, err := s.modelService.GetEmbeddingModel(ctx, kb.EmbeddingModelID)
	if err != nil {
		logger.Warnf(ctx, "wiki ingest: taxonomy plan embed model unavailable, feeding all folders: %v", err)
		return capFolders(pool, wikiTaxonomyPromptMaxPaths)
	}

	folderTexts := make([]string, len(deeper))
	for i, p := range deeper {
		folderTexts[i] = strings.Join(p, " / ")
	}
	itemTexts := make([]string, len(items))
	for i, it := range items {
		itemTexts[i] = strings.TrimSpace(it.title + " " + previewText(it.about, 120))
	}

	// Through the pool, not straight at the provider: BatchEmbedWithPool is
	// what splits the inputs by BATCH_EMBED_SIZE. Calling BatchEmbed directly
	// put every folder (or item) into one request, which a provider with a
	// per-request input-count limit rejects however low that setting is
	// (#3390).
	folderVecs, err := embedder.BatchEmbedWithPool(ctx, embedder, folderTexts)
	if err != nil {
		logger.Warnf(ctx, "wiki ingest: taxonomy plan folder embed failed, feeding all folders: %v", err)
		return capFolders(pool, wikiTaxonomyPromptMaxPaths)
	}
	itemVecs, err := embedder.BatchEmbedWithPool(ctx, embedder, itemTexts)
	if err != nil {
		logger.Warnf(ctx, "wiki ingest: taxonomy plan item embed failed, feeding all folders: %v", err)
		return capFolders(pool, wikiTaxonomyPromptMaxPaths)
	}

	selected := append(l1Paths, selectFoldersByVectors(deeper, folderVecs, itemVecs, wikiTaxonomyRelevantTopK)...)
	return capFolders(selected, wikiTaxonomyPromptMaxPaths)
}

// selectFoldersByVectors returns the deeper folders that rank in any item's
// top-K by cosine similarity, preserving the input order for determinism.
func selectFoldersByVectors(deeper [][]string, folderVecs, itemVecs [][]float32, topK int) [][]string {
	if len(deeper) != len(folderVecs) || len(itemVecs) == 0 || topK <= 0 {
		return nil
	}
	chosen := make(map[int]struct{})
	for _, iv := range itemVecs {
		type scored struct {
			idx int
			sim float64
		}
		ranking := make([]scored, 0, len(folderVecs))
		for fi, fv := range folderVecs {
			ranking = append(ranking, scored{fi, cosineSimilarity(iv, fv)})
		}
		sort.SliceStable(ranking, func(a, b int) bool { return ranking[a].sim > ranking[b].sim })
		for k := 0; k < topK && k < len(ranking); k++ {
			chosen[ranking[k].idx] = struct{}{}
		}
	}
	out := make([][]string, 0, len(chosen))
	for i := range deeper {
		if _, ok := chosen[i]; ok {
			out = append(out, deeper[i])
		}
	}
	return out
}

// cosineSimilarity returns the cosine of two equal-length vectors, or 0 for empty
// / mismatched / zero-norm inputs.
func cosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// capFolders truncates a folder list to at most max entries (max <= 0 = no cap).
func capFolders(paths [][]string, max int) [][]string {
	if max > 0 && len(paths) > max {
		return paths[:max]
	}
	return paths
}

// collectTaxonomyItems extracts the entity/concept pages from a batch's slug
// updates, in deterministic slug order so chunk boundaries are stable. Summary
// and retract-only slugs are skipped (they carry no directory category).
func collectTaxonomyItems(slugUpdates map[string][]SlugUpdate) []wikiTaxonomyItem {
	slugs := make([]string, 0, len(slugUpdates))
	for slug := range slugUpdates {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)

	items := make([]wikiTaxonomyItem, 0, len(slugs))
	for _, slug := range slugs {
		for _, u := range slugUpdates[slug] {
			if u.Type != types.WikiPageTypeEntity && u.Type != types.WikiPageTypeConcept {
				continue
			}
			title := strings.TrimSpace(u.Item.Name)
			if title == "" {
				title = slug
			}
			items = append(items, wikiTaxonomyItem{
				slug:     slug,
				title:    title,
				pageType: u.Type,
				about:    strings.TrimSpace(u.Item.Description),
			})
			break // one entry per slug is enough for classification
		}
	}
	return items
}

// parseTaxonomyAssignments parses the planning LLM's JSON into a slug → path map.
// Malformed output yields nil; individual entries with a blank slug are dropped.
func parseTaxonomyAssignments(raw string) map[string][]string {
	raw = cleanLLMJSON(raw)
	if raw == "" {
		return nil
	}
	var parsed struct {
		Assignments []struct {
			Slug string   `json:"slug"`
			Path []string `json:"path"`
		} `json:"assignments"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil
	}
	out := make(map[string][]string, len(parsed.Assignments))
	for _, a := range parsed.Assignments {
		slug := strings.TrimSpace(a.Slug)
		if slug == "" {
			continue
		}
		out[slug] = a.Path
	}
	return out
}

// AgronomicWikiTaxonomySkeleton returns CropCanon's preset 6-domain agronomic
// directory tree skeleton (crops/cultivars, genetics/QTL, traits/physiology,
// pests/diseases, agronomy/statistics, and standards/policies).
func AgronomicWikiTaxonomySkeleton(lang string) [][]string {
	lowerLang := strings.ToLower(strings.TrimSpace(lang))
	if strings.HasPrefix(lowerLang, "en") {
		return [][]string{
			{"crops-cultivars", "cultivars-germplasm"},
			{"genetics-qtl", "genes-qtl"},
			{"traits-physiology", "agronomic-traits"},
			{"pests-diseases", "pathogens-resistance"},
			{"agronomy-practices", "cultivation-statistics"},
			{"standards-policies", "standards-regions"},
		}
	}
	return [][]string{
		{"作物与种质谱系", "主栽品种与种质"},
		{"遗传与基因定位", "基因与QTL"},
		{"性状与生理生化", "农艺与品质性状"},
		{"病虫草害与抗性", "病原与抗性机理"},
		{"农艺栽培与统计", "栽培措施与产量统计"},
		{"政策标准与产区", "技术标准与主产区"},
	}
}

// ClassifyAgronomicWikiTaxonomyPath classifies an entity/concept title and
// description into CropCanon's agronomic directory skeleton, leveraging the
// Planteome + sugarcane taxonomy catalog first and falling back to domain
// lexical markers.
func ClassifyAgronomicWikiTaxonomyPath(title, about, lang string) ([]string, bool) {
	skeleton := AgronomicWikiTaxonomySkeleton(lang)
	cat := taxonomy.DefaultCatalog()
	if cat != nil {
		for _, text := range []string{title, title + " " + about} {
			entries, _ := cat.MatchText(text)
			if len(entries) == 0 {
				continue
			}
			for _, targetCat := range []taxonomy.Category{
				taxonomy.CategoryGeneQTL,
				taxonomy.CategoryDisease,
				taxonomy.CategoryTrait,
				taxonomy.CategoryCultivar,
				taxonomy.CategoryCrop,
			} {
				for _, e := range entries {
					if e.Category != targetCat {
						continue
					}
					switch e.Category {
					case taxonomy.CategoryCrop, taxonomy.CategoryCultivar:
						return append([]string(nil), skeleton[0]...), true
					case taxonomy.CategoryGeneQTL:
						return append([]string(nil), skeleton[1]...), true
					case taxonomy.CategoryTrait:
						return append([]string(nil), skeleton[2]...), true
					case taxonomy.CategoryDisease:
						return append([]string(nil), skeleton[3]...), true
					}
				}
			}
		}
	}

	combined := strings.ToLower(strings.TrimSpace(title + " " + about))
	switch {
	case strings.Contains(combined, "qtl") || strings.Contains(combined, "gene") ||
		strings.Contains(combined, "基因") || strings.Contains(combined, "等位基因") || strings.Contains(combined, "转录因子"):
		return append([]string(nil), skeleton[1]...), true
	case strings.Contains(combined, "smut") || strings.Contains(combined, "mosaic") ||
		strings.Contains(combined, "blight") || strings.Contains(combined, "黑穗病") ||
		strings.Contains(combined, "宿根矮化") || strings.Contains(combined, "花叶病") || strings.Contains(combined, "病虫"):
		return append([]string(nil), skeleton[3]...), true
	case strings.Contains(combined, "sucrose") || strings.Contains(combined, "brix") ||
		strings.Contains(combined, "trait") || strings.Contains(combined, "蔗糖分") ||
		strings.Contains(combined, "锤度") || strings.Contains(combined, "性状") || strings.Contains(combined, "抗旱"):
		return append([]string(nil), skeleton[2]...), true
	case strings.Contains(combined, "fertiliz") || strings.Contains(combined, "irrigat") ||
		strings.Contains(combined, "水肥") || strings.Contains(combined, "滴灌") ||
		strings.Contains(combined, "宿根管理") || strings.Contains(combined, "农艺") || strings.Contains(combined, "栽培"):
		return append([]string(nil), skeleton[4]...), true
	case strings.Contains(combined, "gb/t") || strings.Contains(combined, "ny/t") ||
		strings.Contains(combined, "standard") || strings.Contains(combined, "policy") ||
		strings.Contains(combined, "标准") || strings.Contains(combined, "规程") || strings.Contains(combined, "政策"):
		return append([]string(nil), skeleton[5]...), true
	case strings.Contains(combined, "sugarcane") || strings.Contains(combined, "saccharum") ||
		strings.Contains(combined, "cultivar") || strings.Contains(combined, "甘蔗") ||
		strings.Contains(combined, "水稻") || strings.Contains(combined, "品种") || strings.Contains(combined, "新台糖"):
		return append([]string(nil), skeleton[0]...), true
	default:
		return nil, false
	}
}

// WikiFoldUnit represents a folded paragraph unit inside a document section
// (Level 1 gist + Level 2 verbatim sentences).
type WikiFoldUnit struct {
	UnitID         string   `json:"unit_id"`
	Level1Gist     string   `json:"level1_gist"`
	Level2Verbatim []string `json:"level2_verbatim"`
}

// WikiFoldSection represents one folded chapter/section in the multi-level
// chapter folding ladder (Level 0 takeaway + topic + nested units).
type WikiFoldSection struct {
	SectionID      string         `json:"section_id"`
	Heading        string         `json:"heading"`
	Depth          int            `json:"depth"`
	SectionSHA256  string         `json:"section_sha256"`
	Level0Takeaway string         `json:"level0_takeaway"`
	Topic          string         `json:"topic"`
	Units          []WikiFoldUnit `json:"units"`
	CacheHit       bool           `json:"cache_hit"`
}

// WikiDocumentFoldResult contains the multi-level folded chapter hierarchy and
// SHA-256 content cache metadata for a document.
type WikiDocumentFoldResult struct {
	DocumentID    string            `json:"document_id"`
	ContentSHA256 string            `json:"content_sha256"`
	CacheHit      bool              `json:"cache_hit"`
	Sections      []WikiFoldSection `json:"sections"`
}

// WikiFoldCache provides thread-safe SHA-256 caching of folded documents and
// individual chapters so unchanged corpora skip redundant LLM re-compilation.
type WikiFoldCache struct {
	mu       sync.RWMutex
	docs     map[string]*WikiDocumentFoldResult
	sections map[string]WikiFoldSection
}

var defaultWikiFoldCache = NewWikiFoldCache()

// NewWikiFoldCache creates a new SHA-256 document/chapter fold cache.
func NewWikiFoldCache() *WikiFoldCache {
	return &WikiFoldCache{
		docs:     make(map[string]*WikiDocumentFoldResult),
		sections: make(map[string]WikiFoldSection),
	}
}

// DefaultWikiFoldCache returns the process-wide SHA-256 fold cache.
func DefaultWikiFoldCache() *WikiFoldCache {
	return defaultWikiFoldCache
}

// ComputeWikiFoldSHA256 computes the canonical SHA-256 hex digest of content.
func ComputeWikiFoldSHA256(content string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(content), "\r\n", "\n")
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

// FoldDocumentWithCache splits markdown content into multi-level chapters,
// reuses cached folds whenever the document or section SHA-256 is unchanged,
// and invokes foldFn only on cache misses.
func (c *WikiFoldCache) FoldDocumentWithCache(
	docID string,
	rawMarkdown string,
	foldFn func(heading, body string) (takeaway, topic string, err error),
) (*WikiDocumentFoldResult, error) {
	docHash := ComputeWikiFoldSHA256(rawMarkdown)
	docCacheKey := docID + ":" + docHash

	c.mu.RLock()
	if cached, ok := c.docs[docCacheKey]; ok {
		cloned := cloneFoldResult(cached)
		cloned.CacheHit = true
		for i := range cloned.Sections {
			cloned.Sections[i].CacheHit = true
		}
		c.mu.RUnlock()
		return cloned, nil
	}
	c.mu.RUnlock()

	rawSections := splitMarkdownIntoFoldSections(rawMarkdown)
	foldedSections := make([]WikiFoldSection, 0, len(rawSections))

	for idx, sec := range rawSections {
		secHash := ComputeWikiFoldSHA256(sec.heading + "\n" + sec.body)
		c.mu.RLock()
		cachedSec, secOK := c.sections[secHash]
		c.mu.RUnlock()

		if secOK {
			cachedSec.SectionID = fmt.Sprintf("S%d", idx+1)
			cachedSec.Depth = sec.depth
			cachedSec.CacheHit = true
			foldedSections = append(foldedSections, cachedSec)
			continue
		}

		units := buildFoldUnits(sec.body)
		takeaway := ""
		topic := sec.heading
		if foldFn != nil {
			var err error
			takeaway, topic, err = foldFn(sec.heading, sec.body)
			if err != nil {
				return nil, err
			}
		}
		if strings.TrimSpace(takeaway) == "" {
			if len(units) > 0 {
				takeaway = units[0].Level1Gist
			} else {
				takeaway = sec.heading
			}
		}
		if strings.TrimSpace(topic) == "" {
			topic = sec.heading
		}

		built := WikiFoldSection{
			SectionID:      fmt.Sprintf("S%d", idx+1),
			Heading:        sec.heading,
			Depth:          sec.depth,
			SectionSHA256:  secHash,
			Level0Takeaway: strings.TrimSpace(takeaway),
			Topic:          strings.TrimSpace(topic),
			Units:          units,
			CacheHit:       false,
		}
		c.mu.Lock()
		c.sections[secHash] = built
		c.mu.Unlock()

		foldedSections = append(foldedSections, built)
	}

	res := &WikiDocumentFoldResult{
		DocumentID:    docID,
		ContentSHA256: docHash,
		CacheHit:      false,
		Sections:      foldedSections,
	}
	c.mu.Lock()
	c.docs[docCacheKey] = cloneFoldResult(res)
	c.mu.Unlock()
	return res, nil
}

type rawFoldSection struct {
	heading string
	depth   int
	body    string
}

func splitMarkdownIntoFoldSections(md string) []rawFoldSection {
	normalized := strings.ReplaceAll(strings.TrimSpace(md), "\r\n", "\n")
	if normalized == "" {
		return nil
	}
	lines := strings.Split(normalized, "\n")
	var out []rawFoldSection
	currHeading := "Overview"
	currDepth := 1
	var currLines []string

	flush := func() {
		body := strings.TrimSpace(strings.Join(currLines, "\n"))
		if body != "" || len(out) > 0 {
			out = append(out, rawFoldSection{
				heading: currHeading,
				depth:   currDepth,
				body:    body,
			})
		}
		currLines = nil
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			hashes := 0
			for hashes < len(trimmed) && trimmed[hashes] == '#' {
				hashes++
			}
			if hashes >= 1 && hashes <= 4 && hashes < len(trimmed) && trimmed[hashes] == ' ' {
				if len(currLines) > 0 {
					flush()
				}
				currHeading = strings.TrimSpace(trimmed[hashes+1:])
				currDepth = hashes
				continue
			}
		}
		currLines = append(currLines, line)
	}
	if len(currLines) > 0 || len(out) == 0 {
		flush()
	}
	return out
}

func buildFoldUnits(body string) []WikiFoldUnit {
	if strings.TrimSpace(body) == "" {
		return nil
	}
	paras := strings.Split(body, "\n\n")
	units := make([]WikiFoldUnit, 0, len(paras))
	uIdx := 1
	for _, p := range paras {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		sentences := splitSentencesForFold(p)
		if len(sentences) == 0 {
			continue
		}
		gist := sentences[0]
		if len([]rune(gist)) > 120 {
			r := []rune(gist)
			gist = string(r[:120]) + "..."
		}
		units = append(units, WikiFoldUnit{
			UnitID:         fmt.Sprintf("U%d", uIdx),
			Level1Gist:     gist,
			Level2Verbatim: sentences,
		})
		uIdx++
	}
	return units
}

func splitSentencesForFold(para string) []string {
	var out []string
	var cur strings.Builder
	for _, r := range para {
		cur.WriteRune(r)
		if r == '。' || r == '！' || r == '？' || r == ';' || r == '；' || r == '\n' {
			s := strings.TrimSpace(cur.String())
			if s != "" {
				out = append(out, s)
			}
			cur.Reset()
		}
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}

func cloneFoldResult(in *WikiDocumentFoldResult) *WikiDocumentFoldResult {
	if in == nil {
		return nil
	}
	out := *in
	out.Sections = make([]WikiFoldSection, len(in.Sections))
	for i, s := range in.Sections {
		secCopy := s
		if len(s.Units) > 0 {
			secCopy.Units = make([]WikiFoldUnit, len(s.Units))
			copy(secCopy.Units, s.Units)
		}
		out.Sections[i] = secCopy
	}
	return &out
}

// FormatFoldedContentWithinBudget returns rawMarkdown verbatim when it fits
// within maxRunes, and progressively compresses long documents via the
// multi-level folded chapter hierarchy (Level 0 takeaway + Level 1 paragraph
// gists) so every chapter remains represented within budget.
func FormatFoldedContentWithinBudget(res *WikiDocumentFoldResult, rawMarkdown string, maxRunes int) string {
	if maxRunes <= 0 || len([]rune(rawMarkdown)) <= maxRunes {
		return rawMarkdown
	}
	if res == nil || len(res.Sections) == 0 {
		return string([]rune(rawMarkdown)[:maxRunes])
	}

	// Tier 1: Heading + Level0Takeaway + Level1Gist per paragraph unit.
	var tier1 strings.Builder
	for i, sec := range res.Sections {
		if i > 0 {
			tier1.WriteString("\n\n")
		}
		hashes := strings.Repeat("#", max(1, min(4, sec.Depth)))
		fmt.Fprintf(&tier1, "%s %s\n", hashes, sec.Heading)
		if sec.Level0Takeaway != "" {
			fmt.Fprintf(&tier1, "- %s\n", sec.Level0Takeaway)
		}
		for _, u := range sec.Units {
			if u.Level1Gist != "" && u.Level1Gist != sec.Level0Takeaway {
				fmt.Fprintf(&tier1, "  - %s\n", u.Level1Gist)
			}
		}
	}
	t1Str := tier1.String()
	if len([]rune(t1Str)) <= maxRunes {
		return t1Str
	}

	// Tier 2: Heading + Level0Takeaway only.
	var tier2 strings.Builder
	for i, sec := range res.Sections {
		if i > 0 {
			tier2.WriteByte('\n')
		}
		hashes := strings.Repeat("#", max(1, min(4, sec.Depth)))
		fmt.Fprintf(&tier2, "%s %s: %s", hashes, sec.Heading, sec.Level0Takeaway)
	}
	t2Runes := []rune(tier2.String())
	if len(t2Runes) <= maxRunes {
		return string(t2Runes)
	}
	return string(t2Runes[:maxRunes])
}
