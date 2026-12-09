<script setup>
import { computed } from 'vue'
import { Handle, Position } from '@vue-flow/core'
import { Check, AlertCircle, RefreshCw, ShieldCheck } from 'lucide-vue-next'
import { NODE_CATALOG, CATEGORY_META, getNodeType } from './schema.js'

const props = defineProps({
  node: { type: Object, required: true },
  runState: { type: Object, default: null }
})

const nodeType = computed(() => getNodeType(props.node))
const meta = computed(() => NODE_CATALOG[nodeType.value] || {})
const categoryColor = computed(() => CATEGORY_META[meta.value.category]?.color || '#6bf1d0')
const data = computed(() => props.node.data || {})

const statusLabel = computed(() => {
  const s = props.runState?.status
  if (!s) return ''
  return {
    running: '执行中',
    waiting: '待确认',
    success: '完成',
    error: '失败',
    canceled: '已停止',
    skipped: '未触发'
  }[s] || ''
})

const durationText = computed(() => {
  const ms = props.runState?.duration
  if (!Number.isFinite(ms)) return ''
  return ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`
})

const summaryText = computed(() => {
  const d = data.value
  switch (nodeType.value) {
    case 'start': {
      const count = Array.isArray(d.variables) ? d.variables.length : 0
      return count ? `${count} 个运行参数` : '无额外入参'
    }
    case 'end': {
      const count = Array.isArray(d.outputs) ? d.outputs.filter(o => o.key).length : 0
      return count ? `输出 ${count} 个结果字段` : '流程结束'
    }
    case 'classifier':
      return d.input ? `输入：${d.input}` : '未配置分类输入'
    case 'if_else': {
      const count = Array.isArray(d.branches) ? d.branches.length : 0
      return `${count} 条条件分支 + ELSE`
    }
    case 'upload':
    case 'move':
    case 'extract':
      return d.dest || d.source ? `${d.source || '未填源'} → ${d.dest || '未填目标'}` : '待配置路径'
    case 'tail':
      return d.source ? `${d.source}（最后 ${d.lines ?? 100} 行）` : '待配置日志路径'
    case 'command':
      return d.command ? d.command.split('\n')[0] : '待输入 Shell 命令'
    case 'llm':
      return d.userPrompt || '待配置 AI 提示词'
    case 'delay':
      return `等待 ${d.seconds ?? 5} 秒`
    case 'approval':
      return d.message || '执行前暂停人工确认'
    case 'template':
      return d.content || '待配置文本模板'
    case 'http':
      return d.url ? `${d.method || 'GET'} ${d.url}` : '待配置请求地址'
    default:
      return ''
  }
})

const isBranchNode = computed(() => nodeType.value === 'classifier' || nodeType.value === 'if_else')
</script>

<template>
  <div
    class="wf-node"
    :class="[
      `wf-cat-${meta.category || 'flow'}`,
      {
        'is-selected': node.selected,
        [`is-${runState?.status}`]: !!runState?.status
      }
    ]"
    :style="{ '--wf-accent': categoryColor }"
  >
    <Handle
      v-if="nodeType !== 'start'"
      id="in"
      type="target"
      :position="Position.Left"
      class="wf-handle wf-handle-in"
    />

    <div class="wf-node-head">
      <span class="wf-node-icon">
        <component :is="meta.icon" :size="14" />
      </span>
      <span class="wf-node-title" :title="data.title || meta.label">
        {{ data.title || meta.label }}
      </span>
      <span class="wf-node-type">{{ meta.label }}</span>
    </div>

    <div v-if="runState?.status" class="wf-node-status" :data-status="runState.status">
      <RefreshCw v-if="runState.status === 'running'" :size="12" class="connection-spinner" />
      <ShieldCheck v-else-if="runState.status === 'waiting'" :size="12" />
      <Check v-else-if="runState.status === 'success'" :size="12" />
      <AlertCircle v-else-if="runState.status === 'error'" :size="12" />
      <span>{{ statusLabel }}</span>
      <small v-if="runState.status === 'running' && runState.progress && !runState.progress.indeterminate">
        {{ runState.progress.percent }}%
      </small>
      <small v-else-if="durationText">{{ durationText }}</small>
    </div>
    <div
      v-if="runState?.status === 'running' && runState.progress && !runState.progress.indeterminate"
      class="wf-node-progress-bar"
    >
      <i :style="{ width: runState.progress.percent + '%' }"></i>
    </div>

    <div class="wf-node-summary" :title="summaryText">
      {{ summaryText }}
    </div>

    <div v-if="nodeType === 'classifier'" class="wf-node-branches">
      <div
        v-for="cls in data.classes || []"
        :key="cls.id"
        class="wf-node-branch-row"
      >
        <span class="wf-branch-tag">意图</span>
        <span class="wf-branch-name">{{ cls.name || '未命名分类' }}</span>
        <Handle
          :id="'class_' + cls.id"
          type="source"
          :position="Position.Right"
          class="wf-handle wf-handle-out"
        />
      </div>
    </div>

    <div v-else-if="nodeType === 'if_else'" class="wf-node-branches">
      <div
        v-for="branch in data.branches || []"
        :key="branch.id"
        class="wf-node-branch-row"
      >
        <span class="wf-branch-tag">{{ branch.label || 'IF' }}</span>
        <span class="wf-branch-name">{{ branch.conditions?.length || 0 }} 条规则</span>
        <Handle
          :id="branch.id"
          type="source"
          :position="Position.Right"
          class="wf-handle wf-handle-out"
        />
      </div>
      <div class="wf-node-branch-row is-else">
        <span class="wf-branch-tag">ELSE</span>
        <span class="wf-branch-name">其他情况</span>
        <Handle
          id="else"
          type="source"
          :position="Position.Right"
          class="wf-handle wf-handle-out wf-handle-else"
        />
      </div>
    </div>

    <Handle
      v-if="!isBranchNode && nodeType !== 'end'"
      id="default"
      type="source"
      :position="Position.Right"
      class="wf-handle wf-handle-out"
    />
  </div>
</template>
