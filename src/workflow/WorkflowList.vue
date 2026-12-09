<script setup>
import { ref, computed } from 'vue'
import { Layers, Plus, Sparkles, Search, Play, Copy, Trash2, Settings2, RefreshCw, ShieldCheck } from 'lucide-vue-next'
import { NODE_CATALOG, getNodeType } from './schema.js'

const props = defineProps({
  workflows: { type: Array, default: () => [] },
  servers: { type: Array, default: () => [] },
  currentSession: { type: Object, default: null },
  activeRunsByWorkflow: { type: Object, default: () => ({}) },
  busy: { type: String, default: '' }
})

const emit = defineEmits(['create', 'generate', 'edit', 'duplicate', 'delete', 'run'])

const keyword = ref('')

const isConnected = computed(() => !!(props.currentSession && !props.currentSession.closed))

const filteredWorkflows = computed(() => {
  if (!isConnected.value) return []
  const q = keyword.value.trim().toLowerCase()
  const activeServerId = props.currentSession.server.id

  return props.workflows
    .filter(w => {
      if (w.serverId !== activeServerId) return false
      if (!q) return true
      return (
        String(w.name || '').toLowerCase().includes(q) ||
        String(w.description || '').toLowerCase().includes(q)
      )
    })
    .sort((a, b) => String(b.updatedAt || '').localeCompare(String(a.updatedAt || '')))
})

function activeRunFor(w) {
  return w?.id ? (props.activeRunsByWorkflow?.[w.id] || null) : null
}

function scopeLabel(w) {
  const srv = props.servers.find(s => s.id === w.serverId)
  return srv ? `绑定 · ${srv.name}` : '绑定服务器已删除'
}

function nodeBadges(w) {
  const nodes = (w.nodes || []).filter(n => !['start', 'end'].includes(getNodeType(n)))
  return nodes.slice(0, 4).map(n => {
    const t = getNodeType(n)
    return n.data?.title || NODE_CATALOG[t]?.label || t
  })
}
</script>

<template>
  <div class="wf-list-page">
    <div class="pane-head">
      <span><Layers :size="17" /> 工作流</span>
      <span v-if="isConnected" class="pane-actions">
        <button :disabled="!!busy" @click="emit('generate')">
          <Sparkles :size="16" /> AI 生成工作流
        </button>
        <button class="primary" :disabled="!!busy" @click="emit('create')">
          <Plus :size="16" /> 新增工作流
        </button>
      </span>
    </div>

    <template v-if="isConnected">
      <div class="wf-list-toolbar">
        <label class="wf-list-search">
          <Search :size="15" />
          <input v-model="keyword" placeholder="搜索当前服务器工作流" />
        </label>
      </div>

      <div class="scroll wf-list-body">
        <div v-if="!filteredWorkflows.length" class="wf-list-empty">
          <Layers :size="36" :stroke-width="1.4" />
          <h3>{{ keyword ? '没有匹配的工作流' : '当前服务器还没有工作流' }}</h3>
          <p>像 Dify 一样拖拽编排 SSH 操作、条件分支、意图识别、AI 分析和 HTTP 通知。</p>
          <div class="wf-empty-actions">
            <button :disabled="!!busy" @click="emit('generate')">
              <Sparkles :size="15" /> AI 一句话生成
            </button>
            <button class="primary" :disabled="!!busy" @click="emit('create')">
              <Plus :size="15" /> 新增工作流
            </button>
          </div>
        </div>

        <div v-else class="wf-card-grid">
          <article
            v-for="w in filteredWorkflows"
            :key="w.id"
            class="wf-card"
            :class="{
              'is-running': !!activeRunFor(w),
              'is-waiting': !!activeRunFor(w)?.pendingApproval
            }"
          >
            <div class="wf-card-top">
              <div>
                <strong :title="w.name">{{ w.name }}</strong>
                <div class="wf-card-tags">
                  <span class="wf-tag">{{ scopeLabel(w) }}</span>
                  <span class="wf-tag">{{ (w.nodes || []).length }} 节点</span>
                </div>
              </div>
            </div>

            <div
              v-if="activeRunFor(w)"
              class="wf-card-running"
              :class="{ 'is-waiting': !!activeRunFor(w).pendingApproval }"
            >
              <div class="wf-card-running-head">
                <ShieldCheck v-if="activeRunFor(w).pendingApproval" :size="13" />
                <RefreshCw v-else :size="13" class="connection-spinner" />
                <span>
                  {{
                    activeRunFor(w).pendingApproval
                      ? `等待确认 · ${activeRunFor(w).pendingApproval.title}`
                      : `后台执行中 · ${activeRunFor(w).activeNodeTitle || '准备中'}`
                  }}
                </span>
                <strong
                  v-if="
                    !activeRunFor(w).pendingApproval &&
                    activeRunFor(w).activeProgress &&
                    !activeRunFor(w).activeProgress.indeterminate
                  "
                >
                  {{ activeRunFor(w).activeProgress.percent }}%
                </strong>
              </div>
              <div
                v-if="
                  !activeRunFor(w).pendingApproval &&
                  activeRunFor(w).activeProgress &&
                  !activeRunFor(w).activeProgress.indeterminate
                "
                class="wf-card-running-progress"
              >
                <i :style="{ width: activeRunFor(w).activeProgress.percent + '%' }"></i>
              </div>
            </div>

            <p v-if="w.description" class="wf-card-desc">{{ w.description }}</p>

            <div class="wf-card-flow">
              <span v-for="(label, idx) in nodeBadges(w)" :key="idx" class="wf-flow-pill">
                {{ label }}
              </span>
              <span v-if="(w.nodes || []).length > 6" class="wf-flow-more">
                +{{ (w.nodes || []).length - 6 }}
              </span>
            </div>

            <div class="wf-card-actions">
              <button type="button" @click="emit('edit', w)">
                <Settings2 :size="14" /> 编辑画布
              </button>
              <button type="button" @click="emit('duplicate', w)">
                <Copy :size="14" /> 复制
              </button>
              <button
                type="button"
                class="danger"
                :disabled="!!activeRunFor(w)"
                :title="activeRunFor(w) ? '运行中不可删除' : '删除工作流'"
                @click="emit('delete', w)"
              >
                <Trash2 :size="14" />
              </button>
              <button
                v-if="activeRunFor(w)?.pendingApproval"
                type="button"
                class="wf-card-run wf-btn-waiting"
                @click="emit('run', w)"
              >
                <ShieldCheck :size="14" /> 去确认
              </button>
              <button
                v-else-if="activeRunFor(w)"
                type="button"
                class="wf-card-run wf-btn-running"
                @click="emit('run', w)"
              >
                <RefreshCw :size="14" class="connection-spinner" /> 查看进度
              </button>
              <button v-else type="button" class="primary wf-card-run" @click="emit('run', w)">
                <Play :size="14" /> 运行
              </button>
            </div>
          </article>
        </div>
      </div>
    </template>
    <p v-else class="empty">连接服务器后查看和管理该服务器的工作流。</p>
  </div>
</template>
