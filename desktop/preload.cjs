const {contextBridge,ipcRenderer,webUtils}=require('electron')
const methods='activationStatus activate state serverSave serverSecret serverTest serverDelete serverExport modelSave modelKey modelTest modelList modelSelect modelProfileSelect chat generateTemplate plan analyze runAssistantCommand approveAssistantCommand stopAssistantCommand deploymentStep notifyTaskComplete analyzeCommand pick connect attach buffer write resize detach close list file downloads revealDownload cancel templateSave templateDelete preflight run workflowRun workflowStop workflowApprove workflowGenerate workflowGenerateCommand'.split(' ')
contextBridge.exposeInMainWorld('workbench',Object.fromEntries([
  ['customTitleBar',['darwin','win32'].includes(process.platform)],
  ['windowsTitleBar',process.platform==='win32'],
  ...methods.map(name=>[name,(...args)=>ipcRenderer.invoke(name,...args)]),
  ['dropPath',file=>file ? webUtils.getPathForFile(file) : ''],
  ['subscribe',callback=>{const listener=(_,value)=>callback(value);ipcRenderer.on('ssh:event',listener);return ()=>ipcRenderer.removeListener('ssh:event',listener)}]
]))
