<template>
  <div class="cc-eval-studio">
    <BotanicalHeroBanner
      eyebrow="CropCanon 评测与长专著蒸馏"
      title="农学评测与专著蒸馏"
      subtitle="比较不同版本的回答与引用，或按章节提炼专著内容。"
      compact
    >
      <template #actions>
        <div class="cc-studio-tabs" role="tablist" aria-label="评测与蒸馏工作台切换">
          <button
            type="button"
            role="tab"
            :aria-selected="activeTab === 'eval'"
            class="cc-studio-tabs__pill cc-pressable"
            :class="{ 'is-active': activeTab === 'eval' }"
            @click="switchTab('eval')"
          >
            农学基准评测
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="activeTab === 'distill'"
            class="cc-studio-tabs__pill cc-pressable"
            :class="{ 'is-active': activeTab === 'distill' }"
            @click="switchTab('distill')"
          >
            长专著滚动蒸馏
          </button>
        </div>
      </template>
    </BotanicalHeroBanner>

    <!-- Tab 1: 农学基准评测与跨版本回归实验室 -->
    <div v-if="activeTab === 'eval'" class="cc-eval-pane cc-enter">
      <!-- 顶部操作工具栏 -->
      <section class="cc-action-bar">
        <div class="cc-action-bar__left">
          <t-button theme="primary" @click="toggleLaunchPanel">
            {{ showLaunchCard ? '收起新建面板' : '发起新评测' }}
          </t-button>
          <t-button variant="outline" @click="importModalVisible = true">
            导入农学数据集
          </t-button>
          <t-button variant="outline" :loading="runsLoading" @click="refreshWorkspace">
            刷新历史
          </t-button>
        </div>

        <div class="cc-action-bar__right">
          <t-input
            v-model="datasetFilter"
            clearable
            placeholder="按数据集标识筛选历史记录..."
            class="cc-filter-input"
            @enter="loadRuns"
            @clear="clearDatasetFilter"
          />
        </div>
      </section>

      <!-- 全局连接/权限温和提示条 -->
      <div v-if="bannerNotice" class="cc-studio-callout" :class="`is-${bannerNotice.tone}`">
        <span>{{ bannerNotice.text }}</span>
      </div>

      <!-- 内联可折叠：发起新评测卡片 -->
      <section v-if="showLaunchCard" ref="launchPanel" class="cc-launch-card cc-enter" tabindex="-1" aria-label="配置评测任务">
        <header class="cc-launch-card__head">
          <div>
            <span class="cc-launch-card__eyebrow">新建基准评测任务</span>
            <h2 class="cc-launch-card__title cc-serif-title">配置知识库、模型与农学评测集</h2>
          </div>
          <t-button size="small" variant="text" @click="showLaunchCard = false">关闭</t-button>
        </header>

        <div class="cc-launch-grid">
          <div class="cc-field-box">
            <label class="cc-field-box__label">评测知识库</label>
            <t-select
              v-model="launchForm.knowledgeBaseId"
              placeholder="选择目标农学知识库"
              :loading="resourcesLoading"
              filterable
            >
              <t-option
                v-for="kb in knowledgeBases"
                :key="kb.id"
                :value="kb.id"
                :label="kb.name"
              />
            </t-select>
          </div>

          <div class="cc-field-box">
            <label class="cc-field-box__label">生成对话模型</label>
            <t-select
              v-model="launchForm.chatModelId"
              placeholder="选择问答生成模型"
              :loading="resourcesLoading"
              filterable
            >
              <t-option
                v-for="m in chatModels"
                :key="m.id"
                :value="m.id"
                :label="m.display_name || m.name"
              />
            </t-select>
          </div>

          <div class="cc-field-box">
            <label class="cc-field-box__label">重排模型（可选）</label>
            <t-select
              v-model="launchForm.rerankModelId"
              clearable
              placeholder="默认沿用知识库配置或留空"
              :loading="resourcesLoading"
              filterable
            >
              <t-option
                v-for="m in rerankModels"
                :key="m.id"
                :value="m.id"
                :label="m.display_name || m.name"
              />
            </t-select>
          </div>

          <div class="cc-field-box">
            <label class="cc-field-box__label">数据集标识</label>
            <t-input
              v-model="launchForm.datasetId"
              placeholder="已导入的数据集标识，如 sugarcane-bench-v1"
            />
          </div>

          <div class="cc-field-box">
            <label class="cc-field-box__label">基准评测集格式</label>
            <t-select v-model="launchForm.datasetFormat">
              <t-option
                v-for="opt in DATASET_FORMAT_OPTIONS"
                :key="opt.value"
                :value="opt.value"
                :label="`${opt.label} (${opt.value})`"
              />
            </t-select>
          </div>

          <div class="cc-field-box">
            <label class="cc-field-box__label">版本标签（用于跨版本对比）</label>
            <t-input
              v-model="launchForm.versionTag"
              placeholder="例如：v2.0-sag2-verified"
            />
          </div>

          <div class="cc-field-box">
            <label class="cc-field-box__label">限定作物学域（可选多选）</label>
            <t-select
              v-model="launchForm.cropScope"
              multiple
              clearable
              placeholder="不选则覆盖全作物域"
            >
              <t-option
                v-for="crop in CROP_DOMAIN_OPTIONS"
                :key="crop.slug"
                :value="crop.slug"
                :label="crop.labelZh"
              />
            </t-select>
          </div>

          <div class="cc-field-box cc-field-box--audit">
            <div class="cc-field-box__audit-row">
              <span class="cc-field-box__label">纳入隔离区风险文献复核</span>
              <t-switch v-model="launchForm.auditMode" />
            </div>
            <span class="cc-field-box__hint">开启后不排除解析风险标签，需管理员或贡献者权限</span>
          </div>
        </div>

        <footer class="cc-launch-card__foot">
          <t-button variant="outline" :disabled="startingRun" @click="showLaunchCard = false">
            取消
          </t-button>
          <t-button theme="primary" :loading="startingRun" @click="handleStartRun">
            启动持久化评测
          </t-button>
        </footer>
      </section>

      <!-- 持久化评测任务列表 + 跨版本选择器 -->
      <section class="cc-runs-panel">
        <header class="cc-runs-panel__header">
          <div>
            <h2 class="cc-runs-panel__title cc-serif-title">评测记录与版本对比</h2>
            <p v-if="runs.length >= 2" class="cc-runs-panel__sub">
              选择基线版本和目标版本，查看指标变化与表现下降的样本。
            </p>
          </div>

          <div v-if="runs.length > 0" class="cc-compare-controls">
            <t-select
              v-model="baseRunId"
              placeholder="选择基线版本"
              class="cc-compare-controls__select"
              clearable
            >
              <t-option
                v-for="r in runs"
                :key="`base-${r.id}`"
                :value="r.id"
                :label="formatRunOptionLabel(r)"
              />
            </t-select>

            <span class="cc-compare-controls__vs">对比</span>

            <t-select
              v-model="targetRunId"
              placeholder="选择目标版本"
              class="cc-compare-controls__select"
              clearable
            >
              <t-option
                v-for="r in runs"
                :key="`target-${r.id}`"
                :value="r.id"
                :label="formatRunOptionLabel(r)"
              />
            </t-select>

            <t-button
              theme="primary"
              :loading="comparing"
              :disabled="!canCompare"
              @click="handleCompareRuns"
            >
              跨版本回归对比
            </t-button>
          </div>
        </header>

        <div v-if="emptyHistoryState" class="cc-empty-garden" role="status">
          <p v-if="emptyHistoryState === 'loading'" class="cc-empty-garden__desc">正在读取评测记录…</p>
          <template v-else-if="emptyHistoryState === 'error'">
            <h3 class="cc-empty-garden__title cc-serif-title">未能读取评测记录</h3>
            <t-button variant="outline" @click="loadRuns">重新加载</t-button>
          </template>
          <template v-else-if="emptyHistoryState === 'filtered'">
            <h3 class="cc-empty-garden__title cc-serif-title">没有匹配的评测记录</h3>
            <p class="cc-empty-garden__desc">数据集「{{ appliedDatasetFilter }}」下暂无记录。请核对数据集标识，或查看全部记录。</p>
            <t-button variant="outline" @click="clearDatasetFilter">清除筛选</t-button>
          </template>
          <template v-else>
            <span class="cc-empty-garden__pill">尚无评测记录</span>
            <h3 class="cc-empty-garden__title cc-serif-title">开始第一次农学评测</h3>
            <p class="cc-empty-garden__desc">
              导入包含问题和参考答案的数据集，再选择知识库和模型。已有数据集标识？可以直接配置任务。
            </p>
            <div class="cc-empty-garden__actions">
              <t-button theme="primary" @click="importModalVisible = true">导入农学数据集</t-button>
              <t-button variant="outline" @click="openLaunchPanel">配置评测任务</t-button>
            </div>
          </template>
        </div>

        <div v-else class="cc-runs-table-wrap">
          <table class="cc-runs-table">
            <thead>
              <tr>
                <th>版本标签 / 任务编号</th>
                <th>数据集与类型</th>
                <th>完成进度</th>
                <th>任务状态</th>
                <th>发起时间</th>
                <th>回归对比角色</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="run in runs"
                :key="run.id"
                class="cc-runs-table__row"
                :class="{ 'is-selected': selectedRunId === run.id }"
                @click="selectRun(run.id)"
              >
                <td>
                  <div class="cc-run-id-cell">
                    <strong class="cc-run-id-cell__tag">
                      {{ run.version_tag || '未标记版本' }}
                    </strong>
                    <span class="cc-run-id-cell__mono cc-tabular">{{ run.id }}</span>
                  </div>
                </td>
                <td>
                  <div class="cc-run-dataset-cell">
                    <span class="cc-run-dataset-cell__id">{{ run.dataset_id || '默认数据集' }}</span>
                    <span v-if="run.dataset_format" class="cc-format-pill">
                      {{ formatDatasetFormatLabel(run.dataset_format) }}
                    </span>
                  </div>
                </td>
                <td class="cc-tabular">
                  {{ run.finished }} / {{ run.total || run.finished }}
                </td>
                <td>
                  <span
                    class="cc-task-status"
                    :class="`is-${formatEvalTaskStatus(run.status).tone}`"
                  >
                    {{ formatEvalTaskStatus(run.status).label }}
                  </span>
                </td>
                <td class="cc-tabular cc-runs-table__time">
                  {{ formatDateTimeShort(run.start_time) }}
                </td>
                <td @click.stop>
                  <div class="cc-role-btns">
                    <button
                      type="button"
                      class="cc-role-btn cc-pressable"
                      :class="{ 'is-base': baseRunId === run.id }"
                      @click="baseRunId = baseRunId === run.id ? '' : run.id"
                    >
                      {{ baseRunId === run.id ? '当前基线' : '设为基线' }}
                    </button>
                    <button
                      type="button"
                      class="cc-role-btn cc-pressable"
                      :class="{ 'is-target': targetRunId === run.id }"
                      @click="targetRunId = targetRunId === run.id ? '' : run.id"
                    >
                      {{ targetRunId === run.id ? '当前目标' : '设为目标' }}
                    </button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>

      <!-- 跨版本对比图表与差异明细 -->
      <div v-if="comparisonResult" class="cc-compare-wrapper">
        <div class="cc-compare-wrapper__close">
          <t-button size="small" variant="text" @click="comparisonResult = null">
            收起跨版本对比视图
          </t-button>
        </div>
        <EvalCompareChart :comparison="comparisonResult" />
      </div>

      <!-- 选中评测任务详情：3 项核心 KPI + 次级指标条 + 逐样本 PipelineTrace 瀑布图 -->
      <section v-if="selectedDetail" class="cc-detail-section cc-enter">
        <header class="cc-detail-section__head">
          <div>
            <span class="cc-detail-section__eyebrow">单次评测深度剖析</span>
            <h2 class="cc-detail-section__title cc-serif-title">
              {{ selectedDetail.task.version_tag || selectedDetail.task.id }}
              <span class="cc-detail-section__sub">
                · 数据集 {{ selectedDetail.task.dataset_id }}
              </span>
            </h2>
          </div>
          <t-button
            size="small"
            variant="outline"
            :loading="detailLoading"
            @click="loadRunDetail(selectedDetail.task.id)"
          >
            刷新该任务详情
          </t-button>
        </header>

        <!-- 核心 3 KPI 卡片（严守 ≤ 3 项核心指标） -->
        <div class="cc-kpi-grid">
          <article class="cc-kpi-card cc-lift">
            <span class="cc-kpi-card__label">引文核验率</span>
            <strong class="cc-kpi-card__value cc-tabular">
              {{ formatRatePercent(agronomyMetrics?.citation_verification_rate) }}
            </strong>
            <span class="cc-kpi-card__note">逐句锚定 [S1] 原文证据与跨度核验通过比例</span>
          </article>

          <article class="cc-kpi-card cc-lift">
            <span class="cc-kpi-card__label">数值精确度</span>
            <strong class="cc-kpi-card__value cc-tabular">
              {{ formatRatePercent(agronomyMetrics?.numeric_accuracy) }}
            </strong>
            <span class="cc-kpi-card__note">产量、糖分、施肥量等农学数值及量纲一致率</span>
          </article>

          <article class="cc-kpi-card cc-lift">
            <span class="cc-kpi-card__label">不可答拒答率</span>
            <strong class="cc-kpi-card__value cc-tabular">
              {{ formatRatePercent(agronomyMetrics?.unanswerable_abstention_rate) }}
            </strong>
            <span class="cc-kpi-card__note">缺失直接证据时触发审慎拒答并清空悬空引文比例</span>
          </article>
        </div>

        <!-- 次级诊断指标条 -->
        <div class="cc-secondary-strip cc-tabular">
          <div class="cc-secondary-strip__item">
            <span class="cc-secondary-strip__label">误拒答率</span>
            <strong>{{ formatRatePercent(agronomyMetrics?.false_abstention_rate) }}</strong>
          </div>
          <div class="cc-secondary-strip__item">
            <span class="cc-secondary-strip__label">跨作物污染率</span>
            <strong
              :class="{
                'is-warn': (agronomyMetrics?.cross_crop_contamination_rate ?? 0) > 0,
              }"
            >
              {{ formatRatePercent(agronomyMetrics?.cross_crop_contamination_rate) }}
            </strong>
          </div>
          <div class="cc-secondary-strip__item">
            <span class="cc-secondary-strip__label">P50 / P95 延迟</span>
            <strong>
              {{ formatLatencyMs(agronomyMetrics?.latency_p50_ms) }} /
              {{ formatLatencyMs(agronomyMetrics?.latency_p95_ms) }}
            </strong>
          </div>
          <div v-if="retrievalNdcgText !== '—'" class="cc-secondary-strip__item">
            <span class="cc-secondary-strip__label">检索 NDCG@10</span>
            <strong>{{ retrievalNdcgText }}</strong>
          </div>
        </div>

        <!-- 逐题评测结果与可展开 PipelineTrace 瀑布图 -->
        <div class="cc-cases-card">
          <header class="cc-cases-card__head">
            <h3 class="cc-cases-card__title">逐题结果与检索核验管线耗时瀑布图</h3>
            <span class="cc-cases-card__count cc-tabular">
              共 {{ caseResults.length }} 条样本记录
            </span>
          </header>

          <div v-if="caseResults.length === 0" class="cc-cases-empty">
            该评测任务正在执行或尚未产生逐题轨迹明细。
          </div>

          <div v-else class="cc-cases-table-wrap">
            <table class="cc-cases-table">
              <thead>
                <tr>
                  <th>样本</th>
                  <th>作物域</th>
                  <th>问题与生成回答摘要</th>
                  <th>双阶核验</th>
                  <th>农学判定</th>
                  <th>总耗时</th>
                  <th>管线轨迹</th>
                </tr>
              </thead>
              <tbody>
                <template v-for="item in caseResults" :key="item.id || item.case_id">
                  <tr class="cc-cases-table__row">
                    <td class="cc-cases-table__id cc-tabular">
                      {{ item.case_id || `#${item.case_index + 1}` }}
                    </td>
                    <td>
                      <span class="cc-crop-tag">{{ formatCropLabelZh(item.crop_domain) }}</span>
                    </td>
                    <td class="cc-cases-table__qa">
                      <div class="cc-cases-table__q">{{ item.question }}</div>
                      <div v-if="item.generated_answer" class="cc-cases-table__a">
                        {{ item.generated_answer }}
                      </div>
                    </td>
                    <td>
                      <span
                        class="cc-verify-badge"
                        :class="`is-${formatVerificationStatusZh(item.verification_status, item.abstained).tone}`"
                      >
                        {{ formatVerificationStatusZh(item.verification_status, item.abstained).label }}
                      </span>
                    </td>
                    <td>
                      <div class="cc-flag-pills">
                        <span
                          class="cc-flag-pill"
                          :class="item.citation_verified ? 'is-ok' : 'is-muted'"
                        >
                          {{ item.citation_verified ? '引文核实' : '无引文' }}
                        </span>
                        <span
                          class="cc-flag-pill"
                          :class="item.numeric_accurate ? 'is-ok' : 'is-warn'"
                        >
                          {{ item.numeric_accurate ? '数值吻合' : '数值待核' }}
                        </span>
                        <span
                          v-if="item.cross_crop_contaminated"
                          class="cc-flag-pill is-danger"
                        >
                          跨作物污染
                        </span>
                      </div>
                    </td>
                    <td class="cc-tabular">
                      {{ formatLatencyMs(item.latency_ms ?? item.pipeline_trace?.total_latency_ms) }}
                    </td>
                    <td>
                      <button
                        type="button"
                        class="cc-trace-toggle cc-pressable"
                        :aria-expanded="expandedCaseIds.has(caseRowKey(item))"
                        @click="toggleCaseTrace(caseRowKey(item))"
                      >
                        {{ expandedCaseIds.has(caseRowKey(item)) ? '收起轨迹' : '展开瀑布图' }}
                      </button>
                    </td>
                  </tr>

                  <!-- 展开行：PipelineTrace 阶段耗时瀑布图 -->
                  <tr
                    v-if="expandedCaseIds.has(caseRowKey(item))"
                    class="cc-trace-drawer-row"
                  >
                    <td colspan="7">
                      <div class="cc-trace-drawer">
                        <div class="cc-trace-answers">
                          <div class="cc-trace-answers__col">
                            <span class="cc-trace-answers__label">标准参考答案</span>
                            <p>{{ item.expected_answer || '（不可答拒答样本，无参考答案）' }}</p>
                          </div>
                          <div class="cc-trace-answers__col">
                            <span class="cc-trace-answers__label">系统实际输出</span>
                            <p>{{ item.generated_answer || '（已触发审慎拒答）' }}</p>
                          </div>
                        </div>

                        <div class="cc-waterfall">
                          <div class="cc-waterfall__head">
                            <span class="cc-waterfall__title">管线阶段耗时瀑布条</span>
                            <span class="cc-waterfall__total cc-tabular">
                              总耗时
                              {{
                                formatLatencyMs(
                                  item.pipeline_trace?.total_latency_ms ?? item.latency_ms,
                                )
                              }}
                            </span>
                          </div>

                          <div
                            v-if="getWaterfallBars(item).length === 0"
                            class="cc-waterfall__empty"
                          >
                            当前样本未记录细分阶段耗时数据。
                          </div>

                          <div v-else class="cc-waterfall__rows">
                            <div
                              v-for="(bar, bIdx) in getWaterfallBars(item)"
                              :key="`${bar.stageKey}-${bIdx}`"
                              class="cc-waterfall__row"
                            >
                              <span class="cc-waterfall__stage-name">{{ bar.label }}</span>
                              <div class="cc-waterfall__track">
                                <div
                                  class="cc-waterfall__bar"
                                  :class="{ 'is-error': bar.isError }"
                                  :style="{
                                    left: `${bar.offsetPct}%`,
                                    width: `${bar.widthPct}%`,
                                  }"
                                />
                              </div>
                              <span class="cc-waterfall__ms cc-tabular">
                                {{ bar.durationDisplay }}
                              </span>
                            </div>
                          </div>
                        </div>

                        <!-- 召回切片与冲突标签 -->
                        <div
                          v-if="
                            item.pipeline_trace?.verified_citations?.length ||
                            item.pipeline_trace?.conflicts?.length ||
                            item.pipeline_trace?.retrieved_docs?.length
                          "
                          class="cc-trace-meta"
                        >
                          <div
                            v-if="item.pipeline_trace?.verified_citations?.length"
                            class="cc-trace-meta__group"
                          >
                            <span class="cc-trace-meta__label">已核验引文：</span>
                            <span
                              v-for="cid in item.pipeline_trace.verified_citations"
                              :key="cid"
                              class="cc-cite-chip cc-tabular"
                            >
                              [{{ cid }}]
                            </span>
                          </div>

                          <div
                            v-if="item.pipeline_trace?.retrieved_docs?.length"
                            class="cc-trace-meta__group"
                          >
                            <span class="cc-trace-meta__label">召回证据块：</span>
                            <span
                              v-for="(doc, dIdx) in item.pipeline_trace.retrieved_docs"
                              :key="`${doc.chunk_id || doc.knowledge_id}-${dIdx}`"
                              class="cc-doc-chip cc-tabular"
                            >
                              {{ formatCropLabelZh(doc.crop_domain) }} · 得分
                              {{ typeof doc.score === 'number' ? doc.score.toFixed(2) : '—' }}
                              <em v-if="doc.parse_risk">（隔离复核）</em>
                            </span>
                          </div>

                          <div
                            v-if="item.pipeline_trace?.conflicts?.length"
                            class="cc-trace-meta__group"
                          >
                            <span class="cc-trace-meta__label">核验冲突项：</span>
                            <span
                              v-for="(conf, cIdx) in item.pipeline_trace.conflicts"
                              :key="cIdx"
                              class="cc-conflict-chip"
                            >
                              {{ formatConflictLabelZh(conf) }}
                            </span>
                          </div>
                        </div>
                      </div>
                    </td>
                  </tr>
                </template>
              </tbody>
            </table>
          </div>
        </div>
      </section>
    </div>

    <!-- Tab 2: 长专著滚动蒸馏 -->
    <BookDistillPanel v-else />

    <!-- 导入农学基准评测集弹窗 -->
    <EvalImportModal
      v-model:visible="importModalVisible"
      @imported="handleDatasetImported"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { MessagePlugin } from 'tdesign-vue-next'
import BotanicalHeroBanner from '@/components/cropcanon/BotanicalHeroBanner.vue'
import EvalCompareChart from '@/components/cropcanon/EvalCompareChart.vue'
import EvalImportModal from '@/components/cropcanon/EvalImportModal.vue'
import BookDistillPanel from '@/components/cropcanon/BookDistillPanel.vue'
import { listKnowledgeBases } from '@/api/knowledge-base'
import { listModels, type ModelConfig } from '@/api/model'
import {
  CROP_DOMAIN_OPTIONS,
  compareEvaluationRuns,
  getEvaluationDetail,
  listEvaluationRuns,
  startEvaluationRun,
  type BenchDatasetFormat,
  type EvaluationCaseResult,
  type EvaluationComparisonResult,
  type EvaluationDetail,
  type EvaluationTaskSummary,
} from '@/api/cropcanon'
import {
  DATASET_FORMAT_OPTIONS,
  buildPipelineWaterfall,
  formatConflictLabelZh,
  formatCropLabelZh,
  formatDatasetFormatLabel,
  formatDateTimeShort,
  formatEvalTaskStatus,
  formatLatencyMs,
  formatRatePercent,
  formatVerificationStatusZh,
  normalizeEvaluationRunList,
} from './evaluationHelpers'

type StudioTab = 'eval' | 'distill'

interface KBItem {
  id: string
  name: string
}

const route = useRoute()
const router = useRouter()

function resolveTabFromQuery(rawTab: unknown): StudioTab {
  return String(rawTab || '').toLowerCase() === 'distill' ? 'distill' : 'eval'
}

const activeTab = ref<StudioTab>(resolveTabFromQuery(route.query.tab))

watch(
  () => route.query.tab,
  (nextTab) => {
    activeTab.value = resolveTabFromQuery(nextTab)
  },
)

function switchTab(tab: StudioTab) {
  activeTab.value = tab
  if (resolveTabFromQuery(route.query.tab) !== tab) {
    router.replace({
      path: route.path,
      query: { ...route.query, tab },
    })
  }
}

const importModalVisible = ref(false)
const showLaunchCard = ref(false)
const launchPanel = ref<HTMLElement | null>(null)
const resourcesLoading = ref(false)
const runsLoading = ref(true)
const historyFailed = ref(false)
const appliedDatasetFilter = ref('')
let historyRequest = 0
const startingRun = ref(false)
const detailLoading = ref(false)
const comparing = ref(false)

const datasetFilter = ref('')
const bannerNotice = ref<{ tone: 'info' | 'warning' | 'error'; text: string } | null>(null)

const knowledgeBases = ref<KBItem[]>([])
const allModels = ref<ModelConfig[]>([])

const chatModels = computed(() =>
  allModels.value.filter((m) => m.type === 'KnowledgeQA' && m.id),
)
const rerankModels = computed(() =>
  allModels.value.filter((m) => m.type === 'Rerank' && m.id),
)

const launchForm = reactive({
  knowledgeBaseId: '',
  chatModelId: '',
  rerankModelId: '',
  datasetId: 'sugarcane-bench-v1',
  datasetFormat: 'SugarcaneLit' as BenchDatasetFormat,
  versionTag: 'v1.0-cropcanon',
  cropScope: [] as string[],
  auditMode: false,
})

const runs = ref<EvaluationTaskSummary[]>([])
const emptyHistoryState = computed(() => {
  if (runs.value.length) return null
  if (runsLoading.value) return 'loading'
  if (historyFailed.value) return 'error'
  return appliedDatasetFilter.value ? 'filtered' : 'first'
})
const selectedRunId = ref('')
const selectedDetail = ref<EvaluationDetail | null>(null)
const expandedCaseIds = ref<Set<string>>(new Set())

const baseRunId = ref('')
const targetRunId = ref('')
const comparisonResult = ref<EvaluationComparisonResult | null>(null)

const canCompare = computed(
  () => Boolean(baseRunId.value && targetRunId.value && baseRunId.value !== targetRunId.value),
)

const agronomyMetrics = computed(() => selectedDetail.value?.metric?.agronomy_metrics)
const caseResults = computed(() => selectedDetail.value?.case_results ?? [])

const retrievalNdcgText = computed(() => {
  const ndcg = selectedDetail.value?.metric?.retrieval_metrics?.ndcg10
  return typeof ndcg === 'number' ? formatRatePercent(ndcg) : '—'
})

function caseRowKey(item: EvaluationCaseResult): string {
  return item.id || `${item.run_id}-${item.case_id}-${item.case_index}`
}

function getWaterfallBars(item: EvaluationCaseResult) {
  return buildPipelineWaterfall(
    item.pipeline_trace?.stages,
    item.pipeline_trace?.total_latency_ms ?? item.latency_ms,
  )
}

function toggleCaseTrace(key: string) {
  const next = new Set(expandedCaseIds.value)
  if (next.has(key)) {
    next.delete(key)
  } else {
    next.add(key)
  }
  expandedCaseIds.value = next
}

function formatRunOptionLabel(run: EvaluationTaskSummary): string {
  const tag = run.version_tag || run.id.slice(0, 8)
  const ds = run.dataset_id ? ` · ${run.dataset_id}` : ''
  return `${tag}${ds}`
}

async function loadSelectResources() {
  resourcesLoading.value = true
  try {
    const [kbResp, modelsResp] = await Promise.allSettled([
      listKnowledgeBases(),
      listModels(),
    ])

    if (kbResp.status === 'fulfilled') {
      const rawKbs = (kbResp.value as any)?.data ?? kbResp.value
      if (Array.isArray(rawKbs)) {
        knowledgeBases.value = rawKbs
          .filter((item) => item && item.id)
          .map((item) => ({ id: String(item.id), name: String(item.name || item.id) }))
        if (!launchForm.knowledgeBaseId && knowledgeBases.value.length > 0) {
          launchForm.knowledgeBaseId = knowledgeBases.value[0].id
        }
      }
    }

    if (modelsResp.status === 'fulfilled' && Array.isArray(modelsResp.value)) {
      allModels.value = modelsResp.value
      if (!launchForm.chatModelId && chatModels.value.length > 0) {
        const defaultChat = chatModels.value.find((m) => m.is_default) ?? chatModels.value[0]
        if (defaultChat?.id) launchForm.chatModelId = defaultChat.id
      }
      if (!launchForm.rerankModelId && rerankModels.value.length > 0) {
        const defaultRerank = rerankModels.value.find((m) => m.is_default)
        if (defaultRerank?.id) launchForm.rerankModelId = defaultRerank.id
      }
    }
  } finally {
    resourcesLoading.value = false
  }
}

function toggleLaunchPanel() {
  if (showLaunchCard.value) showLaunchCard.value = false
  else void openLaunchPanel()
}

async function openLaunchPanel() {
  showLaunchCard.value = true
  if (!resourcesLoading.value && (!knowledgeBases.value.length || !chatModels.value.length)) {
    void loadSelectResources()
  }
  await nextTick()
  launchPanel.value?.focus({ preventScroll: true })
  launchPanel.value?.scrollIntoView({ block: 'start' })
}

async function loadRunDetail(taskId: string) {
  if (!taskId) return
  detailLoading.value = true
  try {
    const resp = await getEvaluationDetail(taskId)
    if (selectedRunId.value !== taskId) return
    if (resp?.data) {
      selectedDetail.value = resp.data
      const firstCase = resp.data.case_results?.[0]
      if (firstCase && expandedCaseIds.value.size === 0) {
        expandedCaseIds.value = new Set([caseRowKey(firstCase)])
      }
    }
  } catch (err: any) {
    if (selectedRunId.value !== taskId) return
    bannerNotice.value = {
      tone: 'warning',
      text: err?.message || '读取评测详情失败，请稍后重试。',
    }
  } finally {
    detailLoading.value = false
  }
}

async function selectRun(taskId: string) {
  selectedRunId.value = taskId
  expandedCaseIds.value = new Set()
  await loadRunDetail(taskId)
}

function clearDatasetFilter() {
  datasetFilter.value = ''
  return loadRuns()
}

async function loadRuns() {
  const request = ++historyRequest
  const filter = datasetFilter.value.trim()
  runsLoading.value = true
  historyFailed.value = false
  bannerNotice.value = null
  try {
    const resp = await listEvaluationRuns(filter)
    if (request !== historyRequest) return
    if (!resp?.success || !Array.isArray(resp.data)) throw new Error('未收到有效的评测记录')
    appliedDatasetFilter.value = filter
    const normalized = normalizeEvaluationRunList(resp?.data)
    runs.value = normalized

    if (normalized.length >= 2 && !baseRunId.value && !targetRunId.value) {
      targetRunId.value = normalized[0].id
      baseRunId.value = normalized[1].id
    }

    if (normalized.length > 0) {
      const targetSelect =
        normalized.find((item) => item.id === selectedRunId.value)?.id ?? normalized[0].id
      selectedRunId.value = targetSelect
      await loadRunDetail(targetSelect)
    } else {
      selectedRunId.value = ''
      selectedDetail.value = null
    }
  } catch (err: any) {
    if (request !== historyRequest) return
    historyFailed.value = true
    const msg = String(err?.message || '')
    const isUnauth =
      err?.status === 401 ||
      err?.response?.status === 401 ||
      /\b401\b|unauthorized|未登录|token/i.test(msg)
    bannerNotice.value = {
      tone: 'warning',
      text: isUnauth
        ? '当前会话尚未登录或鉴权已过期，登录后即可同步评测历史记录；下方工作台结构与配置面板仍可先行浏览。'
        : msg
          ? `暂无法连接评测历史服务（${msg}），您仍可查看界面配置或在服务恢复后刷新。`
          : '暂无法获取历史评测记录，请确认已登录工作空间且后端服务在线。',
    }
  } finally {
    if (request === historyRequest) runsLoading.value = false
  }
}

async function refreshWorkspace() {
  await Promise.allSettled([loadRuns(), loadSelectResources()])
}

function handleDatasetImported(payload: {
  datasetId: string
  format: BenchDatasetFormat
  count: number
}) {
  launchForm.datasetId = payload.datasetId
  launchForm.datasetFormat = payload.format
  void openLaunchPanel()
}

async function handleStartRun() {
  if (!launchForm.datasetId.trim()) {
    MessagePlugin.warning('请填写要评测的数据集标识')
    return
  }
  if (!launchForm.knowledgeBaseId) {
    MessagePlugin.warning('请选择评测目标知识库')
    return
  }
  if (!launchForm.chatModelId) {
    MessagePlugin.warning('请选择生成对话模型')
    return
  }

  startingRun.value = true
  bannerNotice.value = null
  try {
    const resp = await startEvaluationRun({
      dataset_id: launchForm.datasetId.trim(),
      knowledge_base_id: launchForm.knowledgeBaseId,
      chat_id: launchForm.chatModelId,
      rerank_id: launchForm.rerankModelId || undefined,
      version_tag: launchForm.versionTag.trim() || undefined,
      dataset_format: launchForm.datasetFormat,
      crop_scope: launchForm.cropScope.length > 0 ? launchForm.cropScope : undefined,
      audit_mode: launchForm.auditMode || undefined,
    })

    if (resp?.data?.task?.id) {
      MessagePlugin.success(`评测任务「${resp.data.task.version_tag || resp.data.task.id}」已启动`)
      showLaunchCard.value = false
      selectedRunId.value = resp.data.task.id
      selectedDetail.value = resp.data
      await loadRuns()
    }
  } catch (err: any) {
    bannerNotice.value = {
      tone: 'error',
      text: err?.message || '发起评测失败，请确认数据集已导入且当前账号具备管理员权限。',
    }
  } finally {
    startingRun.value = false
  }
}

async function handleCompareRuns() {
  if (!canCompare.value) {
    MessagePlugin.warning('请选择两个不同的评测版本进行对比')
    return
  }
  comparing.value = true
  bannerNotice.value = null
  try {
    const resp = await compareEvaluationRuns(baseRunId.value, targetRunId.value)
    if (resp?.data) {
      comparisonResult.value = resp.data
    }
  } catch (err: any) {
    bannerNotice.value = {
      tone: 'error',
      text: err?.message || '跨版本回归对比计算失败，请确认两个评测任务均已完成。',
    }
  } finally {
    comparing.value = false
  }
}

onMounted(() => {
  loadRuns()
  loadSelectResources()
})
</script>

<style lang="less" scoped>
.cc-eval-studio {
  min-width: 0;
  > * { flex-shrink: 0; }
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: var(--app-space-6);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-5);
  background: linear-gradient(180deg, var(--cc-backdrop-start) 0%, var(--cc-backdrop-end) 100%);
}

.cc-studio-tabs {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-1);
  padding: 4px;
  border-radius: var(--app-radius-pill);
  background: color-mix(in srgb, var(--cc-card-bg) 82%, transparent);
  border: 1px solid var(--cc-hairline-strong);
  box-shadow: var(--cc-shadow-pill);
}

.cc-studio-tabs__pill {
  border: 0;
  background: transparent;
  padding: 6px 18px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-base);
  font-weight: 500;
  color: var(--cc-ink-2);
  cursor: pointer;
}

.cc-studio-tabs__pill.is-active {
  background: var(--td-brand-color);
  color: var(--cc-on-brand);
  font-weight: 600;
  box-shadow: var(--cc-shadow-pill);
}

.cc-eval-pane {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-5);
}

.cc-action-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-3);
  flex-wrap: wrap;
  padding: var(--app-space-3) var(--app-space-4);
  border-radius: var(--cc-radius-card);
  background: var(--cc-card-bg);
  border: 1px solid var(--cc-hairline);
  box-shadow: var(--cc-shadow-pill);
}

.cc-action-bar__left {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-action-bar__right {
  min-width: 240px;
}

.cc-filter-input {
  width: 260px;
}

.cc-studio-callout {
  padding: var(--app-space-3) var(--app-space-4);
  border-radius: var(--app-radius-md);
  font-size: var(--app-text-sm);
  line-height: 1.5;
}

.cc-studio-callout.is-info {
  background: var(--cc-sage-well);
  color: var(--cc-sage-ink);
}

.cc-studio-callout.is-warning {
  background: var(--cc-ochre-pill);
  color: var(--cc-ochre-ink);
}

.cc-studio-callout.is-error {
  background: var(--td-error-color-1);
  color: var(--td-error-color);
}

.cc-launch-card,
.cc-runs-panel,
.cc-detail-section {
  background: var(--cc-card-bg);
  border-radius: var(--cc-radius-panel);
  border: 1px solid var(--cc-hairline);
  box-shadow: var(--cc-shadow-panel);
  padding: var(--app-space-5) var(--app-space-6);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
}

.cc-launch-card__head,
.cc-runs-panel__header,
.cc-detail-section__head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--app-space-4);
  flex-wrap: wrap;
}

.cc-launch-card__eyebrow,
.cc-detail-section__eyebrow {
  display: inline-block;
  font-size: var(--app-text-2xs);
  font-weight: 600;
  color: var(--cc-sage-ink);
  margin-bottom: 2px;
}

.cc-launch-card__title,
.cc-runs-panel__title,
.cc-detail-section__title {
  margin: 0;
  font-size: var(--app-text-2xl);
  color: var(--cc-ink-1);
}

.cc-detail-section__sub {
  font-family: var(--app-font-family);
  font-size: var(--app-text-base);
  font-weight: 400;
  color: var(--cc-ink-3);
}

.cc-runs-panel__sub {
  margin: 4px 0 0;
  font-size: var(--app-text-sm);
  color: var(--cc-ink-2);
}

.cc-launch-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(230px, 1fr));
  gap: var(--app-space-4);
}

.cc-field-box {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-field-box--audit {
  padding: var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
  justify-content: center;
}

.cc-field-box__audit-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
}

.cc-field-box__label {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-field-box__hint {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
}

.cc-launch-card__foot {
  display: flex;
  justify-content: flex-end;
  gap: var(--app-space-2);
}

.cc-compare-controls {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-compare-controls__select {
  width: 210px;
}

.cc-compare-controls__vs {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--cc-ink-3);
}

.cc-empty-garden {
  padding: var(--app-space-8) var(--app-space-6);
  border-radius: var(--cc-radius-card);
  background: var(--cc-well-bg);
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--app-space-3);
}

.cc-empty-garden__pill {
  padding: 2px 10px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-xs);
  font-weight: 600;
}

.cc-empty-garden__title {
  margin: 0;
  font-size: var(--app-text-2xl);
  color: var(--cc-ink-1);
}

.cc-empty-garden__desc {
  overflow-wrap: anywhere;
  margin: 0;
  max-width: 680px;
  font-size: var(--app-text-base);
  line-height: 1.65;
  color: var(--cc-ink-2);
}

.cc-empty-garden__actions {
  display: flex;
  gap: var(--app-space-2);
  flex-wrap: wrap;
  margin-top: var(--app-space-1);
}

.cc-runs-table-wrap,
.cc-cases-table-wrap {
  width: 100%;
  overflow-x: auto;
  border-radius: var(--app-radius-md);
  border: 1px solid var(--cc-hairline);
}

.cc-runs-table,
.cc-cases-table {
  width: 100%;
  border-collapse: collapse;
  text-align: left;
  font-size: var(--app-text-sm);

  th {
    padding: var(--app-space-3) var(--app-space-4);
    background: var(--cc-well-bg);
    color: var(--cc-ink-2);
    font-size: var(--app-text-xs);
    font-weight: 600;
    border-bottom: 1px solid var(--cc-hairline);
    white-space: nowrap;
  }

  td {
    padding: var(--app-space-3) var(--app-space-4);
    border-bottom: 1px solid var(--cc-hairline);
    color: var(--cc-ink-1);
    vertical-align: middle;
  }

  tbody tr:last-child td {
    border-bottom: 0;
  }
}

.cc-runs-table__row {
  cursor: pointer;
  transition: background-color var(--app-motion-fast) var(--app-ease-out);
}

.cc-runs-table__row.is-selected {
  background: var(--cc-sage-well);
}

@media (hover: hover) and (pointer: fine) {
  .cc-runs-table__row:hover:not(.is-selected) {
    background: var(--cc-well-bg);
  }
}

.cc-run-id-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.cc-run-id-cell__tag {
  font-size: var(--app-text-base);
  color: var(--cc-ink-1);
}

.cc-run-id-cell__mono {
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
}

.cc-run-dataset-cell {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.cc-run-dataset-cell__id {
  font-weight: 500;
}

.cc-format-pill {
  display: inline-flex;
  align-self: flex-start;
  padding: 1px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-well-bg);
  color: var(--cc-ink-2);
  font-size: var(--app-text-2xs);
}

.cc-task-status {
  display: inline-flex;
  align-items: center;
  padding: 2px 10px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  white-space: nowrap;
  flex-shrink: 0;
}

.cc-task-status.is-success {
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
}

.cc-task-status.is-running {
  background: var(--cc-ochre-pill);
  color: var(--cc-ochre-ink);
}

.cc-task-status.is-danger {
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
}

.cc-task-status.is-pending {
  background: var(--cc-well-bg);
  color: var(--cc-ink-2);
}

.cc-runs-table__time {
  color: var(--cc-ink-2);
  font-size: var(--app-text-xs);
  white-space: nowrap;
}

.cc-role-btns {
  display: inline-flex;
  align-items: center;
  gap: var(--app-space-1);
  flex-wrap: nowrap;
  white-space: nowrap;
}

.cc-role-btn {
  border: 1px solid var(--cc-hairline-strong);
  background: var(--cc-card-bg);
  padding: 3px 10px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-2);
  cursor: pointer;
  white-space: nowrap;
  flex-shrink: 0;
}

.cc-role-btn.is-base {
  background: var(--cc-terracotta-soft);
  border-color: var(--cc-terracotta);
  color: var(--cc-terracotta-ink);
  font-weight: 600;
}

.cc-role-btn.is-target {
  background: var(--td-brand-color);
  border-color: var(--td-brand-color);
  color: var(--cc-on-brand);
  font-weight: 600;
}

.cc-compare-wrapper {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-compare-wrapper__close {
  display: flex;
  justify-content: flex-end;
}

.cc-kpi-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--app-space-4);
}

.cc-kpi-card {
  padding: var(--app-space-5);
  border-radius: var(--cc-radius-card);
  background: var(--cc-well-bg);
  border: 1px solid var(--cc-hairline);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-1);
}

.cc-kpi-card__label {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--cc-ink-2);
}

.cc-kpi-card__value {
  font-size: var(--app-text-4xl);
  line-height: 1.2;
  color: var(--td-brand-color);
}

.cc-kpi-card__note {
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-3);
  line-height: 1.45;
}

.cc-secondary-strip {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-4);
  flex-wrap: wrap;
  padding: var(--app-space-3) var(--app-space-4);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
}

.cc-secondary-strip__item {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  font-size: var(--app-text-sm);
  color: var(--cc-ink-1);

  .is-warn {
    color: var(--cc-terracotta-ink);
  }
}

.cc-secondary-strip__label {
  color: var(--cc-ink-2);
  font-size: var(--app-text-xs);
}

.cc-cases-card {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-3);
}

.cc-cases-card__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
}

.cc-cases-card__title {
  margin: 0;
  font-size: var(--app-text-lg);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-cases-card__count {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-3);
}

.cc-cases-empty {
  padding: var(--app-space-5);
  border-radius: var(--app-radius-md);
  background: var(--cc-well-bg);
  text-align: center;
  font-size: var(--app-text-sm);
  color: var(--cc-ink-3);
}

.cc-cases-table__row td {
  vertical-align: top;
}

.cc-cases-table__id {
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
  white-space: nowrap;
}

.cc-crop-tag {
  display: inline-flex;
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-well);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  white-space: nowrap;
}

.cc-cases-table__qa {
  max-width: 380px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.cc-cases-table__q {
  font-weight: 600;
  color: var(--cc-ink-1);
  line-height: 1.45;
}

.cc-cases-table__a {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
  line-height: 1.5;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.cc-verify-badge {
  display: inline-flex;
  padding: 2px 10px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-2xs);
  font-weight: 600;
  white-space: nowrap;
}

.cc-verify-badge.is-supported {
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
}

.cc-verify-badge.is-abstained {
  background: var(--cc-ochre-pill);
  color: var(--cc-ochre-ink);
}

.cc-verify-badge.is-unsupported {
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
}

.cc-verify-badge.is-neutral {
  background: var(--cc-well-bg);
  color: var(--cc-ink-2);
}

.cc-flag-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.cc-flag-pill {
  padding: 1px 7px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-2xs);
  white-space: nowrap;
}

.cc-flag-pill.is-ok {
  background: var(--cc-sage-well);
  color: var(--cc-sage-ink);
}

.cc-flag-pill.is-warn {
  background: var(--cc-ochre-pill);
  color: var(--cc-ochre-ink);
}

.cc-flag-pill.is-danger {
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
}

.cc-flag-pill.is-muted {
  background: var(--cc-well-bg);
  color: var(--cc-ink-3);
}

.cc-trace-toggle {
  border: 1px solid var(--cc-hairline-strong);
  background: var(--cc-well-bg);
  padding: 4px 10px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-2xs);
  font-weight: 500;
  color: var(--td-brand-color);
  cursor: pointer;
  white-space: nowrap;
}

.cc-trace-drawer-row td {
  background: var(--cc-well-bg);
  padding: var(--app-space-4);
}

.cc-trace-drawer {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
}

.cc-trace-answers {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--app-space-3);
}

.cc-trace-answers__col {
  padding: var(--app-space-3);
  border-radius: var(--app-radius-md);
  background: var(--cc-card-bg);
  border: 1px solid var(--cc-hairline);

  p {
    margin: 6px 0 0;
    font-size: var(--app-text-xs);
    line-height: 1.6;
    color: var(--cc-ink-1);
    white-space: pre-wrap;
  }
}

.cc-trace-answers__label {
  font-size: var(--app-text-2xs);
  font-weight: 600;
  color: var(--cc-ink-3);
}

.cc-waterfall {
  padding: var(--app-space-4);
  border-radius: var(--app-radius-md);
  background: var(--cc-card-bg);
  border: 1px solid var(--cc-hairline);
  display: flex;
  flex-direction: column;
  gap: var(--app-space-3);
}

.cc-waterfall__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
}

.cc-waterfall__title {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-waterfall__total {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
}

.cc-waterfall__empty {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-3);
}

.cc-waterfall__rows {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-waterfall__row {
  display: grid;
  grid-template-columns: 120px minmax(0, 1fr) 76px;
  align-items: center;
  gap: var(--app-space-3);
}

.cc-waterfall__stage-name {
  font-size: var(--app-text-xs);
  color: var(--cc-ink-2);
  white-space: nowrap;
}

.cc-waterfall__track {
  position: relative;
  height: 10px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-well-bg);
  overflow: hidden;
}

.cc-waterfall__bar {
  position: absolute;
  top: 0;
  bottom: 0;
  border-radius: var(--app-radius-pill);
  background: var(--td-brand-color);
}

.cc-waterfall__bar.is-error {
  background: var(--cc-terracotta);
}

.cc-waterfall__ms {
  text-align: right;
  font-size: var(--app-text-2xs);
  color: var(--cc-ink-2);
}

.cc-trace-meta {
  display: flex;
  flex-wrap: wrap;
  gap: var(--app-space-3);
}

.cc-trace-meta__group {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--app-space-1);
  font-size: var(--app-text-xs);
}

.cc-trace-meta__label {
  color: var(--cc-ink-3);
  font-weight: 500;
}

.cc-cite-chip,
.cc-doc-chip {
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);

  em {
    font-style: normal;
    color: var(--cc-terracotta-ink);
  }
}

.cc-conflict-chip {
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-terracotta-pill);
  color: var(--cc-terracotta-ink);
  font-size: var(--app-text-2xs);
}

@media (max-width: 960px) {
  .cc-kpi-grid,
  .cc-trace-answers {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 640px) {
  .cc-eval-studio { padding: var(--app-space-3); gap: var(--app-space-3); }
  .cc-studio-tabs { max-width: 100%; flex-wrap: wrap; border-radius: var(--app-radius-lg); }
  .cc-studio-tabs__pill { padding: 6px 10px; }
  .cc-action-bar__right, .cc-filter-input { width: 100%; min-width: 0; }
  .cc-launch-card, .cc-runs-panel, .cc-empty-garden { padding: var(--app-space-3); }
  .cc-launch-grid { grid-template-columns: minmax(0, 1fr); }
  .cc-launch-card__foot { flex-wrap: wrap; }
  .cc-empty-garden__actions { width: 100%; }
  .cc-empty-garden__actions > * { flex: 1 1 9rem; }
}

@media (prefers-reduced-motion: reduce) {
  .cc-runs-table__row {
    transition: none;
  }
}
</style>
