const path = require('node:path')
const { randomUUID } = require('node:crypto')
const fs = require('node:fs')

const posix = path.posix

const NODE_TYPES = [
  'start',
  'end',
  'classifier',
  'if_else',
  'upload',
  'move',
  'extract',
  'tail',
  'command',
  'llm',
  'delay',
  'approval',
  'template',
  'http'
]

const NODE_TYPE_SET = new Set(NODE_TYPES)
const SSH_NODE_TYPES = new Set(['upload', 'move', 'extract', 'tail', 'command'])
const CONTINUE_ON_ERROR_TYPES = new Set(['upload', 'move', 'extract', 'tail', 'command', 'llm', 'http'])
const MAX_EXECUTION_STEPS = 100

const DEFAULT_TITLES = {
  start: '开始',
  end: '结束',
  classifier: '意图识别',
  if_else: '条件分支',
  upload: '上传文件',
  move: '移动文件',
  extract: '解压归档',
  tail: '查看日志',
  command: '自定义命令',
  llm: 'AI 分析',
  delay: '延时等待',
  approval: '人工确认',
  template: '文本模板',
  http: 'HTTP 请求'
}

const VALID_HTTP_METHODS = new Set(['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD'])

function stripCodeFence(raw) {
  return String(raw || '').trim().replace(/^```(?:json)?\s*|\s*```$/g, '')
}

function basenameAny(value) {
  const str = String(value || '')
  if (!str) return ''
  return str.split(/[\\/]/).pop() || ''
}

function hasRelativeDeleteGlob(command) {
  const deletes = String(command || '').matchAll(/(?:^|[\s;&|()])(?:\/[^\s;&|()]+\/)?rm[ \t]+([^;|&\n]*)/g)
  for (const [, args] of deletes) {
    const words = args.match(/(?:'[^']*'|"[^"]*"|[^\s'"])+/g) || []
    if (words.some(word => /[*?\[]/.test(word) && !/^['"]?\//.test(word))) return true
  }
  return false
}

function stringifyValue(val) {
  if (val === undefined || val === null) return ''
  if (typeof val === 'object') return JSON.stringify(val)
  return String(val)
}

function getByPath(context, expr) {
  const trimmed = String(expr || '').trim()
  if (!trimmed) return undefined
  const dotIndex = trimmed.indexOf('.')
  if (dotIndex === -1) {
    return context?.start?.[trimmed]
  }
  const nodeId = trimmed.slice(0, dotIndex).trim()
  const field = trimmed.slice(dotIndex + 1).trim()
  const nodeOutput = context?.[nodeId]
  if (!nodeOutput || typeof nodeOutput !== 'object') return undefined

  if (Object.hasOwn(nodeOutput, field)) return nodeOutput[field]

  const filenameMatch = field.match(/^(.+):(?:文件名|filename)$/)
  if (filenameMatch) {
    const baseKey = filenameMatch[1]
    if (Object.hasOwn(nodeOutput, baseKey)) return basenameAny(nodeOutput[baseKey])
  }

  let current = nodeOutput
  for (const part of field.split('.')) {
    if (current == null || typeof current !== 'object') return undefined
    current = current[part]
  }
  return current
}

const MODERN_TOKEN_RE = /\{\{#([^#]+?)#\}\}/g
const LEGACY_TOKEN_RE = /\{\{([^{}#]+?)(?::(文件名|filename))?\}\}/g

function resolveSingleRef(raw, context) {
  if (typeof raw !== 'string') return raw
  const modernOnly = raw.match(/^\s*\{\{#([^#]+?)#\}\}\s*$/)
  if (modernOnly) {
    return getByPath(context, modernOnly[1])
  }
  const legacyOnly = raw.match(/^\s*\{\{([^{}#]+?)(?::(文件名|filename))?\}\}\s*$/)
  if (legacyOnly) {
    const [, key, filenameSuffix] = legacyOnly
    const val = key.includes('.') ? getByPath(context, key) : context?.start?.[key.trim()]
    return filenameSuffix ? basenameAny(val) : val
  }
  return resolveTemplate(raw, context)
}

function resolveTemplate(str, context) {
  if (str === undefined || str === null) return ''
  let text = String(str)
  text = text.replace(MODERN_TOKEN_RE, (_, expr) => stringifyValue(getByPath(context, expr)))
  text = text.replace(LEGACY_TOKEN_RE, (_, key, filenameSuffix) => {
    const trimmedKey = key.trim()
    const val = trimmedKey.includes('.') ? getByPath(context, trimmedKey) : context?.start?.[trimmedKey]
    return filenameSuffix ? basenameAny(val) : stringifyValue(val)
  })
  return text
}

function normalizeNode(node, index = 0) {
  const type = node?.type
  const id = String(node?.id || (type === 'start' ? 'start' : type === 'end' ? 'end' : `node_${index + 1}`))
  const position = node?.position && Number.isFinite(Number(node.position.x)) && Number.isFinite(Number(node.position.y))
    ? { x: Number(node.position.x), y: Number(node.position.y) }
    : { x: index * 320, y: 180 }
  const data = { ...(node?.data && typeof node.data === 'object' ? node.data : {}) }
  if (!data.title) data.title = DEFAULT_TITLES[type] || type

  if (type === 'start') {
    data.variables = Array.isArray(data.variables)
      ? data.variables
          .filter(v => v && typeof v === 'object' && String(v.key || '').trim())
          .map(v => ({
            key: String(v.key).trim(),
            label: String(v.label || v.key).trim(),
            type: ['text', 'number', 'file', 'path', 'select'].includes(v.type) ? v.type : 'text',
            required: v.required !== false,
            defaultValue: v.defaultValue ?? '',
            options: Array.isArray(v.options) ? v.options.map(String) : []
          }))
      : []
  } else if (type === 'end') {
    data.outputs = Array.isArray(data.outputs)
      ? data.outputs
          .filter(o => o && typeof o === 'object')
          .map(o => ({
            key: String(o.key || '').trim(),
            label: String(o.label || o.key || '').trim(),
            valueTemplate: String(o.valueTemplate ?? '')
          }))
      : []
  } else if (type === 'classifier') {
    data.input = String(data.input ?? '')
    data.instruction = String(data.instruction ?? '')
    data.classes = Array.isArray(data.classes)
      ? data.classes.map((c, idx) => ({
          id: String(c?.id || `c${idx + 1}`),
          name: String(c?.name || ''),
          description: String(c?.description || '')
        }))
      : []
  } else if (type === 'if_else') {
    data.branches = Array.isArray(data.branches)
      ? data.branches.map((b, idx) => ({
          id: String(b?.id || `branch_${idx + 1}`),
          label: String(b?.label || (idx === 0 ? 'IF' : `ELIF ${idx}`)),
          logic: b?.logic === 'or' ? 'or' : 'and',
          conditions: Array.isArray(b?.conditions)
            ? b.conditions.map(c => ({
                variable: String(c?.variable ?? ''),
                operator: String(c?.operator || 'equals'),
                value: String(c?.value ?? '')
              }))
            : []
        }))
      : []
  } else if (type === 'tail') {
    data.source = String(data.source ?? '')
    data.lines = data.lines ?? 100
  } else if (type === 'delay') {
    data.seconds = data.seconds ?? 5
  } else if (type === 'http') {
    const rawMethod = String(data.method || 'GET').toUpperCase()
    data.method = VALID_HTTP_METHODS.has(rawMethod) ? rawMethod : 'GET'
    data.url = String(data.url ?? '')
    data.headers = Array.isArray(data.headers)
      ? data.headers.map(h => ({ key: String(h?.key || ''), value: String(h?.value ?? '') }))
      : data.headers && typeof data.headers === 'object'
        ? Object.entries(data.headers).map(([key, value]) => ({ key, value: String(value ?? '') }))
        : []
    data.bodyType = ['none', 'json', 'text'].includes(data.bodyType) ? data.bodyType : 'none'
    data.body = String(data.body ?? '')
    data.timeoutSec = Number(data.timeoutSec) > 0 ? Number(data.timeoutSec) : 30
  }

  return { id, type, position, data }
}

function normalizeEdge(edge, index = 0) {
  const source = String(edge?.source || '')
  const target = String(edge?.target || '')
  const sourceHandle = String(edge?.sourceHandle || 'default')
  const targetHandle = String(edge?.targetHandle || 'in')
  return {
    id: String(edge?.id || `e_${source}_${sourceHandle}_${target}_${index}`),
    source,
    sourceHandle,
    target,
    targetHandle
  }
}

function migrateLegacyTemplate(item) {
  if (!item || typeof item !== 'object' || Array.isArray(item)) return null

  if (Array.isArray(item.nodes)) {
    return {
      id: item.id || randomUUID(),
      version: 2,
      name: String(item.name || '未命名工作流'),
      description: String(item.description || ''),
      serverId: item.serverId || '',
      updatedAt: item.updatedAt || new Date().toISOString(),
      nodes: item.nodes.map((node, idx) => normalizeNode(node, idx)),
      edges: Array.isArray(item.edges) ? item.edges.map((edge, idx) => normalizeEdge(edge, idx)) : []
    }
  }

  if (!Array.isArray(item.steps)) return null

  const varMap = new Map()
  const collectParams = (value, isUploadSource = false) => {
    if (typeof value !== 'string') return
    for (const match of value.matchAll(LEGACY_TOKEN_RE)) {
      const key = match[1].trim()
      if (!key) continue
      const existing = varMap.get(key)
      const inferredType = isUploadSource ? 'file' : existing?.type || 'text'
      if (!existing) {
        varMap.set(key, {
          key,
          label: key,
          type: inferredType,
          required: true,
          defaultValue: '',
          options: []
        })
      } else if (isUploadSource) {
        existing.type = 'file'
      }
    }
  }

  for (const step of item.steps) {
    if (!step || typeof step !== 'object') continue
    collectParams(step.source, step.op === 'upload')
    collectParams(step.dest, false)
    collectParams(step.command, false)
  }

  const startNode = normalizeNode(
    {
      id: 'start',
      type: 'start',
      position: { x: 80, y: 180 },
      data: { title: '开始', variables: [...varMap.values()] }
    },
    0
  )

  const stepNodes = item.steps.map((step, index) => {
    const id = `step_${index + 1}`
    const op = step?.op || 'command'
    const data = { title: DEFAULT_TITLES[op] || op }
    if (op === 'command') {
      data.command = String(step?.command || '')
      data.cwd = ''
      data.timeoutSec = 300
    } else if (op === 'tail') {
      data.source = String(step?.source || '')
      data.lines = step?.lines ?? 100
    } else {
      data.source = String(step?.source || '')
      data.dest = String(step?.dest || '')
    }
    return normalizeNode({ id, type: op, position: { x: 80 + (index + 1) * 320, y: 180 }, data }, index + 1)
  })

  const lastStep = stepNodes.at(-1)
  const endOutputs = []
  if (lastStep) {
    const defaultField = lastStep.type === 'tail' || lastStep.type === 'command' ? 'output' : lastStep.type === 'upload' ? 'remotePath' : 'dest'
    endOutputs.push({
      key: 'result',
      label: '执行结果',
      valueTemplate: `{{#${lastStep.id}.${defaultField}#}}`
    })
  }

  const endNode = normalizeNode(
    {
      id: 'end',
      type: 'end',
      position: { x: 80 + (stepNodes.length + 1) * 320, y: 180 },
      data: { title: '结束', outputs: endOutputs }
    },
    stepNodes.length + 1
  )

  const allNodes = [startNode, ...stepNodes, endNode]
  const edges = []
  for (let i = 0; i < allNodes.length - 1; i++) {
    edges.push(
      normalizeEdge(
        {
          id: `e_${allNodes[i].id}_${allNodes[i + 1].id}`,
          source: allNodes[i].id,
          sourceHandle: 'default',
          target: allNodes[i + 1].id,
          targetHandle: 'in'
        },
        i
      )
    )
  }

  return {
    id: item.id || randomUUID(),
    version: 2,
    name: String(item.name || '未命名工作流'),
    description: '',
    serverId: item.serverId || '',
    updatedAt: item.updatedAt || new Date().toISOString(),
    nodes: allNodes,
    edges
  }
}

function getReachableNodeIds(workflow) {
  const nodes = Array.isArray(workflow?.nodes) ? workflow.nodes : []
  const edges = Array.isArray(workflow?.edges) ? workflow.edges : []
  const start = nodes.find(n => n.type === 'start')
  if (!start) return new Set()
  const adj = new Map()
  for (const edge of edges) {
    if (!adj.has(edge.source)) adj.set(edge.source, [])
    adj.get(edge.source).push(edge.target)
  }
  const visited = new Set([start.id])
  const queue = [start.id]
  while (queue.length) {
    const id = queue.shift()
    for (const next of adj.get(id) || []) {
      if (!visited.has(next)) {
        visited.add(next)
        queue.push(next)
      }
    }
  }
  return visited
}

function workflowNeedsSsh(workflow) {
  const nodes = Array.isArray(workflow?.nodes) ? workflow.nodes : []
  const reachable = getReachableNodeIds(workflow)
  for (const node of nodes) {
    if (reachable.has(node.id) && SSH_NODE_TYPES.has(node.type)) return true
  }
  return false
}

function validateWorkflow(workflow, { servers } = {}) {
  if (!workflow || typeof workflow !== 'object' || Array.isArray(workflow)) {
    throw Error('工作流格式无效')
  }
  const name = String(workflow.name || '').trim()
  if (!name) throw Error('请填写工作流名称')

  if (workflow.serverId && Array.isArray(servers) && !servers.some(server => server.id === workflow.serverId)) {
    throw Error('请选择有效的绑定服务器')
  }

  if (!Array.isArray(workflow.nodes) || !workflow.nodes.length) {
    throw Error('工作流缺少节点')
  }

  const nodeMap = new Map()
  let startCount = 0
  for (const node of workflow.nodes) {
    if (!node || typeof node !== 'object' || !node.id) throw Error('工作流包含无效节点')
    if (nodeMap.has(node.id)) throw Error(`工作流存在重复节点 ID：${node.id}`)
    if (!NODE_TYPE_SET.has(node.type)) throw Error(`不支持的节点类型：${node.type}`)
    if (node.type === 'start') startCount++
    if (node.type === 'classifier') {
      const classes = node.data?.classes
      if (!Array.isArray(classes) || !classes.some(c => String(c?.name || '').trim())) {
        throw Error(`节点「${node.data?.title || '意图识别'}」至少需要配置一个有效的意图分类`)
      }
    }
    if (node.type === 'command' && typeof node.data?.command === 'string' && node.data.command.includes('\0')) {
      throw Error(`节点「${node.data?.title || '自定义命令'}」包含无效字符`)
    }
    nodeMap.set(node.id, node)
  }

  if (startCount === 0) throw Error('工作流必须包含一个「开始」节点')
  if (startCount > 1) throw Error('工作流只能包含一个「开始」节点')

  const edges = Array.isArray(workflow.edges) ? workflow.edges : []
  const handleUsage = new Set()
  const adj = new Map()
  const indegree = new Map([...nodeMap.keys()].map(id => [id, 0]))

  for (const edge of edges) {
    if (!edge || typeof edge !== 'object') throw Error('工作流连线格式无效')
    const sourceNode = nodeMap.get(edge.source)
    const targetNode = nodeMap.get(edge.target)
    if (!sourceNode || !targetNode) throw Error('工作流连线指向了不存在的节点')
    if (edge.source === edge.target) throw Error('节点不能连接到自身')
    if (sourceNode.type === 'end') throw Error('「结束」节点不能再连接下游节点')

    const handleKey = `${edge.source}::${edge.sourceHandle || 'default'}`
    if (handleUsage.has(handleKey)) {
      throw Error('同一出口桩只能连接一条分支')
    }
    handleUsage.add(handleKey)

    if (!adj.has(edge.source)) adj.set(edge.source, [])
    adj.get(edge.source).push(edge.target)
    indegree.set(edge.target, (indegree.get(edge.target) || 0) + 1)
  }

  // Kahn's algorithm for cycle detection
  const queue = []
  for (const [id, deg] of indegree.entries()) {
    if (deg === 0) queue.push(id)
  }
  let visitedCount = 0
  while (queue.length) {
    const id = queue.shift()
    visitedCount++
    for (const next of adj.get(id) || []) {
      const nextDeg = indegree.get(next) - 1
      indegree.set(next, nextDeg)
      if (nextDeg === 0) queue.push(next)
    }
  }
  if (visitedCount !== nodeMap.size) {
    throw Error('工作流存在循环连线，请检查节点连接')
  }

  return true
}

function evaluateCondition(condition, context) {
  const rawVar = String(condition?.variable || '').trim()
  let rawLeft
  if (rawVar.startsWith('{{')) {
    rawLeft = resolveSingleRef(rawVar, context)
  } else if (rawVar.includes('.')) {
    rawLeft = getByPath(context, rawVar)
  } else {
    rawLeft = context?.start?.[rawVar]
  }
  const leftStr = stringifyValue(rawLeft)
  const rightStr = resolveTemplate(condition?.value ?? '', context)
  const op = condition?.operator || 'equals'

  switch (op) {
    case 'contains':
      return leftStr.includes(rightStr)
    case 'not_contains':
      return !leftStr.includes(rightStr)
    case 'equals':
      return leftStr === rightStr
    case 'not_equals':
      return leftStr !== rightStr
    case 'regex': {
      try {
        return new RegExp(rightStr).test(leftStr)
      } catch (err) {
        throw Error('条件分支正则表达式无效：' + err.message)
      }
    }
    case 'gt':
    case 'lt':
    case 'gte':
    case 'lte': {
      if (!leftStr.trim() || !rightStr.trim()) return false
      const a = Number(leftStr)
      const b = Number(rightStr)
      if (!Number.isFinite(a) || !Number.isFinite(b)) return false
      if (op === 'gt') return a > b
      if (op === 'lt') return a < b
      if (op === 'gte') return a >= b
      return a <= b
    }
    case 'empty':
      return rawLeft === undefined || rawLeft === null || leftStr.trim() === ''
    case 'not_empty':
      return !(rawLeft === undefined || rawLeft === null || leftStr.trim() === '')
    case 'is_true':
      return rawLeft === true || leftStr.trim().toLowerCase() === 'true' || leftStr.trim() === '1'
    case 'is_false':
      return rawLeft === false || leftStr.trim().toLowerCase() === 'false' || leftStr.trim() === '0' || leftStr.trim() === ''
    default:
      throw Error(`不支持的条件操作符：${op}`)
  }
}

function evaluateIfElse(node, context) {
  const branches = Array.isArray(node.data?.branches) ? node.data.branches : []
  for (const branch of branches) {
    const conditions = Array.isArray(branch?.conditions) ? branch.conditions : []
    if (!conditions.length) continue
    const useOr = branch.logic === 'or'
    const matched = useOr
      ? conditions.some(c => evaluateCondition(c, context))
      : conditions.every(c => evaluateCondition(c, context))
    if (matched) {
      return { handle: String(branch.id), label: String(branch.label || branch.id) }
    }
  }
  return { handle: 'else', label: 'ELSE' }
}

function createWorkflowEngine(deps = {}) {
  const {
    exec,
    transfer,
    exists,
    ensureRemoteDirectory,
    call,
    absolute = value => {
      if (typeof value !== 'string' || !value.startsWith('/') || value.includes('\0')) {
        throw Error('请输入远程绝对路径')
      }
      return posix.normalize(value)
    },
    logLines = value => {
      const lines = Number(value)
      if (!Number.isInteger(lines) || lines < 1 || lines > 1000) {
        throw Error('日志行数应在 1 到 1000 之间')
      }
      return lines
    },
    model,
    terminalOutput = () => {},
    quote = str => "'" + String(str).replaceAll("'", "'\\''") + "'",
    extraction = '',
    fetchImpl = globalThis.fetch,
    fsImpl = fs,
    generatedCleanupRules = ''
  } = deps

  const activeRuns = new Map()

  function stopWorkflow(runId, ownerId) {
    const run = activeRuns.get(runId)
    if (!run) return false
    if (ownerId != null && run.ownerId != null && run.ownerId !== ownerId) {
      throw Error('无权停止该工作流')
    }
    run.stopped = true
    run.abortController.abort(Error('用户已停止工作流'))
    if (run.approval) run.approval.finish(false)
    if (run.activeChannel) {
      try {
        run.activeChannel.signal?.('INT')
        run.activeChannel.close?.()
      } catch {}
    }
    return true
  }

  function stopOwnerWorkflows(ownerId) {
    for (const [runId, run] of activeRuns.entries()) {
      if (ownerId == null || run.ownerId === ownerId) {
        stopWorkflow(runId, run.ownerId)
      }
    }
  }

  function stopSessionWorkflows(sessionId) {
    if (!sessionId) return
    for (const [runId, run] of activeRuns.entries()) {
      if (run.sessionId === sessionId) {
        stopWorkflow(runId, run.ownerId)
      }
    }
  }

  function approveWorkflow(runId, ownerId, token, approved) {
    const run = activeRuns.get(runId)
    if (!run || !run.approval || run.approval.token !== token) {
      throw Error('此人工确认请求已失效')
    }
    if (ownerId != null && run.ownerId != null && run.ownerId !== ownerId) {
      throw Error('无权处理该确认请求')
    }
    run.approval.finish(approved === true)
    return true
  }

  async function runNodeByType(node, context, run, { session, stepIndex, emitEvent }) {
    const data = node.data || {}
    switch (node.type) {
      case 'start': {
        return { output: context.start, nextHandle: 'default' }
      }
      case 'end': {
        const outputsList = Array.isArray(data.outputs) ? data.outputs : []
        const result = {}
        for (const item of outputsList) {
          const key = String(item?.key || '').trim()
          if (!key) continue
          result[key] = resolveSingleRef(item.valueTemplate ?? '', context)
        }
        return { output: result, nextHandle: null, finalOutputs: result }
      }
      case 'upload': {
        const source = resolveTemplate(data.source || '', context).trim()
        const rawDest = resolveTemplate(data.dest || '', context).trim()
        if (!source || !path.isAbsolute(source) || !fsImpl.statSync(source).isFile()) {
          throw Error('本地源文件不可用：' + (source || '未选择'))
        }
        const filename = basenameAny(source)
        const normalizedDest = absolute(rawDest)
        const remotePath = normalizedDest.endsWith('/') ? posix.join(normalizedDest, filename) : normalizedDest
        emitEvent('node-progress', {
          runId: run.runId,
          nodeId: node.id,
          label: '准备上传 ' + filename,
          bytes: 0,
          size: 0,
          percent: 0,
          indeterminate: true
        })
        await transfer(session, source, remotePath, true, {
          jobId: run.runId,
          stepIndex,
          nodeId: node.id,
          signal: run.abortController.signal,
          onProgress: ({ bytes = 0, size = 0 } = {}) => {
            const percent = size > 0 ? Math.min(100, Math.floor((bytes / size) * 100)) : 0
            emitEvent('node-progress', {
              runId: run.runId,
              nodeId: node.id,
              label: '上传中 · ' + filename,
              bytes,
              size,
              percent,
              indeterminate: size <= 0
            })
          }
        })
        return {
          output: { localPath: source, remotePath, filename, ok: true },
          nextHandle: 'default'
        }
      }
      case 'move': {
        const source = absolute(resolveTemplate(data.source || '', context).trim())
        const dest = absolute(resolveTemplate(data.dest || '', context).trim())
        if (!(await exists(session, source))) throw Error('远程源文件不存在 ' + source)
        if (await exists(session, dest)) throw Error('目标文件已存在 ' + dest)
        await call(session.sftp, 'rename', source, dest)
        return { output: { source, dest, ok: true }, nextHandle: 'default' }
      }
      case 'extract': {
        const source = absolute(resolveTemplate(data.source || '', context).trim())
        const dest = absolute(resolveTemplate(data.dest || '', context).trim())
        if (!(await exists(session, source))) throw Error('远程归档文件不存在 ' + source)
        emitEvent('node-progress', {
          runId: run.runId,
          nodeId: node.id,
          label: '正在解压归档…',
          indeterminate: true
        })
        await ensureRemoteDirectory(session, dest)
        await exec(session, 'python3 -c ' + quote(extraction) + ' ' + quote(source) + ' ' + quote(dest))
        return { output: { source, dest, ok: true }, nextHandle: 'default' }
      }
      case 'tail': {
        const source = absolute(resolveTemplate(data.source || '', context).trim())
        if (!(await exists(session, source))) throw Error('远程日志文件不存在 ' + source)
        const lines = logLines(data.lines ?? 100)
        const output = await exec(session, 'tail -n ' + lines + ' -- ' + quote(source))
        return { output: { source, output, lines, ok: true }, nextHandle: 'default' }
      }
      case 'command': {
        const cmd = resolveTemplate(data.command || '', context).replace(/\r\n/g, '\n')
        if (!cmd.trim() || cmd.includes('\0')) throw Error('请输入有效的自定义命令')
        const cwdRaw = data.cwd ? resolveTemplate(data.cwd, context).trim() : ''
        const cwd = cwdRaw ? absolute(cwdRaw) : (session.shellCwd || '/')
        const timeoutMs = Number(data.timeoutSec) > 0 ? Number(data.timeoutSec) * 1000 : 300000
        terminalOutput(session, '\r\n$ ' + cmd + '\r\n')
        let result
        try {
          result = await exec(session, 'cd ' + quote(cwd) + ' && { ' + cmd + '\n}', {
            structured: true,
            timeout: timeoutMs,
            onChannel: channel => {
              run.activeChannel = channel
              if (run.stopped) {
                try {
                  channel.signal?.('INT')
                  channel.close?.()
                } catch {}
              }
            },
            onOutput: text => {
              terminalOutput(session, text.replace(/\r?\n/g, '\r\n'))
              emitEvent('node-output', { runId: run.runId, nodeId: node.id, chunk: text })
            }
          })
        } finally {
          run.activeChannel = null
          if (session.shell?.writable && !session.terminalCommand) {
            session.shell.write('\r')
          } else {
            terminalOutput(session, '\r\n')
          }
        }
        const ok = result.exitCode === 0 && !result.signal
        if (!ok) {
          const err = Error(result.output?.trim() || '远程命令失败 ' + (result.signal || result.exitCode))
          err.output = result.output || ''
          err.exitCode = result.exitCode ?? null
          err.signal = result.signal || null
          throw err
        }
        return {
          output: { output: result.output || '', exitCode: result.exitCode ?? 0, signal: result.signal || null, ok: true },
          nextHandle: 'default'
        }
      }
      case 'llm': {
        const systemPrompt = resolveTemplate(data.systemPrompt || '', context).trim()
        const userPrompt = resolveTemplate(data.userPrompt || '', context).trim()
        if (!userPrompt) throw Error('AI 分析节点的提示词不能为空')
        const messages = [
          ...(systemPrompt ? [{ role: 'system', content: systemPrompt }] : []),
          { role: 'user', content: userPrompt }
        ]
        const modelOverride = String(data.model || '').trim() || undefined
        emitEvent('node-progress', {
          runId: run.runId,
          nodeId: node.id,
          label: '正在调用 AI 模型…',
          indeterminate: true
        })
        const text = await model(messages, modelOverride)
        return {
          output: { text, model: modelOverride || '默认模型', ok: true },
          nextHandle: 'default'
        }
      }
      case 'classifier': {
        const classes = Array.isArray(data.classes) ? data.classes.filter(c => c && String(c.name || '').trim()) : []
        if (!classes.length) throw Error('意图识别节点至少需要配置一个分类')
        const inputText = resolveTemplate(data.input || '', context).trim()
        const instruction = resolveTemplate(data.instruction || '', context).trim()
        if (!inputText) throw Error('意图识别节点的输入内容不能为空')
        const classList = classes.map(c => ({
          id: c.id,
          name: c.name,
          ...(c.description ? { description: c.description } : {})
        }))
        emitEvent('node-progress', {
          runId: run.runId,
          nodeId: node.id,
          label: '正在识别意图…',
          indeterminate: true
        })
        const raw = await model([
          {
            role: 'system',
            content: [
              '你是工作流意图识别路由器。根据输入内容和可选分类列表，选择最匹配的一个分类。',
              '只返回严格 JSON：{"classId":"分类id","reason":"简短判断理由"}。',
              instruction ? '补充判断指令：' + instruction : ''
            ]
              .filter(Boolean)
              .join('\n')
          },
          {
            role: 'user',
            content: JSON.stringify({ input: inputText, classes: classList })
          }
        ])
        let parsed
        try {
          parsed = JSON.parse(stripCodeFence(raw))
        } catch {
          throw Error('意图识别模型未返回有效的 JSON')
        }
        const matched = classes.find(
          c => c.id === parsed?.classId || c.name.trim().toLowerCase() === String(parsed?.classId || parsed?.className || '').trim().toLowerCase()
        )
        if (!matched) {
          throw Error('意图识别未能匹配到已配置的分类')
        }
        return {
          output: {
            classId: matched.id,
            className: matched.name,
            reason: typeof parsed?.reason === 'string' ? parsed.reason : ''
          },
          nextHandle: 'class_' + matched.id
        }
      }
      case 'if_else': {
        const matched = evaluateIfElse(node, context)
        return {
          output: { matchedBranch: matched.handle, matchedLabel: matched.label },
          nextHandle: matched.handle
        }
      }
      case 'delay': {
        const seconds = Number(data.seconds)
        if (!Number.isFinite(seconds) || seconds <= 0 || seconds > 3600) {
          throw Error('延时秒数应在 1 到 3600 之间')
        }
        const started = Date.now()
        const reportDelay = () => {
          const elapsed = Math.min(seconds, Math.round((Date.now() - started) / 1000))
          const percent = Math.min(100, Math.round((elapsed / seconds) * 100))
          emitEvent('node-progress', {
            runId: run.runId,
            nodeId: node.id,
            label: `延时等待 ${elapsed}s / ${seconds}s`,
            elapsed,
            total: seconds,
            percent,
            indeterminate: false
          })
        }
        reportDelay()
        await new Promise((resolve, reject) => {
          if (run.abortController.signal.aborted) {
            reject(run.abortController.signal.reason || Error('用户已停止工作流'))
            return
          }
          const ticker = setInterval(reportDelay, 1000)
          const cleanup = () => {
            clearInterval(ticker)
            run.abortController.signal.removeEventListener('abort', onAbort)
          }
          const timer = setTimeout(() => {
            cleanup()
            resolve()
          }, Math.round(seconds * 1000))
          const onAbort = () => {
            clearTimeout(timer)
            cleanup()
            reject(run.abortController.signal.reason || Error('用户已停止工作流'))
          }
          run.abortController.signal.addEventListener('abort', onAbort, { once: true })
        })
        return { output: { waitedSeconds: seconds }, nextHandle: 'default' }
      }
      case 'approval': {
        const title = resolveTemplate(data.title || '人工确认', context).trim() || '人工确认'
        const message = resolveTemplate(data.message || '请确认是否继续执行后续步骤', context).trim()
        const token = randomUUID()
        const approved = await new Promise(resolve => {
          if (run.stopped || run.abortController.signal.aborted) {
            resolve(false)
            return
          }
          const timer = setTimeout(() => run.approval?.finish(false), 10 * 60 * 1000)
          const finish = accepted => {
            clearTimeout(timer)
            run.approval = null
            resolve(accepted)
          }
          run.approval = { token, finish }
          emitEvent('node-approval', {
            runId: run.runId,
            nodeId: node.id,
            token,
            title,
            message
          })
        })
        if (!approved) {
          run.stopped = true
          return { canceled: true }
        }
        return {
          output: { approved: true, decidedAt: new Date().toISOString() },
          nextHandle: 'default'
        }
      }
      case 'template': {
        const text = resolveTemplate(data.content || '', context)
        return { output: { text }, nextHandle: 'default' }
      }
      case 'http': {
        if (typeof fetchImpl !== 'function') throw Error('当前运行环境不支持 HTTP 请求')
        const method = String(data.method || 'GET').toUpperCase()
        if (!VALID_HTTP_METHODS.has(method)) throw Error('不支持的 HTTP 方法：' + method)
        const urlStr = resolveTemplate(data.url || '', context).trim()
        if (!urlStr) throw Error('请填写 HTTP 请求地址')
        let url
        try {
          url = new URL(urlStr)
        } catch {
          throw Error('HTTP 请求地址无效：' + urlStr)
        }
        if (!['http:', 'https:'].includes(url.protocol)) {
          throw Error('HTTP 请求仅支持 http 或 https 协议')
        }
        const headers = {}
        const headerList = Array.isArray(data.headers) ? data.headers : []
        for (const h of headerList) {
          const k = String(h?.key || '').trim()
          if (!k) continue
          headers[k] = resolveTemplate(h?.value ?? '', context)
        }
        let body
        if (!['GET', 'HEAD'].includes(method) && data.bodyType !== 'none') {
          body = resolveTemplate(data.body || '', context)
          if (data.bodyType === 'json' && !Object.keys(headers).some(k => k.toLowerCase() === 'content-type')) {
            headers['Content-Type'] = 'application/json'
          }
        }
        const timeoutMs = Number(data.timeoutSec) > 0 ? Number(data.timeoutSec) * 1000 : 30000
        const signal = typeof AbortSignal.any === 'function'
          ? AbortSignal.any([run.abortController.signal, AbortSignal.timeout(timeoutMs)])
          : run.abortController.signal
        emitEvent('node-progress', {
          runId: run.runId,
          nodeId: node.id,
          label: `正在请求 ${method} ${url.host}`,
          indeterminate: true
        })
        const response = await fetchImpl(url.toString(), { method, headers, body, signal })
        const bodyText = await response.text()
        const respHeaders = {}
        response.headers?.forEach?.((value, key) => {
          respHeaders[key] = value
        })
        const output = {
          status: response.status,
          ok: response.ok,
          body: bodyText,
          headers: respHeaders,
          error: response.ok ? '' : 'HTTP ' + response.status
        }
        if (!response.ok) {
          const err = Error('HTTP 请求返回状态码 ' + response.status)
          err.httpResult = output
          throw err
        }
        return { output, nextHandle: 'default' }
      }
      default:
        throw Error('未知节点类型：' + node.type)
    }
  }

  async function runWorkflow({ runId = randomUUID(), workflow: rawWorkflow, inputs = {}, session = null, ownerId = null, emit = () => {} } = {}) {
    const workflow = migrateLegacyTemplate(rawWorkflow)
    validateWorkflow(workflow)

    const needsSsh = workflowNeedsSsh(workflow)
    if (workflow.serverId) {
      if (!session || session.closed) throw Error('请先连接此工作流绑定的服务器')
      if (workflow.serverId !== session.server.id) {
        throw Error('此工作流仅可在绑定的服务器上运行')
      }
    } else if (needsSsh) {
      if (!session || session.closed) throw Error('请先连接目标服务器')
    }

    const nodeMap = new Map(workflow.nodes.map(node => [node.id, node]))
    const startNode = workflow.nodes.find(node => node.type === 'start')
    const startVars = Array.isArray(startNode.data?.variables) ? startNode.data.variables : []

    const resolvedInputs = {}
    for (const v of startVars) {
      const incoming = inputs[v.key]
      const value = incoming !== undefined && incoming !== null && String(incoming) !== ''
        ? incoming
        : (v.defaultValue ?? '')
      if (v.required && String(value).trim() === '') {
        throw Error(`请填写必填参数「${v.label || v.key}」`)
      }
      resolvedInputs[v.key] = v.type === 'number' && String(value).trim() !== '' ? Number(value) : value
      if (v.type === 'file') {
        resolvedInputs[`${v.key}:filename`] = basenameAny(value)
      }
    }
    for (const [k, v] of Object.entries(inputs || {})) {
      if (!Object.hasOwn(resolvedInputs, k)) {
        resolvedInputs[k] = v
      }
    }

    const edgeByHandle = new Map()
    for (const edge of workflow.edges) {
      edgeByHandle.set(`${edge.source}::${edge.sourceHandle || 'default'}`, edge)
    }

    const run = {
      runId,
      ownerId,
      sessionId: session?.id || null,
      abortController: new AbortController(),
      activeChannel: null,
      approval: null,
      stopped: false
    }
    activeRuns.set(runId, run)

    const startedAt = new Date().toISOString()
    const runStartMs = Date.now()
    const emitEvent = (kind, payload) => emit({ kind, ...payload })

    const context = { start: resolvedInputs }
    const trace = []
    const executedIds = new Set()
    let finalOutputs = null
    let status = 'completed'
    let runError = ''

    emitEvent('run-start', {
      runId,
      workflowId: workflow.id,
      workflowName: workflow.name,
      startedAt,
      inputs: resolvedInputs
    })

    try {
      let currentNode = startNode
      let stepsExecuted = 0

      while (currentNode) {
        if (run.stopped || run.abortController.signal.aborted) {
          status = 'canceled'
          break
        }
        if (++stepsExecuted > MAX_EXECUTION_STEPS) {
          throw Error(`工作流执行超过最大步数限制（${MAX_EXECUTION_STEPS} 步）`)
        }

        const nodeStartMs = Date.now()
        const nodeTitle = currentNode.data?.title || DEFAULT_TITLES[currentNode.type] || currentNode.type
        executedIds.add(currentNode.id)
        emitEvent('node-start', {
          runId,
          nodeId: currentNode.id,
          type: currentNode.type,
          title: nodeTitle,
          startedAt: new Date(nodeStartMs).toISOString()
        })

        let outcome
        let nodeStatus = 'success'
        let nodeError = ''
        let nextHandle = 'default'
        let nodeOutput = {}

        try {
          outcome = await runNodeByType(currentNode, context, run, { session, stepIndex: stepsExecuted - 1, emitEvent })
          if (outcome?.canceled) {
            nodeStatus = 'canceled'
            nodeOutput = { canceled: true }
            status = 'canceled'
            nextHandle = null
          } else {
            nodeOutput = outcome?.output ?? {}
            nextHandle = outcome?.nextHandle ?? null
            if (outcome?.finalOutputs !== undefined) {
              finalOutputs = outcome.finalOutputs
            }
          }
        } catch (err) {
          if (run.stopped || run.abortController.signal.aborted) {
            nodeStatus = 'canceled'
            nodeError = '工作流已停止'
            status = 'canceled'
            nextHandle = null
          } else if (CONTINUE_ON_ERROR_TYPES.has(currentNode.type) && currentNode.data?.continueOnError) {
            nodeStatus = 'error'
            nodeError = err.message
            nodeOutput = err.httpResult || {
              ok: false,
              error: err.message,
              output: err.output || '',
              exitCode: err.exitCode ?? null,
              signal: err.signal || null
            }
            nextHandle = 'default'
          } else {
            nodeStatus = 'error'
            nodeError = err.message
            nodeOutput = err.httpResult || {
              ok: false,
              error: err.message,
              output: err.output || '',
              exitCode: err.exitCode ?? null
            }
            const duration = Date.now() - nodeStartMs
            context[currentNode.id] = nodeOutput
            trace.push({
              nodeId: currentNode.id,
              type: currentNode.type,
              title: nodeTitle,
              status: nodeStatus,
              duration,
              output: nodeOutput,
              error: nodeError
            })
            emitEvent('node-end', {
              runId,
              nodeId: currentNode.id,
              status: nodeStatus,
              duration,
              output: nodeOutput,
              error: nodeError,
              nextHandle: null
            })
            throw err
          }
        }

        const duration = Date.now() - nodeStartMs
        context[currentNode.id] = nodeOutput
        trace.push({
          nodeId: currentNode.id,
          type: currentNode.type,
          title: nodeTitle,
          status: nodeStatus,
          duration,
          output: nodeOutput,
          ...(nodeError ? { error: nodeError } : {})
        })
        emitEvent('node-end', {
          runId,
          nodeId: currentNode.id,
          status: nodeStatus,
          duration,
          output: nodeOutput,
          error: nodeError,
          nextHandle
        })

        if (status === 'canceled' || !nextHandle) break

        const nextEdge = edgeByHandle.get(`${currentNode.id}::${nextHandle}`)
        currentNode = nextEdge ? nodeMap.get(nextEdge.target) : null
      }
    } catch (err) {
      status = 'failed'
      runError = err.message
    } finally {
      activeRuns.delete(runId)
    }

    const skippedNodeIds = workflow.nodes
      .filter(node => !executedIds.has(node.id))
      .map(node => node.id)

    const totalDuration = Date.now() - runStartMs
    const record = {
      id: runId,
      kind: 'workflow',
      workflowId: workflow.id,
      workflowSnapshot: workflow,
      origin: '工作流 / ' + workflow.name,
      server: session?.server?.name || '本地 / 无需服务器',
      serverId: session?.server?.id || '',
      endpoint: session ? `${session.server.host}:${session.server.port}/${session.server.user}` : '',
      time: startedAt,
      status,
      duration: totalDuration,
      inputs: resolvedInputs,
      trace,
      skippedNodeIds,
      finalOutputs: finalOutputs || {},
      ...(runError ? { error: runError } : {})
    }

    emitEvent('run-end', {
      runId,
      status,
      duration: totalDuration,
      skippedNodeIds,
      finalOutputs: record.finalOutputs,
      error: runError,
      record
    })

    return record
  }

  async function generateWorkflowFromPrompt(request) {
    if (typeof model !== 'function') throw Error('模型服务不可用')
    const promptText = String(request || '').trim()
    if (!promptText) throw Error('请输入工作流需求描述')

    const raw = await model([
      {
        role: 'system',
        content: [
          '你是服务器运维工作流编排专家。根据用户描述生成类似 Dify 的可执行 SSH 运维工作流 JSON。只返回严格 JSON，不要包含 Markdown 说明。',
          generatedCleanupRules,
          '若关键操作目标完全无法推断，可返回 {"question":"需要补充的问题"}；只要目标明确或可通过开始参数传入，就直接生成完整工作流。',
          '工作流 JSON 格式：',
          '{"name":"工作流名称","description":"简短说明","nodes":[{"id":"nodeId","type":"节点类型","data":{...}}],"edges":[{"source":"源节点id","sourceHandle":"出口桩","target":"目标节点id","targetHandle":"in"}]}',
          '可用节点类型及 data 字段：',
          '1. start (必须有且仅1个，id="start"): {"title":"开始","variables":[{"key":"参数键","label":"中文名","type":"text|number|file|path|select","required":true,"defaultValue":""}]}',
          '2. end (建议收尾): {"title":"结束","outputs":[{"key":"result","label":"结果","valueTemplate":"{{#上游节点id.字段#}}"}]}',
          '3. classifier (意图识别): {"title":"意图识别","input":"{{#start.参数#}}","instruction":"判断规则","classes":[{"id":"c1","name":"分类1","description":"说明"}]} -> 对应 sourceHandle 为 "class_c1"',
          '4. if_else (条件分支): {"title":"条件分支","branches":[{"id":"b1","label":"IF","logic":"and","conditions":[{"variable":"{{#cmd1.exitCode#}}","operator":"equals|not_equals|contains|not_contains|regex|gt|lt|empty|not_empty","value":"0"}]}]} -> 命中走 sourceHandle="b1"，兜底走 sourceHandle="else"',
          '5. upload: {"title":"上传文件","source":"{{#start.localFile#}}","dest":"{{#start.targetDir#}}/{{#start.localFile:filename#}}","continueOnError":false}',
          '6. move: {"title":"移动文件","source":"/绝对源路径","dest":"/绝对目标路径","continueOnError":false}',
          '7. extract: {"title":"解压归档","source":"/绝对压缩包路径","dest":"/绝对目标目录","continueOnError":false}',
          '8. tail: {"title":"查看日志","source":"/绝对日志路径","lines":100,"continueOnError":false}',
          '9. command: {"title":"自定义命令","command":"单行或多行 shell 命令","cwd":"","timeoutSec":300,"continueOnError":false}',
          '10. llm (AI分析): {"title":"AI 分析","systemPrompt":"系统角色","userPrompt":"分析以下输出：{{#tail1.output#}}","continueOnError":false}',
          '11. delay: {"title":"延时等待","seconds":5}',
          '12. approval: {"title":"人工确认","message":"即将执行关键操作，确认是否继续？"}',
          '13. template: {"title":"文本模板","content":"组装内容 {{#llm1.text#}}"}',
          '14. http: {"title":"HTTP 请求","method":"GET|POST","url":"https://...","headers":[],"bodyType":"none|json|text","body":"","timeoutSec":30,"continueOnError":false}',
          '除 classifier 和 if_else 外，所有节点的 sourceHandle 必须为 "default"。',
          '变量引用统一使用 {{#nodeId.field#}}；对 file 类型入参可用 {{#start.key:filename#}} 引用文件名。',
          '不能出现循环连线或自环；同一 (source, sourceHandle) 只能有 1 条出边。'
        ]
          .filter(Boolean)
          .join('\n')
      },
      { role: 'user', content: promptText }
    ])

    let parsed
    try {
      parsed = JSON.parse(stripCodeFence(raw))
    } catch {
      throw Error('模型未返回有效的工作流 JSON，请重试')
    }

    if (typeof parsed?.question === 'string' && parsed.question.trim()) {
      return { question: parsed.question.trim() }
    }

    if (!parsed || typeof parsed !== 'object' || !Array.isArray(parsed.nodes) || !parsed.nodes.length) {
      throw Error('模型返回的工作流结构无效')
    }

    for (const node of parsed.nodes) {
      if (node?.type === 'command') {
        const cmd = String(node.data?.command || '')
        if (!cmd.trim() || cmd.includes('\0')) {
          throw Error('模型生成的命令节点内容无效')
        }
        if (hasRelativeDeleteGlob(cmd)) {
          throw Error('生成的删除命令使用了相对通配符，请指定绝对目录后重新生成')
        }
      }
    }

    const workflow = migrateLegacyTemplate({
      id: randomUUID(),
      version: 2,
      name: String(parsed.name || 'AI 生成工作流').trim(),
      description: String(parsed.description || '').trim(),
      serverId: '',
      nodes: parsed.nodes,
      edges: Array.isArray(parsed.edges) ? parsed.edges : []
    })

    validateWorkflow(workflow)
    return { workflow }
  }

  async function generateCommandFromPrompt({ request, currentCommand = '', cwd = '', variables = [], workflowContext = null } = {}) {
    if (typeof model !== 'function') throw Error('模型服务不可用')
    const promptText = String(request || '').trim()
    if (!promptText) throw Error('请输入想要让 AI 生成的命令需求')

    const varList = Array.isArray(variables) ? variables : []
    const raw = await model([
      {
        role: 'system',
        content: [
          '你是 Linux / SSH 运维 Shell 命令助手。根据用户在工作流「自定义命令」节点中的需求生成安全、可执行的 Shell 命令。只返回严格 JSON。',
          generatedCleanupRules,
          '返回格式：{"command":"Shell 命令（支持多行）","explanation":"简短中文说明"}；如果关键路径或目标完全不明确，返回 {"question":"需要补充的问题"}。',
          '输入可能包含 workflowContext（完整画布节点与连线上下文，含开始节点文件/文本入参、上传文件 upload / 移动 move / 解压 extract / 命令 command 等节点的路径配置与输出 token）和 availableVariables（变量列表，relation 为 upstream=已连线上游、start=开始入参、canvas=画布中未连线节点）。',
          '如果传入了可用变量列表或 workflowContext（token 形如 {{#节点id.字段#}}），在需要引用前置节点输出或开始入参时直接使用对应 token。',
          '重要：当用户提到“刚上传的文件”“上传的压缩包”“前面步骤的文件/路径/输出”等，禁止反问用户具体文件名，必须直接结合 workflowContext 和 availableVariables 生成动态变量命令：',
          '1) 若已有连线上游 upload 节点（relation="upstream"），优先使用 {{#<uploadId>.filename#}} 或 {{#<uploadId>.remotePath#}}；',
          '2) 若 upload 节点在画布中但尚未连线（relation="canvas"），仍使用 {{#<uploadId>.filename#}} / {{#<uploadId>.remotePath#}}（或当上传源文件来自开始文件入参时可用 {{#start.<参数键>:filename#}}）生成命令，并在 explanation 中简短提醒用户将上传节点连线到当前命令节点之前；',
          '3) 清理目录内除指定/刚上传文件外的所有文件与子目录时，必须使用绝对目录和安全写法（禁止相对通配符），例如：find /目标目录 -mindepth 1 -maxdepth 1 ! -name \'{{#<uploadId>.filename#}}\' -exec rm -rf -- {} +。',
          '若用户提供了当前已有命令，可在此基础上修改、补充或优化。禁止返回包含控制字符（\\0）的命令。'
        ]
          .filter(Boolean)
          .join('\n')
      },
      {
        role: 'user',
        content: JSON.stringify({
          request: promptText,
          ...(currentCommand ? { currentCommand } : {}),
          ...(cwd ? { cwd } : {}),
          ...(varList.length ? { availableVariables: varList } : {}),
          ...(workflowContext ? { workflowContext } : {})
        })
      }
    ])

    let parsed
    try {
      parsed = JSON.parse(stripCodeFence(raw))
    } catch {
      throw Error('模型未返回有效的命令 JSON，请重试')
    }

    if (typeof parsed?.question === 'string' && parsed.question.trim()) {
      return { question: parsed.question.trim() }
    }

    const command = typeof parsed?.command === 'string' ? parsed.command.replace(/\r\n/g, '\n').trim() : ''
    if (!command || command.includes('\0')) {
      throw Error('模型没有生成有效的命令')
    }
    if (hasRelativeDeleteGlob(command)) {
      throw Error('生成的删除命令使用了相对通配符，请指定绝对目录后重新生成')
    }

    return {
      command,
      explanation: typeof parsed?.explanation === 'string' ? parsed.explanation.trim() : ''
    }
  }

  return {
    validateWorkflow,
    runWorkflow,
    stopWorkflow,
    stopOwnerWorkflows,
    stopSessionWorkflows,
    approveWorkflow,
    generateWorkflowFromPrompt,
    generateCommandFromPrompt
  }
}

module.exports = {
  NODE_TYPES,
  SSH_NODE_TYPES,
  CONTINUE_ON_ERROR_TYPES,
  MAX_EXECUTION_STEPS,
  DEFAULT_TITLES,
  hasRelativeDeleteGlob,
  resolveSingleRef,
  resolveTemplate,
  migrateLegacyTemplate,
  getReachableNodeIds,
  workflowNeedsSsh,
  validateWorkflow,
  evaluateCondition,
  evaluateIfElse,
  createWorkflowEngine
}
