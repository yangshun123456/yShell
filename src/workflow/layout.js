import { getNodeType } from './schema.js'

function estimateNodeHeight(node) {
  const type = getNodeType(node)
  if (type === 'classifier') {
    const count = Array.isArray(node.data?.classes) ? node.data.classes.length : 1
    return 116 + Math.max(1, count) * 30
  }
  if (type === 'if_else') {
    const count = Array.isArray(node.data?.branches) ? node.data.branches.length : 0
    return 116 + (count + 1) * 30
  }
  return 118
}

export function autoLayoutWorkflow(nodes = [], edges = []) {
  if (!nodes.length) return nodes

  const nodeMap = new Map(nodes.map(n => [n.id, n]))
  const outMap = new Map(nodes.map(n => [n.id, []]))
  const inMap = new Map(nodes.map(n => [n.id, []]))
  const indegree = new Map(nodes.map(n => [n.id, 0]))

  for (const edge of edges) {
    if (!nodeMap.has(edge.source) || !nodeMap.has(edge.target)) continue
    outMap.get(edge.source).push({ target: edge.target, handle: edge.sourceHandle || 'default' })
    inMap.get(edge.target).push(edge.source)
    indegree.set(edge.target, (indegree.get(edge.target) || 0) + 1)
  }

  // Kahn 拓扑排序，优先把 start 放最前面
  const queue = nodes
    .filter(n => indegree.get(n.id) === 0)
    .sort((a, b) => (getNodeType(a) === 'start' ? -1 : getNodeType(b) === 'start' ? 1 : 0))
    .map(n => n.id)

  const topo = []
  const visited = new Set()
  while (queue.length) {
    const id = queue.shift()
    if (visited.has(id)) continue
    visited.add(id)
    topo.push(id)
    for (const { target } of outMap.get(id) || []) {
      const deg = indegree.get(target) - 1
      indegree.set(target, deg)
      if (deg <= 0 && !visited.has(target)) queue.push(target)
    }
  }
  // 兜底任何未进入拓扑的节点
  for (const n of nodes) {
    if (!visited.has(n.id)) topo.push(n.id)
  }

  const rankMap = new Map()
  for (const id of topo) {
    const preds = inMap.get(id) || []
    if (!preds.length) {
      rankMap.set(id, getNodeType(nodeMap.get(id)) === 'start' ? 0 : 0)
    } else {
      const maxPred = Math.max(...preds.map(p => rankMap.get(p) ?? 0))
      rankMap.set(id, maxPred + 1)
    }
  }

  // 根据前驱的 sourceHandle 顺序给同层节点排序，避免分支交叉
  const handleOrder = new Map()
  for (const n of nodes) {
    const t = getNodeType(n)
    if (t === 'classifier') {
      ;(n.data?.classes || []).forEach((c, idx) => handleOrder.set(`${n.id}::class_${c.id}`, idx))
    } else if (t === 'if_else') {
      ;(n.data?.branches || []).forEach((b, idx) => handleOrder.set(`${n.id}::${b.id}`, idx))
      handleOrder.set(`${n.id}::else`, 999)
    }
  }

  const columns = new Map()
  for (const id of topo) {
    const rank = rankMap.get(id) || 0
    if (!columns.has(rank)) columns.set(rank, [])
    columns.get(rank).push(id)
  }

  const xGap = 330
  const yGap = 44
  const startX = 80
  const centerY = 250
  const positionById = new Map()

  const sortedRanks = [...columns.keys()].sort((a, b) => a - b)
  for (const rank of sortedRanks) {
    const colIds = columns.get(rank)
    colIds.sort((a, b) => {
      const score = id => {
        const incoming = edges.filter(e => e.target === id)
        if (!incoming.length) return 0
        const avgY = incoming.reduce((sum, e) => {
          const py = positionById.get(e.source)?.y ?? 0
          const hOrder = handleOrder.get(`${e.source}::${e.sourceHandle || 'default'}`) ?? 0
          return sum + py + hOrder * 40
        }, 0) / incoming.length
        return avgY
      }
      return score(a) - score(b)
    })

    const heights = colIds.map(id => estimateNodeHeight(nodeMap.get(id)))
    const totalHeight = heights.reduce((sum, h) => sum + h, 0) + Math.max(0, colIds.length - 1) * yGap
    let curY = centerY - totalHeight / 2

    colIds.forEach((id, idx) => {
      positionById.set(id, {
        x: Math.round(startX + rank * xGap),
        y: Math.round(curY)
      })
      curY += heights[idx] + yGap
    })
  }

  return nodes.map(node => ({
    ...node,
    position: positionById.get(node.id) || node.position || { x: 80, y: 180 }
  }))
}
