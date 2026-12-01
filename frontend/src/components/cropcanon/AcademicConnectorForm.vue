<template>
  <div class="cc-academic-form cc-enter">
    <div class="cc-academic-banner">
      <div class="cc-academic-banner__title">
        仅限合规开放学术源 · 自动执行 DOI→arXiv→PMID 去重、SSRF 校验与假 PDF 拦截
      </div>
      <div class="cc-academic-banner__pills">
        <span class="cc-status-pill cc-status-pill--oa" title="开放获取许可明确且通过 PDF 文件头与标题一致性校验">
          开放获取全文入库
        </span>
        <span class="cc-status-pill cc-status-pill--inst" title="受机构订阅保护或 OA 下载受阻时自动降级保留题录与摘要，不中断批次">
          需机构订阅自动存摘要
        </span>
        <span class="cc-status-pill cc-status-pill--verify" title="自动校验 %PDF- 魔数、Flate 流与文献标题匹配度，拦截 HTML 登录页伪装">
          真 PDF 完整性核验
        </span>
      </div>
    </div>

    <div class="cc-academic-field">
      <div class="cc-academic-field__head">
        <label class="cc-academic-label">开放学术白名单平台（多选）</label>
        <span class="cc-academic-hint cc-tabular">已启用 {{ localConfig.platforms.length }} / {{ ACADEMIC_OPEN_PLATFORMS.length }}</span>
      </div>
      <div class="cc-platform-grid" role="group" aria-label="开放学术白名单平台">
        <button
          v-for="platform in ACADEMIC_OPEN_PLATFORMS"
          :key="platform.id"
          type="button"
          class="cc-platform-pill cc-pressable"
          :class="{ 'is-active': localConfig.platforms.includes(platform.id) }"
          :aria-pressed="localConfig.platforms.includes(platform.id)"
          @click="togglePlatform(platform.id)"
        >
          <span class="cc-platform-pill__name">{{ platform.label }}</span>
          <span class="cc-platform-pill__desc">{{ platform.descZh }}</span>
        </button>
      </div>
    </div>

    <div class="cc-academic-field">
      <label class="cc-academic-label">学术检索式（农学主题 / 品种 / 基因 / 病害词）</label>
      <t-input
        :value="localConfig.query"
        placeholder="例如：Saccharum officinarum ratoon stunting disease 或 Oryza sativa blast resistance"
        clearable
        @change="(val: string) => updateField('query', String(val || ''))"
      />
      <p class="cc-academic-desc">支持英文学名、品种代号、基因座与布尔检索词；若已配置下方期刊官方 RSS，本项可留空。</p>
    </div>

    <div class="cc-academic-row">
      <div class="cc-academic-field">
        <label class="cc-academic-label">Unpaywall 开放全文邮箱（选填）</label>
        <t-input
          :value="localConfig.unpaywall_email || ''"
          placeholder="research-team@institute.edu.cn"
          clearable
          @change="(val: string) => updateField('unpaywall_email', String(val || '').trim())"
        />
        <p class="cc-academic-desc">填写科研机构联系邮箱后，系统自动对含 DOI 的文献补充查询 Unpaywall 合规 OA 全文链接。</p>
      </div>

      <div class="cc-academic-field cc-academic-field--narrow">
        <label class="cc-academic-label">单平台同步上限</label>
        <t-input-number
          :value="localConfig.max_results"
          :min="1"
          :max="100"
          theme="normal"
          class="cc-tabular"
          @change="(val: number | string) => updateMaxResults(val)"
        />
        <p class="cc-academic-desc">范围 1–100 篇/轮</p>
      </div>
    </div>

    <div class="cc-academic-switch-row">
      <div class="cc-academic-switch-copy">
        <span class="cc-academic-label">自动拉取并核验开放获取（OA）PDF 全文</span>
        <span class="cc-academic-desc">单篇上限 32 MiB；若遇付费墙 HTML 拦截页自动标记为「需机构订阅」并保留题录摘要。</span>
      </div>
      <t-switch
        :value="localConfig.download_oa_pdf"
        @change="(val: boolean) => updateField('download_oa_pdf', Boolean(val))"
      />
    </div>

    <div class="cc-academic-field">
      <label class="cc-academic-label">合规期刊官方 RSS 订阅链接（每行一条 HTTPS 地址）</label>
      <t-textarea
        :value="rssUrlsText"
        placeholder="https://www.mdpi.com/rss/journal/agronomy&#10;https://bmcplantbiol.biomedcentral.com/articles/most-recent/rss.xml"
        :autosize="{ minRows: 3, maxRows: 6 }"
        spellcheck="false"
        @change="(val: string) => updateRssUrls(String(val || ''))"
      />
      <p class="cc-academic-desc">所有订阅地址在测试连接与增量拉取阶段均执行严格 SSRF 内网地址阻断校验。</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { ACADEMIC_OPEN_PLATFORMS, type AcademicConnectorConfig } from '@/api/cropcanon'
import { normalizeAcademicSettings } from '@/views/knowledge/components/cropcanonKnowledgeHelpers'

const props = defineProps<{
  modelValue?: Record<string, any>
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', next: AcademicConnectorConfig): void
}>()

const localConfig = computed(() => normalizeAcademicSettings(props.modelValue))

const rssUrlsText = computed(() => (localConfig.value.rss_feed_urls || []).join('\n'))

function emitPatch(patch: Partial<AcademicConnectorConfig>) {
  const merged = normalizeAcademicSettings({
    ...(props.modelValue || {}),
    ...localConfig.value,
    ...patch,
  })
  emit('update:modelValue', merged)
}

function togglePlatform(platformId: string) {
  const current = [...localConfig.value.platforms]
  const idx = current.indexOf(platformId)
  if (idx >= 0) {
    if (current.length <= 1) return
    current.splice(idx, 1)
  } else {
    current.push(platformId)
  }
  emitPatch({ platforms: current })
}

function updateField<K extends keyof AcademicConnectorConfig>(key: K, value: AcademicConnectorConfig[K]) {
  emitPatch({ [key]: value } as Partial<AcademicConnectorConfig>)
}

function updateMaxResults(raw: number | string) {
  const num = Number(raw)
  const clamped = Number.isFinite(num) && num > 0 ? Math.min(100, Math.max(1, Math.round(num))) : 25
  emitPatch({ max_results: clamped })
}

function updateRssUrls(text: string) {
  const urls = text
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
  const nextPlatforms = [...localConfig.value.platforms]
  if (urls.length > 0 && !nextPlatforms.includes('journal_rss')) {
    nextPlatforms.push('journal_rss')
  }
  emitPatch({ rss_feed_urls: urls, platforms: nextPlatforms })
}
</script>

<style lang="less" scoped>
.cc-academic-form {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
}

.cc-academic-banner {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
  padding: var(--app-space-3) var(--app-space-4);
  border-radius: var(--cc-radius-card);
  background: var(--cc-sage-well);
  border: 1px solid var(--cc-hairline-strong);
}

.cc-academic-banner__title {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--cc-sage-ink);
  line-height: 1.5;
}

.cc-academic-banner__pills {
  display: flex;
  flex-wrap: wrap;
  gap: var(--app-space-2);
}

.cc-status-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 9px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  line-height: 1.45;
}

.cc-status-pill--oa {
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
}

.cc-status-pill--inst {
  background: var(--cc-ochre-pill);
  color: var(--cc-ochre-ink);
}

.cc-status-pill--verify {
  background: var(--cc-card-bg);
  color: var(--td-brand-color);
  border: 1px solid var(--cc-hairline-strong);
}

.cc-academic-field {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-1);
  flex: 1;
  min-width: 0;
}

.cc-academic-field--narrow {
  flex: 0 0 156px;
}

.cc-academic-field__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
}

.cc-academic-label {
  font-size: var(--app-text-md);
  font-weight: 600;
  color: var(--cc-ink-1);
  line-height: 1.45;
}

.cc-academic-hint {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-3);
}

.cc-academic-desc {
  margin: 0;
  font-size: var(--app-text-xs);
  line-height: 1.55;
  color: var(--cc-ink-3);
}

.cc-platform-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(172px, 1fr));
  gap: var(--app-space-2);
  margin-top: var(--app-space-1);
}

.cc-platform-pill {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 2px;
  padding: var(--app-space-2) var(--app-space-3);
  border-radius: var(--app-radius-md);
  border: 1px solid var(--cc-hairline-strong);
  background: var(--cc-card-bg);
  color: var(--cc-ink-1);
  text-align: left;
  font-family: var(--app-font-family);
  cursor: pointer;
}

.cc-platform-pill.is-active {
  background: var(--cc-sage-well);
  border-color: var(--td-brand-color);
  box-shadow: var(--cc-shadow-pill);
}

.cc-platform-pill:focus-visible {
  outline: 2px solid var(--td-brand-color);
  outline-offset: 2px;
}

.cc-platform-pill__name {
  font-size: var(--app-text-md);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-platform-pill.is-active .cc-platform-pill__name {
  color: var(--td-brand-color);
}

.cc-platform-pill__desc {
  font-size: var(--app-text-2xs);
  line-height: 1.4;
  color: var(--cc-ink-2);
}

.cc-academic-row {
  display: flex;
  flex-wrap: wrap;
  gap: var(--app-space-3);
}

.cc-academic-switch-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-4);
  padding: var(--app-space-3) var(--app-space-4);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
}

.cc-academic-switch-copy {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

@media (hover: hover) and (pointer: fine) {
  .cc-platform-pill:hover:not(.is-active) {
    border-color: var(--td-brand-color);
    transform: translateY(-1px);
  }
}

@media (prefers-reduced-motion: reduce) {
  .cc-platform-pill {
    transition: none;
  }
}
</style>
