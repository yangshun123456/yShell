import {
  Play,
  Flag,
  GitBranch,
  Tags,
  Upload,
  ArrowRightLeft,
  Archive,
  FileText,
  Terminal,
  Sparkles,
  Clock,
  ShieldCheck,
  Braces,
  Globe
} from 'lucide-vue-next'

export const SSH_NODE_TYPES = new Set(['upload', 'move', 'extract', 'tail', 'command'])
export const CONTINUE_ON_ERROR_TYPES = new Set(['upload', 'move', 'extract', 'tail', 'command', 'llm', 'http'])

export const CATEGORY_META = {
  flow: { id: 'flow', label: '流程控制', color: '#6bf1d0' },
  ssh: { id: 'ssh', label: 'SSH / SFTP', color: '#87aaff' },
  ai: { id: 'ai', label: 'AI 能力', color: '#c89bff' },
  ops: { id: 'ops', label: '运维常用', color: '#ffc678' }
}

export const CONDITION_OPERATORS = [
  { value: 'contains', label: '包含', needsValue: true },
  { value: 'not_contains', label: '不包含', needsValue: true },
  { value: 'equals', label: '等于', needsValue: true },
  { value: 'not_equals', label: '不等于', needsValue: true },
  { value: 'regex', label: '正则匹配', needsValue: true },
  { value: 'gt', label: '大于 (>)', needsValue: true },
  { value: 'lt', label: '小于 (<)', needsValue: true },
  { value: 'gte', label: '大于等于 (>=)', needsValue: true },
  { value: 'lte', label: '小于等于 (<=)', needsValue: true },
  { value: 'empty', label: '为空', needsValue: false },
  { value: 'not_empty', label: '非空', needsValue: false },
  { value: 'is_true', label: '为真 (true)', needsValue: false },
  { value: 'is_false', label: '为假 (false)', needsValue: false }
]

export const NODE_CATALOG = {
  start: {
    type: 'start',
    label: '开始',
    category: 'flow',
    icon: Play,
    description: '定义工作流入口参数，供下游节点引用',
    addable: false,
    defaultData: () => ({
      title: '开始',
      variables: []
    }),
    outputFields: node => {
      const vars = Array.isArray(node?.data?.variables) ? node.data.variables : []
      const fields = []
      for (const v of vars) {
        if (!v?.key?.trim()) continue
        const key = v.key.trim()
        fields.push({ key, label: v.label || key })
        if (v.type === 'file') {
          fields.push({ key: `${key}:filename`, label: `${v.label || key}（文件名）` })
        }
      }
      return fields
    }
  },
  end: {
    type: 'end',
    label: '结束',
    category: 'flow',
    icon: Flag,
    description: '汇总并输出工作流最终结果',
    addable: true,
    defaultData: () => ({
      title: '结束',
      outputs: [{ key: 'result', label: '最终结果', valueTemplate: '' }]
    }),
    outputFields: () => []
  },
  classifier: {
    type: 'classifier',
    label: '意图识别',
    category: 'flow',
    icon: Tags,
    description: '用大模型判断输入意图并路由到对应分支',
    addable: true,
    defaultData: () => ({
      title: '意图识别',
      input: '',
      instruction: '',
      classes: [
        { id: 'c1', name: '正常或部署', description: '状态正常或继续发布' },
        { id: 'c2', name: '异常排查', description: '存在错误日志需要分析或告警' }
      ]
    }),
    outputFields: () => [
      { key: 'className', label: '命中意图名称' },
      { key: 'classId', label: '命中意图 ID' },
      { key: 'reason', label: '判断理由' }
    ]
  },
  if_else: {
    type: 'if_else',
    label: '条件分支',
    category: 'flow',
    icon: GitBranch,
    description: '按变量规则判断条件，择一进入 IF 或 ELSE 分支',
    addable: true,
    defaultData: () => ({
      title: '条件分支',
      branches: [
        {
          id: 'branch_1',
          label: 'IF',
          logic: 'and',
          conditions: [{ variable: '', operator: 'equals', value: '' }]
        }
      ]
    }),
    outputFields: () => [
      { key: 'matchedLabel', label: '命中分支标签' },
      { key: 'matchedBranch', label: '命中分支 ID' }
    ]
  },
  upload: {
    type: 'upload',
    label: '上传文件',
    category: 'ssh',
    icon: Upload,
    description: '通过 SFTP 将本地文件上传至服务器目录或路径',
    addable: true,
    defaultData: () => ({
      title: '上传文件',
      source: '',
      dest: '',
      continueOnError: false
    }),
    outputFields: () => [
      { key: 'remotePath', label: '远程文件路径' },
      { key: 'filename', label: '文件名' },
      { key: 'localPath', label: '本地文件路径' },
      { key: 'ok', label: '是否成功' }
    ]
  },
  move: {
    type: 'move',
    label: '移动文件',
    category: 'ssh',
    icon: ArrowRightLeft,
    description: '移动或重命名服务器上的文件/目录',
    addable: true,
    defaultData: () => ({
      title: '移动文件',
      source: '',
      dest: '',
      continueOnError: false
    }),
    outputFields: () => [
      { key: 'dest', label: '目标路径' },
      { key: 'source', label: '源路径' },
      { key: 'ok', label: '是否成功' }
    ]
  },
  extract: {
    type: 'extract',
    label: '解压归档',
    category: 'ssh',
    icon: Archive,
    description: '将远程 zip/tar 归档安全解压到目标目录',
    addable: true,
    defaultData: () => ({
      title: '解压归档',
      source: '',
      dest: '',
      continueOnError: false
    }),
    outputFields: () => [
      { key: 'dest', label: '解压目录' },
      { key: 'source', label: '归档路径' },
      { key: 'ok', label: '是否成功' }
    ]
  },
  tail: {
    type: 'tail',
    label: '查看日志',
    category: 'ssh',
    icon: FileText,
    description: '读取远程文件末尾 N 行日志输出',
    addable: true,
    defaultData: () => ({
      title: '查看日志',
      source: '',
      lines: 100,
      continueOnError: false
    }),
    outputFields: () => [
      { key: 'output', label: '日志内容' },
      { key: 'source', label: '文件路径' },
      { key: 'lines', label: '行数' },
      { key: 'ok', label: '是否成功' }
    ]
  },
  command: {
    type: 'command',
    label: '自定义命令',
    category: 'ssh',
    icon: Terminal,
    description: '在指定工作目录执行 Shell 命令并返回输出和退出码',
    addable: true,
    defaultData: () => ({
      title: '自定义命令',
      command: '',
      cwd: '',
      timeoutSec: 300,
      continueOnError: false
    }),
    outputFields: () => [
      { key: 'output', label: '命令输出' },
      { key: 'exitCode', label: '退出码' },
      { key: 'ok', label: '是否成功' },
      { key: 'error', label: '错误信息' }
    ]
  },
  llm: {
    type: 'llm',
    label: 'AI 分析',
    category: 'ai',
    icon: Sparkles,
    description: '调用已配置的大模型分析日志、生成摘要或诊断异常',
    addable: true,
    defaultData: () => ({
      title: 'AI 分析',
      systemPrompt: '你是资深 Linux 运维工程师，请简明准确地分析内容并给出可执行建议。',
      userPrompt: '',
      model: '',
      continueOnError: false
    }),
    outputFields: () => [
      { key: 'text', label: '分析文本' },
      { key: 'model', label: '使用模型' },
      { key: 'ok', label: '是否成功' }
    ]
  },
  delay: {
    type: 'delay',
    label: '延时等待',
    category: 'ops',
    icon: Clock,
    description: '暂停指定秒数后再继续执行（如等待服务启动）',
    addable: true,
    defaultData: () => ({
      title: '延时等待',
      seconds: 5
    }),
    outputFields: () => [{ key: 'waitedSeconds', label: '等待秒数' }]
  },
  approval: {
    type: 'approval',
    label: '人工确认',
    category: 'ops',
    icon: ShieldCheck,
    description: '暂停工作流等待人工核查确认后再继续或终止',
    addable: true,
    defaultData: () => ({
      title: '人工确认',
      message: '即将执行关键操作，请核对上游输出后确认是否继续？'
    }),
    outputFields: () => [
      { key: 'approved', label: '是否批准' },
      { key: 'decidedAt', label: '确认时间' }
    ]
  },
  template: {
    type: 'template',
    label: '文本模板',
    category: 'ops',
    icon: Braces,
    description: '将多个上游变量拼接格式化为指定文本',
    addable: true,
    defaultData: () => ({
      title: '文本模板',
      content: ''
    }),
    outputFields: () => [{ key: 'text', label: '生成文本' }]
  },
  http: {
    type: 'http',
    label: 'HTTP 请求',
    category: 'ops',
    icon: Globe,
    description: '发起 HTTP/HTTPS 请求（用于健康检查或 Webhook 通知）',
    addable: true,
    defaultData: () => ({
      title: 'HTTP 请求',
      method: 'POST',
      url: '',
      headers: [],
      bodyType: 'json',
      body: '',
      timeoutSec: 30,
      continueOnError: false
    }),
    outputFields: () => [
      { key: 'status', label: 'HTTP 状态码' },
      { key: 'ok', label: '是否 2xx 成功' },
      { key: 'body', label: '响应正文' },
      { key: 'error', label: '错误信息' }
    ]
  }
}

export const CATEGORY_GROUPS = ['flow', 'ssh', 'ai', 'ops'].map(category => ({
  ...CATEGORY_META[category],
  items: Object.values(NODE_CATALOG).filter(item => item.category === category && item.addable)
}))

export function createWorkflowNode(type, id, position = { x: 200, y: 180 }) {
  const meta = NODE_CATALOG[type]
  if (!meta) throw Error(`未知节点类型: ${type}`)
  return {
    id,
    type: 'workflow',
    nodeType: type,
    deletable: type !== 'start',
    position: { x: position.x, y: position.y },
    data: {
      nodeType: type,
      ...meta.defaultData()
    }
  }
}

/**
 * 将引擎格式节点（node.type = 'start' | 'command' ...）转换为 VueFlow 节点（type = 'workflow'）
 */
export function toFlowNode(engineNode) {
  const nodeType = engineNode.nodeType || engineNode.type
  return {
    id: engineNode.id,
    type: 'workflow',
    deletable: nodeType !== 'start',
    position: { ...(engineNode.position || { x: 100, y: 180 }) },
    data: {
      ...(engineNode.data || {}),
      nodeType
    }
  }
}

/**
 * 将 VueFlow 节点还原为纯 JSON 引擎格式
 */
export function toEngineNode(flowNode) {
  const nodeType = flowNode.data?.nodeType || flowNode.nodeType || flowNode.type
  const cleanData = JSON.parse(JSON.stringify(flowNode.data || {}))
  delete cleanData.nodeType
  return {
    id: flowNode.id,
    type: nodeType,
    position: {
      x: Math.round(flowNode.position?.x || 0),
      y: Math.round(flowNode.position?.y || 0)
    },
    data: cleanData
  }
}

export function createBlankWorkflow() {
  return {
    id: '',
    version: 2,
    name: '新建工作流',
    description: '',
    serverId: '',
    nodes: [
      {
        id: 'start',
        type: 'start',
        position: { x: 80, y: 180 },
        data: NODE_CATALOG.start.defaultData()
      },
      {
        id: 'end',
        type: 'end',
        position: { x: 460, y: 180 },
        data: NODE_CATALOG.end.defaultData()
      }
    ],
    edges: [
      {
        id: 'e_start_end',
        source: 'start',
        sourceHandle: 'default',
        target: 'end',
        targetHandle: 'in'
      }
    ]
  }
}

const LEGACY_TOKEN_RE = /\{\{([^{}#]+?)(?::(文件名|filename))?\}\}/g

export function stepsToWorkflow(steps = [], { name = '新建工作流', serverId = '' } = {}) {
  const varMap = new Map()
  const collect = (val, isUploadSource = false) => {
    if (typeof val !== 'string') return
    for (const m of val.matchAll(LEGACY_TOKEN_RE)) {
      const key = m[1].trim()
      if (!key) continue
      if (!varMap.has(key)) {
        varMap.set(key, {
          key,
          label: key,
          type: isUploadSource ? 'file' : 'text',
          required: true,
          defaultValue: '',
          options: []
        })
      } else if (isUploadSource) {
        varMap.get(key).type = 'file'
      }
    }
  }

  for (const s of steps) {
    collect(s.source, s.op === 'upload')
    collect(s.dest, false)
    collect(s.command, false)
  }

  const startNode = {
    id: 'start',
    type: 'start',
    position: { x: 80, y: 180 },
    data: { title: '开始', variables: [...varMap.values()] }
  }

  const stepNodes = steps.map((s, idx) => {
    const id = `step_${idx + 1}`
    const op = s.op || 'command'
    const meta = NODE_CATALOG[op]
    const data = { ...(meta?.defaultData() || {}), title: meta?.label || op }
    if (op === 'command') data.command = s.command || ''
    else if (op === 'tail') {
      data.source = s.source || ''
      data.lines = s.lines ?? 100
    } else {
      data.source = s.source || ''
      data.dest = s.dest || ''
    }
    return {
      id,
      type: op,
      position: { x: 80 + (idx + 1) * 320, y: 180 },
      data
    }
  })

  const last = stepNodes.at(-1)
  const endOutputs = last
    ? [{
        key: 'result',
        label: '执行结果',
        valueTemplate: `{{#${last.id}.${last.type === 'tail' || last.type === 'command' ? 'output' : last.type === 'upload' ? 'remotePath' : 'dest'}#}}`
      }]
    : []

  const endNode = {
    id: 'end',
    type: 'end',
    position: { x: 80 + (stepNodes.length + 1) * 320, y: 180 },
    data: { title: '结束', outputs: endOutputs }
  }

  const allNodes = [startNode, ...stepNodes, endNode]
  const edges = []
  for (let i = 0; i < allNodes.length - 1; i++) {
    edges.push({
      id: `e_${allNodes[i].id}_${allNodes[i + 1].id}`,
      source: allNodes[i].id,
      sourceHandle: 'default',
      target: allNodes[i + 1].id,
      targetHandle: 'in'
    })
  }

  return { id: '', version: 2, name, description: '', serverId: serverId || '', nodes: allNodes, edges }
}

export function ensureWorkflowV2(item) {
  if (item && typeof item === 'object' && Array.isArray(item.nodes) && item.nodes.length) {
    return {
      ...item,
      version: 2,
      id: item.id || '',
      name: item.name || '未命名工作流',
      description: item.description || '',
      serverId: item.serverId || '',
      edges: Array.isArray(item.edges) ? item.edges : []
    }
  }
  if (item && typeof item === 'object' && Array.isArray(item.steps)) {
    const converted = stepsToWorkflow(item.steps, {
      name: item.name || '未命名工作流',
      serverId: item.serverId || ''
    })
    return {
      ...converted,
      id: item.id || '',
      updatedAt: item.updatedAt || ''
    }
  }
  const blank = createBlankWorkflow()
  return {
    ...blank,
    id: item?.id || '',
    name: item?.name || blank.name,
    serverId: item?.serverId || ''
  }
}

export function getNodeType(node) {
  return node?.data?.nodeType || node?.nodeType || node?.type
}

export function getReachableNodeIds(workflow) {
  const nodes = Array.isArray(workflow?.nodes) ? workflow.nodes : []
  const edges = Array.isArray(workflow?.edges) ? workflow.edges : []
  const start = nodes.find(n => getNodeType(n) === 'start')
  if (!start) return new Set()
  const adj = new Map()
  for (const e of edges) {
    if (!adj.has(e.source)) adj.set(e.source, [])
    adj.get(e.source).push(e.target)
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

export function workflowNeedsSsh(workflow) {
  const nodes = Array.isArray(workflow?.nodes) ? workflow.nodes : []
  const reachable = getReachableNodeIds(workflow)
  return nodes.some(n => reachable.has(n.id) && SSH_NODE_TYPES.has(getNodeType(n)))
}

export function hasCycleInGraph(nodes, edges, candidateEdge = null) {
  const nodeIds = new Set(nodes.map(n => n.id))
  const adj = new Map([...nodeIds].map(id => [id, []]))
  const indegree = new Map([...nodeIds].map(id => [id, 0]))
  const allEdges = candidateEdge ? [...edges, candidateEdge] : edges

  for (const edge of allEdges) {
    if (!nodeIds.has(edge.source) || !nodeIds.has(edge.target)) continue
    if (edge.source === edge.target) return true
    adj.get(edge.source).push(edge.target)
    indegree.set(edge.target, (indegree.get(edge.target) || 0) + 1)
  }

  const queue = []
  for (const [id, deg] of indegree.entries()) {
    if (deg === 0) queue.push(id)
  }
  let visited = 0
  while (queue.length) {
    const id = queue.shift()
    visited++
    for (const next of adj.get(id) || []) {
      const nextDeg = indegree.get(next) - 1
      indegree.set(next, nextDeg)
      if (nextDeg === 0) queue.push(next)
    }
  }
  return visited !== nodeIds.size
}

export function getUpstreamNodes(nodes, edges, targetNodeId) {
  const nodeMap = new Map(nodes.map(n => [n.id, n]))
  const revAdj = new Map()
  for (const e of edges) {
    if (!revAdj.has(e.target)) revAdj.set(e.target, [])
    revAdj.get(e.target).push(e.source)
  }
  const ancestors = []
  const seen = new Set([targetNodeId])
  const queue = [targetNodeId]
  while (queue.length) {
    const id = queue.shift()
    for (const prevId of revAdj.get(id) || []) {
      if (!seen.has(prevId) && nodeMap.has(prevId)) {
        seen.add(prevId)
        ancestors.push(nodeMap.get(prevId))
        queue.push(prevId)
      }
    }
  }
  // 把 start 放最前，其余按发现逆序（离 start 近的在前面）
  const ordered = ancestors.reverse()
  const startIdx = ordered.findIndex(n => getNodeType(n) === 'start')
  if (startIdx > 0) {
    const [startNode] = ordered.splice(startIdx, 1)
    ordered.unshift(startNode)
  }

  return ordered
    .map(node => {
      const nType = getNodeType(node)
      const meta = NODE_CATALOG[nType]
      const fields = (meta?.outputFields?.(node) || []).map(f => ({
        ...f,
        token: `{{#${node.id}.${f.key}#}}`
      }))
      return {
        id: node.id,
        type: nType,
        title: node.data?.title || meta?.label || nType,
        color: CATEGORY_META[meta?.category]?.color || '#6bf1d0',
        fields
      }
    })
    .filter(group => group.fields.length > 0)
}

function truncateText(val, max = 240) {
  const str = String(val ?? '').trim()
  if (!str) return ''
  return str.length > max ? str.slice(0, max) + '…' : str
}

function summarizeNodeConfig(node, nType) {
  const data = node?.data || {}
  switch (nType) {
    case 'start':
      return {
        variables: (Array.isArray(data.variables) ? data.variables : []).map(v => ({
          key: v?.key || '',
          label: v?.label || v?.key || '',
          type: v?.type || 'text',
          ...(v?.defaultValue ? { defaultValue: truncateText(v.defaultValue, 120) } : {})
        }))
      }
    case 'upload':
    case 'move':
    case 'extract':
      return {
        source: truncateText(data.source, 240),
        dest: truncateText(data.dest, 240)
      }
    case 'tail':
      return {
        source: truncateText(data.source, 240),
        lines: data.lines ?? 100
      }
    case 'command':
      return {
        cwd: truncateText(data.cwd, 160),
        command: truncateText(data.command, 240)
      }
    case 'http':
      return {
        method: data.method || 'GET',
        url: truncateText(data.url, 240)
      }
    case 'template':
      return {
        content: truncateText(data.content, 240)
      }
    case 'classifier':
      return {
        input: truncateText(data.input, 160),
        classes: (Array.isArray(data.classes) ? data.classes : [])
          .map(c => c?.name)
          .filter(Boolean)
      }
    case 'if_else':
      return {
        branches: (Array.isArray(data.branches) ? data.branches : [])
          .map(b => b?.label)
          .filter(Boolean)
      }
    case 'delay':
      return { seconds: data.seconds ?? 5 }
    case 'approval':
      return { message: truncateText(data.message, 160) }
    case 'llm':
      return { userPrompt: truncateText(data.userPrompt, 160) }
    case 'end':
      return {
        outputs: (Array.isArray(data.outputs) ? data.outputs : []).map(o => ({
          key: o?.key || '',
          valueTemplate: truncateText(o?.valueTemplate, 160)
        }))
      }
    default:
      return {}
  }
}

function describeNodeContext(node, nType, relation) {
  const data = node?.data || {}
  const suffix = relation === 'canvas' ? '（画布中尚未连线到当前节点）' : ''
  switch (nType) {
    case 'start':
      return '工作流开始入参'
    case 'upload': {
      const src = truncateText(data.source, 120) || '本地文件'
      const dst = truncateText(data.dest, 120) || '远程路径'
      return `上传: ${src} -> ${dst}${suffix}`
    }
    case 'move':
    case 'extract': {
      const src = truncateText(data.source, 120) || '源路径'
      const dst = truncateText(data.dest, 120) || '目标路径'
      return `${src} -> ${dst}${suffix}`
    }
    case 'tail':
      return `日志: ${truncateText(data.source, 120) || '远程日志'}${suffix}`
    default:
      return relation === 'canvas' ? '画布中尚未连线到当前节点' : ''
  }
}

export function buildCommandAiContext(nodes, edges, currentNodeId) {
  const safeNodes = Array.isArray(nodes) ? nodes : []
  const safeEdges = Array.isArray(edges) ? edges : []
  const upstreamGroups = getUpstreamNodes(safeNodes, safeEdges, currentNodeId)
  const upstreamIdSet = new Set(upstreamGroups.map(g => g.id))
  const nodeMap = new Map(safeNodes.map(n => [n.id, n]))

  const variables = []
  const seenTokens = new Set()
  const pushVar = item => {
    if (!item?.token || seenTokens.has(item.token)) return
    seenTokens.add(item.token)
    variables.push(item)
  }

  for (const g of upstreamGroups) {
    const srcNode = nodeMap.get(g.id)
    const context = describeNodeContext(srcNode, g.type, 'upstream')
    for (const f of g.fields) {
      pushVar({
        node: g.title,
        nodeId: g.id,
        nodeType: g.type,
        label: f.label,
        token: f.token,
        relation: 'upstream',
        ...(context ? { context } : {})
      })
    }
  }

  const startNode = safeNodes.find(n => getNodeType(n) === 'start')
  if (startNode && !upstreamIdSet.has(startNode.id)) {
    const meta = NODE_CATALOG.start
    const title = startNode.data?.title || meta?.label || '开始'
    const context = describeNodeContext(startNode, 'start', 'start')
    for (const f of meta?.outputFields?.(startNode) || []) {
      pushVar({
        node: title,
        nodeId: startNode.id,
        nodeType: 'start',
        label: f.label,
        token: `{{#${startNode.id}.${f.key}#}}`,
        relation: 'start',
        ...(context ? { context } : {})
      })
    }
  }

  for (const node of safeNodes) {
    if (!node || node.id === currentNodeId || upstreamIdSet.has(node.id)) continue
    const nType = getNodeType(node)
    if (nType === 'end' || (startNode && node.id === startNode.id)) continue
    const meta = NODE_CATALOG[nType]
    const fields = meta?.outputFields?.(node) || []
    if (!fields.length) continue
    const title = node.data?.title || meta?.label || nType
    const context = describeNodeContext(node, nType, 'canvas')
    for (const f of fields) {
      pushVar({
        node: title,
        nodeId: node.id,
        nodeType: nType,
        label: f.label,
        token: `{{#${node.id}.${f.key}#}}`,
        relation: 'canvas',
        ...(context ? { context } : {})
      })
    }
  }

  const startBucket = []
  const upstreamBucket = []
  const canvasBucket = []
  const currentBucket = []
  const endBucket = []

  for (const node of safeNodes) {
    if (!node) continue
    const nType = getNodeType(node)
    if (node.id === currentNodeId) {
      currentBucket.push({ node, relation: 'current' })
    } else if (nType === 'start') {
      startBucket.push({ node, relation: upstreamIdSet.has(node.id) ? 'upstream' : 'start' })
    } else if (nType === 'end') {
      endBucket.push({ node, relation: 'end' })
    } else if (upstreamIdSet.has(node.id)) {
      upstreamBucket.push({ node, relation: 'upstream' })
    } else {
      canvasBucket.push({ node, relation: 'canvas' })
    }
  }

  const contextNodes = [...startBucket, ...upstreamBucket, ...canvasBucket, ...currentBucket, ...endBucket].map(
    ({ node, relation }) => {
      const nType = getNodeType(node)
      const meta = NODE_CATALOG[nType]
      const outputs =
        relation === 'current' || nType === 'end'
          ? []
          : (meta?.outputFields?.(node) || []).map(f => ({
              key: f.key,
              label: f.label,
              token: `{{#${node.id}.${f.key}#}}`
            }))
      return {
        id: node.id,
        type: nType,
        title: node.data?.title || meta?.label || nType,
        relation,
        config: summarizeNodeConfig(node, nType),
        ...(outputs.length ? { outputs } : {})
      }
    }
  )

  return {
    variables,
    workflowContext: {
      currentNodeId,
      nodes: contextNodes,
      edges: safeEdges.map(e => ({
        source: e.source,
        target: e.target,
        ...(e.sourceHandle && e.sourceHandle !== 'default' ? { sourceHandle: e.sourceHandle } : {})
      }))
    }
  }
}

export function validateWorkflowClient(workflow) {
  const errors = []
  if (!String(workflow?.name || '').trim()) errors.push('请填写工作流名称')
  const nodes = Array.isArray(workflow?.nodes) ? workflow.nodes : []
  const edges = Array.isArray(workflow?.edges) ? workflow.edges : []
  const starts = nodes.filter(n => getNodeType(n) === 'start')
  if (starts.length !== 1) errors.push('工作流必须且只能包含一个「开始」节点')
  if (hasCycleInGraph(nodes, edges)) errors.push('工作流存在循环连线')

  for (const n of nodes) {
    const t = getNodeType(n)
    if (t === 'classifier') {
      const valid = (n.data?.classes || []).some(c => String(c?.name || '').trim())
      if (!valid) errors.push(`节点「${n.data?.title || '意图识别'}」至少需要一个意图分类`)
    }
  }
  return { valid: errors.length === 0, errors }
}
