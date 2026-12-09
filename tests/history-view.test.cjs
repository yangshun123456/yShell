const test = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const { pathToFileURL } = require('node:url')

async function loadHelpers() {
  return import(pathToFileURL(path.join(__dirname, '../src/history/historyHelpers.js')).href)
}

test('normalizeHistoryStatus 与 getHistoryCategory 正确分类并归一化工作流与任务记录', async () => {
  const {
    normalizeHistoryStatus,
    getHistoryCategory,
    getHistoryCategoryLabel,
    getHistoryTitle
  } = await loadHelpers()

  const wfDone = { kind: 'workflow', origin: '工作流 / 上传目录测试', status: 'completed', running: false }
  const wfRunning = { kind: 'workflow', origin: '工作流 / 发布', status: 'completed', running: true }
  const wfStopped = { kind: 'workflow', origin: '工作流/构建部署', status: 'canceled', running: false }
  assert.equal(normalizeHistoryStatus(wfDone), 'completed')
  assert.equal(normalizeHistoryStatus(wfRunning), 'running')
  assert.equal(normalizeHistoryStatus(wfStopped), 'canceled')
  assert.equal(getHistoryCategory(wfDone), 'workflow')
  assert.equal(getHistoryCategoryLabel('workflow'), '工作流')
  assert.equal(getHistoryTitle(wfDone), '上传目录测试')
  assert.equal(getHistoryTitle(wfStopped), '构建部署')

  const aiDone = {
    origin: 'AI 操作',
    running: false,
    steps: [{ op: 'command', command: 'df -h' }],
    results: [{ ok: true, output: 'ok' }]
  }
  const aiFailed = {
    origin: '',
    running: false,
    steps: [{ op: 'upload' }, { op: 'extract' }],
    results: [{ ok: true }, { ok: false, output: 'Permission denied' }]
  }
  const taskPartial = {
    origin: '快捷部署模板',
    running: false,
    steps: [{ op: 'upload' }, { op: 'command' }],
    results: [{ ok: true }]
  }
  const taskRunning = {
    origin: '定时任务',
    running: true,
    steps: [{ op: 'command' }],
    results: []
  }

  assert.equal(normalizeHistoryStatus(aiDone), 'completed')
  assert.equal(normalizeHistoryStatus(aiFailed), 'failed')
  assert.equal(normalizeHistoryStatus(taskPartial), 'canceled')
  assert.equal(normalizeHistoryStatus(taskRunning), 'running')
  assert.equal(getHistoryCategory(aiDone), 'ai')
  assert.equal(getHistoryCategory(aiFailed), 'ai')
  assert.equal(getHistoryCategory(taskPartial), 'task')
  assert.equal(getHistoryCategoryLabel('ai'), 'AI 操作')
  assert.equal(getHistoryCategoryLabel('task'), '快捷任务')
  assert.equal(getHistoryTitle(aiFailed), 'AI 操作')
})

test('耗时统计、格式化、步骤计数与相对比例计算准确', async () => {
  const {
    getHistoryDurationMs,
    formatDuration,
    getHistoryStepStats,
    getStepDurationRatio
  } = await loadHelpers()

  const wfJob = {
    kind: 'workflow',
    duration: 65400,
    trace: [
      { status: 'success', duration: 12 },
      { status: 'success', duration: 62000 },
      { status: 'error', duration: 3388 }
    ]
  }
  assert.equal(getHistoryDurationMs(wfJob), 65400)
  assert.equal(formatDuration(65400), '1m 5.4s')
  assert.equal(formatDuration(243), '243 ms')
  assert.equal(formatDuration(1420), '1.4 s')
  assert.equal(formatDuration(null), '—')

  const traceSumOnly = {
    kind: 'workflow',
    trace: [{ status: 'success', duration: 400 }, { status: 'canceled', duration: 600 }]
  }
  assert.equal(getHistoryDurationMs(traceSumOnly), 1000)

  const noDurationJob = { steps: [{ op: 'command' }], results: [{ ok: true }] }
  assert.equal(getHistoryDurationMs(noDurationJob), null)

  assert.deepEqual(getHistoryStepStats(wfJob), {
    total: 3,
    succeeded: 2,
    failed: 1,
    stopped: 0,
    running: 0
  })

  const partialTask = {
    running: false,
    steps: [{ op: 'upload' }, { op: 'extract' }, { op: 'command' }],
    results: [{ ok: true }, { ok: false }]
  }
  assert.deepEqual(getHistoryStepStats(partialTask), {
    total: 3,
    succeeded: 1,
    failed: 1,
    stopped: 1,
    running: 0
  })

  assert.equal(getStepDurationRatio(0, 1000), 0)
  assert.equal(getStepDurationRatio(1, 1000), 3)
  assert.equal(getStepDurationRatio(500, 1000), 50)
  assert.equal(getStepDurationRatio(1200, 1000), 100)
})

test('多维筛选、关键词匹配与时间分段归组正确', async () => {
  const { filterHistory, groupHistoryByTime } = await loadHelpers()

  const now = new Date(2026, 11, 7, 17, 0, 0).getTime()
  const items = [
    {
      id: 'h1',
      kind: 'workflow',
      origin: '工作流 / 上传目录测试',
      server: '我的服务器',
      status: 'completed',
      time: new Date(2026, 11, 7, 15, 9, 12).toISOString(),
      trace: [{ title: '解压归档', status: 'success', output: { text: 'extracted ok' } }]
    },
    {
      id: 'h2',
      origin: 'AI 操作',
      server: '生产节点 A',
      running: false,
      time: new Date(2026, 11, 6, 20, 30, 0).toISOString(),
      steps: [{ op: 'command', command: 'systemctl restart nginx' }],
      results: [{ ok: false, output: 'Unit nginx.service not found' }]
    },
    {
      id: 'h3',
      origin: '发布助手',
      server: '我的服务器',
      running: false,
      time: new Date(2026, 11, 3, 10, 0, 0).toISOString(),
      steps: [{ op: 'upload', dest: '/opt/app.tar.gz' }],
      results: [{ ok: true, output: 'uploaded' }]
    },
    {
      id: 'h4',
      kind: 'workflow',
      origin: '工作流 / 旧归档',
      server: '测试机',
      status: 'canceled',
      time: new Date(2026, 10, 20, 9, 0, 0).toISOString(),
      trace: []
    }
  ]

  assert.deepEqual(
    filterHistory(items, { category: 'workflow' }).map(i => i.id),
    ['h1', 'h4']
  )
  assert.deepEqual(
    filterHistory(items, { status: 'failed' }).map(i => i.id),
    ['h2']
  )
  assert.deepEqual(
    filterHistory(items, { server: '我的服务器' }).map(i => i.id),
    ['h1', 'h3']
  )
  assert.deepEqual(
    filterHistory(items, { query: 'nginx' }).map(i => i.id),
    ['h2']
  )
  assert.deepEqual(
    filterHistory(items, { category: 'ai', status: 'failed', query: 'not found' }).map(i => i.id),
    ['h2']
  )

  const groups = groupHistoryByTime(items, now)
  assert.deepEqual(
    groups.map(g => ({ key: g.key, label: g.label, ids: g.items.map(i => i.id) })),
    [
      { key: 'today', label: '今天', ids: ['h1'] },
      { key: 'yesterday', label: '昨天', ids: ['h2'] },
      { key: 'week', label: '近 7 天', ids: ['h3'] },
      { key: 'older', label: '更早', ids: ['h4'] }
    ]
  )
})

test('App.vue 接入 HistoryView 且分析所选日志按钮与 pre 保持同级父元素', () => {
  const appSource = fs.readFileSync(path.join(__dirname, '../src/App.vue'), 'utf8')
  const viewSource = fs.readFileSync(path.join(__dirname, '../src/components/HistoryView.vue'), 'utf8')

  assert.match(appSource, /import HistoryView from '\.\/components\/HistoryView\.vue'/)
  assert.match(appSource, /<HistoryView[\s\S]*@open-workflow="openWorkflowHistory"[\s\S]*@analyze-log="analyzeLog"/)

  const outputWrapMatch = viewSource.match(
    /<div[^>]*class="hist-step-output-wrap"[^>]*>([\s\S]*?)<\/div>/
  )
  assert.ok(outputWrapMatch, '普通任务输出区域应包裹在 .hist-step-output-wrap 内')
  const wrapInner = viewSource.slice(viewSource.indexOf('selectedJob.results?.[i]?.output'))
  assert.match(wrapInner, /<pre class="hist-output-pre">/)
  assert.match(wrapInner, /@click="emit\('analyze-log',\s*\$event\)"/)
})
