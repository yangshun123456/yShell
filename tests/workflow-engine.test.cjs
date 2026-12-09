const test = require('node:test')
const assert = require('node:assert/strict')
const path = require('node:path')
const {
  migrateLegacyTemplate,
  resolveTemplate,
  resolveSingleRef,
  validateWorkflow,
  workflowNeedsSsh,
  evaluateIfElse,
  createWorkflowEngine
} = require('../desktop/workflow-engine.cjs')

test('migrateLegacyTemplate converts linear steps and extracts start variables', () => {
  const legacy = {
    id: 'tpl-1',
    name: '上传并解压部署',
    serverId: 'srv-1',
    steps: [
      { op: 'upload', source: '{{本地文件}}', dest: '{{目标目录}}/{{本地文件:文件名}}' },
      { op: 'extract', source: '{{目标目录}}/{{本地文件:文件名}}', dest: '{{目标目录}}' },
      { op: 'tail', source: '/var/log/app.log', lines: 50 },
      { op: 'command', command: 'systemctl restart app' }
    ]
  }

  const wf = migrateLegacyTemplate(legacy)
  assert.equal(wf.id, 'tpl-1')
  assert.equal(wf.version, 2)
  assert.equal(wf.serverId, 'srv-1')
  assert.equal(wf.nodes.length, 6) // start + 4 steps + end
  assert.equal(wf.edges.length, 5)

  const start = wf.nodes.find(n => n.type === 'start')
  assert.ok(start)
  assert.deepEqual(
    start.data.variables.map(v => ({ key: v.key, type: v.type })),
    [
      { key: '本地文件', type: 'file' },
      { key: '目标目录', type: 'text' }
    ]
  )

  validateWorkflow(wf, { servers: [{ id: 'srv-1' }] })
  assert.equal(workflowNeedsSsh(wf), true)
})

test('resolveTemplate and resolveSingleRef support modern and legacy syntax', () => {
  const ctx = {
    start: { pkg: '/Users/demo/release.tar.gz', env: 'prod', count: 5 },
    cmd_1: { output: 'OK\nready', exitCode: 0 }
  }

  assert.equal(resolveTemplate('部署 {{#start.env#}} -> {{#start.pkg:filename#}}', ctx), '部署 prod -> release.tar.gz')
  assert.equal(resolveTemplate('旧格式 {{env}} / {{pkg:文件名}}', ctx), '旧格式 prod / release.tar.gz')
  assert.equal(resolveTemplate('输出：{{#cmd_1.output#}} ({{#cmd_1.exitCode#}})', ctx), '输出：OK\nready (0)')
  assert.equal(resolveSingleRef('{{#cmd_1.exitCode#}}', ctx), 0)
  assert.equal(resolveSingleRef('{{#start.count#}}', ctx), 5)
})

test('validateWorkflow enforces graph invariants and single outbound edge per handle', () => {
  const validGraph = {
    name: '分支汇合图',
    nodes: [
      { id: 'start', type: 'start', data: { title: '开始', variables: [] } },
      {
        id: 'cond',
        type: 'if_else',
        data: {
          title: '判断',
          branches: [{ id: 'b1', label: 'IF', logic: 'and', conditions: [{ variable: '{{#start.x#}}', operator: 'equals', value: '1' }] }]
        }
      },
      { id: 'a', type: 'template', data: { content: 'A' } },
      { id: 'b', type: 'template', data: { content: 'B' } },
      { id: 'end', type: 'end', data: { outputs: [] } }
    ],
    edges: [
      { source: 'start', sourceHandle: 'default', target: 'cond' },
      { source: 'cond', sourceHandle: 'b1', target: 'a' },
      { source: 'cond', sourceHandle: 'else', target: 'b' },
      { source: 'a', sourceHandle: 'default', target: 'end' },
      { source: 'b', sourceHandle: 'default', target: 'end' }
    ]
  }
  assert.equal(validateWorkflow(validGraph), true)

  // Missing start
  assert.throws(
    () => validateWorkflow({ ...validGraph, nodes: validGraph.nodes.filter(n => n.type !== 'start'), edges: [] }),
    /开始/
  )

  // Duplicate start
  assert.throws(
    () => validateWorkflow({
      ...validGraph,
      nodes: [...validGraph.nodes, { id: 'start2', type: 'start', data: { variables: [] } }]
    }),
    /只能包含一个/
  )

  // Self loop
  assert.throws(
    () => validateWorkflow({
      ...validGraph,
      edges: [...validGraph.edges, { source: 'a', sourceHandle: 'extra', target: 'a' }]
    }),
    /不能连接到自身/
  )

  // Cycle
  assert.throws(
    () => validateWorkflow({
      name: '环',
      nodes: [
        { id: 'start', type: 'start', data: { variables: [] } },
        { id: 'n1', type: 'template', data: { content: '1' } },
        { id: 'n2', type: 'template', data: { content: '2' } }
      ],
      edges: [
        { source: 'start', sourceHandle: 'default', target: 'n1' },
        { source: 'n1', sourceHandle: 'default', target: 'n2' },
        { source: 'n2', sourceHandle: 'default', target: 'n1' }
      ]
    }),
    /循环连线/
  )

  // Multiple edges on same sourceHandle
  assert.throws(
    () => validateWorkflow({
      ...validGraph,
      edges: [
        ...validGraph.edges,
        { source: 'start', sourceHandle: 'default', target: 'end' }
      ]
    }),
    /同一出口桩只能连接一条分支/
  )
})

test('workflowNeedsSsh detects reachable SSH nodes accurately', () => {
  const pureAiHttp = {
    name: '纯AI',
    nodes: [
      { id: 'start', type: 'start', data: { variables: [] } },
      { id: 'llm1', type: 'llm', data: { userPrompt: 'hi' } },
      { id: 'http1', type: 'http', data: { method: 'GET', url: 'https://example.com' } },
      { id: 'orphan_cmd', type: 'command', data: { command: 'ls' } },
      { id: 'end', type: 'end', data: { outputs: [] } }
    ],
    edges: [
      { source: 'start', sourceHandle: 'default', target: 'llm1' },
      { source: 'llm1', sourceHandle: 'default', target: 'http1' },
      { source: 'http1', sourceHandle: 'default', target: 'end' }
    ]
  }
  assert.equal(workflowNeedsSsh(pureAiHttp), false)

  const withSsh = {
    ...pureAiHttp,
    edges: [
      { source: 'start', sourceHandle: 'default', target: 'orphan_cmd' },
      { source: 'orphan_cmd', sourceHandle: 'default', target: 'end' }
    ]
  }
  assert.equal(workflowNeedsSsh(withSsh), true)
})

test('evaluateIfElse handles all operators, logic modes, and else fallback', () => {
  const ctx = {
    start: { text: 'Error: timeout', emptyVal: '' },
    cmd: { exitCode: 2, output: 'port 8080 ready' }
  }
  const node = {
    data: {
      branches: [
        {
          id: 'b1',
          label: 'IF',
          logic: 'and',
          conditions: [
            { variable: '{{#cmd.exitCode#}}', operator: 'gt', value: '0' },
            { variable: '{{#start.text#}}', operator: 'contains', value: 'timeout' },
            { variable: '{{#start.emptyVal#}}', operator: 'empty', value: '' }
          ]
        },
        {
          id: 'b2',
          label: 'ELIF',
          logic: 'or',
          conditions: [
            { variable: '{{#cmd.output#}}', operator: 'regex', value: '^port \\d+' }
          ]
        }
      ]
    }
  }
  assert.deepEqual(evaluateIfElse(node, ctx), { handle: 'b1', label: 'IF' })

  ctx.start.text = 'all good'
  assert.deepEqual(evaluateIfElse(node, ctx), { handle: 'b2', label: 'ELIF' })

  ctx.cmd.output = 'nothing'
  assert.deepEqual(evaluateIfElse(node, ctx), { handle: 'else', label: 'ELSE' })
})

test('runWorkflow executes linear SSH workflow and produces end outputs', async () => {
  const transfers = []
  const commands = []
  const events = []
  const fakeFs = { statSync: () => ({ isFile: () => true }) }
  const engine = createWorkflowEngine({
    fsImpl: fakeFs,
    exists: async () => true,
    ensureRemoteDirectory: async () => {},
    transfer: async (_s, src, dest, _upload, jobStep) => {
      transfers.push({ src, dest })
      assert.ok(jobStep?.signal)
      jobStep?.onProgress?.({ bytes: 512, size: 1024 })
    },
    exec: async (_s, cmd, opts = {}) => {
      commands.push(cmd)
      if (cmd.includes('python3')) return ''
      if (cmd.includes('tail -n')) return 'ERROR line 1\nOK line 2'
      if (opts.structured) {
        opts.onOutput?.('restarted\n')
        return { output: 'restarted\n', exitCode: 0, signal: null }
      }
      return ''
    }
  })

  const workflow = {
    id: 'wf-ssh',
    name: '部署流程',
    nodes: [
      {
        id: 'start',
        type: 'start',
        data: {
          variables: [
            { key: 'pkg', label: '本地包', type: 'file', required: true },
            { key: 'dir', label: '目录', type: 'path', required: true }
          ]
        }
      },
      { id: 'u1', type: 'upload', data: { source: '{{#start.pkg#}}', dest: '{{#start.dir#}}/' } },
      { id: 'e1', type: 'extract', data: { source: '{{#u1.remotePath#}}', dest: '{{#start.dir#}}' } },
      { id: 'c1', type: 'command', data: { command: 'systemctl restart demo', cwd: '{{#start.dir#}}' } },
      { id: 't1', type: 'tail', data: { source: '/var/log/demo.log', lines: 20 } },
      { id: 'end', type: 'end', data: { outputs: [{ key: 'log', valueTemplate: '{{#t1.output#}}' }] } }
    ],
    edges: [
      { source: 'start', sourceHandle: 'default', target: 'u1' },
      { source: 'u1', sourceHandle: 'default', target: 'e1' },
      { source: 'e1', sourceHandle: 'default', target: 'c1' },
      { source: 'c1', sourceHandle: 'default', target: 't1' },
      { source: 't1', sourceHandle: 'default', target: 'end' }
    ]
  }

  const session = { server: { id: 's1', name: 'Prod', host: '10.0.0.1', port: 22, user: 'root' }, shellCwd: '/root' }
  const record = await engine.runWorkflow({
    workflow,
    inputs: { pkg: '/Users/me/dist.zip', dir: '/opt/app' },
    session,
    emit: e => events.push(e)
  })

  assert.equal(record.status, 'completed')
  assert.deepEqual(transfers, [{ src: '/Users/me/dist.zip', dest: '/opt/app/dist.zip' }])
  assert.ok(commands.some(c => c.includes("cd '/opt/app' && { systemctl restart demo")))
  assert.equal(record.finalOutputs.log, 'ERROR line 1\nOK line 2')
  assert.ok(events.some(e => e.kind === 'node-output' && e.chunk === 'restarted\n'))
  assert.ok(events.some(e => e.kind === 'node-progress' && e.nodeId === 'u1' && e.percent === 50 && e.bytes === 512 && e.size === 1024))
  assert.ok(events.some(e => e.kind === 'node-progress' && e.nodeId === 'e1' && e.indeterminate === true))
})

test('runWorkflow routes classifier + continueOnError + if_else + llm + http without SSH', async () => {
  const httpCalls = []
  let llmPromptSeen = ''
  const engine = createWorkflowEngine({
    model: async messages => {
      const sys = messages[0]?.content || ''
      if (sys.includes('意图识别路由器')) {
        return JSON.stringify({ classId: 'c_err', reason: '发现异常关键词' })
      }
      llmPromptSeen = messages.at(-1).content
      return '根因分析：内存溢出'
    },
    fetchImpl: async (url, init) => {
      httpCalls.push({ url, init })
      return {
        status: 200,
        ok: true,
        text: async () => '{"ok":true}',
        headers: new Map([['content-type', 'application/json']])
      }
    }
  })

  const workflow = {
    id: 'wf-ai',
    name: '智能分诊与告警',
    nodes: [
      { id: 'start', type: 'start', data: { variables: [{ key: 'msg', type: 'text', required: true }] } },
      {
        id: 'cls',
        type: 'classifier',
        data: {
          input: '{{#start.msg#}}',
          classes: [
            { id: 'c_ok', name: '正常' },
            { id: 'c_err', name: '故障' }
          ]
        }
      },
      { id: 'ok_tpl', type: 'template', data: { content: '一切正常' } },
      { id: 'llm1', type: 'llm', data: { userPrompt: '分析：{{#start.msg#}} [{{#cls.reason#}}]' } },
      {
        id: 'tpl1',
        type: 'template',
        data: { content: '[告警] 意图={{#cls.className#}} | {{#llm1.text#}}' }
      },
      {
        id: 'http1',
        type: 'http',
        data: {
          method: 'POST',
          url: 'https://hooks.example.com/notify',
          bodyType: 'json',
          body: '{"text":"{{#tpl1.text#}}"}'
        }
      },
      { id: 'end', type: 'end', data: { outputs: [{ key: 'summary', valueTemplate: '{{#tpl1.text#}}' }] } }
    ],
    edges: [
      { source: 'start', sourceHandle: 'default', target: 'cls' },
      { source: 'cls', sourceHandle: 'class_c_ok', target: 'ok_tpl' },
      { source: 'cls', sourceHandle: 'class_c_err', target: 'llm1' },
      { source: 'ok_tpl', sourceHandle: 'default', target: 'end' },
      { source: 'llm1', sourceHandle: 'default', target: 'tpl1' },
      { source: 'tpl1', sourceHandle: 'default', target: 'http1' },
      { source: 'http1', sourceHandle: 'default', target: 'end' }
    ]
  }

  // session = null should succeed because workflow has no SSH nodes
  const record = await engine.runWorkflow({
    workflow,
    inputs: { msg: 'Java heap space OOM' },
    session: null
  })

  assert.equal(record.status, 'completed')
  assert.ok(record.skippedNodeIds.includes('ok_tpl'))
  assert.ok(llmPromptSeen.includes('Java heap space OOM'))
  assert.equal(httpCalls.length, 1)
  assert.equal(httpCalls[0].init.headers['Content-Type'], 'application/json')
  assert.match(record.finalOutputs.summary, /\[告警\] 意图=故障 \| 根因分析：内存溢出/)
})

test('continueOnError captures failed command output for downstream if_else handling', async () => {
  const engine = createWorkflowEngine({
    exec: async () => ({ output: 'nginx: [emerg] bind failed', exitCode: 1, signal: null })
  })

  const workflow = {
    name: '失败捕获分支',
    nodes: [
      { id: 'start', type: 'start', data: { variables: [] } },
      { id: 'cmd', type: 'command', data: { command: 'nginx -t', continueOnError: true } },
      {
        id: 'check',
        type: 'if_else',
        data: {
          branches: [
            {
              id: 'failed',
              label: '命令失败',
              logic: 'and',
              conditions: [{ variable: '{{#cmd.exitCode#}}', operator: 'not_equals', value: '0' }]
            }
          ]
        }
      },
      { id: 'err_tpl', type: 'template', data: { content: '捕获异常：{{#cmd.output#}}' } },
      { id: 'ok_tpl', type: 'template', data: { content: '检查通过' } },
      { id: 'end', type: 'end', data: { outputs: [{ key: 'msg', valueTemplate: '{{#err_tpl.text#}}' }] } }
    ],
    edges: [
      { source: 'start', sourceHandle: 'default', target: 'cmd' },
      { source: 'cmd', sourceHandle: 'default', target: 'check' },
      { source: 'check', sourceHandle: 'failed', target: 'err_tpl' },
      { source: 'check', sourceHandle: 'else', target: 'ok_tpl' },
      { source: 'err_tpl', sourceHandle: 'default', target: 'end' },
      { source: 'ok_tpl', sourceHandle: 'default', target: 'end' }
    ]
  }

  const record = await engine.runWorkflow({
    workflow,
    session: { server: { id: 's1', name: 's1', host: '1.1.1.1', port: 22, user: 'root' }, shellCwd: '/' }
  })

  assert.equal(record.status, 'completed')
  assert.ok(record.skippedNodeIds.includes('ok_tpl'))
  assert.equal(record.finalOutputs.msg, '捕获异常：nginx: [emerg] bind failed')
})

test('approval node pauses execution until approved or rejected, and stopWorkflow cancels delay', async () => {
  const engine = createWorkflowEngine()

  const approvalWorkflow = {
    name: '人工审批测试',
    nodes: [
      { id: 'start', type: 'start', data: { variables: [] } },
      { id: 'app', type: 'approval', data: { title: '发布确认', message: '确认发布？' } },
      { id: 'tpl', type: 'template', data: { content: '已发布' } },
      { id: 'end', type: 'end', data: { outputs: [{ key: 'res', valueTemplate: '{{#tpl.text#}}' }] } }
    ],
    edges: [
      { source: 'start', sourceHandle: 'default', target: 'app' },
      { source: 'app', sourceHandle: 'default', target: 'tpl' },
      { source: 'tpl', sourceHandle: 'default', target: 'end' }
    ]
  }

  // 1. Approve path
  const approvedPromise = engine.runWorkflow({
    runId: 'run-approve',
    workflow: approvalWorkflow,
    ownerId: 10,
    emit: ev => {
      if (ev.kind === 'node-approval') {
        setImmediate(() => engine.approveWorkflow('run-approve', 10, ev.token, true))
      }
    }
  })
  const approvedRec = await approvedPromise
  assert.equal(approvedRec.status, 'completed')
  assert.equal(approvedRec.finalOutputs.res, '已发布')

  // 2. Reject path
  const rejectedPromise = engine.runWorkflow({
    runId: 'run-reject',
    workflow: approvalWorkflow,
    ownerId: 10,
    emit: ev => {
      if (ev.kind === 'node-approval') {
        setImmediate(() => engine.approveWorkflow('run-reject', 10, ev.token, false))
      }
    }
  })
  const rejectedRec = await rejectedPromise
  assert.equal(rejectedRec.status, 'canceled')
  assert.ok(rejectedRec.skippedNodeIds.includes('tpl'))

  // 3. Delay cancellation via stopWorkflow
  const delayWorkflow = {
    name: '延时停止测试',
    nodes: [
      { id: 'start', type: 'start', data: { variables: [] } },
      { id: 'd1', type: 'delay', data: { seconds: 60 } },
      { id: 'end', type: 'end', data: { outputs: [] } }
    ],
    edges: [
      { source: 'start', sourceHandle: 'default', target: 'd1' },
      { source: 'd1', sourceHandle: 'default', target: 'end' }
    ]
  }

  const startedAt = Date.now()
  const delayRun = engine.runWorkflow({
    runId: 'run-delay',
    workflow: delayWorkflow,
    ownerId: 10,
    emit: ev => {
      if (ev.kind === 'node-start' && ev.nodeId === 'd1') {
        setTimeout(() => engine.stopWorkflow('run-delay', 10), 20)
      }
    }
  })
  const delayRec = await delayRun
  assert.equal(delayRec.status, 'canceled')
  assert.ok(Date.now() - startedAt < 2000)
})

test('generateWorkflowFromPrompt validates AI output and rejects unsafe relative delete globs', async () => {
  const safeEngine = createWorkflowEngine({
    model: async () => JSON.stringify({
      name: '检查磁盘并分析',
      nodes: [
        { id: 'start', type: 'start', data: { variables: [] } },
        { id: 'cmd1', type: 'command', data: { command: 'df -h' } },
        { id: 'llm1', type: 'llm', data: { userPrompt: '分析：{{#cmd1.output#}}' } },
        { id: 'end', type: 'end', data: { outputs: [{ key: 'report', valueTemplate: '{{#llm1.text#}}' }] } }
      ],
      edges: [
        { source: 'start', sourceHandle: 'default', target: 'cmd1' },
        { source: 'cmd1', sourceHandle: 'default', target: 'llm1' },
        { source: 'llm1', sourceHandle: 'default', target: 'end' }
      ]
    })
  })
  const generated = await safeEngine.generateWorkflowFromPrompt('检查磁盘并用AI分析')
  assert.equal(generated.workflow.version, 2)
  assert.equal(generated.workflow.nodes.length, 4)

  const unsafeEngine = createWorkflowEngine({
    model: async () => JSON.stringify({
      name: '危险清理',
      nodes: [
        { id: 'start', type: 'start', data: { variables: [] } },
        { id: 'cmd1', type: 'command', data: { command: 'cd /tmp && rm -rf ./*' } },
        { id: 'end', type: 'end', data: { outputs: [] } }
      ],
      edges: [
        { source: 'start', sourceHandle: 'default', target: 'cmd1' },
        { source: 'cmd1', sourceHandle: 'default', target: 'end' }
      ]
    })
  })
  await assert.rejects(unsafeEngine.generateWorkflowFromPrompt('清空目录'), /相对通配符/)
})

test('frontend schema and autoLayoutWorkflow handle branching, convergence and upstream lookup', async () => {
  const { pathToFileURL } = require('node:url')
  const schema = await import(pathToFileURL(path.join(__dirname, '../src/workflow/schema.js')).href)
  const layout = await import(pathToFileURL(path.join(__dirname, '../src/workflow/layout.js')).href)

  const blank = schema.createBlankWorkflow()
  assert.equal(blank.nodes.length, 2)
  assert.equal(schema.validateWorkflowClient(blank).valid, true)

  const fallbackLegacy = schema.ensureWorkflowV2({
    id: 'legacy-99',
    name: '发布演示服务',
    serverId: 'srv-2',
    steps: [
      { op: 'upload', source: '{{本地文件}}', dest: '/data/{{本地文件:文件名}}' },
      { op: 'command', command: 'ls -la /data' }
    ]
  })
  assert.equal(fallbackLegacy.id, 'legacy-99')
  assert.equal(fallbackLegacy.name, '发布演示服务')
  assert.equal(fallbackLegacy.serverId, 'srv-2')
  assert.equal(fallbackLegacy.nodes.length, 4)
  assert.equal(fallbackLegacy.edges.length, 3)

  const converted = schema.stepsToWorkflow(
    [
      { op: 'upload', source: '{{本地文件}}', dest: '/opt/apps/' },
      { op: 'tail', source: '/var/log/app.log', lines: 80 }
    ],
    { name: '上传与查日志', serverId: 'srv-1' }
  )
  assert.equal(converted.nodes.length, 4)
  assert.equal(schema.workflowNeedsSsh(converted), true)

  const upstreamOfEnd = schema.getUpstreamNodes(converted.nodes, converted.edges, 'end')
  assert.equal(upstreamOfEnd[0].id, 'start')
  assert.ok(upstreamOfEnd.some(g => g.id === 'step_2' && g.fields.some(f => f.key === 'output')))

  const branchNodes = [
    { id: 'start', type: 'start', data: { variables: [] } },
    {
      id: 'if1',
      type: 'if_else',
      data: { branches: [{ id: 'b1', label: 'IF', conditions: [] }] }
    },
    { id: 'ok', type: 'template', data: { content: 'ok' } },
    { id: 'err', type: 'template', data: { content: 'err' } },
    { id: 'end', type: 'end', data: { outputs: [] } }
  ]
  const branchEdges = [
    { source: 'start', sourceHandle: 'default', target: 'if1' },
    { source: 'if1', sourceHandle: 'b1', target: 'ok' },
    { source: 'if1', sourceHandle: 'else', target: 'err' },
    { source: 'ok', sourceHandle: 'default', target: 'end' },
    { source: 'err', sourceHandle: 'default', target: 'end' }
  ]
  const laid = layout.autoLayoutWorkflow(branchNodes, branchEdges)
  const posMap = Object.fromEntries(laid.map(n => [n.id, n.position]))
  assert.ok(posMap.start.x < posMap.if1.x)
  assert.ok(posMap.if1.x < posMap.ok.x)
  assert.equal(posMap.ok.x, posMap.err.x)
  assert.notEqual(posMap.ok.y, posMap.err.y)
  assert.ok(posMap.ok.x < posMap.end.x)
})

test('runWorkflow enforces strict server binding even when workflow has no SSH nodes', async () => {
  const engine = createWorkflowEngine({
    model: async () => 'ok'
  })
  const boundWf = {
    name: '服务器绑定测试',
    serverId: 'srv-a',
    nodes: [
      { id: 'start', type: 'start', data: { variables: [] } },
      { id: 'tpl', type: 'template', data: { content: 'hello' } },
      { id: 'end', type: 'end', data: { outputs: [{ key: 'out', valueTemplate: '{{#tpl.text#}}' }] } }
    ],
    edges: [
      { source: 'start', sourceHandle: 'default', target: 'tpl' },
      { source: 'tpl', sourceHandle: 'default', target: 'end' }
    ]
  }

  await assert.rejects(engine.runWorkflow({ workflow: boundWf, session: null }), /请先连接此工作流绑定的服务器/)
  await assert.rejects(
    engine.runWorkflow({
      workflow: boundWf,
      session: { server: { id: 'srv-b', name: 'B', host: '2.2.2.2', port: 22, user: 'root' } }
    }),
    /此工作流仅可在绑定的服务器上运行/
  )

  const okRec = await engine.runWorkflow({
    workflow: boundWf,
    session: { server: { id: 'srv-a', name: 'A', host: '1.1.1.1', port: 22, user: 'root' } }
  })
  assert.equal(okRec.status, 'completed')
  assert.equal(okRec.finalOutputs.out, 'hello')
})

test('createWorkflowRunStore tracks concurrent background runs, progress, approval and reattach', async () => {
  const { pathToFileURL } = require('node:url')
  const { createWorkflowRunStore } = await import(
    pathToFileURL(path.join(__dirname, '../src/workflow/runStore.js')).href
  )

  const store = createWorkflowRunStore()
  const run1 = store.registerRun({
    runId: 'r1',
    workflow: { id: 'wf1', name: '上传发布', serverId: 's1', nodes: [], edges: [] },
    inputs: { file: '/tmp/a.zip' },
    sessionId: 'sess-1',
    serverName: 'Srv1'
  })
  const run2 = store.registerRun({
    runId: 'r2',
    workflow: { id: 'wf2', name: '审批任务', serverId: 's2', nodes: [], edges: [] },
    inputs: {},
    sessionId: 'sess-2',
    serverName: 'Srv2'
  })

  assert.equal(store.runningRuns.value.length, 2)
  assert.equal(store.getActiveRunForWorkflow('wf1').runId, 'r1')
  assert.equal(store.isRunActive('r1'), true)

  store.applyEvent({ kind: 'node-start', runId: 'r1', nodeId: 'u1', type: 'upload', title: '上传文件' })
  store.applyEvent({
    kind: 'node-progress',
    runId: 'r1',
    nodeId: 'u1',
    label: '上传中 · a.zip',
    bytes: 512,
    size: 1024,
    percent: 50,
    indeterminate: false
  })
  assert.equal(run1.activeNodeTitle, '上传文件')
  assert.equal(run1.activeProgress.percent, 50)
  assert.equal(run1.nodeStates.u1.progress.percent, 50)
  assert.equal(store.activeRunsByWorkflow.value.wf1.activeProgress.percent, 50)

  store.applyEvent({ kind: 'node-start', runId: 'r2', nodeId: 'a1', type: 'approval', title: '人工确认' })
  store.applyEvent({
    kind: 'node-approval',
    runId: 'r2',
    nodeId: 'a1',
    token: 'tok-1',
    title: '确认上线',
    message: '请确认'
  })
  assert.equal(store.hasPendingApproval.value, true)
  assert.equal(run2.nodeStates.a1.status, 'waiting')

  store.applyEvent({ kind: 'node-end', runId: 'r1', nodeId: 'u1', status: 'success', duration: 120, output: { ok: true } })
  store.applyEvent({ kind: 'run-end', runId: 'r1', status: 'completed', duration: 130, finalOutputs: { res: 'ok' }, skippedNodeIds: ['skip1'] })
  assert.equal(run1.running, false)
  assert.equal(run1.status, 'completed')
  assert.equal(run1.nodeStates.skip1.status, 'skipped')
  assert.equal(store.getActiveRunForWorkflow('wf1'), null)
  assert.equal(store.runningRuns.value.length, 1)

  store.markFailed('r2', '会话已关闭')
  assert.equal(run2.running, false)
  assert.equal(run2.status, 'failed')
  assert.equal(run2.error, '会话已关闭')
  assert.equal(store.hasPendingApproval.value, false)
  assert.equal(store.runningRuns.value.length, 0)
})

test('stopSessionWorkflows cancels only runs belonging to the closed session', async () => {
  const engine = createWorkflowEngine()
  const delayWf = seconds => ({
    name: '延时任务',
    nodes: [
      { id: 'start', type: 'start', data: { variables: [] } },
      { id: 'd1', type: 'delay', data: { seconds } },
      { id: 'end', type: 'end', data: { outputs: [] } }
    ],
    edges: [
      { source: 'start', sourceHandle: 'default', target: 'd1' },
      { source: 'd1', sourceHandle: 'default', target: 'end' }
    ]
  })

  const runA = engine.runWorkflow({
    runId: 'run-a',
    workflow: delayWf(30),
    session: { id: 'sess-a', server: { id: 's1', name: 'A', host: '1.1.1.1', port: 22, user: 'root' } },
    emit: ev => {
      if (ev.kind === 'node-start' && ev.nodeId === 'd1') {
        setTimeout(() => engine.stopSessionWorkflows('sess-a'), 20)
      }
    }
  })

  const runB = engine.runWorkflow({
    runId: 'run-b',
    workflow: delayWf(0.06),
    session: { id: 'sess-b', server: { id: 's2', name: 'B', host: '2.2.2.2', port: 22, user: 'root' } }
  })

  const [recA, recB] = await Promise.all([runA, runB])
  assert.equal(recA.status, 'canceled')
  assert.equal(recB.status, 'completed')
})

test('generateCommandFromPrompt generates commands with variables, handles questions, and blocks relative delete globs', async () => {
  const safeEngine = createWorkflowEngine({
    model: async messages => {
      const user = JSON.parse(messages.at(-1).content)
      if (user.request === '补充细节') return JSON.stringify({ question: '请提供目标服务名' })
      assert.equal(user.availableVariables[0].token, '{{#start.dir#}}')
      return JSON.stringify({
        command: "cd '{{#start.dir#}}' && systemctl restart app",
        explanation: '进入目录并重启 app 服务'
      })
    }
  })

  const res = await safeEngine.generateCommandFromPrompt({
    request: '进入部署目录重启服务',
    variables: [{ node: '开始', label: '目录', token: '{{#start.dir#}}' }]
  })
  assert.equal(res.command, "cd '{{#start.dir#}}' && systemctl restart app")
  assert.equal(res.explanation, '进入目录并重启 app 服务')

  const qRes = await safeEngine.generateCommandFromPrompt({ request: '补充细节' })
  assert.equal(qRes.question, '请提供目标服务名')

  const unsafeEngine = createWorkflowEngine({
    model: async () => JSON.stringify({ command: 'rm -rf ./*', explanation: '危险操作' })
  })
  await assert.rejects(unsafeEngine.generateCommandFromPrompt({ request: '清空当前目录' }), /相对通配符/)
})

test('buildCommandAiContext includes connected and disconnected upload/start context for AI command prompt', async () => {
  const { pathToFileURL } = require('node:url')
  const { buildCommandAiContext } = await import(
    pathToFileURL(path.join(__dirname, '../src/workflow/schema.js')).href
  )

  const nodes = [
    {
      id: 'start',
      type: 'workflow',
      data: {
        nodeType: 'start',
        title: '开始',
        variables: [{ key: '本地文件', label: '本地文件', type: 'file', required: true }]
      }
    },
    {
      id: 'step_2',
      type: 'workflow',
      data: {
        nodeType: 'upload',
        title: '上传文件',
        source: '{{#start.本地文件#}}',
        dest: '/ysApp/demo/{{#start.本地文件:filename#}}'
      }
    },
    {
      id: 'step_1',
      type: 'workflow',
      data: {
        nodeType: 'command',
        title: '自定义命令',
        command: 'rm -rf /ysApp/demo/*',
        cwd: ''
      }
    }
  ]

  // 场景 1：上传节点与命令节点已连线（upstream）
  const wiredCtx = buildCommandAiContext(
    nodes,
    [
      { id: 'e1', source: 'start', target: 'step_2' },
      { id: 'e2', source: 'step_2', target: 'step_1' }
    ],
    'step_1'
  )
  const wiredUploadFilename = wiredCtx.variables.find(v => v.token === '{{#step_2.filename#}}')
  assert.ok(wiredUploadFilename)
  assert.equal(wiredUploadFilename.relation, 'upstream')
  assert.match(wiredUploadFilename.context, /\/ysApp\/demo\/\{\{#start\.本地文件:filename#\}\}/)
  assert.equal(wiredCtx.workflowContext.currentNodeId, 'step_1')
  assert.equal(wiredCtx.workflowContext.nodes.find(n => n.id === 'step_2').relation, 'upstream')

  // 场景 2：命令节点尚未连线到上传节点（如用户刚删线/新增节点）
  const unwiredCtx = buildCommandAiContext(
    nodes,
    [{ id: 'e1', source: 'start', target: 'step_2' }],
    'step_1'
  )
  const unwiredStartFile = unwiredCtx.variables.find(v => v.token === '{{#start.本地文件:filename#}}')
  const unwiredUploadFile = unwiredCtx.variables.find(v => v.token === '{{#step_2.filename#}}')
  assert.equal(unwiredStartFile?.relation, 'start')
  assert.equal(unwiredUploadFile?.relation, 'canvas')
  assert.match(unwiredUploadFile.context, /尚未连线/)
  assert.deepEqual(
    unwiredCtx.workflowContext.nodes.find(n => n.id === 'step_2').config,
    { source: '{{#start.本地文件#}}', dest: '/ysApp/demo/{{#start.本地文件:filename#}}' }
  )

  const ctxEngine = createWorkflowEngine({
    model: async messages => {
      const system = messages[0].content
      const user = JSON.parse(messages.at(-1).content)
      assert.match(system, /workflowContext/)
      assert.match(system, /刚上传的文件/)
      assert.equal(user.workflowContext.currentNodeId, 'step_1')
      assert.ok(user.availableVariables.some(v => v.token === '{{#step_2.filename#}}'))
      return JSON.stringify({
        command: "find /ysApp/demo -mindepth 1 -maxdepth 1 ! -name '{{#step_2.filename#}}' -exec rm -rf -- {} +",
        explanation: '保留刚上传的文件，删除 /ysApp/demo 下的其他文件与文件夹'
      })
    }
  })

  const out = await ctxEngine.generateCommandFromPrompt({
    request: '删除 /ysApp/demo/ 目录下除了我刚才上传的那个文件的其他文件和文件夹',
    currentCommand: 'rm -rf /ysApp/demo/*',
    variables: unwiredCtx.variables,
    workflowContext: unwiredCtx.workflowContext
  })
  assert.equal(
    out.command,
    "find /ysApp/demo -mindepth 1 -maxdepth 1 ! -name '{{#step_2.filename#}}' -exec rm -rf -- {} +"
  )
})




