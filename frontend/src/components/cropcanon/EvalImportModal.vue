<template>
  <t-dialog
    :visible="visible"
    header="导入农学基准评测数据集"
    width="680px"
    :confirm-btn="null"
    :cancel-btn="null"
    destroy-on-close
    @close="closeModal"
  >
    <div class="cc-import-modal">
      <p class="cc-import-modal__lead">
        导入的数据集将按当前工作空间租户隔离持久化，支持 JSON 数组或逐行 JSONL 格式，单次提交上限为 32 MiB。
      </p>

      <!-- 数据集标识 -->
      <div class="cc-field">
        <label class="cc-field__label" for="cc-eval-dataset-id">数据集标识</label>
        <t-input
          id="cc-eval-dataset-id"
          v-model="datasetId"
          placeholder="例如：sugarcane-bench-2026"
          :disabled="submitting"
        />
      </div>

      <!-- 评测集格式选择 -->
      <div class="cc-field">
        <div class="cc-field__row">
          <span class="cc-field__label">基准评测集格式</span>
          <button
            type="button"
            class="cc-link-btn cc-pressable"
            :disabled="submitting"
            @click="fillSampleCases"
          >
            填入当前格式示例样本
          </button>
        </div>

        <div class="cc-format-grid" role="radiogroup" aria-label="基准评测集格式">
          <button
            v-for="opt in DATASET_FORMAT_OPTIONS"
            :key="opt.value"
            type="button"
            role="radio"
            :aria-checked="selectedFormat === opt.value"
            class="cc-format-card cc-pressable"
            :class="{ 'is-selected': selectedFormat === opt.value }"
            :disabled="submitting"
            @click="selectedFormat = opt.value"
          >
            <div class="cc-format-card__top">
              <span class="cc-format-card__name">{{ opt.label }}</span>
              <span class="cc-format-card__badge">{{ opt.badge }}</span>
            </div>
            <span class="cc-format-card__desc">{{ opt.description }}</span>
          </button>
        </div>
      </div>

      <!-- 文件读取或直接粘贴 -->
      <div class="cc-field">
        <div class="cc-field__row">
          <label class="cc-field__label" for="cc-eval-payload">样本内容（JSONL / JSON）</label>
          <div class="cc-upload-trigger">
            <input
              ref="fileInputRef"
              type="file"
              accept=".jsonl,.json,.txt"
              class="cc-upload-trigger__input"
              @change="handleFileSelect"
            />
            <t-button
              size="small"
              variant="outline"
              :disabled="submitting"
              @click="triggerFileChoose"
            >
              读取本地 JSONL / JSON 文件
            </t-button>
          </div>
        </div>

        <t-textarea
          id="cc-eval-payload"
          v-model="rawPayload"
          :autosize="{ minRows: 6, maxRows: 12 }"
          placeholder="每行粘贴一条 JSON 样本，或粘贴完整 JSON 数组..."
          :disabled="submitting"
        />

        <!-- 32 MiB 体积计量与样本校验反馈 -->
        <div class="cc-budget-bar cc-tabular">
          <span :class="{ 'is-over': !byteBudget.ok }">
            {{ byteBudget.message }}
          </span>
          <span v-if="parsedPreview.ok" class="cc-budget-bar__ok">
            已识别 {{ parsedPreview.estimatedCount }} 条评测样本
          </span>
          <span v-else-if="rawPayload.trim()" class="cc-budget-bar__err">
            {{ parsedPreview.error }}
          </span>
        </div>
      </div>

      <div v-if="errorMessage" class="cc-error-callout" role="alert">
        {{ errorMessage }}
      </div>

      <footer class="cc-import-modal__footer">
        <t-button variant="outline" :disabled="submitting" @click="closeModal">
          取消
        </t-button>
        <t-button
          theme="primary"
          :loading="submitting"
          :disabled="!parsedPreview.ok"
          @click="submitImport"
        >
          确认导入数据集
        </t-button>
      </footer>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { importEvaluationDataset, type BenchDatasetFormat } from '@/api/cropcanon'
import {
  DATASET_FORMAT_OPTIONS,
  MAX_EVALUATION_BODY_BYTES,
  formatByteSize,
  parseAndValidateDatasetInput,
  validatePayloadByteBudget,
} from '@/views/evaluation/evaluationHelpers'

const props = defineProps<{
  visible: boolean
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'imported', payload: { datasetId: string; format: BenchDatasetFormat; count: number }): void
}>()

const datasetId = ref('sugarcane-bench-v1')
const selectedFormat = ref<BenchDatasetFormat>('SugarcaneLit')
const rawPayload = ref('')
const errorMessage = ref('')
const submitting = ref(false)
const fileInputRef = ref<HTMLInputElement | null>(null)

const byteBudget = computed(() => validatePayloadByteBudget(rawPayload.value))
const parsedPreview = computed(() =>
  parseAndValidateDatasetInput(rawPayload.value, datasetId.value, selectedFormat.value),
)

function closeModal() {
  if (submitting.value) return
  emit('update:visible', false)
}

function triggerFileChoose() {
  fileInputRef.value?.click()
}

function fillSampleCases() {
  errorMessage.value = ''
  const matched = DATASET_FORMAT_OPTIONS.find((item) => item.value === selectedFormat.value)
  if (!matched) return
  rawPayload.value = matched.sampleHint
  if (!datasetId.value.trim()) {
    datasetId.value = `${selectedFormat.value.toLowerCase()}-bench`
  }
}

async function handleFileSelect(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return

  errorMessage.value = ''
  if (file.size > MAX_EVALUATION_BODY_BYTES) {
    errorMessage.value = `所选文件体积为 ${formatByteSize(file.size)}，超出 32 MiB 安全上限，请拆分后导入。`
    return
  }

  try {
    const text = await file.text()
    const check = validatePayloadByteBudget(text)
    if (!check.ok) {
      errorMessage.value = check.message
      return
    }
    rawPayload.value = text
    if (!datasetId.value.trim()) {
      const stem = file.name.replace(/\.[^.]+$/, '').replace(/[^A-Za-z0-9._-]/g, '-')
      if (stem) datasetId.value = stem
    }
  } catch {
    errorMessage.value = '读取本地文件失败，请确认文件编码为 UTF-8。'
  }
}

async function submitImport() {
  errorMessage.value = ''
  const check = parsedPreview.value
  if (!check.ok || !check.request) {
    errorMessage.value = check.error || '请检查数据集标识与样本格式。'
    return
  }

  submitting.value = true
  try {
    const resp = await importEvaluationDataset(check.request)
    const count = Number(resp?.data?.count ?? check.estimatedCount)
    MessagePlugin.success(`数据集「${check.request.dataset_id}」导入成功（共 ${count} 条样本）`)
    emit('imported', {
      datasetId: check.request.dataset_id,
      format: selectedFormat.value,
      count,
    })
    rawPayload.value = ''
    if (props.visible) {
      emit('update:visible', false)
    }
  } catch (err: any) {
    errorMessage.value = err?.message || '导入数据集失败，请检查管理员权限或后端服务连接。'
  } finally {
    submitting.value = false
  }
}
</script>

<style lang="less" scoped>
.cc-import-modal {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-4);
}

.cc-import-modal__lead {
  margin: 0;
  font-size: var(--app-text-sm);
  line-height: 1.6;
  color: var(--cc-ink-2);
}

.cc-field {
  display: flex;
  flex-direction: column;
  gap: var(--app-space-2);
}

.cc-field__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  flex-wrap: wrap;
}

.cc-field__label {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-link-btn {
  border: 0;
  background: transparent;
  padding: 2px 6px;
  border-radius: var(--app-radius-xs);
  color: var(--td-brand-color);
  font-size: var(--app-text-xs);
  font-weight: 500;
  cursor: pointer;
}

.cc-format-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--app-space-2);
}

.cc-format-card {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--app-space-1);
  padding: var(--app-space-3);
  border-radius: var(--app-radius-md);
  border: 1px solid var(--cc-hairline-strong);
  background: var(--cc-well-bg);
  text-align: left;
  cursor: pointer;
}

.cc-format-card.is-selected {
  background: var(--cc-sage-well);
  border-color: var(--td-brand-color);
  box-shadow: var(--cc-shadow-pill);
}

.cc-format-card__top {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
}

.cc-format-card__name {
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--cc-ink-1);
}

.cc-format-card__badge {
  padding: 1px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--cc-sage-pill);
  color: var(--cc-sage-ink);
  font-size: var(--app-text-2xs);
  font-weight: 500;
}

.cc-format-card__desc {
  font-size: var(--app-text-xs);
  line-height: 1.5;
  color: var(--cc-ink-2);
}

.cc-upload-trigger__input {
  display: none;
}

.cc-budget-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--app-space-2);
  flex-wrap: wrap;
  font-size: var(--app-text-xs);
  color: var(--cc-ink-3);
}

.cc-budget-bar .is-over,
.cc-budget-bar__err {
  color: var(--td-error-color);
  font-weight: 500;
}

.cc-budget-bar__ok {
  color: var(--cc-sage-ink);
  font-weight: 500;
}

.cc-error-callout {
  padding: var(--app-space-3) var(--app-space-4);
  border-radius: var(--app-radius-md);
  background: var(--td-error-color-1);
  border: 1px solid var(--td-error-color-3);
  color: var(--td-error-color);
  font-size: var(--app-text-sm);
}

.cc-import-modal__footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: var(--app-space-2);
  padding-top: var(--app-space-2);
}

@media (max-width: 640px) {
  .cc-format-grid {
    grid-template-columns: 1fr;
  }
}
</style>
