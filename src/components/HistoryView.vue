<script setup>
import { ref, computed, watch, onUnmounted } from 'vue'
import {
  History,
  Search,
  Server,
  Layers,
  Sparkles,
  Terminal,
  Clock,
  CheckCircle2,
  XCircle,
  Ban,
  RefreshCw,
  Folder,
  RotateCcw,
  ExternalLink,
  Copy,
  Check,
  X
} from 'lucide-vue-next'
import {
  normalizeHistoryStatus,
  getHistoryCategory,
  getHistoryCategoryLabel,
  getHistoryTitle,
  getHistoryDurationMs,
  formatDuration,
  getHistoryStepStats,
  getStepDurationRatio,
  filterHistory,
  groupHistoryByTime
} from '../history/historyHelpers.js'

const props = defineProps({
  history: { type: Array, default: () => [] },
  templates: { type: Array, default: () => [] },
  currentSession: { type: Object, default: null },
  jobUploads: { type: Object, default: () => new Map() },
  labels: { type: Object, default: () => ({}) },
  nodeCatalog: { type: Object, default: () => ({}) },
  transferPercent: { type: Function, required: true },
  formatSize: { type: Function, required: true }
})

const emit = defineEmits(['open-workflow', 'retry-job', 'open-dir', 'analyze-log'])

const STATUS_LABELS = {
  completed: '已完成',
  failed: '失败',
  canceled: '已停止',
  running: '执行中'
}

const TRACE_STATUS_LABELS = {
  running: '执行中',
  waiting: '等待确认',
  success: '完成',
  error: '失败',
  canceled: '已停止'
}

const categoryFilter = ref('all')
const statusFilter = ref('all')
const serverFilter = ref('all')
const searchQuery = ref('')
const selectedId = ref('')
const copiedStepKey = ref('')
let copyTimer

onUnmounted(() => {
  clearTimeout(copyTimer)
})

const categoryCounts = computed(() => {
  const counts = { all: props.history.length, workflow: 0, ai: 0, task: 0 }
  for (const job of props.history) {
    const cat = getHistoryCategory(job)
    counts[cat] = (counts[cat] || 0) + 1
  }
  return counts
})

const serverOptions = computed(() => {
  const seen = new Set()
  const list = []
  for (const job of props.history) {
    const name = job?.server
    if (name && !seen.has(name)) {
      seen.add(name)
      list.push(name)
    }
  }
  return list
})

const statusScopeItems = computed(() =>
  filterHistory(props.history, {
    category: categoryFilter.value,
    status: 'all',
    server: serverFilter.value,
    query: searchQuery.value
  })
)

const statusCounts = computed(() => {
  const counts = { all: statusScopeItems.value.length, completed: 0, failed: 0, canceled: 0, running: 0 }
  for (const job of statusScopeItems.value) {
    const st = normalizeHistoryStatus(job)
    counts[st] = (counts[st] || 0) + 1
  }
  return counts
})

const categoryChips = computed(() => {
  const items = [
    { key: 'all', label: '全部', count: categoryCounts.value.all },
    { key: 'workflow', label: '工作流', count: categoryCounts.value.workflow },
    { key: 'ai', label: 'AI 操作', count: categoryCounts.value.ai }
  ]
  if (categoryCounts.value.task > 0) {
    items.push({ key: 'task', label: '快捷任务', count: categoryCounts.value.task })
  }
  return items
})

const statusChips = computed(() => {
  const items = [
    { key: 'all', label: '全部状态', count: statusCounts.value.all },
    { key: 'completed', label: '已完成', count: statusCounts.value.completed },
    { key: 'failed', label: '失败', count: statusCounts.value.failed },
    { key: 'canceled', label: '已停止', count: statusCounts.value.canceled }
  ]
  if (statusCounts.value.running > 0) {
    items.push({ key: 'running', label: '执行中', count: statusCounts.value.running })
  }
  return items
})

const filteredHistory = computed(() =>
  filterHistory(props.history, {
    category: categoryFilter.value,
    status: statusFilter.value,
    server: serverFilter.value,
    query: searchQuery.value
  })
)

const groupedHistory = computed(() => groupHistoryByTime(filteredHistory.value))

const hasActiveFilters = computed(
  () =>
    categoryFilter.value !== 'all' ||
    statusFilter.value !== 'all' ||
    serverFilter.value !== 'all' ||
    searchQuery.value.trim() !== ''
)

watch(
  filteredHistory,
  list => {
    if (!list.some(item => item.id === selectedId.value)) {
      selectedId.value = list[0]?.id || ''
    }
  },
  { immediate: true }
)

const selectedJob = computed(
  () => filteredHistory.value.find(item => item.id === selectedId.value) || filteredHistory.value[0] || null
)

const selectedStatus = computed(() => (selectedJob.value ? normalizeHistoryStatus(selectedJob.value) : ''))
const selectedCategory = computed(() => (selectedJob.value ? getHistoryCategory(selectedJob.value) : ''))
const selectedDuration = computed(() => (selectedJob.value ? getHistoryDurationMs(selectedJob.value) : null))
const selectedStepStats = computed(() => (selectedJob.value ? getHistoryStepStats(selectedJob.value) : null))

const maxTraceDuration = computed(() => {
  if (selectedJob.value?.kind !== 'workflow' || !Array.isArray(selectedJob.value.trace)) return 0
  let max = 0
  for (const t of selectedJob.value.trace) {
    if (typeof t?.duration === 'number' && Number.isFinite(t.duration) && t.duration > max) {
      max = t.duration
    }
  }
  return max
})

function resetFilters() {
  categoryFilter.value = 'all'
  statusFilter.value = 'all'
  serverFilter.value = 'all'
  searchQuery.value = ''
}

function canOpenWorkflowCanvas(job) {
  if (!job || job.kind !== 'workflow') return false
  return !!(job.workflowSnapshot || props.templates.some(t => t.id === job.workflowId))
}

function canRetryJob(job) {
  if (!job || job.kind === 'workflow' || job.running) return false
  const results = Array.isArray(job.results) ? job.results : []
  const steps = Array.isArray(job.steps) ? job.steps : []
  return results.filter(r => r?.ok).length < steps.length
}

function categoryIcon(category) {
  if (category === 'workflow') return Layers
  if (category === 'ai') return Sparkles
  return Terminal
}

function statusIcon(status) {
  if (status === 'completed') return CheckCircle2
  if (status === 'failed') return XCircle
  if (status === 'running') return RefreshCw
  return Ban
}

function formatShortTime(timeValue) {
  const date = new Date(timeValue)
  if (Number.isNaN(date.getTime())) return '—'
  const now = new Date()
  const pad = n => String(n).padStart(2, '0')
  const sameDay =
    date.getFullYear() === now.getFullYear() &&
    date.getMonth() === now.getMonth() &&
    date.getDate() === now.getDate()
  if (sameDay) {
    return `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`
  }
  return `${pad(date.getMonth() + 1)}/${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

function formatFullTime(timeValue) {
  const date = new Date(timeValue)
  if (Number.isNaN(date.getTime())) return '—'
  return date.toLocaleString()
}

function ledgerSummaryMeta(job) {
  const stats = getHistoryStepStats(job)
  const durationMs = getHistoryDurationMs(job)
  const parts = [`${stats.total} 步`]
  if (durationMs != null) parts.push(formatDuration(durationMs))
  return parts.join(' · ')
}

function getErrorSnippet(job) {
  const status = normalizeHistoryStatus(job)
  if (status !== 'failed' && status !== 'canceled') return ''
  if (job?.error) return String(job.error)
  if (job?.kind === 'workflow' && Array.isArray(job.trace)) {
    const errored = job.trace.find(t => t?.error)
    if (errored?.error) return String(errored.error)
  }
  if (Array.isArray(job?.results)) {
    const failedResult = job.results.find(r => r && r.ok === false && r.output)
    if (failedResult?.output) return String(failedResult.output)
  }
  return ''
}

function traceTone(traceItem) {
  if (traceItem?.status === 'success') return 'completed'
  if (traceItem?.status === 'error') return 'failed'
  if (traceItem?.status === 'running' || traceItem?.status === 'waiting') return 'running'
  return 'canceled'
}

function stepStatusInfo(job, stepIndex) {
  if (props.jobUploads.has(`${job.id}:${stepIndex}`)) {
    return { label: '上传中', tone: 'running' }
  }
  const result = job.results?.[stepIndex]
  if (result?.ok) return { label: '完成', tone: 'completed' }
  if (result) return { label: '失败', tone: 'failed' }
  if (job.running) return { label: '等待结果', tone: 'running' }
  return { label: '待执行', tone: 'canceled' }
}

function resolveOpenDir(step) {
  if (!step?.dest) return '/'
  return step.op === 'extract' ? step.dest : step.dest.replace(/\/[^/]+$/, '') || '/'
}

async function copyOutput(key, text) {
  if (!text) return
  try {
    await navigator.clipboard?.writeText(String(text))
    copiedStepKey.value = key
    clearTimeout(copyTimer)
    copyTimer = setTimeout(() => {
      copiedStepKey.value = ''
    }, 1500)
  } catch {}
}
</script>

<template>
  <div class="hist-page">
    <div class="pane-head hist-head">
      <span class="hist-title-group">
        <History :size="17" />
        <span>运行历史</span>
        <small v-if="history.length" class="hist-total-badge">{{ history.length }} 条</small>
      </span>
      <div v-if="history.length" class="hist-toolbar-controls">
        <label class="hist-search-box">
          <Search :size="14" />
          <input
            v-model="searchQuery"
            type="text"
            placeholder="搜索名称、服务器、命令或报错"
            aria-label="搜索运行历史"
          />
          <button
            v-if="searchQuery"
            type="button"
            class="hist-search-clear"
            title="清空搜索"
            aria-label="清空搜索"
            @click="searchQuery = ''"
          >
            <X :size="13" />
          </button>
        </label>
        <select v-model="serverFilter" class="hist-server-select" aria-label="按服务器筛选">
          <option value="all">全部服务器</option>
          <option v-for="srv in serverOptions" :key="srv" :value="srv">{{ srv }}</option>
        </select>
      </div>
    </div>

    <div v-if="history.length" class="hist-filter-bar">
      <div class="hist-filter-group" role="group" aria-label="按来源分类">
        <button
          v-for="chip in categoryChips"
          :key="chip.key"
          type="button"
          class="xfer-filter-chip hist-chip"
          :class="{ active: categoryFilter === chip.key }"
          @click="categoryFilter = chip.key"
        >
          <component :is="categoryIcon(chip.key)" v-if="chip.key !== 'all'" :size="12" />
          <span>{{ chip.label }}</span>
          <small class="hist-chip-count">{{ chip.count }}</small>
        </button>
      </div>

      <div class="hist-filter-group" role="group" aria-label="按执行状态筛选">
        <button
          v-for="chip in statusChips"
          :key="chip.key"
          type="button"
          class="xfer-filter-chip hist-chip"
          :class="{ active: statusFilter === chip.key }"
          :data-status="chip.key === 'all' ? undefined : chip.key"
          @click="statusFilter = chip.key"
        >
          <span>{{ chip.label }}</span>
          <small class="hist-chip-count">{{ chip.count }}</small>
        </button>
        <button v-if="hasActiveFilters" type="button" class="hist-reset-btn" @click="resetFilters">
          重置筛选
        </button>
      </div>
    </div>

    <div v-if="!history.length" class="hist-empty">
      <History :size="36" :stroke-width="1.4" />
      <h3>暂无运行历史</h3>
      <p>执行 AI 操作或运行工作流后，每一步的结果、耗时与输出都会保存在这里。</p>
    </div>

    <div v-else-if="!filteredHistory.length" class="hist-empty">
      <Search :size="32" :stroke-width="1.4" />
      <h3>没有匹配的运行记录</h3>
      <p>尝试切换分类、状态或调整搜索关键词。</p>
      <button type="button" class="btn-outline" @click="resetFilters">重置筛选</button>
    </div>

    <div v-else class="hist-split">
      <!-- Left Ledger -->
      <aside class="scroll hist-ledger" aria-label="运行历史列表">
        <section v-for="group in groupedHistory" :key="group.key" class="hist-group">
          <div class="hist-group-head">
            <span>{{ group.label }}</span>
            <small>{{ group.items.length }}</small>
          </div>
          <button
            v-for="j in group.items"
            :key="j.id"
            type="button"
            class="hist-item"
            :class="{ active: selectedJob?.id === j.id }"
            :data-status="normalizeHistoryStatus(j)"
            @click="selectedId = j.id"
          >
            <div class="hist-item-top">
              <strong :title="getHistoryTitle(j)">{{ getHistoryTitle(j) }}</strong>
              <span class="hist-status-pill" :data-status="normalizeHistoryStatus(j)">
                <RefreshCw v-if="normalizeHistoryStatus(j) === 'running'" :size="11" class="connection-spinner" />
                {{ STATUS_LABELS[normalizeHistoryStatus(j)] }}
              </span>
            </div>
            <div class="hist-item-meta">
              <span class="hist-cat-tag" :data-category="getHistoryCategory(j)">
                {{ getHistoryCategoryLabel(getHistoryCategory(j)) }}
              </span>
              <span class="hist-item-server" :title="j.server">{{ j.server }}</span>
              <span class="hist-item-steps">{{ ledgerSummaryMeta(j) }}</span>
            </div>
            <div class="hist-item-foot">
              <time>{{ formatShortTime(j.time) }}</time>
              <span v-if="getErrorSnippet(j)" class="hist-item-error" :title="getErrorSnippet(j)">
                {{ getErrorSnippet(j) }}
              </span>
            </div>
          </button>
        </section>
      </aside>

      <!-- Right Detail Timeline -->
      <section v-if="selectedJob" class="scroll hist-detail" aria-label="运行详情时间线">
        <header class="hist-detail-head">
          <div class="hist-detail-title-block">
            <div class="hist-detail-heading">
              <h2>{{ getHistoryTitle(selectedJob) }}</h2>
              <span class="hist-status-pill" :data-status="selectedStatus">
                <component
                  :is="statusIcon(selectedStatus)"
                  :size="12"
                  :class="{ 'connection-spinner': selectedStatus === 'running' }"
                />
                {{ STATUS_LABELS[selectedStatus] }}
              </span>
            </div>
            <div class="hist-detail-meta">
              <span class="hist-cat-tag" :data-category="selectedCategory">
                <component :is="categoryIcon(selectedCategory)" :size="12" />
                {{ getHistoryCategoryLabel(selectedCategory) }}
              </span>
              <span class="hist-meta-chip"><Server :size="12" /> {{ selectedJob.server }}</span>
              <span class="hist-meta-chip"><Clock :size="12" /> {{ formatFullTime(selectedJob.time) }}</span>
              <span v-if="selectedDuration != null" class="hist-meta-chip hist-mono">
                总耗时 {{ formatDuration(selectedDuration) }}
              </span>
              <span v-if="selectedStepStats" class="hist-meta-chip">
                步骤 {{ selectedStepStats.succeeded }}/{{ selectedStepStats.total }} 成功
                <template v-if="selectedStepStats.failed"> · {{ selectedStepStats.failed }} 失败</template>
              </span>
            </div>
          </div>

          <div class="hist-detail-actions">
            <button
              v-if="canOpenWorkflowCanvas(selectedJob)"
              type="button"
              class="primary"
              @click="emit('open-workflow', selectedJob)"
            >
              <ExternalLink :size="14" /> 在画布中查看
            </button>
            <button
              v-else-if="canRetryJob(selectedJob)"
              type="button"
              class="btn-outline"
              @click="emit('retry-job', selectedJob)"
            >
              <RotateCcw :size="14" /> 重试剩余步骤
            </button>
          </div>
        </header>

        <div v-if="selectedJob.error" class="hist-error-banner" role="alert">
          <XCircle :size="15" />
          <span>{{ selectedJob.error }}</span>
        </div>

        <div class="hist-timeline">
          <template v-if="selectedJob.kind === 'workflow'">
            <p v-if="!(selectedJob.trace && selectedJob.trace.length)" class="muted">
              暂无步骤执行记录。
            </p>
            <div
              v-for="(t, ti) in selectedJob.trace || []"
              :key="ti"
              class="hist-step"
              :data-status="traceTone(t)"
            >
              <span class="hist-step-dot" :data-status="traceTone(t)" aria-hidden="true"></span>
              <div class="hist-step-card">
                <div class="hist-step-head">
                  <div class="hist-step-title">
                    <span class="hist-step-index">{{ ti + 1 }}</span>
                    <strong>{{ t.title || nodeCatalog[t.type]?.label || t.type }}</strong>
                    <span class="hist-step-status" :data-status="traceTone(t)">
                      {{ TRACE_STATUS_LABELS[t.status] || t.status }}
                    </span>
                  </div>
                  <div v-if="t.duration != null" class="hist-step-duration">
                    <span v-if="maxTraceDuration > 0" class="hist-duration-track" aria-hidden="true">
                      <i
                        class="hist-duration-bar"
                        :data-status="traceTone(t)"
                        :style="{ width: getStepDurationRatio(t.duration, maxTraceDuration) + '%' }"
                      ></i>
                    </span>
                    <small class="hist-mono">{{ formatDuration(t.duration) }}</small>
                  </div>
                </div>

                <p v-if="t.error" class="hist-step-error">{{ t.error }}</p>

                <div v-if="t.output && (t.output.output || t.output.text)" class="hist-step-output-wrap">
                  <pre class="hist-output-pre">{{ t.output.output || t.output.text }}</pre>
                  <button
                    type="button"
                    class="hist-copy-btn"
                    :title="copiedStepKey === `wf-${selectedJob.id}-${ti}` ? '已复制' : '复制输出'"
                    @click="copyOutput(`wf-${selectedJob.id}-${ti}`, t.output.output || t.output.text)"
                  >
                    <Check v-if="copiedStepKey === `wf-${selectedJob.id}-${ti}`" :size="12" />
                    <Copy v-else :size="12" />
                    {{ copiedStepKey === `wf-${selectedJob.id}-${ti}` ? '已复制' : '复制' }}
                  </button>
                </div>
              </div>
            </div>
          </template>

          <template v-else>
            <p v-if="!(selectedJob.steps && selectedJob.steps.length)" class="muted">
              暂无步骤执行记录。
            </p>
            <div
              v-for="(s, i) in selectedJob.steps || []"
              :key="i"
              class="hist-step"
              :data-status="stepStatusInfo(selectedJob, i).tone"
            >
              <span
                class="hist-step-dot"
                :data-status="stepStatusInfo(selectedJob, i).tone"
                aria-hidden="true"
              ></span>
              <div class="hist-step-card">
                <div class="hist-step-head">
                  <div class="hist-step-title">
                    <span class="hist-step-index">{{ i + 1 }}</span>
                    <strong>{{ labels[s.op] || s.op }}</strong>
                    <span class="hist-step-status" :data-status="stepStatusInfo(selectedJob, i).tone">
                      {{ stepStatusInfo(selectedJob, i).label }}
                    </span>
                  </div>
                  <button
                    v-if="
                      selectedJob.results?.[i]?.ok &&
                      s.dest &&
                      currentSession?.server.id === selectedJob.serverId &&
                      !currentSession.closed
                    "
                    type="button"
                    class="btn-outline hist-step-action-btn"
                    @click="emit('open-dir', resolveOpenDir(s))"
                  >
                    <Folder :size="12" /> 打开目录
                  </button>
                </div>

                <pre v-if="s.op === 'command'" class="hist-cmd-pre">{{ s.command }}</pre>
                <code v-else-if="s.dest || s.source" class="hist-path-code">{{ s.dest || s.source }}</code>

                <div v-if="jobUploads.has(selectedJob.id + ':' + i)" class="history-upload-progress">
                  <progress
                    :value="transferPercent(jobUploads.get(selectedJob.id + ':' + i))"
                    max="100"
                    aria-label="上传进度"
                  ></progress>
                  <small>
                    {{ transferPercent(jobUploads.get(selectedJob.id + ':' + i)) }}% ·
                    {{ formatSize(jobUploads.get(selectedJob.id + ':' + i).bytes) }} /
                    {{ formatSize(jobUploads.get(selectedJob.id + ':' + i).size) }}
                  </small>
                </div>

                <div v-if="selectedJob.results?.[i]?.output" class="hist-step-output-wrap">
                  <pre class="hist-output-pre">{{ selectedJob.results[i].output }}</pre>
                  <button
                    v-if="s.op === 'tail' && selectedJob.results[i]?.ok"
                    type="button"
                    class="btn-outline hist-analyze-btn"
                    @mousedown.prevent
                    @click="emit('analyze-log', $event)"
                  >
                    <Sparkles :size="12" /> 分析所选日志
                  </button>
                  <button
                    type="button"
                    class="hist-copy-btn"
                    :title="copiedStepKey === `job-${selectedJob.id}-${i}` ? '已复制' : '复制输出'"
                    @click="copyOutput(`job-${selectedJob.id}-${i}`, selectedJob.results[i].output)"
                  >
                    <Check v-if="copiedStepKey === `job-${selectedJob.id}-${i}`" :size="12" />
                    <Copy v-else :size="12" />
                    {{ copiedStepKey === `job-${selectedJob.id}-${i}` ? '已复制' : '复制' }}
                  </button>
                </div>
              </div>
            </div>
          </template>
        </div>
      </section>
    </div>
  </div>
</template>
