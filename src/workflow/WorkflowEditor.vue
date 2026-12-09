<script setup>
import { ref, reactive, computed, onMounted, onUnmounted, watch, nextTick } from 'vue'
import { VueFlow, useVueFlow } from '@vue-flow/core'
import { Background } from '@vue-flow/background'
import { Controls } from '@vue-flow/controls'
import { MiniMap } from '@vue-flow/minimap'
import {
  ArrowLeft,
  Save,
  Play,
  Square,
  Plus,
  LayoutGrid,
  Sparkles,
  Server,
  Minimize2
} from 'lucide-vue-next'
import WorkflowNode from './WorkflowNode.vue'
import WorkflowEdge from './WorkflowEdge.vue'
import NodeInspector from './NodeInspector.vue'
import WorkflowRunDrawer from './WorkflowRunDrawer.vue'
import {
  NODE_CATALOG,
  CATEGORY_GROUPS,
  toFlowNode,
  toEngineNode,
  createWorkflowNode,
  ensureWorkflowV2,
  getNodeType,
  hasCycleInGraph,
  validateWorkflowClient
} from './schema.js'
import { autoLayoutWorkflow } from './layout.js'

const props = defineProps({
  initialWorkflow: { type: Object, required: true },
  initialMode: { type: String, default: 'edit' },
  initialRunRecord: { type: Object, default: null },
  activeRun: { type: Object, default: null },
  minimized: { type: Boolean, default: false },
  servers: { type: Array, default: () => [] },
  currentSession: { type: Object, default: null },
  modelOptions: { type: Array, default: () => [] },
  currentModel: { type: String, default: '' },
  pickLocalFile: { type: Function, required: true },
  saveWorkflowFn: { type: Function, required: true },
  startRunFn: { type: Function, required: true },
  stopWorkflowFn: { type: Function, required: true },
  approveWorkflowFn: { type: Function, required: true },
  askAiCommand: { type: Function, default: null },
  notifyError: { type: Function, required: true },
  notifySuccess: { type: Function, required: true }
})

const emit = defineEmits(['close', 'bind-run', 'minimize', 'meta-change'])

const flowId = 'wf-' + crypto.randomUUID()
const { fitView, setCenter } = useVueFlow(flowId)

const normalizedInitial = ensureWorkflowV2(props.initialWorkflow)

const meta = reactive({
  id: normalizedInitial.id || '',
  version: 2,
  name: normalizedInitial.name || '未命名工作流',
  description: normalizedInitial.description || '',
  serverId: normalizedInitial.serverId || (props.currentSession && !props.currentSession.closed ? props.currentSession.server.id : '')
})

const boundServerLabel = computed(() => {
  const srv = props.servers.find(s => s.id === meta.serverId) || (props.currentSession?.server?.id === meta.serverId ? props.currentSession.server : null)
  return srv ? `${srv.name} (${srv.host})` : '未绑定服务器'
})

const flowNodes = ref((normalizedInitial.nodes || []).map(toFlowNode))
const flowEdges = ref(
  (normalizedInitial.edges || []).map(e => ({
    ...e,
    sourceHandle: e.sourceHandle || 'default',
    targetHandle: e.targetHandle || 'in'
  }))
)

const dirty = ref(!normalizedInitial.id)
const saving = ref(false)
const drawerMode = ref(props.initialMode === 'run' ? 'run' : 'edit')
const selectedNodeId = ref('')
const selectedEdgeId = ref('')
const hoveredEdgeId = ref('')
let edgeHoverTimer = null
const addMenuOpen = ref(false)
const confirmExitOpen = ref(false)

watch(
  () => [meta.name, meta.id, dirty.value],
  ([name, id, isDirty]) => {
    emit('meta-change', { name, id, dirty: isDirty })
  },
  { immediate: true }
)

const selectedNode = computed(() =>
  flowNodes.value.find(n => n.id === selectedNodeId.value) || null
)

// 运行状态（优先绑定全局 runStore 中的活跃/最近运行实例）
const viewedRun = ref(props.activeRun || null)
const runInputs = reactive({})

const staticRunState = reactive({
  status: 'idle',
  duration: 0,
  error: '',
  nodeStates: {},
  traceList: [],
  finalOutputs: {}
})

if (!viewedRun.value && props.initialRunRecord) {
  const rec = props.initialRunRecord
  staticRunState.status = rec.status || 'completed'
  staticRunState.duration = rec.duration || 0
  staticRunState.error = rec.error || ''
  staticRunState.finalOutputs = rec.finalOutputs || {}
  staticRunState.traceList = (rec.trace || []).map(t => ({ ...t }))
  for (const t of rec.trace || []) {
    staticRunState.nodeStates[t.nodeId] = { status: t.status, duration: t.duration }
  }
  for (const id of rec.skippedNodeIds || []) {
    staticRunState.nodeStates[id] = { status: 'skipped' }
  }
  if (rec.inputs) Object.assign(runInputs, rec.inputs)
} else if (viewedRun.value?.inputs) {
  Object.assign(runInputs, viewedRun.value.inputs)
}

watch(
  () => props.activeRun,
  next => {
    viewedRun.value = next || null
    if (next?.inputs) Object.assign(runInputs, next.inputs)
    if (next) drawerMode.value = 'run'
  }
)

const running = computed(() => !!viewedRun.value?.running)
const runStatus = computed(() => viewedRun.value?.status ?? staticRunState.status)
const runDuration = computed(() => viewedRun.value?.duration ?? staticRunState.duration)
const runError = computed(() => viewedRun.value?.error ?? staticRunState.error)
const runNodeStates = computed(() => viewedRun.value?.nodeStates ?? staticRunState.nodeStates)
const traceList = computed(() => viewedRun.value?.traceList ?? staticRunState.traceList)
const finalOutputs = computed(() => viewedRun.value?.finalOutputs ?? staticRunState.finalOutputs)
const pendingApproval = computed(() => viewedRun.value?.pendingApproval ?? null)

function syncRunInputsWithStart() {
  const start = flowNodes.value.find(n => getNodeType(n) === 'start')
  const vars = start?.data?.variables || []
  for (const v of vars) {
    if (!Object.hasOwn(runInputs, v.key)) {
      runInputs[v.key] = v.defaultValue ?? ''
    }
  }
}
syncRunInputsWithStart()

watch(
  () => flowNodes.value.find(n => getNodeType(n) === 'start')?.data?.variables,
  () => syncRunInputsWithStart(),
  { deep: true }
)

function syncEdgeRunStyles() {
  const states = runNodeStates.value || {}
  for (const edge of flowEdges.value) {
    const srcState = states[edge.source]?.status
    const tgtState = states[edge.target]?.status
    const active = srcState === 'running' || (srcState === 'success' && tgtState === 'running')
    const passed = srcState === 'success' && ['success', 'error', 'waiting', 'running'].includes(tgtState)
    edge.animated = active
    edge.class = active ? 'wf-edge-active' : passed ? 'wf-edge-passed' : ''
  }
}

watch(runNodeStates, syncEdgeRunStyles, { deep: true, immediate: true })

const currentWorkflowPayload = computed(() => ({
  id: meta.id,
  version: 2,
  name: meta.name,
  description: meta.description,
  serverId: meta.serverId,
  nodes: flowNodes.value.map(toEngineNode),
  edges: flowEdges.value.map(({ id, source, sourceHandle, target, targetHandle }) => ({
    id,
    source,
    sourceHandle: sourceHandle || 'default',
    target,
    targetHandle: targetHandle || 'in'
  }))
}))

function markDirty() {
  dirty.value = true
}

function clearEdgeHoverTimer() {
  if (edgeHoverTimer) {
    clearTimeout(edgeHoverTimer)
    edgeHoverTimer = null
  }
}

function handleEdgeMouseEnter({ edge }) {
  clearEdgeHoverTimer()
  hoveredEdgeId.value = edge.id
}

function handleEdgeMouseLeave({ edge }) {
  clearEdgeHoverTimer()
  edgeHoverTimer = setTimeout(() => {
    if (hoveredEdgeId.value === edge.id) {
      hoveredEdgeId.value = ''
    }
  }, 140)
}

function handleEdgeButtonEnter(edgeId) {
  clearEdgeHoverTimer()
  hoveredEdgeId.value = edgeId
}

function handleEdgeButtonLeave(edgeId) {
  clearEdgeHoverTimer()
  if (hoveredEdgeId.value === edgeId) {
    hoveredEdgeId.value = ''
  }
}

function handleEdgeClick({ edge }) {
  selectedEdgeId.value = edge.id
  selectedNodeId.value = ''
  addMenuOpen.value = false
}

function handleNodeClick({ node }) {
  selectedNodeId.value = node.id
  selectedEdgeId.value = ''
  if (drawerMode.value === 'run' && !running.value && runStatus.value === 'idle') {
    drawerMode.value = 'edit'
  }
  addMenuOpen.value = false
}

function handlePaneClick() {
  selectedNodeId.value = ''
  selectedEdgeId.value = ''
  addMenuOpen.value = false
}

function handleConnect(params) {
  if (!params.source || !params.target) return
  if (params.source === params.target) {
    props.notifyError('节点不能连接到自身')
    return
  }
  const sourceNode = flowNodes.value.find(n => n.id === params.source)
  if (!sourceNode) return
  if (getNodeType(sourceNode) === 'end') {
    props.notifyError('「结束」节点不能再连接下游节点')
    return
  }

  const sourceHandle = params.sourceHandle || 'default'
  const targetHandle = params.targetHandle || 'in'
  const remaining = flowEdges.value.filter(
    e => !(e.source === params.source && (e.sourceHandle || 'default') === sourceHandle)
  )
  const newEdge = {
    id: `e_${params.source}_${sourceHandle}_${params.target}_${Date.now()}`,
    source: params.source,
    sourceHandle,
    target: params.target,
    targetHandle
  }

  if (hasCycleInGraph(flowNodes.value, remaining, newEdge)) {
    props.notifyError('不能创建循环连线')
    return
  }

  flowEdges.value = [...remaining, newEdge]
  markDirty()
}

function removeHandleEdges(nodeId, handleId) {
  const before = flowEdges.value.length
  flowEdges.value = flowEdges.value.filter(
    e => !(e.source === nodeId && (e.sourceHandle || 'default') === handleId)
  )
  if (flowEdges.value.length !== before) markDirty()
}

function deleteEdge(edgeId) {
  if (running.value || !edgeId) return
  if (!flowEdges.value.some(e => e.id === edgeId)) return
  flowEdges.value = flowEdges.value.filter(e => e.id !== edgeId)
  if (selectedEdgeId.value === edgeId) selectedEdgeId.value = ''
  if (hoveredEdgeId.value === edgeId) hoveredEdgeId.value = ''
  markDirty()
}

function deleteNode(nodeId) {
  const node = flowNodes.value.find(n => n.id === nodeId)
  if (!node || getNodeType(node) === 'start') {
    props.notifyError('「开始」节点不能删除')
    return
  }
  flowNodes.value = flowNodes.value.filter(n => n.id !== nodeId)
  const removedEdgeIds = new Set(
    flowEdges.value.filter(e => e.source === nodeId || e.target === nodeId).map(e => e.id)
  )
  flowEdges.value = flowEdges.value.filter(e => !removedEdgeIds.has(e.id))
  if (selectedNodeId.value === nodeId) selectedNodeId.value = ''
  if (removedEdgeIds.has(selectedEdgeId.value)) selectedEdgeId.value = ''
  if (removedEdgeIds.has(hoveredEdgeId.value)) hoveredEdgeId.value = ''
  markDirty()
}

function addNode(type) {
  addMenuOpen.value = false
  let counter = flowNodes.value.length + 1
  while (flowNodes.value.some(n => n.id === `${type}_${counter}`)) counter++
  const newId = `${type}_${counter}`

  const anchor = selectedNode.value
  const anchorType = anchor ? getNodeType(anchor) : ''
  const anchorFreeDefault =
    anchor &&
    !['end', 'classifier', 'if_else'].includes(anchorType) &&
    !flowEdges.value.some(e => e.source === anchor.id && (e.sourceHandle || 'default') === 'default')

  const position = anchor
    ? { x: anchor.position.x + 330, y: anchor.position.y + (anchorFreeDefault ? 0 : 120) }
    : { x: 240 + (flowNodes.value.length % 4) * 50, y: 180 + (flowNodes.value.length % 3) * 60 }

  const node = createWorkflowNode(type, newId, position)
  flowNodes.value = [...flowNodes.value, node]

  if (anchorFreeDefault) {
    flowEdges.value = [
      ...flowEdges.value,
      {
        id: `e_${anchor.id}_${newId}`,
        source: anchor.id,
        sourceHandle: 'default',
        target: newId,
        targetHandle: 'in'
      }
    ]
  }

  selectedNodeId.value = newId
  drawerMode.value = 'edit'
  markDirty()
  nextTick(() => {
    setCenter(position.x + 120, position.y + 60, { zoom: 1, duration: 250 })
  })
}

function applyAutoLayout() {
  flowNodes.value = autoLayoutWorkflow(flowNodes.value, flowEdges.value)
  markDirty()
  nextTick(() => fitView({ padding: 0.22, duration: 250 }))
}

async function saveWorkflow() {
  if (saving.value) return false
  const payload = currentWorkflowPayload.value
  const check = validateWorkflowClient(payload)
  if (!check.valid) {
    props.notifyError(check.errors[0])
    return false
  }
  saving.value = true
  try {
    const saved = await props.saveWorkflowFn(payload)
    if (saved?.id) meta.id = saved.id
    dirty.value = false
    props.notifySuccess('工作流已保存')
    return true
  } catch (err) {
    props.notifyError(err?.message || String(err))
    return false
  } finally {
    saving.value = false
  }
}

function openRunMode() {
  drawerMode.value = 'run'
  syncRunInputsWithStart()
}

function startRun() {
  if (running.value) return
  const payload = currentWorkflowPayload.value
  const check = validateWorkflowClient(payload)
  if (!check.valid) {
    props.notifyError(check.errors[0])
    return
  }

  try {
    const sessionId = props.currentSession && !props.currentSession.closed ? props.currentSession.id : null
    const run = props.startRunFn({
      workflow: payload,
      inputs: JSON.parse(JSON.stringify(runInputs)),
      sessionId
    })
    viewedRun.value = run
    drawerMode.value = 'run'
    emit('bind-run', run.runId)
  } catch (err) {
    props.notifyError(err?.message || String(err))
  }
}

async function stopRun() {
  const runId = viewedRun.value?.runId
  if (!runId) return
  try {
    await props.stopWorkflowFn(runId)
  } catch (err) {
    props.notifyError(err?.message || String(err))
  }
}

async function handleApproval(approved) {
  const currentApproval = pendingApproval.value
  if (!currentApproval || !viewedRun.value) return
  const { runId, token } = currentApproval
  viewedRun.value.pendingApproval = null
  try {
    await props.approveWorkflowFn(runId, token, approved)
  } catch (err) {
    if (viewedRun.value && !viewedRun.value.pendingApproval) {
      viewedRun.value.pendingApproval = currentApproval
    }
    props.notifyError(err?.message || String(err))
  }
}

function focusNode(nodeId) {
  const node = flowNodes.value.find(n => n.id === nodeId)
  if (!node) return
  selectedNodeId.value = nodeId
  setCenter(node.position.x + 120, node.position.y + 60, { duration: 250 })
}

function requestClose() {
  if (dirty.value) {
    confirmExitOpen.value = true
    return
  }
  emit('close', { backgrounded: running.value, workflowName: meta.name })
}

async function saveAndClose() {
  const ok = await saveWorkflow()
  if (ok) {
    confirmExitOpen.value = false
    emit('close', { backgrounded: running.value, workflowName: meta.name })
  }
}

function discardAndClose() {
  confirmExitOpen.value = false
  emit('close', { backgrounded: running.value, workflowName: meta.name })
}

function handleKeydown(event) {
  if (props.minimized) return
  if (event.key === 'Escape') {
    if (addMenuOpen.value) {
      addMenuOpen.value = false
      return
    }
    if (confirmExitOpen.value) {
      confirmExitOpen.value = false
      return
    }
  }
  const target = event.target
  const isEditingText =
    target &&
    (['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName) || target.isContentEditable)
  if (!isEditingText && !running.value && selectedEdgeId.value && (event.key === 'Delete' || event.key === 'Backspace')) {
    event.preventDefault()
    deleteEdge(selectedEdgeId.value)
    return
  }
  if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 's') {
    event.preventDefault()
    saveWorkflow()
  }
}

function handleNodesChange(changes) {
  for (const change of changes) {
    if (change.type === 'remove') {
      if (selectedNodeId.value === change.id) selectedNodeId.value = ''
      markDirty()
    }
  }
}

function handleEdgesChange(changes) {
  let removed = false
  for (const change of changes) {
    if (change.type === 'remove') {
      if (selectedEdgeId.value === change.id) selectedEdgeId.value = ''
      if (hoveredEdgeId.value === change.id) hoveredEdgeId.value = ''
      removed = true
    } else if (change.type === 'select') {
      if (change.selected) {
        selectedEdgeId.value = change.id
      } else if (selectedEdgeId.value === change.id) {
        selectedEdgeId.value = ''
      }
    }
  }
  if (removed) markDirty()
}

onMounted(() => {
  window.addEventListener('keydown', handleKeydown)
  nextTick(() => fitView({ padding: 0.24 }))
})

onUnmounted(() => {
  clearEdgeHoverTimer()
  window.removeEventListener('keydown', handleKeydown)
})
</script>

<template>
  <section class="wf-studio" aria-label="工作流可视化编辑器">
    <header class="wf-topbar">
      <div class="wf-topbar-left">
        <button
          type="button"
          class="wf-back-btn"
          :class="{ 'is-background-run': running }"
          @click="requestClose"
        >
          <ArrowLeft :size="16" /> {{ running ? '后台运行并返回' : '返回工作台' }}
        </button>
        <button
          type="button"
          class="wf-min-btn"
          title="最小化到工作台底部，保留当前编辑现场"
          @click="emit('minimize')"
        >
          <Minimize2 :size="15" /> 最小化
        </button>
        <input
          v-model="meta.name"
          class="wf-name-input"
          placeholder="输入工作流名称"
          aria-label="工作流名称"
          @input="markDirty"
        />
        <span v-if="dirty" class="wf-dirty-dot" title="有未保存修改">未保存</span>
      </div>

      <div class="wf-topbar-right">
        <span class="wf-server-badge" title="此工作流强制绑定当前服务器">
          <Server :size="14" />
          <span>{{ boundServerLabel }}</span>
        </span>

        <button type="button" title="自动整齐排版" @click="applyAutoLayout">
          <LayoutGrid :size="15" /> 自动排版
        </button>

        <button type="button" :disabled="saving" @click="saveWorkflow">
          <Save :size="15" /> {{ saving ? '保存中…' : '保存' }}
        </button>

        <button
          v-if="running"
          type="button"
          class="wf-stop-btn"
          @click="stopRun"
        >
          <Square :size="13" fill="currentColor" /> 停止
        </button>
        <button v-else type="button" class="primary" @click="openRunMode">
          <Play :size="15" /> 运行
        </button>
      </div>
    </header>

    <div class="wf-workspace">
      <div class="wf-canvas-wrap">
        <VueFlow
          :id="flowId"
          v-model:nodes="flowNodes"
          v-model:edges="flowEdges"
          :default-viewport="{ zoom: 0.95, x: 40, y: 40 }"
          :min-zoom="0.25"
          :max-zoom="2"
          :nodes-draggable="!running"
          :nodes-connectable="!running"
          :delete-key-code="running ? null : ['Backspace', 'Delete']"
          @pane-ready="() => fitView({ padding: 0.24 })"
          @connect="handleConnect"
          @node-click="handleNodeClick"
          @edge-click="handleEdgeClick"
          @edge-mouse-enter="handleEdgeMouseEnter"
          @edge-mouse-leave="handleEdgeMouseLeave"
          @pane-click="handlePaneClick"
          @node-drag-stop="markDirty"
          @nodes-change="handleNodesChange"
          @edges-change="handleEdgesChange"
        >
          <Background pattern-color="#1f3149" :gap="22" :size="1.4" />
          <Controls position="bottom-left" />
          <MiniMap position="bottom-right" class="wf-minimap" />

          <template #node-workflow="nodeProps">
            <WorkflowNode
              :node="nodeProps"
              :run-state="runNodeStates[nodeProps.id]"
            />
          </template>

          <template #edge-default="edgeProps">
            <WorkflowEdge
              v-bind="edgeProps"
              :show-delete="hoveredEdgeId === edgeProps.id || selectedEdgeId === edgeProps.id"
              :disabled="running"
              @delete-edge="deleteEdge"
              @button-enter="handleEdgeButtonEnter"
              @button-leave="handleEdgeButtonLeave"
            />
          </template>
        </VueFlow>

        <!-- 底部居中悬浮添加节点工具栏 -->
        <div class="wf-dock">
          <button
            type="button"
            class="primary wf-dock-add"
            :disabled="running"
            @click="addMenuOpen = !addMenuOpen"
          >
            <Plus :size="16" /> 添加节点
          </button>

          <div v-if="addMenuOpen" class="wf-add-popover">
            <div v-for="group in CATEGORY_GROUPS" :key="group.id" class="wf-add-group">
              <div class="wf-add-group-title">
                <i :style="{ background: group.color }"></i>
                <span>{{ group.label }}</span>
              </div>
              <div class="wf-add-grid">
                <button
                  v-for="item in group.items"
                  :key="item.type"
                  type="button"
                  class="wf-add-item"
                  @click="addNode(item.type)"
                >
                  <span class="wf-node-icon" :style="{ '--wf-accent': group.color }">
                    <component :is="item.icon" :size="14" />
                  </span>
                  <span>
                    <b>{{ item.label }}</b>
                    <small>{{ item.description }}</small>
                  </span>
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>

      <WorkflowRunDrawer
        v-if="drawerMode === 'run'"
        :workflow="currentWorkflowPayload"
        :inputs="runInputs"
        :servers="servers"
        :current-session="currentSession"
        :running="running"
        :run-status="runStatus"
        :run-duration="runDuration"
        :run-error="runError"
        :trace-list="traceList"
        :final-outputs="finalOutputs"
        :pending-approval="pendingApproval"
        :pick-local-file="pickLocalFile"
        @start-run="startRun"
        @stop-run="stopRun"
        @approve="handleApproval"
        @focus-node="focusNode"
        @close="drawerMode = 'edit'"
      />

      <NodeInspector
        v-else-if="selectedNode"
        :node="selectedNode"
        :nodes="flowNodes"
        :edges="flowEdges"
        :model-options="modelOptions"
        :current-model="currentModel"
        :pick-local-file="pickLocalFile"
        :ask-ai-command="askAiCommand"
        @changed="markDirty"
        @delete-node="deleteNode"
        @remove-handle-edges="removeHandleEdges"
        @close="selectedNodeId = ''"
      />

      <aside v-else class="wf-drawer wf-overview-drawer" aria-label="工作流概览">
        <div class="wf-drawer-head">
          <div class="wf-drawer-title">
            <span class="wf-node-icon" style="--wf-accent: #6bf1d0">
              <Sparkles :size="15" />
            </span>
            <div>
              <strong>工作流概览</strong>
              <small>{{ flowNodes.length }} 个节点 · {{ flowEdges.length }} 条连线</small>
            </div>
          </div>
        </div>
        <div class="wf-drawer-body">
          <div class="wf-field">
            <label>工作流说明（可选）</label>
            <textarea
              v-model="meta.description"
              rows="3"
              placeholder="简要描述这个工作流的用途与触发前置条件"
              @input="markDirty"
            />
          </div>
          <div class="wf-tips-box">
            <strong>快速编排提示</strong>
            <ul>
              <li>点击画布中的节点，可在右侧编辑参数与引用上游变量。</li>
              <li>从节点右侧圆点拖到下一节点左侧圆点建立连线；点击或悬停连线可点 <code>×</code> 或按 <code>Delete</code> 删除。</li>
              <li>「意图识别」和「条件分支」支持按不同结果路由到对应单路分支。</li>
              <li>点击右上角「运行」，可直接在画布上实时查看节点状态与输出。</li>
            </ul>
          </div>
        </div>
      </aside>
    </div>

    <div v-if="confirmExitOpen" class="overlay wf-exit-overlay">
      <section class="dialog wf-exit-dialog">
        <div class="pane-head"><b>有未保存的工作流修改</b></div>
        <div class="dialog-body">
          <p>是否在退出画布前保存对「{{ meta.name || '未命名工作流' }}」的修改？</p>
          <p v-if="running" class="muted">当前工作流正在执行中，返回工作台后将继续在后台运行。</p>
          <div class="dialog-actions">
            <button type="button" @click="confirmExitOpen = false">继续编辑</button>
            <button type="button" @click="confirmExitOpen = false; emit('minimize')">先最小化</button>
            <button type="button" class="danger" @click="discardAndClose">放弃修改</button>
            <button type="button" class="primary" @click="saveAndClose">保存并退出</button>
          </div>
        </div>
      </section>
    </div>
  </section>
</template>
