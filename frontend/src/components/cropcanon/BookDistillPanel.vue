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
          <p class="cc-monograph-card__meta cc-tabular">
            <span>{{ formatCropLabelZh(form.cropDomain) }}</span>
            <span>·</span>
            <span v-if="sourceMode === 'upload'">
              {{ selectedUploadFile ? `${selectedUploadMeta?.sourceFormat?.toUpperCase() || '文献'} · ${formatByteSize(selectedUploadFile.size)}` : '支持 PDF / EPUB / DOCX（≤ 64 MiB）' }}
            </span>
            <span v-else-if="sourceMode === 'knowledge'">
              {{ form.knowledgeId.trim() ? '知识库直读模式' : '等待输入知识库文献标识' }}
            </span>
            <span v-else>已切分 {{ splitPages.length }} 页</span>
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
          <h3 class="cc-distill-form-card__title">专著来源与蒸馏配置</h3>
          <button
            type="button"
            class="cc-sample-btn cc-pressable"
            :disabled="running || querying"
            @click="loadSampleMonograph"
          >
            载入甘蔗专著示例
          </button>
        </div>

        <!-- 三源模式切换 -->
        <div class="cc-source-tabs" role="tablist" aria-label="专著来源方式">
          <button
            type="button"
            role="tab"
            :aria-selected="sourceMode === 'upload'"
            class="cc-source-tabs__btn cc-pressable"
            :class="{ 'is-active': sourceMode === 'upload' }"
            :disabled="running"
            @click="switchSourceMode('upload')"
          >
            电子书/影印 PDF 上传
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="sourceMode === 'knowledge'"
            class="cc-source-tabs__btn cc-pressable"
            :class="{ 'is-active': sourceMode === 'knowledge' }"
            :disabled="running"
            @click="switchSourceMode('knowledge')"
          >
            知识库已有文献
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="sourceMode === 'paste'"
            class="cc-source-tabs__btn cc-pressable"
            :class="{ 'is-active': sourceMode === 'paste' }"
            :disabled="running"
            @click="switchSourceMode('paste')"
          >
            粘贴文本稿
          </button>
        </div>

        <div class="cc-form-grid">
          <div class="cc-form-item">
            <label class="cc-form-item__label" for="cc-book-id">专著标识</label>
            <t-input
              id="cc-book-id"
              v-model="form.bookId"
              clearable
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
            clearable
            placeholder="例如：现代甘蔗遗传育种与高产栽培学"
            :disabled="running"
          />
        </div>

        <!-- 模式 1：电子书 / 影印 PDF 直接上传 -->
        <div v-if="sourceMode === 'upload'" class="cc-form-item">
          <div class="cc-switch-row">
            <label class="cc-form-item__label">专著文件（PDF / EPUB / DOCX / MD / TXT）</label>
            <span class="cc-form-item__hint cc-tabular">上限 64 MiB</span>
          </div>
          <input
            ref="ebookUploadInputRef"
            type="file"
            accept=".pdf,.epub,.docx,.md,.txt"
            class="cc-hidden-file"
            @change="handleEbookUploadChange"
          />
          <div
            class="cc-upload-zone cc-pressable"
            :class="{ 'is-dragging': isDragOver, 'is-selected': Boolean(selectedUploadFile), 'is-disabled': running }"
            role="button"
            tabindex="0"
            @click="!running && triggerEbookUpload()"
            @keydown.enter.prevent="!running && triggerEbookUpload()"
            @keydown.space.prevent="!running && triggerEbookUpload()"
            @dragover.prevent="handleDragOver"
            @dragleave.prevent="handleDragLeave"
            @drop.prevent="handleDropUpload"
          >
            <template v-if="selectedUploadFile">
              <div class="cc-upload-zone__file">
                <div class="cc-upload-zone__file-meta">
                  <span class="cc-upload-zone__badge">{{ uploadFormatBadgeText }}</span>
                  <strong class="cc-upload-zone__name">{{ selectedUploadFile.name }}</strong>
                  <span class="cc-upload-zone__size cc-tabular">
                    {{ formatByteSize(selectedUploadFile.size) }} / 64.00 MiB
                  </span>
                </div>
                <div class="cc-upload-zone__btns" @click.stop>
                  <t-button size="small" variant="outline" :disabled="running" @click="triggerEbookUpload">
                    更换文件
                  </t-button>
                  <t-button size="small" variant="text" :disabled="running" @click="clearSelectedUpload">
                    移除
                  </t-button>
                </div>
              </div>
            </template>
            <template v-else>
              <div class="cc-upload-zone__prompt">
                <strong class="cc-upload-zone__cta">点击选择或拖拽电子书 / 影印 PDF 到此处</strong>
                <span class="cc-upload-zone__sub">
                  支持原生文字版与扫描影印版 PDF、EPUB、DOCX、Markdown 与纯文本（暂不支持 CAJ / MOBI / DOC，请先转 PDF 或 EPUB）
                </span>
              </div>
            </template>
          </div>
        </div>

        <!-- 模式 2：知识库已有文献直读 -->
        <div v-else-if="sourceMode === 'knowledge'" class="cc-form-item">
          <label class="cc-form-item__label" for="cc-knowledge-id">知识库文献标识</label>
          <t-input
            id="cc-knowledge-id"
            v-model="form.knowledgeId"
            clearable
            placeholder="输入当前租户知识库内已有文献 ID（无需重复上传）"
            :disabled="running"
          />
          <span class="cc-form-item__hint">
            直接从服务端租户隔离存储读取原始文献（上限 64 MiB）并按指定识别模式分页蒸馏
          </span>
        </div>

        <!-- 模式 3：粘贴文本稿 -->
        <div v-else class="cc-form-item">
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

        <!-- OCR 质量与速度模式 -->
        <div class="cc-form-item">
          <label class="cc-form-item__label" for="cc-ocr-mode">OCR 质量与速度模式</label>
          <t-select id="cc-ocr-mode" v-model="form.ocrMode" :disabled="running">
            <t-option
              v-for="opt in BOOK_DISTILL_OCR_MODE_OPTIONS"
              :key="opt.value"
              :value="opt.value"
              :label="opt.label"
            />
          </t-select>
          <span class="cc-form-item__hint">{{ activeOcrModeDescription }}</span>
        </div>

        <!-- 起始页、试读页数、断点停止与重置 -->
        <div class="cc-form-grid">
          <div class="cc-form-item">
            <label class="cc-form-item__label" for="cc-start-page">起始页（可选）</label>
            <t-input
              id="cc-start-page"
              v-model="form.startPageText"
              type="number"
              min="1"
              placeholder="默认从第 1 页起"
              :disabled="running"
            />
          </div>

          <div class="cc-form-item">
            <label class="cc-form-item__label" for="cc-max-pages">本次试读页数（可选）</label>
            <t-input
              id="cc-max-pages"
              v-model="form.maxPagesText"
              type="number"
              min="0"
              placeholder="0 表示读完全书"
              :disabled="running"
            />
          </div>
        </div>
        <span class="cc-form-item__hint cc-range-hint">
          可跳过封面目录（如从第 31 页开读）或先试读 3 页验收效果；保持同一专著标识即可跨批次无缝续跑。
        </span>

        <div class="cc-form-grid">
          <div class="cc-form-item">
            <label class="cc-form-item__label" for="cc-stop-page">
              断点测试停止页（可选）
            </label>
            <t-input
              id="cc-stop-page"
              v-model="form.stopAfterPageText"
              type="number"
              min="0"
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
            <span class="cc-form-item__hint">文献换版或更换模式后开启以重建指纹</span>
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
        <div class="cc-distill-empty__badge">SHA-256 原子断点续跑 · 三级混合 OCR 分流</div>
        <h3 class="cc-distill-empty__title cc-serif-title">长专著跨章节滚动认知记忆工作台</h3>
        <p class="cc-distill-empty__desc">
          支持电子书与影印 PDF 直接上传或知识库直读。系统自动按页区分原生文字层、本地百度 PP-OCR 与疑难页高精识别（MinerU / PaddleOCR-VL / VLM），逐页保留前页 600 字尾窗、近 5 页提要与近 8 条农学笔记，每满 20 页折叠全局认知并落盘检查点。
        </p>
        <div class="cc-distill-empty__steps">
          <span>1. 上传 PDF/EPUB/DOCX、选库内文献或粘贴正文</span>
          <span>2. 选定 OCR 质量模式与试读页码范围</span>
          <span>3. 审阅页面分流统计、章节大纲与 Wiki 草稿</span>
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

        <!-- 页面分流与 OCR 统计卡 -->
        <section v-if="routingSummary" class="cc-routing-card">
          <header class="cc-routing-card__head">
            <div>
              <span class="cc-understanding-card__eyebrow">智能分流遥测</span>
              <h4 class="cc-section-head__title">页面分流与 OCR 统计</h4>
            </div>
            <div class="cc-routing-card__badges cc-tabular">
              <span class="cc-mini-pill">{{ routingSummary.sourceFormatLabel }}</span>
              <span class="cc-mini-pill">{{ routingSummary.ocrModeLabel }}</span>
              <span v-if="routingSummary.pageRangeLabel" class="cc-mini-pill cc-mini-pill--warm">
                {{ routingSummary.pageRangeLabel }}
              </span>
              <span class="cc-mini-pill cc-mini-pill--neutral">
                耗时 {{ routingSummary.elapsedDisplay }}
              </span>
            </div>
          </header>

          <div class="cc-routing-engines">
            <span class="cc-engine-chip">
              <span class="cc-engine-chip__k">版面检视</span>
              <strong class="cc-engine-chip__v">{{ routingSummary.inspectorLabel }}</strong>
            </span>
            <span class="cc-engine-chip">
              <span class="cc-engine-chip__k">识别引擎</span>
              <strong class="cc-engine-chip__v">{{ routingSummary.ocrEngineLabel }}</strong>
            </span>
          </div>

          <div class="cc-routing-grid cc-tabular">
            <div class="cc-routing-cell">
              <span class="cc-routing-cell__label">原生文字提取</span>
              <strong class="cc-routing-cell__val">{{ routingSummary.nativeTextPages }} 页</strong>
            </div>
            <div class="cc-routing-cell">
              <span class="cc-routing-cell__label">本地百度 OCR</span>
              <strong class="cc-routing-cell__val">{{ routingSummary.localOcrPages }} 页</strong>
            </div>
            <div class="cc-routing-cell cc-routing-cell--escalated">
              <span class="cc-routing-cell__label">高精升级识别</span>
              <strong class="cc-routing-cell__val">{{ routingSummary.totalEscalatedPages }} 页</strong>
              <span v-if="routingSummary.totalEscalatedPages > 0" class="cc-routing-cell__sub">
                MinerU {{ routingSummary.escalatedMinerUPages }} · PaddleOCR-VL {{ routingSummary.escalatedPaddleVLPages }} · VLM {{ routingSummary.escalatedVlmPages }}
              </span>
            </div>
            <div class="cc-routing-cell">
              <span class="cc-routing-cell__label">空白页跳过</span>
              <strong class="cc-routing-cell__val">{{ routingSummary.emptyPages }} 页</strong>
            </div>
          </div>
        </section>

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
  runBookDistillUpload,
  type BookDistillCheckpointState,
  type BookDistillOCRMode,
  type BookDistillResult,
} from '@/api/cropcanon'
import {
  BOOK_DISTILL_OCR_MODE_OPTIONS,
  MAX_EVALUATION_BODY_BYTES,
  buildBookDistillFormData,
  buildSafeBookDistillPayload,
  formatBookRoutingSummary,
  formatByteSize,
  formatCropLabelZh,
  formatDateTimeShort,
  isCheckpointBoundaryStopError,
  normalizeBookDistillResult,
  normalizeBookDistillStatus,
  normalizeChapterOutlines,
  normalizeRunningUnderstanding,
  normalizeWikiDrafts,
  splitMonographPages,
  suggestBookIdFromFileName,
  validateBookDistillUploadFile,
} from '@/views/evaluation/evaluationHelpers'

type DistillSourceMode = 'upload' | 'knowledge' | 'paste'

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

const sourceMode = ref<DistillSourceMode>('upload')

const form = reactive({
  bookId: '',
  bookTitle: '',
  cropDomain: 'sugarcane',
  knowledgeId: '',
  ocrMode: 'auto' as BookDistillOCRMode,
  startPageText: '',
  maxPagesText: '',
  stopAfterPageText: '',
  reset: false,
  rawPagesText: SAMPLE_MONOGRAPH_TEXT,
})

const running = ref(false)
const querying = ref(false)
const isDragOver = ref(false)
const selectedUploadFile = ref<File | null>(null)
const ebookUploadInputRef = ref<HTMLInputElement | null>(null)
const bookFileInputRef = ref<HTMLInputElement | null>(null)
const noticeBanner = ref<{ tone: 'info' | 'warning' | 'error'; text: string } | null>(null)

const distillResult = ref<BookDistillResult | null>(null)
const checkpointState = ref<BookDistillCheckpointState | null>(null)
const expandedChapters = ref<Set<number>>(new Set([1]))
const selectedDraftIndex = ref(0)

const splitPages = computed(() => splitMonographPages(form.rawPagesText))

const selectedUploadMeta = computed(() =>
  selectedUploadFile.value
    ? validateBookDistillUploadFile(selectedUploadFile.value.name, selectedUploadFile.value.size)
    : null,
)

const uploadFormatBadgeText = computed(() => {
  const fmt = selectedUploadMeta.value?.sourceFormat
  if (fmt === 'pdf') return 'PDF'
  if (fmt === 'epub') return 'EPUB'
  if (fmt === 'docx') return 'DOCX'
  if (fmt === 'md') return 'MD'
  if (fmt === 'txt') return 'TXT'
  return '文献'
})

const activeOcrModeDescription = computed(() => {
  const matched = BOOK_DISTILL_OCR_MODE_OPTIONS.find((item) => item.value === form.ocrMode)
  return matched?.description || ''
})

const payloadPreview = computed(() =>
  buildSafeBookDistillPayload({
    book_id: form.bookId,
    book_title: form.bookTitle,
    crop_domain: form.cropDomain,
    pages: sourceMode.value === 'paste' ? splitPages.value : undefined,
    knowledge_id: sourceMode.value === 'knowledge' ? form.knowledgeId : undefined,
    ocr_mode: form.ocrMode,
    start_page: form.startPageText,
    max_pages: form.maxPagesText,
    reset: form.reset,
    stop_after_page: form.stopAfterPageText,
  }),
)

const hasAnyState = computed(() => Boolean(distillResult.value || checkpointState.value))

const displayBookTitle = computed(
  () => distillResult.value?.book_title || checkpointState.value?.book_title || form.bookTitle || '专著蒸馏进度',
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
      : '本轮蒸馏完成'
  }
  if (checkpointState.value?.updated_at) {
    return formatDateTimeShort(checkpointState.value.updated_at)
  }
  return '就绪'
})

const routingSummary = computed(() =>
  formatBookRoutingSummary(
    distillResult.value?.page_routing_stats ?? checkpointState.value?.page_routing_stats,
  ),
)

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

function switchSourceMode(next: DistillSourceMode) {
  sourceMode.value = next
  noticeBanner.value = null
}

function loadSampleMonograph() {
  noticeBanner.value = null
  sourceMode.value = 'paste'
  form.bookId = 'sugarcane-monograph-01'
  form.bookTitle = '现代甘蔗遗传育种与高产栽培学'
  form.cropDomain = 'sugarcane'
  form.rawPagesText = SAMPLE_MONOGRAPH_TEXT
}

function triggerEbookUpload() {
  ebookUploadInputRef.value?.click()
}

function applySelectedEbookFile(file: File | undefined | null) {
  if (!file) return
  noticeBanner.value = null
  const check = validateBookDistillUploadFile(file.name, file.size)
  if (!check.ok) {
    selectedUploadFile.value = null
    noticeBanner.value = { tone: 'error', text: check.error || '文件校验未通过。' }
    return
  }

  selectedUploadFile.value = file
  const stem = file.name.replace(/\.[^.]+$/, '').trim()
  if (stem && !form.bookTitle.trim()) {
    form.bookTitle = stem
  }
  if (!form.bookId.trim()) {
    form.bookId = suggestBookIdFromFileName(file.name)
  }
}

function handleEbookUploadChange(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  applySelectedEbookFile(file)
}

function handleDragOver() {
  if (!running.value) isDragOver.value = true
}

function handleDragLeave() {
  isDragOver.value = false
}

function handleDropUpload(event: DragEvent) {
  isDragOver.value = false
  if (running.value) return
  const file = event.dataTransfer?.files?.[0]
  applySelectedEbookFile(file)
}

function clearSelectedUpload() {
  selectedUploadFile.value = null
  noticeBanner.value = null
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
    const stem = file.name.replace(/\.[^.]+$/, '').trim()
    if (stem && !form.bookTitle.trim()) {
      form.bookTitle = stem
    }
    if (!form.bookId.trim()) {
      form.bookId = suggestBookIdFromFileName(file.name)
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
    const normalized = normalizeBookDistillStatus(resp?.data)
    if (normalized) {
      checkpointState.value = normalized
      distillResult.value = null
      noticeBanner.value = {
        tone: 'info',
        text: `已同步「${normalized.book_id}」持久化检查点（已完成 ${normalized.last_completed_page}/${normalized.total_pages} 页）。`,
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

  let resp: { success: boolean; data: BookDistillResult }
  let activeBookId = ''
  let activeStopPage = 0

  if (sourceMode.value === 'upload') {
    const builtForm = buildBookDistillFormData({
      file: selectedUploadFile.value,
      fileName: selectedUploadFile.value?.name,
      book_id: form.bookId,
      book_title: form.bookTitle,
      crop_domain: form.cropDomain,
      ocr_mode: form.ocrMode,
      start_page: form.startPageText,
      max_pages: form.maxPagesText,
      stop_after_page: form.stopAfterPageText,
      reset: form.reset,
    })
    if (!builtForm.ok || !builtForm.formData) {
      noticeBanner.value = { tone: 'error', text: builtForm.error || '请完善上传文件与专著参数配置。' }
      return
    }
    activeBookId = form.bookId.trim()
    activeStopPage = Number(form.stopAfterPageText) || 0

    running.value = true
    try {
      resp = await runBookDistillUpload(builtForm.formData)
    } catch (err: any) {
      await handleDistillFailure(err, activeBookId, activeStopPage)
      return
    } finally {
      running.value = false
    }
  } else {
    if (sourceMode.value === 'knowledge' && !form.knowledgeId.trim()) {
      noticeBanner.value = { tone: 'error', text: '请先输入知识库已有文献标识。' }
      return
    }
    const built = payloadPreview.value
    if (!built.ok || !built.payload) {
      noticeBanner.value = { tone: 'error', text: built.error || '请完善专著蒸馏配置。' }
      return
    }
    activeBookId = built.payload.book_id
    activeStopPage = built.payload.stop_after_page ?? 0

    running.value = true
    try {
      resp = await runBookDistill(built.payload)
    } catch (err: any) {
      await handleDistillFailure(err, activeBookId, activeStopPage)
      return
    } finally {
      running.value = false
    }
  }

  const normalized = normalizeBookDistillResult(resp?.data)
  if (normalized) {
    distillResult.value = normalized
    checkpointState.value = null
    selectedDraftIndex.value = 0
    expandedChapters.value = new Set(
      normalizeChapterOutlines(normalized.chapter_outlines)
        .slice(0, 2)
        .map((item) => item.index),
    )
    form.reset = false
    MessagePlugin.success(`《${normalized.book_title}》蒸馏完成（共处理 ${normalized.processed_pages} 页）`)
  }
}

async function handleDistillFailure(err: any, bookId: string, stopAfterPage: number) {
  // 若设置了停止页触发页边界原子中断，自动拉取最新检查点展示进度
  if (stopAfterPage > 0 && bookId && isCheckpointBoundaryStopError(err)) {
    try {
      const cpResp = await getBookDistillStatus(bookId)
      const normalized = normalizeBookDistillStatus(cpResp?.data)
      if (normalized) {
        checkpointState.value = normalized
        distillResult.value = null
        form.reset = false
        noticeBanner.value = {
          tone: 'info',
          text: `已在第 ${normalized.last_completed_page} 页边界原子保存 SHA-256 检查点。清空「断点测试停止页」再次启动即可无缝续跑。`,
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

.cc-source-tabs {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--app-space-1);
  padding: var(--app-space-1);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
  border: 1px solid var(--cc-hairline);
}

.cc-source-tabs__btn {
  border: 0;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--cc-ink-2);
  padding: var(--app-space-2) var(--app-space-1);
  font-size: var(--app-text-xs);
  font-weight: 500;
  line-height: 1.35;
  text-align: center;
  cursor: pointer;
  transition: background-color var(--app-motion-fast) var(--app-ease-out),
    color var(--app-motion-fast) var(--app-ease-out),
    box-shadow var(--app-motion-fast) var(--app-ease-out);
}

.cc-source-tabs__btn:hover:not(:disabled) {
  color: var(--cc-ink-1);
}

.cc-source-tabs__btn.is-active {
  background: var(--cc-card-bg);
  color: var(--td-brand-color);
  font-weight: 600;
  box-shadow: var(--cc-shadow-pill);
}

.cc-upload-zone {
  padding: var(--app-space-4);
  border-radius: var(--app-radius-md);
  border: 1.5px dashed var(--cc-hairline-strong);
  background: var(--cc-well-bg);
  cursor: pointer;
  transition: border-color var(--app-motion-fast) var(--app-ease-out),
    background-color var(--app-motion-fast) var(--app-ease-out);
}

.cc-upload-zone:hover:not(.is-disabled),
.cc-upload-zone.is-dragging {
  border-color: var(--td-brand-color);
  background: var(--cc-sage-well);
}

.cc-upload-zone.is-selected {
  border-style: solid;
  border-color: color-mix(in srgb, var(--td-brand-color) 36%, transparent);
}

.cc-upload-zone.is-disabled {
  opacity: 0.65;
  cursor: not-allowed;
}

.cc-upload-zone__prompt {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-1);
  text-align: center;
}

.cc-upload-zone__cta {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--td-brand-color);
}

.cc-upload-zone__sub {
  font-size: var(--app-text-2xs);
  line-height: 1.5;
  color: var(--cc-ink-3);
}

.cc-upload-zone__file {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-upload-zone__file-meta {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  min-width: 0;
  flex: 1 1 200px;
  flex-wrap: wrap;
}

.cc-upload-zone__badge {
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  flex-shrink: 0;
}

.cc-upload-zone__name {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-1);
  word-break: break-all;
}

.cc-upload-zone__size {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
}

.cc-upload-zone__btns {
  display: flex;
  align-items: center;
  gap: var(--app-space-1);
}

.cc-range-hint {
  margin-top: calc(var(--app-space-2) * -1);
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
.cc-routing-card,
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

.cc-mini-pill--warm {
  background: var(--cc-terracotta-soft);
  color: var(--cc-terracotta-ink);
}

.cc-mini-pill--neutral {
  background: var(--cc-well-bg);
  color: var(--cc-ink-2);
}

.cc-routing-card__head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-routing-card__badges {
  display: flex;
  flex-wrap: wrap;
  gap: var(--app-space-1);
}

.cc-routing-engines {
  display: flex;
  flex-wrap: wrap;
  gap: var(--app-space-2);
}

.cc-engine-chip {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-2);
  padding: var(--app-space-1) var(--app-space-3);
  border-radius: var(--app-radius-pill);
  background: var(--cc-well-bg);
  border: 1px solid var(--cc-hairline);
  font-size: var(--app-text-xs);
}

.cc-engine-chip__k {
  color: var(--cc-ink-3);
}

.cc-engine-chip__v {
  color: var(--cc-ink-1);
  font-weight: 600;
}

.cc-routing-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: var(--app-space-2);
}

.cc-routing-cell {
  padding: var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.cc-routing-cell--escalated {
  background: var(--cc-terracotta-soft);

  .cc-routing-cell__label {
    color: var(--cc-terracotta-ink);
  }

  .cc-routing-cell__val {
    color: var(--cc-terracotta-ink);
  }
}

.cc-routing-cell__label {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
}

.cc-routing-cell__val {
  font-size: var(--app-text-base);
  color: var(--cc-ink-1);
}

.cc-routing-cell__sub {
  font-size: var(--app-text-2xs);
  color: var(--cc-terracotta-ink);
  line-height: 1.35;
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

  .cc-routing-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 640px) {
  .cc-form-grid,
  .cc-telemetry-grid,
  .cc-routing-grid,
  .cc-source-tabs {
    grid-template-columns: 1fr;
  }
}

@media (prefers-reduced-motion: reduce) {
  .cc-progress-track__fill,
  .cc-source-tabs__btn,
  .cc-upload-zone {
    transition: none;
  }
}
</style>
