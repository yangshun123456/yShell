export function initWailsBridge() {
  if (typeof window === 'undefined' || window.workbench) {
    return window?.workbench || null
  }

  const app = window.go?.backend?.App
  const rt = window.runtime
  if (!app) {
    return null
  }

  const platform = typeof navigator !== 'undefined' ? navigator.platform || '' : ''
  const isWindows = /Win/i.test(platform)
  const isMac = /Mac/i.test(platform)

  const workbench = {
    isWails: true,
    customTitleBar: isMac || isWindows,
    windowsTitleBar: isWindows,

    activationStatus: () => app.ActivationStatus(),
    activate: value => app.Activate(value ?? ''),
    state: () => app.State(),

    serverSave: server => app.ServerSave(server),
    serverSecret: id => app.ServerSecret(id ?? ''),
    serverTest: draft => app.ServerTest(draft),
    serverDelete: id => app.ServerDelete(id ?? ''),
    serverExport: () => app.ServerExport(),

    modelSave: draft => app.ModelSave(draft),
    modelKey: id => app.ModelKey(id ?? ''),
    modelTest: draft => app.ModelTest(draft ?? null),
    modelList: draft => app.ModelList(draft ?? null),
    modelSelect: name => app.ModelSelect(name ?? ''),
    modelProfileSelect: id => app.ModelProfileSelect(id ?? ''),

    chat: messages => app.Chat(messages ?? []),
    generateTemplate: request => app.GenerateTemplate(request ?? ''),
    plan: ctxData => app.Plan(ctxData ?? null),
    analyze: excerpt => app.Analyze(excerpt ?? ''),

    runAssistantCommand: (id, command, approvalMode, confirmed = false) =>
      app.RunAssistantCommand(id ?? '', command ?? '', approvalMode ?? 'request', !!confirmed),
    approveAssistantCommand: (id, token, accepted) =>
      app.ApproveAssistantCommand(id ?? '', token ?? '', !!accepted),
    stopAssistantCommand: id => app.StopAssistantCommand(id ?? ''),
    deploymentStep: (id, goal, steps) => app.DeploymentStep(id ?? '', goal ?? '', steps ?? []),
    notifyTaskComplete: (id, title, body) => app.NotifyTaskComplete(id ?? '', title ?? '', body ?? ''),
    analyzeCommand: (question, command, output) =>
      app.AnalyzeCommand(question ?? '', command ?? '', output ?? ''),

    pick: (options = {}) => app.Pick(options ?? {}),
    connect: id => app.Connect(id ?? ''),
    attach: id => app.Attach(id ?? ''),
    buffer: id => app.Buffer(id ?? ''),
    write: (id, data) => app.Write(id ?? '', data ?? ''),
    resize: (id, cols, rows) => app.Resize(id ?? '', Number(cols) || 80, Number(rows) || 24),
    detach: id => app.Detach(id ?? ''),
    close: id => app.Close(id ?? ''),

    list: (id, dir) => app.List(id ?? '', dir ?? '/'),
    file: (id, action, src = '', dest = null) =>
      app.File(id ?? '', action ?? '', src ?? '', dest ?? null),
    downloads: () => app.Downloads(),
    revealDownload: id => app.RevealDownload(id ?? ''),
    cancel: id => app.Cancel(id ?? ''),

    templateSave: tpl => app.TemplateSave(tpl),
    templateDelete: id => app.TemplateDelete(id ?? ''),
    preflight: (id, steps, templateId = '') =>
      app.Preflight(id ?? '', steps ?? [], templateId ?? ''),
    run: (id, steps, retryId = '', origin = '', templateId = '') =>
      app.Run(id ?? '', steps ?? [], retryId ?? '', origin ?? '', templateId ?? ''),

    workflowRun: req => app.WorkflowRun(req ?? {}),
    workflowStop: runId => app.WorkflowStop(runId ?? ''),
    workflowApprove: (runId, token, approved) =>
      app.WorkflowApprove(runId ?? '', token ?? '', !!approved),
    workflowGenerate: request => app.WorkflowGenerate(request ?? ''),
    workflowGenerateCommand: req => app.WorkflowGenerateCommand(req ?? {}),

    dropPath: () => '',

    subscribe: callback => {
      if (!rt?.EventsOn || typeof callback !== 'function') {
        return () => {}
      }
      const off = rt.EventsOn('ssh:event', callback)
      return () => {
        if (typeof off === 'function') off()
        else rt.EventsOff?.('ssh:event')
      }
    },

    onNativeFileDrop: callback => {
      if (!rt?.OnFileDrop || typeof callback !== 'function') {
        return () => {}
      }
      rt.OnFileDrop((x, y, paths) => {
        callback({ x, y, paths: Array.isArray(paths) ? paths : [] })
      }, false)
      return () => {
        rt.OnFileDropOff?.()
      }
    }
  }

  window.workbench = workbench
  return workbench
}
