<template>
  <div class="cc-distill-studio cc-enter">
    <!-- 左栏：精装农学专著典藏卡 + 蒸馏任务配置 -->
    <aside class="cc-distill-left">
      <div class="cc-monograph-card cc-lift">
        <div class="cc-monograph-card__cover">
          <img
            :src="monographCover"
            alt="农学专著植物标本精装封面"
            class="cc-monograph-card__img"
          />
          <span class="cc-monograph-card__spine" aria-hidden="true" />
        </div>
        <div class="cc-monograph-card__info">
          <span class="cc-monograph-card__eyebrow">滚动记忆蒸馏典藏</span>
          <h2 class="cc-monograph-card__title cc-serif-title">
            {{ form.bookTitle.trim() || '现代甘蔗遗传育种与高产栽培学' }}
          </h2>
          <p class="cc-monograph-card__meta">
            <span>{{ formatCropLabelZh(form.cropDomain) }}</span>
            <span>·</span>
            <span class="cc-tabular">已切分 {{ splitPages.length }} 页</span>
          </p>
          <div class="cc-monograph-card__specs">
            <span class="cc-spec-chip">前页尾窗 600 字</span>
            <span class="cc-spec-chip">近 5 页提要滑窗</span>
            <span class="cc-spec-chip">每 20 页认知折叠</span>
          </div>
        </div>
      </div>

      <section class="cc-distill-form-card">
        <div class="cc-distill-form-card__head">
          <h3 class="cc-distill-form-card__title">专著参数与分页正文</h3>
          <button
            type="button"
            class="cc-sample-btn cc-pressable"
            :disabled="running || querying"
            @click="loadSampleMonograph"
          >
            载入甘蔗专著示例
          </button>
        </div>

        <div class="cc-form-grid">
          <div class="cc-form-item">
            <label class="cc-form-item__label" for="cc-book-id">专著标识</label>
            <t-input
              id="cc-book-id"
              v-model="form.bookId"
              placeholder="例如：sugarcane-monograph-01"
              :disabled="running"
            />
          </div>

          <div class="cc-form-item">
            <label class="cc-form-item__label" for="cc-book-crop">所属作物学域</label>
            <t-select id="cc-book-crop" v-model="form.cropDomain" :disabled="running">
              <t-option
                v-for="crop in CROP_DOMAIN_OPTIONS"
                :key="crop.slug"
                :value="crop.slug"
                :label="`${crop.labelZh} (${crop.scientificName})`"
              />
            </t-select>
          </div>
        </div>

        <div class="cc-form-item">
          <label class="cc-form-item__label" for="cc-book-title">专著全称</label>
          <t-input
            id="cc-book-title"
            v-model="form.bookTitle"
            placeholder="例如：现代甘蔗遗传育种与高产栽培学"
            :disabled="running"
          />
        </div>

        <div class="cc-form-grid">
          <div class="cc-form-item">
            <label class="cc-form-item__label" for="cc-stop-page">
              断点测试停止页（可选）
            </label>
            <t-input
              id="cc-stop-page"
              v-model="form.stopAfterPageText"
              type="number"
              placeholder="0 表示完整跑完"
              :disabled="running"
            />
            <span class="cc-form-item__hint">设正整数可在该页落盘检查点后暂停</span>
          </div>

          <div class="cc-form-item cc-form-item--switch">
            <div class="cc-switch-row">
              <span class="cc-form-item__label">重置已有检查点</span>
              <t-switch v-model="form.reset" :disabled="running" />
            </div>
            <span class="cc-form-item__hint">正文修订后需开启以重算 SHA-256 指纹</span>
          </div>
        </div>

        <div class="cc-form-item">
          <div class="cc-switch-row">
            <label class="cc-form-item__label" for="cc-book-pages">
              分页正文（支持换页符、=== PAGE === 或段落自动切分）
            </label>
            <div>
              <input
                ref="bookFileInputRef"
                type="file"
                accept=".txt,.md"
                class="cc-hidden-file"
                @change="handleMonographFile"
              />
              <t-button
                size="small"
                variant="outline"
                :disabled="running"
                @click="triggerBookFile"
              >
                导入 .txt / .md 专著稿
              </t-button>
            </div>
          </div>

          <t-textarea
            id="cc-book-pages"
            v-model="form.rawPagesText"
            :autosize="{ minRows: 7, maxRows: 13 }"
            placeholder="粘贴专著章节正文，使用 === PAGE 1 === 显式分页，或按自然段落自动聚合分页..."
            :disabled="running"
          />

          <div class="cc-distill-budget cc-tabular">
            <span :class="{ 'is-error': !payloadPreview.ok && Boolean(form.rawPagesText.trim()) }">
              {{
                payloadPreview.ok
                  ? `就绪：共 ${splitPages.length} 页 · 请求体积 ${formatByteSize(payloadPreview.byteLength)} / 32.00 MiB`
                  : form.rawPagesText.trim()
                    ? payloadPreview.error
                    : '检查点由服务端按租户安全目录原子托管'
              }}
            </span>
          </div>
        </div>

        <div v-if="noticeBanner" class="cc-notice-callout" :class="`is-${noticeBanner.tone}`">
          {{ noticeBanner.text }}
        </div>

        <div class="cc-distill-actions">
          <t-button
            theme="primary"
            :loading="running"
            :disabled="querying"
            @click="handleRunDistill"
          >
            启动 / 断点续跑蒸馏
          </t-button>
          <t-button
            variant="outline"
            :loading="querying"
            :disabled="running || !form.bookId.trim()"
            @click="handleQueryStatus"
          >
            查询检查点状态
          </t-button>
        </div>
      </section>
    </aside>

    <!-- 右栏：SHA-256 检查点状态与滚动记忆认知视图 -->
    <section class="cc-distill-right">
      <div v-if="!hasAnyState" class="cc-distill-empty">
        <div class="cc-distill-empty__badge">SHA-256 原子断点续跑</div>
        <h3 class="cc-distill-empty__title cc-serif-title">长专著跨章节滚动认知记忆工作台</h3>
        <p class="cc-distill-empty__desc">
          针对数百页农学专著，系统逐页保留前页 600 字尾窗、近 5 页提要与近 8 条农学事实笔记，每满 20 页折叠更新全局认知摘要，并在每页完成后原子写入租户隔离检查点。
        </p>
        <div class="cc-distill-empty__steps">
          <span>1. 载入或上传分页专著文本</span>
          <span>2. 启动蒸馏或按页上限验证断点</span>
          <span>3. 审阅章节大纲并复制专题 Wiki 草稿</span>
        </div>
      </div>

      <template v-else>
        <!-- 检查点进度与指纹仪表板 -->
        <div class="cc-checkpoint-card">
          <div class="cc-checkpoint-card__top">
            <div>
              <span class="cc-checkpoint-card__eyebrow">
                {{ distillResult ? '本次蒸馏已完成同步' : '已读取持久化检查点' }}
              </span>
              <h3 class="cc-checkpoint-card__book cc-serif-title">{{ displayBookTitle }}</h3>
            </div>
            <button
              v-if="displaySha256"
              type="button"
              class="cc-sha-pill cc-pressable cc-tabular"
              :title="`点击复制完整 SHA-256：${displaySha256}`"
              @click="copyText(displaySha256, '已复制 SHA-256 内容指纹')"
            >
              <span class="cc-sha-pill__tag">SHA-256</span>
              <span class="cc-sha-pill__hash">{{ shortHash(displaySha256) }}</span>
            </button>
          </div>

          <!-- 进度条 -->
          <div class="cc-progress-block">
            <div class="cc-progress-block__meta cc-tabular">
              <span>已完成页数 {{ completedPages }} / {{ totalPagesCount }} 页</span>
              <strong>{{ progressPercentText }}</strong>
            </div>
            <div class="cc-progress-track" role="progressbar" :aria-valuenow="progressPercentNum" aria-valuemin="0" aria-valuemax="100">
              <div class="cc-progress-track__fill" :style="{ transform: `scaleX(${progressPercentNum / 100})` }" />
            </div>
          </div>

          <!-- 核心调用计数器（严守 ≤ 3 核心指标组） -->
          <div class="cc-telemetry-grid cc-tabular">
            <div class="cc-telemetry-cell">
              <span class="cc-telemetry-cell__label">页级提炼调用</span>
              <strong class="cc-telemetry-cell__val">{{ pageLlmCalls }} 次</strong>
            </div>
            <div class="cc-telemetry-cell">
              <span class="cc-telemetry-cell__label">认知压缩折叠</span>
              <strong class="cc-telemetry-cell__val">{{ compressionLlmCalls }} 次</strong>
            </div>
            <div class="cc-telemetry-cell">
              <span class="cc-telemetry-cell__label">断点状态</span>
              <strong class="cc-telemetry-cell__val">{{ resumeStatusText }}</strong>
            </div>
          </div>
        </div>

        <!-- 宋体滚动认知摘要卡 -->
        <article class="cc-understanding-card">
          <header class="cc-understanding-card__head">
            <div>
              <span class="cc-understanding-card__eyebrow">全局滚动记忆</span>
              <h4 class="cc-understanding-card__title cc-serif-title">滚动认知摘要</h4>
            </div>
            <div class="cc-understanding-card__badges cc-tabular">
              <span v-if="understanding.throughPage" class="cc-mini-pill">
                归纳至第 {{ understanding.throughPage }} 页
              </span>
              <span v-if="understanding.compressionCount !== null" class="cc-mini-pill">
                折叠 {{ understanding.compressionCount }} 轮
              </span>
            </div>
          </header>
          <p class="cc-understanding-card__body">
            {{
              understanding.text ||
                '当前页数尚未触发首轮 20 页全局压缩折叠，或专著已完成逐页事实提取。继续推进页数后将在此生成跨章节综合农学认知摘要。'
            }}
          </p>
        </article>

        <!-- 可折叠章节大纲 -->
        <section v-if="chapterOutlines.length" class="cc-outline-card">
          <header class="cc-section-head">
            <h4 class="cc-section-head__title">章节结构大纲</h4>
            <span class="cc-section-head__count cc-tabular">共 {{ chapterOutlines.length }} 章</span>
          </header>

          <div class="cc-outline-list">
            <div
              v-for="ch in chapterOutlines"
              :key="`${ch.index}-${ch.title}`"
              class="cc-outline-item"
            >
              <button
                type="button"
                class="cc-outline-item__trigger cc-pressable"
                :aria-expanded="expandedChapters.has(ch.index)"
                @click="toggleChapter(ch.index)"
              >
                <span class="cc-outline-item__name">{{ ch.title }}</span>
                <span class="cc-outline-item__pages cc-tabular">
                  {{ ch.startPage ? `P.${ch.startPage}${ch.endPage ? `–${ch.endPage}` : ''}` : '' }}
                </span>
              </button>
              <div v-if="expandedChapters.has(ch.index)" class="cc-outline-item__detail">
                <p v-if="ch.summary" class="cc-outline-item__summary">{{ ch.summary }}</p>
                <ul v-if="ch.keyNotes.length" class="cc-outline-item__notes">
                  <li v-for="(note, nIdx) in ch.keyNotes" :key="nIdx">{{ note }}</li>
                </ul>
              </div>
            </div>
          </div>
        </section>

        <!-- 专题 Wiki 草稿预览与一键复制 Markdown -->
        <section v-if="wikiDrafts.length" class="cc-wiki-draft-card">
          <header class="cc-section-head">
            <div>
              <h4 class="cc-section-head__title">专题 Wiki 草稿预览</h4>
              <span v-if="activeDraft?.pageRange" class="cc-section-head__sub cc-tabular">
                页码锚点 {{ activeDraft.pageRange }}
              </span>
            </div>
            <t-button
              size="small"
              variant="outline"
              @click="activeDraft && copyText(activeDraft.markdown, '已复制专题 Wiki 草稿 Markdown')"
            >
              复制 Markdown
            </t-button>
          </header>

          <div v-if="wikiDrafts.length > 1" class="cc-draft-tabs" role="tablist">
            <button
              v-for="(draft, dIdx) in wikiDrafts"
              :key="draft.slug"
              type="button"
              role="tab"
              :aria-selected="selectedDraftIndex === dIdx"
              class="cc-draft-tabs__btn cc-pressable"
              :class="{ 'is-active': selectedDraftIndex === dIdx }"
              @click="selectedDraftIndex = dIdx"
            >
              {{ draft.title }}
            </button>
          </div>

          <pre v-if="activeDraft" class="cc-wiki-draft-card__pre">{{ activeDraft.markdown }}</pre>
        </section>
      </template>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import monographCover from '@/assets/cropcanon/monograph-sugarcane-cover.jpg'
import {
  CROP_DOMAIN_OPTIONS,
  getBookDistillStatus,
  runBookDistill,
  type BookDistillCheckpointState,
  type BookDistillResult,
} from '@/api/cropcanon'
import {
  MAX_EVALUATION_BODY_BYTES,
  buildSafeBookDistillPayload,
  formatByteSize,
  formatCropLabelZh,
  formatDateTimeShort,
  isCheckpointBoundaryStopError,
  normalizeChapterOutlines,
  normalizeRunningUnderstanding,
  normalizeWikiDrafts,
  splitMonographPages,
} from '@/views/evaluation/evaluationHelpers'

const SAMPLE_MONOGRAPH_TEXT = [
  '=== PAGE 1 ===',
  '# 第一章 现代甘蔗种质资源与高糖系谱演化',
  '现代栽培甘蔗多源于热带种（Saccharum officinarum）与野生割手密（Saccharum spontaneum）的高贵化杂交选育。热带种贡献高蔗糖分与低纤维分基因，割手密则导入宿根性强、抗逆抗病等关键农艺性状。',
  '=== PAGE 2 ===',
  '# 第二章 主栽品种宿根高产机理与脱毒健康种苗',
  '广西蔗区主栽品种 ROC22 与桂糖 42 号在宿根栽培条件下表现突出。大田品比试验表明，采用 50°C 温汤浸种 2 小时脱毒健康种苗可将宿根矮化病带菌率降至 2% 以下，宿根蔗平均亩产稳定在 6.45 吨左右，11 月至次年 1 月平均蔗糖分达 14.8%–15.3%。',
  '=== PAGE 3 ===',
  '# 第三章 机械化收获行距配置与缓释氮肥运筹',
  '针对联合收获机作业碾压宿根蔗兜问题，宽窄行或 1.2–1.4 米等行距配置可显著降低蔗头破损率。早春破垄松蔸配合一次性施用包膜缓释氮肥，氮素利用率较常规分次追肥提高 8.5 个百分点。',
].join('\n\n')

const form = reactive({
  bookId: 'sugarcane-monograph-01',
  bookTitle: '现代甘蔗遗传育种与高产栽培学',
  cropDomain: 'sugarcane',
  stopAfterPageText: '',
  reset: false,
  rawPagesText: SAMPLE_MONOGRAPH_TEXT,
})

const running = ref(false)
const querying = ref(false)
const bookFileInputRef = ref<HTMLInputElement | null>(null)
const noticeBanner = ref<{ tone: 'info' | 'warning' | 'error'; text: string } | null>(null)

const distillResult = ref<BookDistillResult | null>(null)
const checkpointState = ref<BookDistillCheckpointState | null>(null)
const expandedChapters = ref<Set<number>>(new Set([1]))
const selectedDraftIndex = ref(0)

const splitPages = computed(() => splitMonographPages(form.rawPagesText))

const payloadPreview = computed(() =>
  buildSafeBookDistillPayload({
    book_id: form.bookId,
    book_title: form.bookTitle,
    crop_domain: form.cropDomain,
    pages: splitPages.value,
    reset: form.reset,
    stop_after_page: form.stopAfterPageText,
  }),
)

const hasAnyState = computed(() => Boolean(distillResult.value || checkpointState.value))

const displayBookTitle = computed(
  () => distillResult.value?.book_title || checkpointState.value?.book_title || form.bookTitle,
)

const displaySha256 = computed(
  () => distillResult.value?.content_sha256 || checkpointState.value?.content_sha256 || '',
)

const completedPages = computed(() => {
  if (distillResult.value) return distillResult.value.processed_pages
  if (checkpointState.value) return checkpointState.value.last_completed_page
  return 0
})

const totalPagesCount = computed(() => {
  if (distillResult.value) return distillResult.value.total_pages
  if (checkpointState.value) return checkpointState.value.total_pages
  return splitPages.value.length
})

const progressPercentNum = computed(() => {
  const total = totalPagesCount.value
  if (!total || total <= 0) return 0
  return Math.min(100, Math.max(0, Math.round((completedPages.value / total) * 1000) / 10))
})

const progressPercentText = computed(() => `${progressPercentNum.value.toFixed(1)}%`)

const pageLlmCalls = computed(
  () =>
    distillResult.value?.total_page_llm_calls ??
    distillResult.value?.run_page_llm_calls ??
    checkpointState.value?.page_llm_calls ??
    0,
)

const compressionLlmCalls = computed(
  () =>
    distillResult.value?.total_compression_llm_calls ??
    distillResult.value?.run_compression_llm_calls ??
    checkpointState.value?.compression_llm_calls ??
    0,
)

const resumeStatusText = computed(() => {
  if (distillResult.value) {
    return distillResult.value.resumed_from_page > 0
      ? `自第 ${distillResult.value.resumed_from_page} 页续跑完成`
      : '全书蒸馏完成'
  }
  if (checkpointState.value?.updated_at) {
    return formatDateTimeShort(checkpointState.value.updated_at)
  }
  return '就绪'
})

const understanding = computed(() =>
  normalizeRunningUnderstanding(
    distillResult.value?.running_understanding ?? checkpointState.value?.running_understanding,
  ),
)

const chapterOutlines = computed(() =>
  normalizeChapterOutlines(distillResult.value?.chapter_outlines),
)

const wikiDrafts = computed(() => normalizeWikiDrafts(distillResult.value?.wiki_draft_pages))
const activeDraft = computed(() => wikiDrafts.value[selectedDraftIndex.value] ?? wikiDrafts.value[0] ?? null)

function loadSampleMonograph() {
  noticeBanner.value = null
  form.bookId = 'sugarcane-monograph-01'
  form.bookTitle = '现代甘蔗遗传育种与高产栽培学'
  form.cropDomain = 'sugarcane'
  form.rawPagesText = SAMPLE_MONOGRAPH_TEXT
}

function triggerBookFile() {
  bookFileInputRef.value?.click()
}

async function handleMonographFile(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return

  noticeBanner.value = null
  if (file.size > MAX_EVALUATION_BODY_BYTES) {
    noticeBanner.value = {
      tone: 'error',
      text: `专著文件体积为 ${formatByteSize(file.size)}，超出 32 MiB 安全上限，请按卷或章节分批导入。`,
    }
    return
  }

  try {
    const text = await file.text()
    form.rawPagesText = text
    const stem = file.name.replace(/\.[^.]+$/, '')
    if (stem && !form.bookTitle.trim()) {
      form.bookTitle = stem
    }
  } catch {
    noticeBanner.value = { tone: 'error', text: '读取本地专著文件失败，请确认文件为 UTF-8 编码文本。' }
  }
}

function toggleChapter(index: number) {
  const next = new Set(expandedChapters.value)
  if (next.has(index)) {
    next.delete(index)
  } else {
    next.add(index)
  }
  expandedChapters.value = next
}

function shortHash(hash: string): string {
  if (!hash) return '—'
  return hash.length > 20 ? `${hash.slice(0, 10)}…${hash.slice(-8)}` : hash
}

async function copyText(text: string, successMsg: string) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    MessagePlugin.success(successMsg)
  } catch {
    MessagePlugin.info('当前浏览器环境未授予剪贴板权限，请手动选中文本复制')
  }
}

async function handleQueryStatus() {
  const cleanId = form.bookId.trim()
  if (!cleanId) {
    noticeBanner.value = { tone: 'warning', text: '请先输入要查询的专著标识。' }
    return
  }
  noticeBanner.value = null
  querying.value = true
  try {
    const resp = await getBookDistillStatus(cleanId)
    if (resp?.data) {
      checkpointState.value = resp.data
      distillResult.value = null
      noticeBanner.value = {
        tone: 'info',
        text: `已同步「${resp.data.book_id}」持久化检查点（已完成 ${resp.data.last_completed_page}/${resp.data.total_pages} 页）。`,
      }
    }
  } catch (err: any) {
    const msg = String(err?.message || '')
    if (msg.includes('not found') || msg.includes('404')) {
      noticeBanner.value = {
        tone: 'info',
        text: '当前专著标识尚无已保存的检查点记录，可直接点击「启动 / 断点续跑蒸馏」创建。',
      }
    } else {
      noticeBanner.value = {
        tone: 'error',
        text: msg || '查询检查点状态失败，请检查登录状态或后端连接。',
      }
    }
  } finally {
    querying.value = false
  }
}

async function handleRunDistill() {
  noticeBanner.value = null
  const built = payloadPreview.value
  if (!built.ok || !built.payload) {
    noticeBanner.value = { tone: 'error', text: built.error || '请完善专著蒸馏配置。' }
    return
  }

  running.value = true
  try {
    const resp = await runBookDistill(built.payload)
    if (resp?.data) {
      distillResult.value = resp.data
      checkpointState.value = null
      selectedDraftIndex.value = 0
      expandedChapters.value = new Set(
        normalizeChapterOutlines(resp.data.chapter_outlines)
          .slice(0, 2)
          .map((item) => item.index),
      )
      form.reset = false
      MessagePlugin.success(`《${resp.data.book_title}》蒸馏完成（共处理 ${resp.data.processed_pages} 页）`)
    }
  } catch (err: any) {
    // 若用户设置了 stop_after_page 触发页边界原子中断，自动拉取最新检查点展示进度
    if (built.payload.stop_after_page && isCheckpointBoundaryStopError(err)) {
      try {
        const cpResp = await getBookDistillStatus(built.payload.book_id)
        if (cpResp?.data) {
          checkpointState.value = cpResp.data
          distillResult.value = null
          form.reset = false
          noticeBanner.value = {
            tone: 'info',
            text: `已在第 ${cpResp.data.last_completed_page} 页边界原子保存 SHA-256 检查点。清空「断点测试停止页」再次启动即可无缝续跑。`,
          }
          return
        }
      } catch {
        // 忽略二次查询异常，回退展示原始提示
      }
    }
    noticeBanner.value = {
      tone: 'error',
      text: err?.message || '长专著滚动蒸馏执行失败，请检查模型网关与管理员权限。',
    }
  } finally {
    running.value = false
  }
}
</script>

<style lang="less" scoped>
.cc-distill-studio {
  display: grid;
  grid-template-columns: minmax(340px, 440px) minmax(0, 1fr);
  gap: var(--app-space-5);
  align-items: start;
}

.cc-distill-left {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
}

.cc-monograph-card {
  display: flex;
  align-items: center;
  gap: var(--app-space-4);
  padding: var(--app-space-4);
  border-radius: var(--cc-radius-panel);
  background: var(--cc-card-bg);
  border: 1px solid var(--cc-hairline);
  box-shadow: var(--cc-shadow-panel);
}

.cc-monograph-card__cover {
  position: relative;
  width: 82px;
  height: 112px;
  flex-shrink: 0;
  border-radius: var(--app-radius-sm);
  overflow: hidden;
  box-shadow: var(--cc-shadow-paper);
}

.cc-monograph-card__img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.cc-monograph-card__spine {
  position: absolute;
  inset: 0 auto 0 0;
  width: 6px;
  background: linear-gradient(
    90deg,
    color-mix(in srgb, var(--td-brand-color) 46%, transparent),
    transparent
  );
}

.cc-monograph-card__info {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-1);
  min-width: 0;
}

.cc-monograph-card__eyebrow {
  display: inline-flex;
  align-self: flex-start;
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
}

.cc-monograph-card__title {
  margin: 0;
  font-size: var(--app-text-xl);
  line-height: 1.35;
  color: var(--cc-ink-1);
}

.cc-monograph-card__meta {
  margin: 0;
  display: flex;
  align-items: center;
  gap: var(--app-space-1);
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
}

.cc-monograph-card__specs {
  display: flex;
  flex-wrap: wrap;
  gap: var(--app-space-1);
  margin-top: var(--app-space-1);
}

.cc-spec-chip {
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-well-bg);
  color: var(--cc-ink-2);
  font-size: var(--app-text-2xs);
}

.cc-distill-form-card {
  background: var(--cc-card-bg);
  border-radius: var(--cc-radius-panel);
  border: 1px solid var(--cc-hairline);
  box-shadow: var(--cc-shadow-panel);
  padding: var(--app-space-5);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
}

.cc-distill-form-card__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
}

.cc-distill-form-card__title {
  margin: 0;
  font-size: var(--app-text-lg);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-sample-btn {
  border: 0;
  background: var(--cc-sage-well);
  color: var(--cc-sage-ink);
  padding: 4px 10px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-xs);
  font-weight: 500;
  cursor: pointer;
}

.cc-form-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--app-space-3);
}

.cc-form-item {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-1);
}

.cc-form-item--switch {
  justify-content: center;
  padding: var(--app-space-2) var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
}

.cc-switch-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-form-item__label {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-form-item__hint {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
  line-height: 1.4;
}

.cc-hidden-file {
  display: none;
}

.cc-distill-budget {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-3);

  .is-error {
    color: var(--td-error-color);
    font-weight: 500;
  }
}

.cc-notice-callout {
  padding: var(--app-space-3) var(--app-space-4);
  border-radius: var(--app-radius-md);
  font-size: var(--app-text-xs);
  line-height: 1.55;
}

.cc-notice-callout.is-info {
  background: var(--cc-sage-well);
  color: var(--cc-sage-ink);
}

.cc-notice-callout.is-warning {
  background: var(--cc-ochre-pill);
  color: var(--cc-ochre-ink);
}

.cc-notice-callout.is-error {
  background: var(--td-error-color-1);
  color: var(--td-error-color);
}

.cc-distill-actions {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-distill-right {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
  min-width: 0;
}

.cc-distill-empty {
  background: var(--cc-card-bg);
  border-radius: var(--cc-radius-panel);
  border: 1px solid var(--cc-hairline);
  box-shadow: var(--cc-shadow-panel);
  padding: var(--app-space-8) var(--app-space-6);
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--app-space-3);
}

.cc-distill-empty__badge {
  padding: 3px 10px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-xs);
  font-weight: 600;
}

.cc-distill-empty__title {
  margin: 0;
  font-size: var(--app-text-3xl);
  color: var(--cc-ink-1);
}

.cc-distill-empty__desc {
  margin: 0;
  font-size: var(--app-text-base);
  line-height: 1.7;
  color: var(--cc-ink-2);
}

.cc-distill-empty__steps {
  display: flex;
  flex-wrap: wrap;
  gap: var(--app-space-2);
  margin-top: var(--app-space-1);

  span {
    padding: 6px 12px;
    border-radius: var(--app-radius-pill);
    background: var(--cc-well-bg);
    color: var(--cc-ink-2);
    font-size: var(--app-text-xs);
  }
}

.cc-checkpoint-card,
.cc-understanding-card,
.cc-outline-card,
.cc-wiki-draft-card {
  background: var(--cc-card-bg);
  border-radius: var(--cc-radius-panel);
  border: 1px solid var(--cc-hairline);
  box-shadow: var(--cc-shadow-panel);
  padding: var(--app-space-5);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
}

.cc-checkpoint-card__top {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--app-space-3);
  flex-wrap: wrap;
}

.cc-checkpoint-card__eyebrow,
.cc-understanding-card__eyebrow {
  display: inline-block;
  font-size: var(--app-text-2xs);
  font-weight: 600;
  color: var(--cc-sage-ink);
  margin-bottom: 2px;
}

.cc-checkpoint-card__book {
  margin: 0;
  font-size: var(--app-text-2xl);
  color: var(--cc-ink-1);
}

.cc-sha-pill {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-2);
  padding: 4px 10px;
  border: 1px solid var(--cc-hairline-strong);
  border-radius: var(--app-radius-pill);
  background: var(--cc-well-bg);
  cursor: pointer;
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-2);
}

.cc-sha-pill__tag {
  padding: 1px 6px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-weight: 600;
}

.cc-progress-block {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-progress-block__meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: var(--app-text-sm);
  color: var(--cc-ink-2);

  strong {
    color: var(--td-brand-color);
  }
}

.cc-progress-track {
  height: 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-well-bg);
  overflow: hidden;
}

.cc-progress-track__fill {
  height: 100%;
  border-radius: var(--app-radius-pill);
  background: var(--td-brand-color);
  width: 100%;
  transform-origin: left;
  transition: transform var(--app-motion-base) var(--app-ease-out);
}

.cc-telemetry-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--app-space-3);
}

.cc-telemetry-cell {
  padding: var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.cc-telemetry-cell__label {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
}

.cc-telemetry-cell__val {
  font-size: var(--app-text-base);
  color: var(--cc-ink-1);
}

.cc-understanding-card {
  background: linear-gradient(180deg, var(--cc-card-bg) 0%, var(--cc-well-bg) 100%);
}

.cc-understanding-card__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-understanding-card__title {
  margin: 0;
  font-size: var(--app-text-xl);
  color: var(--cc-ink-1);
}

.cc-understanding-card__badges {
  display: flex;
  gap: var(--app-space-2);
}

.cc-mini-pill {
  padding: 2px 10px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 500;
}

.cc-understanding-card__body {
  margin: 0;
  font-family: var(--app-font-serif);
  font-size: var(--app-text-lg);
  line-height: 1.85;
  color: var(--cc-ink-1);
  white-space: pre-wrap;
}

.cc-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-section-head__title {
  margin: 0;
  font-size: var(--app-text-lg);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-section-head__count,
.cc-section-head__sub {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-3);
}

.cc-outline-list {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-outline-item {
  border-radius: var(--app-radius-md);
  border: 1px solid var(--cc-hairline);
  background: var(--cc-well-bg);
  overflow: hidden;
}

.cc-outline-item__trigger {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-3);
  padding: var(--app-space-3) var(--app-space-4);
  border: 0;
  background: transparent;
  text-align: left;
  cursor: pointer;
}

.cc-outline-item__name {
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-outline-item__pages {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-3);
  flex-shrink: 0;
}

.cc-outline-item__detail {
  padding: 0 var(--app-space-4) var(--app-space-3);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-outline-item__summary {
  margin: 0;
  font-size: var(--app-text-sm);
  line-height: 1.65;
  color: var(--cc-ink-2);
}

.cc-outline-item__notes {
  margin: 0;
  padding-left: var(--app-space-4);
  font-size: var(--app-text-xs);
  line-height: 1.6;
  color: var(--cc-ink-2);
}

.cc-draft-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: var(--app-space-1);
}

.cc-draft-tabs__btn {
  border: 1px solid var(--cc-hairline);
  background: var(--cc-well-bg);
  padding: 4px 12px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
  cursor: pointer;
}

.cc-draft-tabs__btn.is-active {
  background: var(--td-brand-color);
  border-color: var(--td-brand-color);
  color: var(--cc-on-brand);
}

.cc-wiki-draft-card__pre {
  margin: 0;
  padding: var(--app-space-4);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-xs);
  line-height: 1.7;
  color: var(--cc-ink-1);
  white-space: pre-wrap;
  word-break: break-word;
  max-height: 360px;
  overflow-y: auto;
}

@media (max-width: 1080px) {
  .cc-distill-studio {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 640px) {
  .cc-form-grid,
  .cc-telemetry-grid {
    grid-template-columns: 1fr;
  }
}

@media (prefers-reduced-motion: reduce) {
  .cc-progress-track__fill {
    transition: none;
  }
}
</style>
