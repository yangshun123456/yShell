<script setup>
import { computed, ref } from 'vue'
import {
  Play,
  Square,
  RefreshCw,
  Check,
  AlertCircle,
  ShieldCheck,
  FolderOpen,
  X,
  Server
} from 'lucide-vue-next'
import { NODE_CATALOG, getNodeType, workflowNeedsSsh } from './schema.js'

const props = defineProps({
  workflow: { type: Object, required: true },
  inputs: { type: Object, required: true },
  servers: { type: Array, default: () => [] },
  currentSession: { type: Object, default: null },
  running: { type: Boolean, default: false },
  runStatus: { type: String, default: 'idle' },
  runDuration: { type: Number, default: 0 },
  runError: { type: String, default: '' },
  traceList: { type: Array, default: () => [] },
  finalOutputs: { type: Object, default: () => ({}) },
  pendingApproval: { type: Object, default: null },
  pickLocalFile: { type: Function, required: true }
})

const emit = defineEmits(['start-run', 'stop-run', 'approve', 'focus-node', 'close'])

const expandedIds = ref(new Set())

const startNode = computed(() =>
  (props.workflow?.nodes || []).find(n => getNodeType(n) === 'start')
)
const variables = computed(() => startNode.value?.data?.variables || [])
const needsSsh = computed(() => workflowNeedsSsh(props.workflow))

const boundServer = computed(() =>
  props.workflow?.serverId
    ? props.servers.find(s => s.id === props.workflow.serverId)
    : null
)

const sessionReady = computed(() => {
  if (props.workflow?.serverId) {
    return !!(props.currentSession && !props.currentSession.closed && props.currentSession.server.id === props.workflow.serverId)
  }
  if (!needsSsh.value) return true
  return !!(props.currentSession && !props.currentSession.closed)
})

const serverStatusText = computed(() => {
  if (props.workflow?.serverId) {
    if (!props.currentSession || props.currentSession.closed) {
      return boundServer.value
        ? `请先连接绑定服务器：${boundServer.value.name}`
        : '请先连接该工作流绑定的服务器'
    }
    if (props.workflow.serverId !== props.currentSession.server.id) {
      return `当前会话为 ${props.currentSession.server.name}，此工作流绑定了 ${boundServer.value?.name || '其他服务器'}`
    }
    return `绑定服务器：${props.currentSession.server.name} (${props.currentSession.server.host})`
  }
  if (!needsSsh.value) return '无需连接服务器（纯 AI / HTTP 工作流）'
  if (!props.currentSession || props.currentSession.closed) return '请先在工作台连接一台目标服务器'
  return `目标服务器：${props.currentSession.server.name} (${props.currentSession.server.host})`
})

const finalOutputEntries = computed(() => Object.entries(props.finalOutputs || {}))

function toggleExpand(key) {
  if (expandedIds.value.has(key)) expandedIds.value.delete(key)
  else expandedIds.value.add(key)
}

async function pickVarFile(key) {
  const file = await props.pickLocalFile()
  if (file) props.inputs[key] = file
}

function formatDuration(ms) {
  if (!Number.isFinite(ms)) return ''
  return ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`
}

function formatOutput(output) {
  if (output === undefined || output === null) return ''
  if (typeof output === 'string') return output
  return JSON.stringify(output, null, 2)
}

function formatBytes(bytes) {
  const n = Number(bytes || 0)
  if (!Number.isFinite(n) || n <= 0) return '0 B'
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  if (n < 1024 * 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MB`
  return `${(n / (1024 * 1024 * 1024)).toFixed(2)} GB`
}

function statusText(status) {
  return (
    {
      running: '执行中',
      waiting: '等待确认',
      success: '完成',
      error: '失败',
      canceled: '已停止'
    }[status] || status
  )
}
</script>

<template>
  <aside class="wf-drawer wf-run-drawer" aria-label="运行与调试面板">
    <div class="wf-drawer-head">
      <div class="wf-drawer-title">
        <span class="wf-node-icon" style="--wf-accent: #6bf1d0">
          <Play :size="15" />
        </span>
        <div>
          <strong>运行工作流</strong>
          <small>实时节点追踪与调试</small>
        </div>
      </div>
      <button type="button" title="返回编辑" :disabled="running" @click="emit('close')">
        <X :size="16" />
      </button>
    </div>

    <div class="wf-drawer-body">
      <div class="wf-run-server" :class="{ warn: !sessionReady, local: !workflow?.serverId && !needsSsh }">
        <Server :size="14" />
        <span>{{ serverStatusText }}</span>
      </div>

      <form class="wf-run-form" @submit.prevent="emit('start-run')">
        <template v-if="variables.length">
          <div class="wf-section-head"><span>运行参数</span></div>
          <div v-for="v in variables" :key="v.key" class="wf-field">
            <label>
              {{ v.label || v.key }}
              <span v-if="v.required" class="wf-req">*</span>
            </label>
            <div v-if="v.type === 'file'" class="inline">
              <input
                v-model="inputs[v.key]"
                :disabled="running"
                :required="v.required"
                placeholder="选择本地文件"
              />
              <button type="button" :disabled="running" @click="pickVarFile(v.key)">
                <FolderOpen :size="14" />
              </button>
            </div>
            <select
              v-else-if="v.type === 'select'"
              v-model="inputs[v.key]"
              :disabled="running"
              :required="v.required"
            >
              <option value="" disabled>请选择</option>
              <option v-for="opt in v.options || []" :key="opt" :value="opt">{{ opt }}</option>
            </select>
            <input
              v-else-if="v.type === 'number'"
              v-model="inputs[v.key]"
              type="number"
              :disabled="running"
              :required="v.required"
              :placeholder="v.defaultValue !== '' ? String(v.defaultValue) : '输入数字'"
            />
            <input
              v-else
              v-model="inputs[v.key]"
              :disabled="running"
              :required="v.required"
              :placeholder="v.type === 'path' ? '/绝对路径' : (v.defaultValue || '请输入')"
            />
          </div>
        </template>

        <div class="wf-run-actions">
          <button
            v-if="running"
            type="button"
            class="wf-stop-btn"
            @click="emit('stop-run')"
          >
            <Square :size="13" fill="currentColor" /> 停止运行
          </button>
          <button
            v-else
            type="submit"
            class="primary wf-start-btn"
            :disabled="!sessionReady"
          >
            <Play :size="14" /> {{ runStatus === 'idle' ? '开始运行' : '重新运行' }}
          </button>
        </div>
      </form>

      <div v-if="pendingApproval" class="wf-approval-card" role="alert">
        <div class="wf-approval-head">
          <ShieldCheck :size="16" />
          <strong>{{ pendingApproval.title }}</strong>
        </div>
        <p>{{ pendingApproval.message }}</p>
        <div class="wf-approval-btns">
          <button type="button" class="primary" @click="emit('approve', true)">
            继续执行
          </button>
          <button type="button" class="danger" @click="emit('approve', false)">
            终止工作流
          </button>
        </div>
      </div>

      <div v-if="runStatus !== 'idle'" class="wf-run-summary" :data-status="runStatus">
        <div class="wf-run-summary-left">
          <RefreshCw v-if="runStatus === 'running'" :size="14" class="connection-spinner" />
          <Check v-else-if="runStatus === 'completed'" :size="14" />
          <AlertCircle v-else :size="14" />
          <strong>
            {{
              {
                running: '工作流执行中…',
                completed: '工作流执行完成',
                failed: '工作流执行失败',
                canceled: '工作流已停止'
              }[runStatus]
            }}
          </strong>
        </div>
        <small v-if="runDuration">{{ formatDuration(runDuration) }}</small>
      </div>
      <p v-if="runError" class="danger wf-run-err">{{ runError }}</p>

      <div v-if="finalOutputEntries.length" class="wf-final-outputs">
        <div class="wf-section-head"><span>最终输出</span></div>
        <div v-for="[k, val] in finalOutputEntries" :key="k" class="wf-final-item">
          <small>{{ k }}</small>
          <pre>{{ formatOutput(val) }}</pre>
        </div>
      </div>

      <div v-if="traceList.length" class="wf-trace-section">
        <div class="wf-section-head"><span>节点执行轨迹 ({{ traceList.length }})</span></div>
        <div
          v-for="(item, idx) in traceList"
          :key="item.nodeId + '_' + idx"
          class="wf-trace-card"
          :data-status="item.status"
          @click="emit('focus-node', item.nodeId)"
        >
          <div class="wf-trace-head">
            <span class="wf-trace-title">
              {{ idx + 1 }}. {{ item.title || NODE_CATALOG[item.type]?.label || item.type }}
            </span>
            <span class="wf-trace-badge" :data-status="item.status">
              {{ statusText(item.status) }}
              <template v-if="item.duration != null">· {{ formatDuration(item.duration) }}</template>
            </span>
          </div>
          <p v-if="item.error" class="danger wf-trace-err">{{ item.error }}</p>
          <div v-if="item.status === 'running' && item.progress" class="wf-trace-progress">
            <progress
              :value="item.progress.indeterminate ? null : item.progress.percent"
              max="100"
              aria-label="节点执行进度"
            ></progress>
            <div class="wf-trace-progress-meta">
              <span>{{ item.progress.label }}</span>
              <strong v-if="!item.progress.indeterminate && item.progress.size > 0">
                {{ item.progress.percent }}% · {{ formatBytes(item.progress.bytes) }} / {{ formatBytes(item.progress.size) }}
              </strong>
              <strong v-else-if="!item.progress.indeterminate">
                {{ item.progress.percent }}%
              </strong>
            </div>
          </div>
          <pre v-if="item.streamText && item.status === 'running'" class="wf-trace-pre">{{ item.streamText }}</pre>
          <template v-else-if="item.output && Object.keys(item.output).length">
            <button
              type="button"
              class="wf-trace-toggle"
              @click.stop="toggleExpand(item.nodeId + '_' + idx)"
            >
              {{ expandedIds.has(item.nodeId + '_' + idx) ? '收起输出' : '查看节点输出' }}
            </button>
            <pre v-if="expandedIds.has(item.nodeId + '_' + idx)" class="wf-trace-pre">{{
              item.output.output || item.output.text || formatOutput(item.output)
            }}</pre>
          </template>
        </div>
      </div>
    </div>
  </aside>
</template>
