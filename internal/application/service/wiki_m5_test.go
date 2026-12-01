// SPDX-License-Identifier: MIT
package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

func TestAgronomicWikiTaxonomyAndSHA256FoldCache(t *testing.T) {
	skeleton := AgronomicWikiTaxonomySkeleton("zh-CN")
	if len(skeleton) != 6 {
		t.Fatalf("expected 6 agronomic directory skeleton domains, got %d", len(skeleton))
	}

	pathTrait, ok := ClassifyAgronomicWikiTaxonomyPath("蔗糖分 (Sucrose Content)", "甘蔗茎秆成熟期含糖量性状", "zh-CN")
	if !ok || len(pathTrait) == 0 || pathTrait[0] != "性状与生理生化" {
		t.Fatalf("expected trait classified under 性状与生理生化, got %v (ok=%v)", pathTrait, ok)
	}

	pathDisease, ok := ClassifyAgronomicWikiTaxonomyPath("Sporisorium scitamineum", "甘蔗黑穗病病原真菌", "zh-CN")
	if !ok || len(pathDisease) == 0 || pathDisease[0] != "病虫草害与抗性" {
		t.Fatalf("expected pathogen classified under 病虫草害与抗性, got %v (ok=%v)", pathDisease, ok)
	}

	cache := NewWikiFoldCache()
	md := "# 第一章 甘蔗高糖育种\n\n新台糖22号在广西蔗区表现出优良的高糖与宿根性。其平均蔗糖分达到15.2%。\n\n## 1.1 关键基因调控\n\nScSPS1基因在成熟期显著上调表达。"

	llmCalls := 0
	foldFn := func(heading, body string) (string, string, error) {
		llmCalls++
		return "摘要:" + heading, heading, nil
	}

	res1, err := cache.FoldDocumentWithCache("doc-sugarcane-1", md, foldFn)
	if err != nil {
		t.Fatalf("first FoldDocumentWithCache failed: %v", err)
	}
	if res1.CacheHit {
		t.Fatalf("expected first fold to be a cache miss")
	}
	if llmCalls != 2 || len(res1.Sections) != 2 {
		t.Fatalf("expected 2 sections folded and 2 foldFn calls, got calls=%d sections=%d", llmCalls, len(res1.Sections))
	}

	// Second call with identical content must hit SHA-256 cache without calling foldFn.
	res2, err := cache.FoldDocumentWithCache("doc-sugarcane-1", md, foldFn)
	if err != nil {
		t.Fatalf("second FoldDocumentWithCache failed: %v", err)
	}
	if !res2.CacheHit {
		t.Fatalf("expected second fold with identical SHA-256 to be a cache hit")
	}
	if llmCalls != 2 {
		t.Fatalf("expected 0 additional foldFn calls on SHA-256 cache hit, got total=%d", llmCalls)
	}
}

type lintMockWikiPageService struct {
	interfaces.WikiPageService
	pages []*types.WikiPage
}

func (m *lintMockWikiPageService) GetStats(context.Context, string) (*types.WikiStats, error) {
	return &types.WikiStats{TotalPages: int64(len(m.pages)), TotalLinks: 3}, nil
}

func (m *lintMockWikiPageService) ListAllSlugs(context.Context, string) ([]string, error) {
	out := make([]string, 0, len(m.pages))
	for _, p := range m.pages {
		out = append(out, p.Slug)
	}
	return out, nil
}

func (m *lintMockWikiPageService) ListPagesCursor(_ context.Context, _ string, cursor string, _ int) ([]*types.WikiPage, string, error) {
	if cursor != "" {
		return nil, "", nil
	}
	return m.pages, "", nil
}

type lintMockKBService struct {
	interfaces.KnowledgeBaseService
}

func (lintMockKBService) GetKnowledgeBaseByIDOnly(_ context.Context, kbID string) (*types.KnowledgeBase, error) {
	return &types.KnowledgeBase{
		ID:               kbID,
		Type:             types.KnowledgeBaseTypeWiki,
		IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
	}, nil
}

func TestWikiLintService_ContradictionOutdatedStandardAndBrokenLinkCandidates(t *testing.T) {
	pages := []*types.WikiPage{
		{
			ID:       "p1",
			Slug:     "entity/roc22-sugarcane",
			Title:    "新台糖22号（ROC22）",
			PageType: types.WikiPageTypeEntity,
			Content:  "新台糖22号（ROC22）是广西主栽品种，成熟期平均蔗糖分达到 14.8%，平均亩产 6.2 吨/亩。参照旧版农业标准 NY/T 1782-2009 执行。参见 [[entity/scsps1-gene]] 与断链 [[entity/guitang-42-cultiv]]。",
			InLinks:  types.StringArray{"concept/sugarcane-breeding"},
			OutLinks: types.StringArray{"entity/scsps1-gene", "entity/guitang-42-cultiv"},
		},
		{
			ID:       "p2",
			Slug:     "concept/sugarcane-breeding",
			Title:    "甘蔗高糖育种",
			PageType: types.WikiPageTypeConcept,
			Content:  "在区域试验中，新台糖22号（ROC22）成熟期平均蔗糖分达到 19.6%，平均亩产 9.8 吨/亩，显著高于对照品种 [[entity/roc22-sugarcane]]。",
			InLinks:  types.StringArray{"entity/roc22-sugarcane"},
			OutLinks: types.StringArray{"entity/roc22-sugarcane"},
		},
		{
			ID:       "p3",
			Slug:     "entity/guitang-42-cultivar",
			Title:    "桂糖42号",
			PageType: types.WikiPageTypeEntity,
			Content:  "桂糖42号由广西甘蔗研究所选育，具有早熟高糖特性，参见 [[entity/roc22-sugarcane]]。",
			InLinks:  types.StringArray{"entity/roc22-sugarcane"},
			OutLinks: types.StringArray{"entity/roc22-sugarcane"},
		},
		{
			ID:       "p4",
			Slug:     "entity/scsps1-gene",
			Title:    "ScSPS1基因",
			PageType: types.WikiPageTypeEntity,
			Content:  "ScSPS1基因编码蔗糖磷酸合成酶，参与甘蔗茎秆蔗糖积累调控 [[entity/roc22-sugarcane]]。",
			InLinks:  types.StringArray{"entity/roc22-sugarcane"},
			OutLinks: types.StringArray{"entity/roc22-sugarcane"},
		},
	}

	lintSvc := NewWikiLintService(&lintMockWikiPageService{pages: pages}, lintMockKBService{}, nil)
	report, err := lintSvc.RunLint(context.Background(), "kb-agronomy")
	if err != nil {
		t.Fatalf("RunLint failed: %v", err)
	}

	var foundContradiction, foundOutdatedStd, foundBrokenWithCandidate bool
	for _, iss := range report.Issues {
		switch iss.Type {
		case LintIssueContradiction:
			foundContradiction = true
		case LintIssueOutdatedStandard:
			if strings.Contains(iss.TargetSlug, "NY/T 1782-2009") {
				foundOutdatedStd = true
			}
		case LintIssueBrokenLink:
			if iss.TargetSlug == "entity/guitang-42-cultiv" {
				for _, cand := range iss.RepairCandidates {
					if cand == "entity/guitang-42-cultivar" {
						foundBrokenWithCandidate = true
					}
				}
			}
		}
	}

	if !foundContradiction {
		t.Fatalf("expected LintIssueContradiction for conflicting ROC22 sucrose/yield claims, got issues: %+v", report.Issues)
	}
	if !foundOutdatedStd {
		t.Fatalf("expected LintIssueOutdatedStandard for NY/T 1782-2009, got issues: %+v", report.Issues)
	}
	if !foundBrokenWithCandidate {
		t.Fatalf("expected LintIssueBrokenLink to include Levenshtein/CJK repair candidate 'entity/guitang-42-cultivar', got issues: %+v", report.Issues)
	}
}

func TestPatchLinkify_NonDestructiveZeroByteCorruption(t *testing.T) {
	original := "# 甘蔗抗病育种笔记\n\n" +
		"在广西蔗区，新台糖22号表现出较高糖分，但需注意甘蔗黑穗病菌侵染风险。\n" +
		"公式区：$$Y_{sucrose} = \\alpha \\cdot \\text{新台糖22号} + \\beta$$ 与行内 `$甘蔗黑穗病菌$` 不可被破坏。\n" +
		"代码块：\n```python\nprint(\"新台糖22号 甘蔗黑穗病菌\")\n```\n" +
		"已有链接 [[entity/existing|水肥一体化]] 及精确数值 15.68% 保持原样。\n"

	specs := []WikiLinkPatchSpec{
		{Term: "新台糖22号", TargetSlug: "entity/roc22"},
		{Term: "甘蔗黑穗病菌", TargetSlug: "entity/sporisorium-scitamineum"},
	}

	patched, edits := PatchLinkify(original, specs, "concept/sugarcane-note")
	if len(edits) != 2 {
		t.Fatalf("expected 2 patch edits, got %d: %+v", len(edits), edits)
	}
	if err := VerifyPatchLinkifyZeroByteCorruption(original, patched, edits); err != nil {
		t.Fatalf("VerifyPatchLinkifyZeroByteCorruption failed: %v", err)
	}
	if !strings.Contains(patched, "[[entity/roc22|新台糖22号]]") {
		t.Fatalf("expected patched content to contain [[entity/roc22|新台糖22号]], got:\n%s", patched)
	}
	if !strings.Contains(patched, "[[entity/sporisorium-scitamineum|甘蔗黑穗病菌]]") {
		t.Fatalf("expected patched content to contain [[entity/sporisorium-scitamineum|甘蔗黑穗病菌]], got:\n%s", patched)
	}
	// Verify LaTeX and code blocks were untouched
	if !strings.Contains(patched, "$$Y_{sucrose} = \\alpha \\cdot \\text{新台糖22号} + \\beta$$") {
		t.Fatalf("LaTeX display math was corrupted:\n%s", patched)
	}
	if !strings.Contains(patched, "`$甘蔗黑穗病菌$`") {
		t.Fatalf("inline code/LaTeX was corrupted:\n%s", patched)
	}
}

func TestRebuildLinks_WiresPatchLinkifyWithoutCorruptingBody(t *testing.T) {
	ctx, _, repo, svc := newRebuildLinksWiki(t)
	kbID := rebuildLinksTestKBID

	requireErr := func(err error) {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	requireErr(repo.Create(ctx, &types.WikiPage{
		ID:              "page-roc22",
		TenantID:        1,
		KnowledgeBaseID: kbID,
		Slug:            "entity/roc22",
		Title:           "新台糖22号",
		Aliases:         types.StringArray{"ROC22"},
		PageType:        types.WikiPageTypeEntity,
		Status:          types.WikiPageStatusPublished,
		Version:         1,
		Content:         "高糖主栽甘蔗品种。",
	}))
	noteOrig := "田间记录：新台糖22号高产稳产，公式 $$E = \\text{新台糖22号}$$ 保持无损。"
	requireErr(repo.Create(ctx, &types.WikiPage{
		ID:              "page-note",
		TenantID:        1,
		KnowledgeBaseID: kbID,
		Slug:            "concept/field-note",
		Title:           "田间栽培记录",
		PageType:        types.WikiPageTypeConcept,
		Status:          types.WikiPageStatusPublished,
		Version:         1,
		Content:         noteOrig,
	}))

	requireErr(svc.RebuildLinks(ctx, kbID))

	updatedNote, err := repo.GetBySlug(ctx, kbID, "concept/field-note")
	requireErr(err)
	if !strings.Contains(updatedNote.Content, "[[entity/roc22|新台糖22号]]") {
		t.Fatalf("expected RebuildLinks to inject [[entity/roc22|新台糖22号]], got: %q", updatedNote.Content)
	}
	if !strings.Contains(updatedNote.Content, "$$E = \\text{新台糖22号}$$") {
		t.Fatalf("expected RebuildLinks to preserve LaTeX span untouched, got: %q", updatedNote.Content)
	}
	if updatedNote.Version != 1 {
		t.Fatalf("expected RebuildLinks not to bump user revision version, got %d", updatedNote.Version)
	}

	rocPage, err := repo.GetBySlug(ctx, kbID, "entity/roc22")
	requireErr(err)
	foundBacklink := false
	for _, inSlug := range rocPage.InLinks {
		if inSlug == "concept/field-note" {
			foundBacklink = true
		}
	}
	if !foundBacklink {
		t.Fatalf("expected entity/roc22 InLinks to include concept/field-note, got: %v", rocPage.InLinks)
	}
}

func TestWikiIngest_FoldDocumentForIngestUsesSHA256CacheAndCompressesLongDocs(t *testing.T) {
	svc := &wikiIngestService{foldCache: NewWikiFoldCache()}
	doc := "# 第一章 品种选育\n\n新台糖22号具有优良宿根性与高蔗糖分表现。\n\n# 第二章 水肥管理\n\n滴灌分次施氮可显著降低氮素淋失并提高单产。"

	res1, out1 := svc.foldDocumentForIngest("kn-fold-1", doc, 4096)
	if res1 == nil || res1.CacheHit {
		t.Fatalf("expected initial fold to be cache miss, got %+v", res1)
	}
	if out1 != doc {
		t.Fatalf("expected within-budget document preserved verbatim")
	}

	res2, _ := svc.foldDocumentForIngest("kn-fold-1", doc, 4096)
	if res2 == nil || !res2.CacheHit || res2.ContentSHA256 != res1.ContentSHA256 {
		t.Fatalf("expected second fold on identical SHA-256 to hit cache, got %+v", res2)
	}

	longDoc := "# 第一章 品种选育\n\n" + strings.Repeat("新台糖22号在旱坡地表现稳产高糖。", 40) +
		"\n\n# 第二章 病害防控\n\n" + strings.Repeat("甘蔗黑穗病菌需采用健康种苗结合温汤浸种防控。", 40)
	_, compressed := svc.foldDocumentForIngest("kn-fold-long", longDoc, 300)
	if len([]rune(compressed)) > 300 {
		t.Fatalf("expected compressed output <= 300 runes, got %d", len([]rune(compressed)))
	}
	if !strings.Contains(compressed, "第一章") || !strings.Contains(compressed, "第二章") {
		t.Fatalf("expected multi-level folding to preserve both chapter headings within budget, got:\n%s", compressed)
	}
}

func TestPromoteQAVerificationGateAndPatchLinkifyHeadingHTMLIndentedCodeMasking(t *testing.T) {
	// 1. PromoteQAToWikiPage must reject unverified, unsupported, abstained, and empty status turns.
	rejectedCases := []WikiPromoteQARequest{
		{KnowledgeBaseID: "kb1", Title: "T", Answer: "A", Verified: false, VerificationStatus: ""},
		{KnowledgeBaseID: "kb1", Title: "T", Answer: "A", Verified: false, VerificationStatus: "supported"},
		{KnowledgeBaseID: "kb1", Title: "T", Answer: "A", Verified: true, VerificationStatus: "unsupported"},
		{KnowledgeBaseID: "kb1", Title: "T", Answer: "A", Verified: true, VerificationStatus: ""},
		{KnowledgeBaseID: "kb1", Title: "T", Answer: "A", Verified: true, Abstained: true, VerificationStatus: "supported"},
	}
	for i, tc := range rejectedCases {
		cp := tc
		if _, err := PromoteQAToWikiPage(context.Background(), nil, 1, &cp); err == nil {
			t.Fatalf("expected PromoteQAToWikiPage case #%d (%+v) to be rejected", i, tc)
		}
	}

	// 2. PatchLinkify must mask ATX headings (# ...), HTML tags/anchors, and 4-space indented code blocks.
	md := "# 新台糖22号高糖栽培总览\n\n" +
		"    code_var = \"新台糖22号\"\n\n" +
		"<img src=\"/fig.png\" alt=\"新台糖22号\"/> 与 <a href=\"/x\">新台糖22号</a> 保持不变。\n\n" +
		"正文中首次出现的新台糖22号应被安全注入链接。\n"
	specs := []WikiLinkPatchSpec{{Term: "新台糖22号", TargetSlug: "entity/roc22"}}
	patched, edits := PatchLinkify(md, specs, "concept/overview")
	if len(edits) != 1 {
		t.Fatalf("expected exactly 1 prose edit (skipping heading, indented code, HTML), got %d: %+v\npatched:\n%s", len(edits), edits, patched)
	}
	if !strings.HasPrefix(patched, "# 新台糖22号高糖栽培总览\n") {
		t.Fatalf("ATX heading was corrupted by PatchLinkify:\n%s", patched)
	}
	if !strings.Contains(patched, "    code_var = \"新台糖22号\"") {
		t.Fatalf("indented code block was corrupted by PatchLinkify:\n%s", patched)
	}
	if !strings.Contains(patched, `alt="新台糖22号"`) || !strings.Contains(patched, `<a href="/x">新台糖22号</a>`) {
		t.Fatalf("HTML attribute/anchor was corrupted by PatchLinkify:\n%s", patched)
	}
	if !strings.Contains(patched, "正文中首次出现的[[entity/roc22|新台糖22号]]应被安全注入链接。") {
		t.Fatalf("expected prose occurrence to be linkified:\n%s", patched)
	}
}
