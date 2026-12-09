import { ref, reactive, computed } from 'vue'

export function createWorkflowRunStore() {
  const runs = reactive({})
  const order = ref([])

  function trimFinishedRuns() {
    if (order.value.length <= 50) return
    const kept = []
    for (const id of order.value) {
      if (kept.length < 50 || runs[id]?.running) {
        kept.push(id)
      } else {
        delete runs[id]
      }
    }
    order.value = kept
  }

  function registerRun({ runId, workflow, inputs = {}, sessionId = null, serverName = '' } = {}) {
    if (!runId) throw Error('缺少 runId')
    const snapshot = JSON.parse(JSON.stringify(workflow || {}))
    const run = reactive({
      runId,
      workflowId: snapshot.id || '',
      workflowName: snapshot.name || '未命名工作流',
      serverId: snapshot.serverId || '',
      serverName: serverName || '',
      sessionId: sessionId || null,
      workflowSnapshot: snapshot,
      status: 'running',
      running: true,
      startedAt: new Date().toISOString(),
      duration: 0,
      error: '',
      inputs: JSON.parse(JSON.stringify(inputs || {})),
      nodeStates: {},
      traceList: [],
      finalOutputs: {},
      pendingApproval: null,
      activeNodeTitle: '',
      activeProgress: null
    })
    runs[runId] = run
    if (!order.value.includes(runId)) {
      order.value.unshift(runId)
    }
    trimFinishedRuns()
    return runs[runId]
  }

  function findLatestTrace(run, nodeId, preferActive = false) {
    for (let i = run.traceList.length - 1; i >= 0; i--) {
      const item = run.traceList[i]
      if (item.nodeId !== nodeId) continue
      if (!preferActive || item.status === 'running' || item.status === 'waiting') {
        return item
      }
    }
    return null
  }

  function applyEvent(event) {
    const runId = event?.runId
    const run = runId ? runs[runId] : null
    if (!run) return null

    if (event.kind === 'run-start') {
      run.status = 'running'
      run.running = true
      if (event.startedAt) run.startedAt = event.startedAt
    } else if (event.kind === 'node-start') {
      run.nodeStates[event.nodeId] = { status: 'running', progress: null }
      run.activeNodeTitle = event.title || event.type || ''
      run.activeProgress = null
      run.traceList.push({
        nodeId: event.nodeId,
        type: event.type,
        title: event.title,
        status: 'running',
        progress: null,
        streamText: '',
        output: null,
        error: ''
      })
    } else if (event.kind === 'node-progress') {
      const progress = {
        label: event.label || '',
        bytes: event.bytes ?? 0,
        size: event.size ?? 0,
        percent: event.percent ?? 0,
        elapsed: event.elapsed,
        total: event.total,
        indeterminate: !!event.indeterminate
      }
      if (run.nodeStates[event.nodeId]) {
        run.nodeStates[event.nodeId].progress = progress
      } else {
        run.nodeStates[event.nodeId] = { status: 'running', progress }
      }
      run.activeProgress = progress
      const traceItem = findLatestTrace(run, event.nodeId, true)
      if (traceItem) traceItem.progress = progress
    } else if (event.kind === 'node-output') {
      const traceItem = findLatestTrace(run, event.nodeId, true)
      if (traceItem) {
        traceItem.streamText = ((traceItem.streamText || '') + (event.chunk || '')).slice(-12000)
      }
    } else if (event.kind === 'node-approval') {
      run.nodeStates[event.nodeId] = { status: 'waiting', progress: null }
      run.activeProgress = null
      const traceItem = findLatestTrace(run, event.nodeId, true)
      if (traceItem) {
        traceItem.status = 'waiting'
        traceItem.progress = null
      }
      run.pendingApproval = {
        runId: event.runId,
        nodeId: event.nodeId,
        token: event.token,
        title: event.title,
        message: event.message
      }
    } else if (event.kind === 'node-end') {
      run.nodeStates[event.nodeId] = {
        status: event.status,
        duration: event.duration,
        progress: null
      }
      run.activeProgress = null
      const traceItem = findLatestTrace(run, event.nodeId, false)
      if (traceItem) {
        traceItem.status = event.status
        traceItem.duration = event.duration
        traceItem.progress = null
        traceItem.output = event.output
        traceItem.error = event.error || ''
      }
      if (run.pendingApproval?.nodeId === event.nodeId) {
        run.pendingApproval = null
      }
    } else if (event.kind === 'run-end') {
      run.running = false
      run.status = event.status || 'completed'
      run.duration = event.duration || 0
      run.finalOutputs = event.finalOutputs || {}
      run.error = event.error || ''
      run.pendingApproval = null
      run.activeProgress = null
      for (const id of event.skippedNodeIds || []) {
        if (!run.nodeStates[id]) run.nodeStates[id] = { status: 'skipped' }
      }
      trimFinishedRuns()
    }

    return run
  }

  function markFailed(runId, message) {
    const run = runId ? runs[runId] : null
    if (!run) return null
    run.running = false
    run.status = 'failed'
    run.error = message || '执行失败'
    run.pendingApproval = null
    run.activeProgress = null
    return run
  }

  function clearApproval(runId) {
    const run = runId ? runs[runId] : null
    if (run) run.pendingApproval = null
  }

  function getRun(runId) {
    return runId ? (runs[runId] || null) : null
  }

  function getActiveRunForWorkflow(workflowId) {
    if (!workflowId) return null
    for (const id of order.value) {
      const run = runs[id]
      if (run?.running && run.workflowId === workflowId) return run
    }
    return null
  }

  function isRunActive(runId) {
    return !!(runId && runs[runId]?.running)
  }

  const runningRuns = computed(() =>
    order.value.map(id => runs[id]).filter(r => r?.running)
  )

  const activeRunsByWorkflow = computed(() => {
    const map = {}
    for (const run of runningRuns.value) {
      if (run.workflowId) map[run.workflowId] = run
    }
    return map
  })

  const hasPendingApproval = computed(() =>
    runningRuns.value.some(r => !!r.pendingApproval)
  )

  return {
    runs,
    registerRun,
    applyEvent,
    markFailed,
    clearApproval,
    getRun,
    getActiveRunForWorkflow,
    isRunActive,
    runningRuns,
    activeRunsByWorkflow,
    hasPendingApproval
  }
}
