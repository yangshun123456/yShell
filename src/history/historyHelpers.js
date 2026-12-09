const WORKFLOW_STATUSES = new Set(['running', 'completed', 'failed', 'canceled'])

const CATEGORY_LABELS = {
  workflow: '工作流',
  ai: 'AI 操作',
  task: '快捷任务'
}

const TIME_BUCKETS = [
  { key: 'today', label: '今天' },
  { key: 'yesterday', label: '昨天' },
  { key: 'week', label: '近 7 天' },
  { key: 'older', label: '更早' }
]

/**
 * Normalize workflow and command job statuses into a shared status key.
 */
export function normalizeHistoryStatus(job) {
  if (job?.kind === 'workflow') {
    if (job.running) return 'running'
    return WORKFLOW_STATUSES.has(job.status) ? job.status : 'completed'
  }
  if (job?.running) return 'running'
  const results = Array.isArray(job?.results) ? job.results : []
  const steps = Array.isArray(job?.steps) ? job.steps : []
  if (results.some(r => r && r.ok === false)) return 'failed'
  if (steps.length > 0 && results.filter(r => r?.ok).length >= steps.length) return 'completed'
  return 'canceled'
}

/**
 * Classify a history item by execution source: workflow, ai, or task.
 */
export function getHistoryCategory(job) {
  if (job?.kind === 'workflow') return 'workflow'
  if (!job?.origin || String(job.origin).toUpperCase().includes('AI')) return 'ai'
  return 'task'
}

export function getHistoryCategoryLabel(category) {
  return CATEGORY_LABELS[category] || '快捷任务'
}

/**
 * Strip redundant source prefixes like "工作流 / " from the display title.
 */
export function getHistoryTitle(job) {
  const cleaned = String(job?.origin || '')
    .replace(/^工作流\s*\/\s*/, '')
    .trim()
  if (cleaned) return cleaned
  return job?.kind === 'workflow' ? '未命名工作流' : 'AI 操作'
}

export function getHistoryDurationMs(job) {
  if (typeof job?.duration === 'number' && Number.isFinite(job.duration)) {
    return Math.max(0, job.duration)
  }
  if (Array.isArray(job?.trace)) {
    let total = 0
    let hasDuration = false
    for (const step of job.trace) {
      if (typeof step?.duration === 'number' && Number.isFinite(step.duration)) {
        total += Math.max(0, step.duration)
        hasDuration = true
      }
    }
    if (hasDuration) return total
  }
  return null
}

export function formatDuration(ms) {
  if (ms == null || !Number.isFinite(ms)) return '—'
  if (ms < 1000) return `${Math.round(ms)} ms`
  if (ms < 60000) return `${(ms / 1000).toFixed(1)} s`
  const minutes = Math.floor(ms / 60000)
  const seconds = ((ms % 60000) / 1000).toFixed(1)
  return `${minutes}m ${seconds}s`
}

export function getHistoryStepStats(job) {
  const stats = { total: 0, succeeded: 0, failed: 0, stopped: 0, running: 0 }
  if (job?.kind === 'workflow') {
    const trace = Array.isArray(job.trace) ? job.trace : []
    stats.total = trace.length
    for (const t of trace) {
      if (t?.status === 'success') stats.succeeded++
      else if (t?.status === 'error') stats.failed++
      else if (t?.status === 'canceled') stats.stopped++
      else if (t?.status === 'running' || t?.status === 'waiting') stats.running++
    }
    return stats
  }
  const steps = Array.isArray(job?.steps) ? job.steps : []
  const results = Array.isArray(job?.results) ? job.results : []
  stats.total = steps.length
  for (let i = 0; i < steps.length; i++) {
    const result = results[i]
    if (result?.ok === true) stats.succeeded++
    else if (result && result.ok === false) stats.failed++
    else if (job?.running) stats.running++
    else stats.stopped++
  }
  return stats
}

export function getStepDurationRatio(stepDuration, maxDuration) {
  if (
    typeof stepDuration !== 'number' ||
    !Number.isFinite(stepDuration) ||
    stepDuration <= 0 ||
    !maxDuration ||
    maxDuration <= 0
  ) {
    return 0
  }
  return Math.min(100, Math.max(3, Math.round((stepDuration / maxDuration) * 100)))
}

export function getTimeBucket(timeValue, nowMs = Date.now()) {
  const target = new Date(timeValue)
  if (Number.isNaN(target.getTime())) return TIME_BUCKETS[3]
  const nowDate = new Date(nowMs)
  const todayStart = new Date(nowDate.getFullYear(), nowDate.getMonth(), nowDate.getDate()).getTime()
  const targetStart = new Date(target.getFullYear(), target.getMonth(), target.getDate()).getTime()
  const diffDays = Math.round((todayStart - targetStart) / 86400000)
  if (diffDays <= 0) return TIME_BUCKETS[0]
  if (diffDays === 1) return TIME_BUCKETS[1]
  if (diffDays < 7) return TIME_BUCKETS[2]
  return TIME_BUCKETS[3]
}

export function matchesHistoryQuery(job, query) {
  const q = String(query || '').trim().toLowerCase()
  if (!q) return true
  const haystacks = [getHistoryTitle(job), job?.origin, job?.server, job?.error]
  if (Array.isArray(job?.trace)) {
    for (const t of job.trace) {
      haystacks.push(t?.title, t?.type, t?.error, t?.output?.output, t?.output?.text)
    }
  }
  if (Array.isArray(job?.steps)) {
    for (const s of job.steps) {
      haystacks.push(s?.op, s?.command, s?.dest, s?.source)
    }
  }
  if (Array.isArray(job?.results)) {
    for (const r of job.results) {
      haystacks.push(r?.output)
    }
  }
  return haystacks.some(value => value != null && String(value).toLowerCase().includes(q))
}

export function filterHistory(items, { category = 'all', status = 'all', server = 'all', query = '' } = {}) {
  const list = Array.isArray(items) ? items : []
  return list.filter(job => {
    if (category !== 'all' && getHistoryCategory(job) !== category) return false
    if (status !== 'all' && normalizeHistoryStatus(job) !== status) return false
    if (server !== 'all' && (job?.server || '') !== server) return false
    if (!matchesHistoryQuery(job, query)) return false
    return true
  })
}

export function groupHistoryByTime(items, nowMs = Date.now()) {
  const list = Array.isArray(items) ? items : []
  const map = new Map(TIME_BUCKETS.map(bucket => [bucket.key, { ...bucket, items: [] }]))
  for (const item of list) {
    const bucket = getTimeBucket(item?.time, nowMs)
    map.get(bucket.key).items.push(item)
  }
  return TIME_BUCKETS.map(bucket => map.get(bucket.key)).filter(group => group.items.length > 0)
}
