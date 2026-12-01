package service

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/cropcanon/taxonomy"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// WikiLintIssueType defines the type of lint issue
type WikiLintIssueType string

const (
	LintIssueOrphanPage       WikiLintIssueType = "orphan_page"
	LintIssueBrokenLink       WikiLintIssueType = "broken_link"
	LintIssueStaleRef         WikiLintIssueType = "stale_ref"
	LintIssueMissingCrossRef  WikiLintIssueType = "missing_cross_ref"
	LintIssueEmptyContent     WikiLintIssueType = "empty_content"
	LintIssueDuplicateSlug    WikiLintIssueType = "duplicate_slug"
	LintIssueContradiction    WikiLintIssueType = "contradiction"
	LintIssueOutdatedStandard WikiLintIssueType = "outdated_standard"
)

// WikiLintIssueSeverity defines the severity of a lint issue
type WikiLintIssueSeverity string

const (
	SeverityInfo    WikiLintIssueSeverity = "info"
	SeverityWarning WikiLintIssueSeverity = "warning"
	SeverityError   WikiLintIssueSeverity = "error"
)

// WikiLintIssue represents a single lint finding
type WikiLintIssue struct {
	Type     WikiLintIssueType     `json:"type" extensions:"x-agent"`
	Severity WikiLintIssueSeverity `json:"severity" extensions:"x-agent"`
	PageSlug string                `json:"page_slug" extensions:"x-agent=slug"`
	// TargetSlug identifies the other page involved in the issue (e.g. the
	// broken link target, or the entity slug for a missing cross-ref). It is
	// the structured field used by AutoFix instead of parsing Description.
	TargetSlug       string   `json:"target_slug,omitempty" extensions:"x-agent"`
	RepairCandidates []string `json:"repair_candidates,omitempty" extensions:"x-agent"`
	Description      string   `json:"description" extensions:"x-agent"`
	AutoFixable      bool     `json:"auto_fixable" extensions:"x-agent"`
}

// WikiLintReport is the complete lint report for a wiki KB
type WikiLintReport struct {
	KnowledgeBaseID string           `json:"knowledge_base_id"`
	Issues          []WikiLintIssue  `json:"issues"`
	HealthScore     int              `json:"health_score" extensions:"x-agent"` // 0-100
	Stats           *types.WikiStats `json:"stats"`
	Summary         string           `json:"summary" extensions:"x-agent"`
}

// WikiLintService provides wiki health checking capabilities
type WikiLintService struct {
	wikiService      interfaces.WikiPageService
	kbService        interfaces.KnowledgeBaseService
	knowledgeService interfaces.KnowledgeService
}

// NewWikiLintService creates a new wiki lint service
func NewWikiLintService(
	wikiService interfaces.WikiPageService,
	kbService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
) *WikiLintService {
	return &WikiLintService{
		wikiService:      wikiService,
		kbService:        kbService,
		knowledgeService: knowledgeService,
	}
}

// lintCursorBatch is the per-batch limit for the streaming page walk.
// Picked at 200 because wiki pages can carry multi-KB content blobs
// and 200 rows × ~20KB ≈ 4MB resident at a time, which is well within
// what we want to hold while running per-page checks.
const lintCursorBatch = 200

// RunLint performs a comprehensive health check on a wiki knowledge base.
//
// At 4w-document scale the legacy "load every page in one shot"
// approach was the dominant tail in this method (and intermittently
// caused OOM in production). We now walk the page set via
// ListPagesCursor in lintCursorBatch-sized windows, accumulating
// issues incrementally — memory stays bounded regardless of KB size.
//
// We also drop the GetGraph(Limit:0) call that the legacy path used
// to compute the live-slug set. ListAllSlugs is a one-column projection
// over the same predicate (kbID + status<>archived), so it gives the
// same answer at a fraction of the cost.
func (s *WikiLintService) RunLint(ctx context.Context, kbID string) (*WikiLintReport, error) {
	// Validate KB
	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, kbID)
	if err != nil {
		return nil, fmt.Errorf("get KB: %w", err)
	}
	if !kb.IsWikiEnabled() {
		return nil, fmt.Errorf("KB %s is not a wiki type", kbID)
	}

	// Get stats
	stats, err := s.wikiService.GetStats(ctx, kbID)
	if err != nil {
		return nil, fmt.Errorf("get stats: %w", err)
	}

	// Compute the live-slug set from the cheap one-column projection.
	// This replaces a full GetGraph call (which materialized every node
	// + edge) with a single Pluck("slug") query.
	liveSlugs, err := s.wikiService.ListAllSlugs(ctx, kbID)
	if err != nil {
		return nil, fmt.Errorf("list all slugs: %w", err)
	}
	slugSet := make(map[string]bool, len(liveSlugs))
	for _, slug := range liveSlugs {
		slugSet[slug] = true
	}

	var issues []WikiLintIssue
	healthScore := 100
	knowledgeLive := make(map[string]bool) // kid -> exists; cached across pages

	// First-pass walk: orphan / broken-link / empty / stale-ref
	// detection. Each check is independent of order; we accumulate
	// issues per-batch and the cursor walk keeps memory bounded.
	//
	// We collect entity / concept titles in this pass too so the
	// missing-cross-ref check (which is intrinsically O(N×M) in
	// distinct entities × pages) doesn't need a second walk to find
	// candidates. The check itself runs in a second walk because it
	// needs the full entity-title set to compare against any page.
	entitySlugs := make(map[string]string) // slug -> title
	allPageTitles := make(map[string]string)
	var allClaims []wikiNumericClaim

	cursor := ""
	for {
		pages, next, err := s.wikiService.ListPagesCursor(ctx, kbID, cursor, lintCursorBatch)
		if err != nil {
			return nil, fmt.Errorf("list pages cursor: %w", err)
		}
		if len(pages) == 0 {
			break
		}
		for _, page := range pages {
			allPageTitles[page.Slug] = page.Title
			// Track entity/concept titles for the second pass.
			if page.PageType == types.WikiPageTypeEntity || page.PageType == types.WikiPageTypeConcept {
				entitySlugs[page.Slug] = page.Title
			}

			// Extract agronomic numeric claims and check for outdated standards.
			if page.PageType != types.WikiPageTypeIndex {
				allClaims = append(allClaims, extractAgronomicNumericClaims(page.Slug, page.Title, page.Content)...)
				issues = append(issues, detectOutdatedStandardIssues(page.Slug, page.Title, page.Content)...)
			}

			// Check 1: Orphan pages (no inbound links, excluding system pages).
			if page.PageType != types.WikiPageTypeIndex {
				if len(page.InLinks) == 0 {
					issues = append(issues, WikiLintIssue{
						Type:        LintIssueOrphanPage,
						Severity:    SeverityWarning,
						PageSlug:    page.Slug,
						Description: fmt.Sprintf("Page '%s' has no inbound links — it's disconnected from the wiki", page.Title),
						AutoFixable: false,
					})
				}
			}

			// Check 2: Broken links — outlinks pointing at slugs that
			// don't exist in the live set.
			for _, outLink := range page.OutLinks {
				if !slugSet[outLink] {
					issues = append(issues, WikiLintIssue{
						Type:        LintIssueBrokenLink,
						Severity:    SeverityError,
						PageSlug:    page.Slug,
						TargetSlug:  outLink,
						Description: fmt.Sprintf("Page '%s' links to [[%s]] which does not exist", page.Title, outLink),
						AutoFixable: true,
					})
				}
			}

			// Check 3: Empty content (count UTF-8 runes rather than raw bytes).
			content := strings.TrimSpace(page.Content)
			contentRunes := utf8.RuneCountInString(content)
			if contentRunes < 50 {
				issues = append(issues, WikiLintIssue{
					Type:        LintIssueEmptyContent,
					Severity:    SeverityWarning,
					PageSlug:    page.Slug,
					Description: fmt.Sprintf("Page '%s' has very little content (%d chars)", page.Title, contentRunes),
					AutoFixable: true,
				})
			}

			// Check 4: Stale source refs — source_refs pointing at
			// soft-deleted knowledge. Cached knowledgeLive lookup keeps
			// per-kid checks O(1) after the first batch encounters
			// each id.
			if s.knowledgeService != nil && page.PageType != types.WikiPageTypeIndex {
				for _, ref := range page.SourceRefs {
					kid := types.WikiSourceKnowledgeID(ref)
					if kid == "" {
						continue
					}
					live, seen := knowledgeLive[kid]
					if !seen {
						kn, err := s.knowledgeService.GetKnowledgeByIDOnly(ctx, kid)
						live = err == nil && kn != nil
						knowledgeLive[kid] = live
					}
					if !live {
						issues = append(issues, WikiLintIssue{
							Type:        LintIssueStaleRef,
							Severity:    SeverityError,
							PageSlug:    page.Slug,
							TargetSlug:  kid,
							Description: fmt.Sprintf("Page '%s' references deleted knowledge %s", page.Title, kid),
							AutoFixable: true,
						})
					}
				}
			}
		}
		if next == "" {
			break
		}
		cursor = next
	}

	// Populate fuzzy Levenshtein + CJK repair candidates for broken links.
	for i := range issues {
		if issues[i].Type == LintIssueBrokenLink && issues[i].TargetSlug != "" {
			cands := RankBrokenLinkRepairCandidates(issues[i].TargetSlug, liveSlugs, allPageTitles, 3)
			if len(cands) > 0 {
				issues[i].RepairCandidates = cands
				issues[i].Description = fmt.Sprintf(
					"%s (repair candidates: %s)",
					issues[i].Description,
					strings.Join(cands, ", "),
				)
			}
		}
	}

	// Detect cross-page numeric/claim contradictions for the same crop/cultivar + metric.
	contradictionIssues := detectContradictionIssues(allClaims)
	issues = append(issues, contradictionIssues...)

	// Second-pass walk: missing-cross-ref check. This needs the full
	// entitySlugs map (built in pass 1), so it has to be a separate
	// pass — but it's still streaming.
	cursor = ""
	for {
		pages, next, err := s.wikiService.ListPagesCursor(ctx, kbID, cursor, lintCursorBatch)
		if err != nil {
			return nil, fmt.Errorf("list pages cursor (pass 2): %w", err)
		}
		if len(pages) == 0 {
			break
		}
		for _, page := range pages {
			lowerContent := strings.ToLower(page.Content)
			outLinkSet := make(map[string]struct{}, len(page.OutLinks))
			for _, l := range page.OutLinks {
				outLinkSet[l] = struct{}{}
			}
			for slug, title := range entitySlugs {
				if slug == page.Slug || title == "" {
					continue
				}
				if !strings.Contains(lowerContent, strings.ToLower(title)) {
					continue
				}
				if _, linked := outLinkSet[slug]; linked {
					continue
				}
				issues = append(issues, WikiLintIssue{
					Type:        LintIssueMissingCrossRef,
					Severity:    SeverityInfo,
					PageSlug:    page.Slug,
					TargetSlug:  slug,
					Description: fmt.Sprintf("Page '%s' mentions '%s' but doesn't link to [[%s]]", page.Title, title, slug),
					AutoFixable: false,
				})
			}
		}
		if next == "" {
			break
		}
		cursor = next
	}

	// Calculate health score
	if stats.TotalPages > 0 {
		// Penalize for orphans
		orphanPct := float64(stats.OrphanCount) / float64(stats.TotalPages) * 100
		if orphanPct > 50 {
			healthScore -= 25
		} else if orphanPct > 25 {
			healthScore -= 10
		}

		// Penalize for broken links
		brokenCount := 0
		for _, issue := range issues {
			if issue.Type == LintIssueBrokenLink {
				brokenCount++
			}
		}
		healthScore -= brokenCount * 5

		// Penalize for no links at all
		if stats.TotalLinks == 0 && stats.TotalPages > 2 {
			healthScore -= 15
		}

		// Penalize for empty pages
		emptyCount := 0
		contradictionCount := 0
		outdatedStdCount := 0
		for _, issue := range issues {
			switch issue.Type {
			case LintIssueEmptyContent:
				emptyCount++
			case LintIssueContradiction:
				contradictionCount++
			case LintIssueOutdatedStandard:
				outdatedStdCount++
			}
		}
		healthScore -= emptyCount * 3
		healthScore -= contradictionCount * 8
		healthScore -= outdatedStdCount * 4
	}

	if healthScore < 0 {
		healthScore = 0
	}

	// Generate summary
	var summary strings.Builder
	errorCount := 0
	warningCount := 0
	infoCount := 0
	for _, issue := range issues {
		switch issue.Severity {
		case SeverityError:
			errorCount++
		case SeverityWarning:
			warningCount++
		case SeverityInfo:
			infoCount++
		}
	}

	if len(issues) == 0 {
		summary.WriteString("Wiki is healthy! No issues found.")
	} else {
		fmt.Fprintf(&summary, "Found %d issues: %d errors, %d warnings, %d suggestions.",
			len(issues), errorCount, warningCount, infoCount)
	}

	report := &WikiLintReport{
		KnowledgeBaseID: kbID,
		Issues:          issues,
		HealthScore:     healthScore,
		Stats:           stats,
		Summary:         summary.String(),
	}

	logger.Infof(ctx, "wiki lint: KB %s — health score %d/100, %d issues", kbID, healthScore, len(issues))

	return report, nil
}

// AutoFix attempts to automatically fix fixable issues
func (s *WikiLintService) AutoFix(ctx context.Context, kbID string) (int, error) {
	report, err := s.RunLint(ctx, kbID)
	if err != nil {
		return 0, err
	}

	fixed := 0
	for _, issue := range report.Issues {
		if !issue.AutoFixable {
			continue
		}

		switch issue.Type {
		case LintIssueBrokenLink:
			// Replace [[broken-slug]] or [[broken-slug|display]] with plain text so
			// prose stays intact without rendering a dangling wiki link.
			if issue.TargetSlug == "" {
				continue
			}
			page, err := s.wikiService.GetPageBySlug(ctx, kbID, issue.PageSlug)
			if err != nil {
				continue
			}
			target := issue.TargetSlug
			brokenRe := regexp.MustCompile(`\[\[\s*` + regexp.QuoteMeta(target) + `\s*(?:\|([^\]]*))?\]\]`)
			page.Content = brokenRe.ReplaceAllStringFunc(page.Content, func(m string) string {
				sub := brokenRe.FindStringSubmatch(m)
				if len(sub) >= 2 && strings.TrimSpace(sub[1]) != "" {
					return strings.TrimSpace(sub[1])
				}
				return target
			})
			if err := s.wikiService.UpdateAutoLinkedContent(ctx, page); err == nil {
				fixed++
			}

		case LintIssueEmptyContent:
			// Archive pages with very little content instead of deleting
			page, err := s.wikiService.GetPageBySlug(ctx, kbID, issue.PageSlug)
			if err != nil {
				continue
			}
			// Don't archive the index page.
			if page.PageType == types.WikiPageTypeIndex {
				continue
			}
			page.Status = types.WikiPageStatusArchived
			if _, err := s.wikiService.UpdatePage(ctx, page); err == nil {
				fixed++
			}

		case LintIssueStaleRef:
			// Strip source_refs that point at soft-deleted knowledge. If the
			// page has no other live sources, delete it outright — leaving
			// an orphan summary page is worse than removing it, because the
			// model would still link to it from other pages and the
			// wiki_read_source_doc drill-down would always fail.
			if issue.TargetSlug == "" {
				continue
			}
			page, err := s.wikiService.GetPageBySlug(ctx, kbID, issue.PageSlug)
			if err != nil || page == nil {
				continue
			}
			if page.PageType == types.WikiPageTypeIndex {
				continue
			}
			remaining := removeSourceRef(page.SourceRefs, issue.TargetSlug)
			if len(remaining) == 0 {
				if err := s.wikiService.DeletePage(ctx, kbID, page.Slug); err == nil {
					fixed++
				}
			} else if len(remaining) != len(page.SourceRefs) {
				page.SourceRefs = remaining
				if err := s.wikiService.UpdatePageMeta(ctx, page); err == nil {
					fixed++
				}
			}
		}
	}

	// Rebuild links after fixes and propagate any write/linkify error.
	if fixed > 0 {
		if err := s.wikiService.RebuildLinks(ctx, kbID); err != nil {
			return fixed, fmt.Errorf("rebuild links after wiki auto-fix: %w", err)
		}
	}

	logger.Infof(ctx, "wiki auto-fix: KB %s — fixed %d issues", kbID, fixed)
	return fixed, nil
}

type wikiNumericClaim struct {
	PageSlug  string
	PageTitle string
	Subject   string
	Metric    string
	Value     float64
	RawValue  string
	Unit      string
}

var (
	agronomicMetricPatterns = []struct {
		canonical string
		keywords  []string
	}{
		{"sucrose_content", []string{"蔗糖分", "含糖量", "糖度", "sucrose content", "sucrose", "sugar content"}},
		{"brix", []string{"锤度", "田间锤度", "brix"}},
		{"yield", []string{"亩产", "单产", "公顷产量", "cane yield", "grain yield", "yield"}},
		{"growth_period", []string{"生育期", "全生育期", "成熟期", "growth period", "maturity days"}},
		{"plant_height", []string{"株高", "茎高", "plant height", "stalk height"}},
		{"germination_rate", []string{"出苗率", "发芽率", "萌发率", "germination rate"}},
		{"smut_incidence", []string{"黑穗病发病率", "黑穗病率", "发病率", "smut incidence"}},
	}

	numericValueUnitRe = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*(%|％|吨/亩|t/ha|t/hm2|kg/亩|公斤/亩|天|d|days|cm|厘米|吨)`)
	standardCodeRe     = regexp.MustCompile(`(?i)\b(GB/T|GB|NY/T|NY|LY/T|DB\d{2}/T)\s*([0-9]+(?:\.[0-9]+)?)\s*[-—–]\s*(19[0-9]{2}|20[0-2][0-9])\b`)
)

func extractAgronomicNumericClaims(pageSlug, pageTitle, content string) []wikiNumericClaim {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	cat := taxonomy.DefaultCatalog()
	defaultSubject := detectPrimarySubject(pageTitle, cat)

	sentences := splitSentencesForFold(pageTitle + "。 " + content)
	var claims []wikiNumericClaim

	for _, sent := range sentences {
		lowerSent := strings.ToLower(sent)
		var metricKey string
		var metricIdx int = -1
		for _, mp := range agronomicMetricPatterns {
			for _, kw := range mp.keywords {
				if idx := strings.Index(lowerSent, strings.ToLower(kw)); idx >= 0 {
					metricKey = mp.canonical
					metricIdx = idx
					break
				}
			}
			if metricKey != "" {
				break
			}
		}
		if metricKey == "" {
			continue
		}

		subj := detectPrimarySubject(sent, cat)
		if subj == "" {
			subj = defaultSubject
		}
		if subj == "" {
			continue
		}

		// Search for numeric value + unit starting near the metric keyword.
		tail := sent
		if metricIdx >= 0 && metricIdx < len(sent) {
			tail = sent[metricIdx:]
		}
		matches := numericValueUnitRe.FindStringSubmatch(tail)
		if len(matches) < 3 {
			matches = numericValueUnitRe.FindStringSubmatch(sent)
		}
		if len(matches) < 3 {
			continue
		}
		val, err := strconv.ParseFloat(matches[1], 64)
		if err != nil || val <= 0 {
			continue
		}
		unit := normalizeClaimUnit(matches[2])
		claims = append(claims, wikiNumericClaim{
			PageSlug:  pageSlug,
			PageTitle: pageTitle,
			Subject:   subj,
			Metric:    metricKey,
			Value:     val,
			RawValue:  matches[1] + matches[2],
			Unit:      unit,
		})
	}
	return claims
}

func detectPrimarySubject(text string, cat *taxonomy.Catalog) string {
	if cat != nil {
		entries, _ := cat.MatchText(text)
		for _, e := range entries {
			if e.Category == taxonomy.CategoryCultivar {
				return strings.ToLower(e.Canonical)
			}
		}
		for _, e := range entries {
			if e.Category == taxonomy.CategoryCrop {
				return strings.ToLower(e.Canonical)
			}
		}
	}
	lower := strings.ToLower(text)
	knownSubjects := []struct {
		canon    string
		variants []string
	}{
		{"roc22", []string{"roc22", "roc-22", "新台糖22号", "新台糖22"}},
		{"gt42", []string{"gt42", "gt-42", "桂糖42号", "桂糖42"}},
		{"yt93-159", []string{"yt93-159", "粤糖93-159"}},
		{"sugarcane", []string{"sugarcane", "saccharum", "甘蔗"}},
		{"rice", []string{"rice", "oryza", "水稻"}},
		{"wheat", []string{"wheat", "triticum", "小麦"}},
	}
	for _, ks := range knownSubjects {
		for _, v := range ks.variants {
			if strings.Contains(lower, v) {
				return ks.canon
			}
		}
	}
	return ""
}

func normalizeClaimUnit(raw string) string {
	u := strings.ToLower(strings.TrimSpace(raw))
	switch u {
	case "%", "％":
		return "%"
	case "吨/亩", "吨":
		return "t/mu"
	case "t/ha", "t/hm2":
		return "t/ha"
	case "kg/亩", "公斤/亩":
		return "kg/mu"
	case "天", "d", "days":
		return "days"
	case "cm", "厘米":
		return "cm"
	default:
		return u
	}
}

func detectContradictionIssues(claims []wikiNumericClaim) []WikiLintIssue {
	if len(claims) < 2 {
		return nil
	}
	type key struct {
		subject string
		metric  string
		unit    string
	}
	grouped := make(map[key][]wikiNumericClaim)
	for _, c := range claims {
		k := key{subject: c.Subject, metric: c.Metric, unit: c.Unit}
		grouped[k] = append(grouped[k], c)
	}

	var issues []WikiLintIssue
	seenPairs := make(map[string]struct{})

	for k, list := range grouped {
		if len(list) < 2 {
			continue
		}
		for i := 0; i < len(list); i++ {
			for j := i + 1; j < len(list); j++ {
				a := list[i]
				b := list[j]
				if a.PageSlug == b.PageSlug {
					continue
				}
				minV := math.Min(a.Value, b.Value)
				maxV := math.Max(a.Value, b.Value)
				if minV <= 0 {
					continue
				}
				relDiff := (maxV - minV) / minV
				// Flag contradiction when relative difference exceeds 12% (or >1.5 percentage points for %)
				if relDiff < 0.12 && !(k.unit == "%" && (maxV-minV) >= 1.5) {
					continue
				}
				pairKey := a.PageSlug + "|" + b.PageSlug + "|" + k.subject + "|" + k.metric
				if a.PageSlug > b.PageSlug {
					pairKey = b.PageSlug + "|" + a.PageSlug + "|" + k.subject + "|" + k.metric
				}
				if _, ok := seenPairs[pairKey]; ok {
					continue
				}
				seenPairs[pairKey] = struct{}{}

				issues = append(issues, WikiLintIssue{
					Type:       LintIssueContradiction,
					Severity:   SeverityError,
					PageSlug:   a.PageSlug,
					TargetSlug: b.PageSlug,
					Description: fmt.Sprintf(
						"Conflicting %s value for '%s': page '%s' states %s whereas page '%s' ([[%s]]) states %s",
						k.metric, k.subject, a.PageTitle, a.RawValue, b.PageTitle, b.PageSlug, b.RawValue,
					),
					AutoFixable: false,
				})
			}
		}
	}
	return issues
}

func detectOutdatedStandardIssues(pageSlug, pageTitle, content string) []WikiLintIssue {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	var issues []WikiLintIssue
	seenStd := make(map[string]struct{})

	matches := standardCodeRe.FindAllStringSubmatch(content, -1)
	lowerContent := strings.ToLower(content)
	hasObsoleteMarker := strings.Contains(lowerContent, "废止") ||
		strings.Contains(lowerContent, "旧版") ||
		strings.Contains(lowerContent, "已替代") ||
		strings.Contains(lowerContent, "superseded") ||
		strings.Contains(lowerContent, "obsolete")

	for _, m := range matches {
		if len(m) < 4 {
			continue
		}
		fullStd := strings.TrimSpace(m[0])
		year, err := strconv.Atoi(m[3])
		if err != nil {
			continue
		}
		if year <= 2012 || hasObsoleteMarker {
			if _, exists := seenStd[fullStd]; exists {
				continue
			}
			seenStd[fullStd] = struct{}{}
			issues = append(issues, WikiLintIssue{
				Type:       LintIssueOutdatedStandard,
				Severity:   SeverityWarning,
				PageSlug:   pageSlug,
				TargetSlug: fullStd,
				Description: fmt.Sprintf(
					"Page '%s' cites outdated or superseded standard '%s' (year %d); verify current national/agricultural revision",
					pageTitle, fullStd, year,
				),
				AutoFixable: false,
			})
		}
	}
	return issues
}

// RankBrokenLinkRepairCandidates ranks live wiki slugs by a combined similarity
// score of normalized Levenshtein edit similarity and CJK character/bigram
// overlap so dangling links receive actionable repair suggestions.
func RankBrokenLinkRepairCandidates(
	brokenSlug string,
	liveSlugs []string,
	slugTitles map[string]string,
	maxCandidates int,
) []string {
	broken := strings.TrimSpace(brokenSlug)
	if broken == "" || len(liveSlugs) == 0 {
		return nil
	}
	if maxCandidates <= 0 {
		maxCandidates = 3
	}

	brokenBase := stripSlugPrefix(broken)
	type scoredSlug struct {
		slug  string
		score float64
	}
	var candidates []scoredSlug

	for _, live := range liveSlugs {
		if live == broken {
			continue
		}
		liveBase := stripSlugPrefix(live)
		simSlug := combinedLevenshteinCJKSimilarity(brokenBase, liveBase)
		simFull := combinedLevenshteinCJKSimilarity(broken, live)
		best := math.Max(simSlug, simFull)

		if title, ok := slugTitles[live]; ok && strings.TrimSpace(title) != "" {
			simTitle := combinedLevenshteinCJKSimilarity(brokenBase, title)
			if simTitle > best {
				best = simTitle
			}
		}

		// Boost prefix/substring overlap for common slug truncation/typo patterns.
		if strings.Contains(liveBase, brokenBase) || strings.Contains(brokenBase, liveBase) {
			best = math.Min(1.0, best+0.18)
		}

		if best >= 0.30 {
			candidates = append(candidates, scoredSlug{slug: live, score: best})
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if math.Abs(candidates[i].score-candidates[j].score) > 1e-6 {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].slug < candidates[j].slug
	})

	if len(candidates) > maxCandidates {
		candidates = candidates[:maxCandidates]
	}
	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, c.slug)
	}
	return out
}

func stripSlugPrefix(slug string) string {
	s := strings.ToLower(strings.TrimSpace(slug))
	if idx := strings.LastIndexByte(s, '/'); idx >= 0 && idx+1 < len(s) {
		return s[idx+1:]
	}
	return s
}

func combinedLevenshteinCJKSimilarity(a, b string) float64 {
	na := strings.ToLower(strings.TrimSpace(a))
	nb := strings.ToLower(strings.TrimSpace(b))
	if na == "" || nb == "" {
		return 0
	}
	if na == nb {
		return 1.0
	}
	ra := []rune(na)
	rb := []rune(nb)
	dist := runeLevenshteinDistance(ra, rb)
	maxLen := len(ra)
	if len(rb) > maxLen {
		maxLen = len(rb)
	}
	levSim := 1.0 - float64(dist)/float64(maxLen)

	cjkSim := cjkAndTokenOverlapSimilarity(ra, rb)
	if hasHanRunes(ra) || hasHanRunes(rb) {
		return 0.45*levSim + 0.55*cjkSim
	}
	return 0.65*levSim + 0.35*cjkSim
}

func runeLevenshteinDistance(a, b []rune) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr[0] = i
		for j := 1; j <= lb; j++ {
			cost := 0
			if a[i-1] != b[j-1] {
				cost = 1
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return prev[lb]
}

func hasHanRunes(rs []rune) bool {
	for _, r := range rs {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func cjkAndTokenOverlapSimilarity(a, b []rune) float64 {
	gramsA := buildRuneAndBigramSet(a)
	gramsB := buildRuneAndBigramSet(b)
	if len(gramsA) == 0 || len(gramsB) == 0 {
		return 0
	}
	inter := 0
	for g := range gramsA {
		if _, ok := gramsB[g]; ok {
			inter++
		}
	}
	union := len(gramsA) + len(gramsB) - inter
	if union <= 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func buildRuneAndBigramSet(rs []rune) map[string]struct{} {
	out := make(map[string]struct{}, len(rs)*2)
	filtered := make([]rune, 0, len(rs))
	for _, r := range rs {
		if r == '-' || r == '_' || unicode.IsSpace(r) {
			continue
		}
		filtered = append(filtered, r)
		out[string(r)] = struct{}{}
	}
	for i := 0; i+1 < len(filtered); i++ {
		out[string(filtered[i:i+2])] = struct{}{}
	}
	return out
}

