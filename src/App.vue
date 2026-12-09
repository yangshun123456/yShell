<script setup>
import {ref,reactive,computed,nextTick,onMounted,onUnmounted,watch} from 'vue'
import {Terminal as XTerminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import {SearchAddon} from '@xterm/addon-search'
import {Terminal,Server,Folder,Layers,History,Settings,Plus,Search,ArrowUpRight,Sparkles,Paperclip,ArrowUp,RefreshCw,X,ChevronRight,Upload,Download,Radio,File,ShieldCheck,SquareArrowOutUpRight,UserRound,PanelLeftOpen,PanelRightOpen,Play,Square,Maximize2,Minimize2,Copy,KeyRound,ArrowLeftRight} from 'lucide-vue-next'
import WorkflowList from './workflow/WorkflowList.vue'
import WorkflowEditor from './workflow/WorkflowEditor.vue'
import HistoryView from './components/HistoryView.vue'
import {createWorkflowRunStore} from './workflow/runStore.js'
import {createBlankWorkflow,stepsToWorkflow,ensureWorkflowV2,NODE_CATALOG} from './workflow/schema.js'
import {autoLayoutWorkflow} from './workflow/layout.js'
const brand=import.meta.env.BASE_URL+'brand.png'
const bridge=window.workbench
const api=bridge && new Proxy({}, {get(_,key){
  const target=bridge
  if(key==='subscribe'||key==='dropPath')return target[key]
  return (...args)=>target[key](...JSON.parse(JSON.stringify(args)))
}})
const db=reactive({servers:[],templates:[],history:[],model:{}})
const tabs=ref([]), active=ref(''), page=ref('terminal'), search=ref(''), error=ref(''), busy=ref(''), modal=ref(''), form=ref({}), preview=ref([]), retry=ref(''), transfers=reactive({}), files=ref([]), selected=ref(''), local=ref(''), prompt=ref(''), question=ref(''), folder=ref(''), terminalHost=ref(null)
const mode=ref('chat'), modelOptions=ref([]), threads=reactive({}), drafts=reactive({})
const messages=computed(()=>threads[active.value]||[])
const pendingReplies=reactive({})
async function requestAssistantReply(id,method,...args){
  pendingReplies[id]=(pendingReplies[id]||0)+1
  startChatReply(id)
  try{return await api[method](...args)}
  finally{
    pendingReplies[id]--
    startChatReply(id)
  }
}
const chatBody=ref(null), commandInput=ref(null)
let followChat=true
function scrollChatToBottom(){
  const body=chatBody.value
  if(!body)return
  for(const output of body.querySelectorAll('.chat-message pre'))output.scrollTop=output.scrollHeight
  body.scrollTop=body.scrollHeight
}
function updateChatFollow(){
  const body=chatBody.value
  if(body)followChat=body.scrollHeight-body.clientHeight-body.scrollTop<=8
}
function startChatReply(id){
  if(active.value!==id||mode.value!=='chat')return
  followChat=true
  nextTick(scrollChatToBottom)
}
watch([active,mode],()=>{
  followChat=true
  if(mode.value==='chat')scrollChatToBottom()
},{flush:'post'})
watch(()=>messages.value.map(({content,output,status,approval,completion})=>[content,output,status,!!approval,!!completion]),()=>{
  if(mode.value==='chat'&&followChat)scrollChatToBottom()
},{flush:'post',deep:true})
const sidePanels=reactive({
  servers:{width:228,min:176,max:390,collapsed:false},
  leftDock:{width:260,min:190,max:600,collapsed:false},
  assistant:{width:440,min:250,max:720,collapsed:false}
})
const panelLayoutKey='ssh-workbench-panel-layout-v1'
function restorePanelLayout(){
  try{
    const saved=JSON.parse(localStorage.getItem(panelLayoutKey))
    for(const key of ['servers','leftDock','assistant']){
      const panel=sidePanels[key], value=saved?.[key]
      if(!value||typeof value!=='object')continue
      if(Number.isFinite(value.width))panel.width=Math.min(panel.max,Math.max(panel.min,value.width))
      if(typeof value.collapsed==='boolean')panel.collapsed=value.collapsed
    }
  }catch{}
}
function savePanelLayout(){
  try{
    localStorage.setItem(panelLayoutKey,JSON.stringify(Object.fromEntries(
      Object.entries(sidePanels).map(([key,{width,collapsed}])=>[key,{width,collapsed}])
    )))
  }catch{}
}
restorePanelLayout()
const panelLayout=computed(()=>({
  '--server-width':(sidePanels.servers.collapsed?44:sidePanels.servers.width)+'px',
  '--left-dock-width':sidePanels.leftDock.width+'px',
  '--assistant-width':(sidePanels.assistant.collapsed?44:sidePanels.assistant.width)+'px'
}))
const panelDrag=ref(null)
function beginPanelResize(event,key){
  if(event.button!==0||panelDrag.value)return
  event.preventDefault()
  event.currentTarget.setPointerCapture(event.pointerId)
  panelDrag.value={key,id:event.pointerId,startX:event.clientX,startWidth:sidePanels[key].width,collapse:false}
}
function movePanelResize(event){
  const drag=panelDrag.value
  if(!drag||drag.id!==event.pointerId)return
  const panel=sidePanels[drag.key]
  const direction=drag.key==='assistant'?-1:1
  const width=drag.startWidth+(event.clientX-drag.startX)*direction
  drag.collapse=width<panel.min-36
  panel.width=Math.min(panel.max,Math.max(panel.min,width))
}
function finishPanelResize(event){
  const drag=panelDrag.value
  if(!drag||drag.id!==event.pointerId)return
  const panel=sidePanels[drag.key]
  if(event.type==='pointerup'&&drag.collapse){
    panel.width=drag.startWidth
    if(drag.key==='leftDock')leftDockOpen.value=false
    else panel.collapsed=true
    nextTick(()=>document.getElementById('expand-'+drag.key)?.focus())
  }
  panelDrag.value=null
  savePanelLayout()
}
const serverHover=ref(null)
function showServerInfo(event,server){
  const rect=event.currentTarget.getBoundingClientRect()
  serverHover.value={server,x:rect.right+10,y:Math.min(rect.top,window.innerHeight-140)}
}
function collapseServerPanel(){
  sidePanels.servers.collapsed=true
  savePanelLayout()
  nextTick(()=>document.getElementById('expand-servers')?.focus())
}
function expandPanel(key){
  sidePanels[key].collapsed=false
  savePanelLayout()
  nextTick(()=>document.getElementById('resize-'+key)?.focus())
}
function resizePanelWithKey(event,key){
  const panel=sidePanels[key]
  if(event.key==='Home'){
    if(key==='leftDock')leftDockOpen.value=false
    else panel.collapsed=true
    nextTick(()=>document.getElementById('expand-'+key)?.focus())
  }else if(event.key==='ArrowLeft'||event.key==='ArrowRight'){
    const direction=key==='assistant'?-1:1
    const delta=event.key==='ArrowRight'?16:-16
    panel.width=Math.min(panel.max,Math.max(panel.min,panel.width+delta*direction))
  }else return
  savePanelLayout()
  event.preventDefault()
}
function hasRelativeDeleteGlob(command){
  const deletes=command.matchAll(/(?:^|[\s;&|()])(?:\/[^\s;&|()]+\/)?rm[ \t]+([^;|&\n]*)/g)
  for(const [,args] of deletes){
    const words=args.match(/(?:'[^']*'|"[^"]*"|[^\s'"])+/g)||[]
    if(words.some(word=>/[*?\[]/.test(word)&&!/^['"]?\//.test(word)))return true
  }
  return false
}
const singleLine=value=>typeof value==='string'&&value.trim()&&!/[\x00-\x1f\x7f-\x9f\u2028\u2029]/u.test(value)
const downloads=ref([])
const downloadCount=computed(()=>downloads.value.filter(item=>item.status==='running').length)
const downloadLabels={running:'下载中',completed:'已完成',failed:'下载失败',canceled:'已取消'}
function transferPercent(item){
  if(item.status==='completed')return 100
  return item.size?Math.min(99,Math.floor(item.bytes/item.size*100)):0
}
function formatSize(bytes){
  const n=Number(bytes)
  if(!Number.isFinite(n)||n<0)return '0 B'
  if(n<1024)return `${Math.round(n)} B`
  if(n<1024*1024)return `${(n/1024).toFixed(1)} KB`
  if(n<1024*1024*1024)return `${(n/(1024*1024)).toFixed(1)} MB`
  return `${(n/(1024*1024*1024)).toFixed(2)} GB`
}
const jobUploads=computed(()=>new Map(Object.values(transfers)
  .filter(transfer=>transfer.jobId)
  .map(transfer=>[transfer.jobId+':'+transfer.stepIndex,transfer])))
const views=new Map(), current=computed(()=>tabs.value.find(t=>t.id===active.value)), filtered=computed(()=>db.servers.filter(s=>[s.name,s.host,s.group].some(x=>x?.toLowerCase().includes(search.value.toLowerCase()))))
const visibleTemplates=computed(()=>!current.value||current.value.closed?[]:db.templates.filter(t=>t.serverId===current.value.server.id))
const nav=[['terminal','终端',Terminal],['files','文件',Folder],['downloads','下载',Download],['templates','工作流',Layers],['history','运行历史',History]]
const labels={upload:'上传文件',move:'移动文件',extract:'解压归档',tail:'查看日志',command:'自定义命令'}
const basename=p=>p.split(/[\\/]/).pop()
const child=(dir,name)=>dir.replace(/\/$/,'')+'/'+name
async function sync(){
  const next=await api.state()
  Object.assign(db,next)
  db.templates=(db.templates||[]).map(ensureWorkflowV2)
}
function errorMessage(error){
  return String(error?.message??error).replace(/^Error invoking remote method '[^']+': (?:\w*Error: )?/,'')
}
const showServerPassword=ref(false)
const notice=ref('')
const noticeAction=ref(null)
let noticeTimer,errorTimer,serverFormRequest=0
function clearNotice(){
  clearTimeout(noticeTimer)
  noticeTimer=undefined
  notice.value=''
  noticeAction.value=null
}
function showNotice(message,action=null){
  clearNotice()
  error.value=''
  notice.value=message
  noticeAction.value=action
  noticeTimer=setTimeout(()=>{notice.value='';noticeAction.value=null},3000)
}
watch(error,value=>{
  clearTimeout(errorTimer)
  errorTimer=undefined
  if(value){
    clearNotice()
    errorTimer=setTimeout(()=>{error.value=''},3000)
  }
},{flush:'sync'})
async function perform(label,fn){error.value='';clearNotice();busy.value=label;try{return await fn()}catch(e){error.value=errorMessage(e)}finally{busy.value=''}}
function serverForm(s={}){
  if(busy.value)return
  const requestId=++serverFormRequest
  connectionTest.value=null
  showServerPassword.value=false
  if(!s?.id){
    form.value={port:22,user:'root',...s,password:'',passwordError:'',savedPasswordLoaded:false}
    modal.value='server'
    return
  }
  return perform('读取服务器设置',async()=>{
    let password='',passwordError=''
    if(s.hasSecret!==false){
      try{password=await api.serverSecret(s.id)}
      catch(err){passwordError=errorMessage(err)}
    }
    if(requestId!==serverFormRequest)return
    form.value={port:22,user:'root',...s,password,passwordError,savedPasswordLoaded:!passwordError&&!!password}
    modal.value='server'
  })
}
function serverPayload(){
  return {...form.value,clearSecret:!!form.value.savedPasswordLoaded&&!form.value.password}
}
function exportServers(){
  return perform('导出服务器配置',async()=>{
    const result=await api.serverExport()
    if(!result?.canceled)showNotice(`已导出 ${result.count} 台服务器配置到 ${result.filePath}`)
  })
}
const modelExamples=[
  {name:'DeepSeek',base:'https://api.deepseek.com',keyPage:'https://platform.deepseek.com/api_keys'},
  {name:'OpenAI',base:'https://api.openai.com/v1',keyPage:'https://platform.openai.com/api-keys'},
  {name:'Google Gemini',base:'https://generativelanguage.googleapis.com/v1beta/openai',keyPage:'https://aistudio.google.com/apikey'}
]
const showModelKey=ref(false)
function settings(){
  return perform('读取模型设置',async()=>{
    connectionTest.value=null
    showModelKey.value=false
    modelOptions.value=[...(db.model.options||[])]
    let key=''
    let keyError=''
    try{key=await api.modelKey()}
    catch(error){keyError=errorMessage(error)}
    form.value={id:db.model.id,name:db.model.name||'',base:db.model.base||'',model:db.model.model||'',key,keyError,savedKeyLoaded:!!key}
    modal.value='settings'
  })
}
async function editModelProfile(id){
  const profile=db.modelProfiles.find(item=>item.id===id)
  if(!profile)return
  return perform('读取模型配置',async()=>{
    let key='',keyError=''
    try{key=await api.modelKey(id)}
    catch(error){keyError=errorMessage(error)}
    form.value={id:profile.id,name:profile.name,base:profile.base||'',model:profile.model||'',key,keyError,savedKeyLoaded:!!key}
    modelOptions.value=[...(profile.options||[])]
    connectionTest.value=null
    showModelKey.value=false
  })
}
function newModelProfile(){
  form.value={name:'',base:'',model:'',key:'',keyError:'',savedKeyLoaded:false}
  modelOptions.value=[]
  connectionTest.value=null
  showModelKey.value=false
}
function selectModelProfile(id){
  return perform('切换模型配置',async()=>{await api.modelProfileSelect(id);await sync()})
}
function changeModelBase(){
  modelOptions.value=[]
  if(form.value.savedKeyLoaded && form.value.base!==(db.modelProfiles?.find(profile=>profile.id===form.value.id)?.base||'')){
    form.value.key=''
    form.value.savedKeyLoaded=false
    showModelKey.value=false
  }
}
function selectModel(name){return perform('切换模型',async()=>{await api.modelSelect(name);await sync()})}
const connectionTest=ref(null)
async function testConnection(){
  if(connectionTest.value?.status==='pending')return
  const test={status:'pending',message:'正在测试连接…'}
  connectionTest.value=test
  const testState=connectionTest.value
  try{
    const isServer=modal.value==='server'
    await (isServer?api.serverTest(serverPayload()):api.modelTest(form.value))
    if(connectionTest.value===testState)connectionTest.value={status:'success',message:isServer?'SSH 登录成功':'模型连接成功'}
  }catch(error){
    if(connectionTest.value===testState){
      const message=errorMessage(error)
      connectionTest.value={status:'error',message}
    }
  }
}
function loadModels(){return perform('正在获取模型',async()=>{
  const draft=form.value, base=draft.base, key=draft.key
  let options
  try{options=await api.modelList(draft)}
  catch(error){
    connectionTest.value={status:'error',message:errorMessage(error)+'。可手动填写模型 ID，再测试连接。'}
    return
  }
  connectionTest.value=null
  if(form.value!==draft||draft.base!==base||draft.key!==key)return
  modelOptions.value=options
  if(!options.length)throw Error('模型服务没有返回可选模型')
  if(!options.includes(draft.model))draft.model=options[0]
})}
const draftQuestions=new Map()
function newChat(){
  if(busy.value)return
  const id=active.value
  delete deploymentContext[id]
  delete threads[id]
  delete drafts[id]
  draftQuestions.delete(id)
  prompt.value=''
  error.value=''
  mode.value='chat'
  followChat=true
  nextTick(()=>{
    scrollChatToBottom()
    promptInput.value?.focus()
  })
}
const promptInput=ref(null)
async function fillCommand(command,id,question=''){
  if(!id||active.value!==id||current.value?.closed||!singleLine(command))return
  drafts[id]=command
  draftQuestions.set(id,question)
  await go('terminal')
  await nextTick()
  if(active.value===id)commandInput.value?.focus()
}
async function analyzeCommandOutput(id,question,command,output){
  const history=threads[id]??(threads[id]=[])
  const excerpt=output.trim().slice(-12000)
  const result={role:'assistant',content:'命令结果',output:excerpt||'（无输出）'}
  history.push(result)
  startChatReply(id)
  try{
    const answer=await requestAssistantReply(id,'analyzeCommand',question,command,excerpt)
    history.push({role:'assistant',content:answer})
  }catch(error){
    history.push({role:'assistant',content:'分析失败：'+errorMessage(error)})
  }
}
function runCommand(event){
  if(event.isComposing||event.keyCode===229||event.repeat)return
  event.preventDefault()
  const id=active.value, command=drafts[id]
  const question=draftQuestions.get(id)
  return executeAssistantCommand(command,id,question)
}
const commandRuns=reactive({})
const commandStatus={waiting:'等待确认',running:'执行中',completed:'已完成',failed:'执行失败',stopped:'已停止'}
async function approveCommand(message,accepted){
  const approval=message.approval
  if(!approval||message.approving)return
  message.approving=true
  try{
    await api.approveAssistantCommand(approval.session,approval.token,accepted)
    message.approval=null
    message.status=accepted?'running':'stopped'
  }catch(e){error.value=errorMessage(e)}
  finally{message.approving=false}
}
async function stopAssistantCommand(id){
  try{await api.stopAssistantCommand(id)}catch(e){error.value=errorMessage(e)}
}
const deployment=ref(null), deploymentContext=reactive({}), approvalMode=ref('request')
const stoppableCommand=computed(()=>Object.entries(commandRuns).find(([,message])=>['running','waiting'].includes(message.status)))
const canStopAssistant=computed(()=>!!deployment.value||!!stoppableCommand.value)
function stopAssistant(){
  if(deployment.value)return stopDeployment()
  if(stoppableCommand.value)return stopAssistantCommand(stoppableCommand.value[0])
}
async function stopDeployment(){
  const task=deployment.value
  if(!task)return
  task.stopped=true
  await stopAssistantCommand(task.id)
}
function taskCompletion(goal,steps,next,duration){
  const last=steps.at(-1)
  const completed=next.verified===true&&last?.verification===true&&last.exitCode===0&&!last.signal
  const project=goal.match(/github\.com[/:][^/\s]+\/([^/\s?#]+)/i)?.[1]?.replace(/\.git$/,'')
  const title=completed?(/部署/.test(goal)?(project?project+' 部署完成':'部署完成'):/修复|纠错/.test(goal)?'问题已修复':'任务已完成'):'任务尚未确认成功'
  return {role:'assistant',content:next.reply,completion:{completed,title,duration,steps:steps.length}}
}
function deploy(goal=prompt.value.trim(),{resume=false}={}){
  const id=active.value
  if(busy.value||!goal||!id||!current.value||current.value.closed)return
  const userMessage=goal
  const previous=resume?deploymentContext[id]:null
  if(previous)goal=previous.goal+'\n用户补充：'+goal
  delete deploymentContext[id]
  const task={id,stopped:false,approval:approvalMode.value,steps:previous?[...previous.steps]:[]}
  deployment.value=task
  prompt.value=''
  mode.value='chat'
  return perform('正在执行任务',async()=>{
    const history=threads[id]??(threads[id]=[])
    history.push({role:'user',content:userMessage})
    const started=Date.now()
    const limit=setTimeout(()=>{task.stopped=true;void stopAssistantCommand(id)},10*60*1000)
    try{
      for(let step=0;step<20&&!task.stopped;step++){
        const next=await requestAssistantReply(id,'deploymentStep',id,goal,task.steps.slice(-20))
        if(task.stopped)break
        if(next.action==='question'){history.push({role:'assistant',content:next.reply});deploymentContext[id]={goal,steps:task.steps.slice(-20)};mode.value='chat';return}
        if(next.action==='done'){
          const summary=taskCompletion(goal,task.steps,next,Date.now()-started)
          history.push(summary)
          if(summary.completion.completed)void api.notifyTaskComplete(id,summary.completion.title,next.reply).catch(()=>{})
          return
        }
        if(!singleLine(next.command)||hasRelativeDeleteGlob(next.command))throw Error('模型生成的命令无效，请补充明确的绝对路径')
        const record=reactive({role:'assistant',content:next.reply,executedCommand:next.command,status:'running',duration:0,output:''})
        history.push(record);commandRuns[id]=record;startChatReply(id)
        const tick=Date.now()
        const timer=setInterval(()=>{record.duration=Date.now()-tick},250)
        let result
        try{result=await api.runAssistantCommand(id,next.command,task.approval)}
        catch(e){record.status='failed';record.content+='：'+errorMessage(e);throw e}
        finally{clearInterval(timer);delete commandRuns[id]}
        if(result.canceled||result.stopped){record.approval=null;record.status='stopped';task.stopped=true;break}
        record.duration=result.duration;record.exitCode=result.exitCode;record.output=result.output||'（无输出）'
        record.status=result.exitCode===0&&!result.signal?'completed':'failed'
        const outcome={verification:next.action==='verify',command:next.command,...result,output:result.output.slice(-12000)}
        task.steps.push(outcome)
        if(record.status==='failed')record.failure={question:goal,...outcome}
      }
      history.push({role:'assistant',content:task.stopped?'任务已停止，已执行的操作仍然保留。':'达到 20 步执行上限，尚未确认任务成功。请查看结果后继续。'})
    }catch(e){
      history.push({role:'assistant',content:'任务执行失败，尚未完成：'+errorMessage(e)})
      throw e
    }finally{clearTimeout(limit);deployment.value=null;startChatReply(id)}
  })
}
function troubleshoot(message){
  return deploy('继续排查并修复以下失败，先诊断再调整，最后验证结果：'+JSON.stringify(message.failure))
}
async function executeAssistantCommand(command,id,question='',confirmed=false){
  if(busy.value||!id||active.value!==id||!current.value||current.value.closed||!singleLine(command))return
  if(drafts[id]===command){
    delete drafts[id]
    draftQuestions.delete(id)
  }
  mode.value='chat'
  const failed=await perform('正在执行并分析命令',async()=>{
    const history=threads[id]??(threads[id]=[])
    const record=reactive({role:'assistant',content:'执行命令',executedCommand:command,status:'running',output:'',duration:0})
    history.push(record)
    commandRuns[id]=record
    startChatReply(id)
    const started=Date.now()
    const timer=setInterval(()=>{record.duration=Date.now()-started},250)
    try{
      const result=await api.runAssistantCommand(id,command,approvalMode.value,confirmed)
      clearInterval(timer)
      if(result.canceled){record.approval=null;record.status='stopped';record.content='已取消执行';return}
      record.output=result.output||'（无输出）'
      record.exitCode=result.exitCode
      record.duration=result.duration
      record.status=result.stopped?'stopped':result.exitCode===0&&!result.signal?'completed':'failed'
      record.content='命令'+commandStatus[record.status]
      if(record.status==='failed'){
        record.failure={question,command,exitCode:result.exitCode,signal:result.signal,output:result.output.slice(-12000)}
        record.content+='，正在继续排查'
      }
      if(record.status==='completed'){
        try{history.push({role:'assistant',content:await requestAssistantReply(id,'analyzeCommand',question,command,result.output.slice(-12000))})}
        catch(e){history.push({role:'assistant',content:'分析失败：'+errorMessage(e)})}
      }
    }catch(e){
      record.status='failed'
      record.content='执行失败：'+errorMessage(e)
      record.failure={question,command,output:record.output,error:errorMessage(e)}
    }finally{clearInterval(timer);delete commandRuns[id];startChatReply(id)}
    return record.failure?record:null
  })
  if(failed&&active.value===id&&!current.value?.closed)return troubleshoot(failed)
}
function analyzeTerminalSelection(){
  const id=active.value
  const output=views.get(id)?.term.getSelection()
  if(busy.value)return
  if(!output?.trim()){error.value='请先在终端选中要分析的输出';return}
  mode.value='chat'
  const history=threads[id]||[]
  const question=history.findLast(message=>message.role==='user')?.content||'请解释这段终端输出'
  return perform('正在分析选中的输出',()=>analyzeCommandOutput(id,question,'',output))
}
function handlePromptEnter(event){
  if(event.isComposing||event.keyCode===229||event.shiftKey)return
  event.preventDefault()
  if(!event.repeat)send()
}
async function prepareChatTransfer(id,action,path){
  if(current.value?.id!==id||current.value.closed)throw Error('请先连接目标服务器')
  if(typeof path!=='string'||!path.startsWith('/')||/[\x00-\x1f]/.test(path))throw Error('请提供有效的远程绝对路径')
  let source=''
  if(action==='upload'){
    source=await api.pick({title:'选择上传文件'})
    if(!source)return
    if(current.value?.id!==id||current.value.closed)throw Error('目标会话已切换，请重新操作')
  }
  const dest=action==='upload'?child(path,basename(source)):path
  const history=threads[id]??(threads[id]=[])
  history.push({role:'assistant',content:'请确认'+(action==='upload'?'上传':'下载')+'文件',transfer:{id,action,source,path:dest,server:current.value.server.name,status:'pending'}})
  startChatReply(id)
}
function confirmChatTransfer(message,accepted){
  const transfer=message.transfer
  if(transfer.status!=='pending')return
  if(!accepted){transfer.status='canceled';return}
  if(current.value?.id!==transfer.id||current.value.closed){error.value='请切换到原 SSH 会话后确认';return}
  transfer.status='running'
  return perform('正在传输文件',async()=>{
    try{
      const result=await api.file(transfer.id,transfer.action,transfer.action==='upload'?transfer.source:transfer.path,transfer.action==='upload'?transfer.path:undefined)
      transfer.status=result?.canceled?'canceled':'completed'
    }catch(error){transfer.status='failed';transfer.error=errorMessage(error)}
    startChatReply(transfer.id)
  })
}
async function send(){
  if(busy.value||!prompt.value.trim())return
  if(mode.value==='task')return plan()
  const taskGoal=await perform('模型正在回复',async()=>{
    const id=active.value
    const history=threads[id]??(threads[id]=[])
    const request=prompt.value.trim()
    const input=history.map(({role,content,executedCommand,exitCode,status,output})=>({role,content:[content,executedCommand?'执行命令：'+executedCommand:'',status?'执行状态：'+status+(exitCode!=null?'，退出码：'+exitCode:''):'',output?'实际输出：'+output.slice(-12000):''].filter(Boolean).join('\n')}))
    const context=id&&folder.value?'\n远程文件面板目录：'+folder.value:''
    history.push({role:'user',content:request})
    prompt.value=''
    startChatReply(id)
    try{
      const raw=await requestAssistantReply(id,'chat',[...input,{role:'user',content:request+context}])
      let parsed
      try{parsed=JSON.parse(raw.trim().replace(/^```(?:json)?\s*|\s*```$/g,''))}catch{}
      if(['upload','download'].includes(parsed?.action))return {id,transfer:parsed.action,path:parsed.action==='upload'?parsed.directory:parsed.path}
      if(parsed?.action==='task'){history.pop();return {goal:request,id,resume:parsed.resume===true}}
      const blocked=typeof parsed?.command==='string'&&hasRelativeDeleteGlob(parsed.command)
      const command=!blocked&&singleLine(parsed?.command)?parsed.command:undefined
      history.push({role:'assistant',content:blocked?'生成的删除命令使用了相对通配符。请提供要清理的绝对目录后重新生成。':typeof parsed?.reply==='string'?parsed.reply:raw,command,question:request})
      startChatReply(id)
      if(command&&(approvalMode.value==='full'||parsed?.execute===true))return {command,id,question:request}
      if(command&&!drafts[id])await fillCommand(command,id,request)
    }catch(error){
      history.pop()
      if(!prompt.value)prompt.value=request
      throw error
    }
  })
  if(taskGoal&&active.value===taskGoal.id){
    if(taskGoal.transfer)return perform('准备文件传输',()=>prepareChatTransfer(taskGoal.id,taskGoal.transfer,taskGoal.path))
    if(taskGoal.command)return executeAssistantCommand(taskGoal.command,taskGoal.id,taskGoal.question)
    return deploy(taskGoal.goal,{resume:taskGoal.resume})
  }
}
async function switchTab(tab){
  workspaceView.value='session'
  active.value=tab.id
  folder.value=tab.cwd
  changeFileRoot()
  page.value='terminal'
  await mountTerm()
  if(!tab.closed&&leftDockOpen.value&&leftDockTab.value==='files')void revealTerminalFolder()
}
async function mountTerm(){
  await nextTick()
  const tab=current.value, host=terminalHost.value
  if(!tab||!host)return
  let view=views.get(tab.id)
  if(!view){
    const term=new XTerminal({
      cursorBlink:true,
      fontFamily:'"JetBrains Mono", "SF Mono", Menlo, Consolas, monospace',
      fontSize:13,
      lineHeight:1.45,
      theme:{
        background:'#141414',
        foreground:'#D8D8D8',
        cursor:'#28A75A',
        cursorAccent:'#141414',
        selectionBackground:'rgba(40, 167, 90, 0.28)',
        black:'#1B1B1B',
        red:'#E05252',
        green:'#34C769',
        yellow:'#E5A534',
        blue:'#60A5FA',
        magenta:'#C084FC',
        cyan:'#38BDF8',
        white:'#E6E6E6'
      }
    })
    const fit=new FitAddon(), finder=new SearchAddon()
    term.loadAddon(fit);term.loadAddon(finder)
    const el=document.createElement('div');el.className='term-inner'
    host.replaceChildren(el);term.open(el)
    term.onData(data=>{if(!tab.closed)api.write(tab.id,data).catch(()=>{})})
    term.onResize(({cols,rows})=>{if(!tab.closed)api.resize(tab.id,cols,rows).catch(()=>{})})
    view={term,el,fit,finder,pendingOutput:[],sequence:0,observer:new ResizeObserver(()=>{if(el.isConnected)fit.fit()})}
    view.observer.observe(el);views.set(tab.id,view)
    const snapshot=await api.buffer(tab.id).catch(error=>{
      if(tab.closed||views.get(tab.id)!==view)return null
      throw error
    })
    if(views.get(tab.id)!==view)return
    if(snapshot){
      term.write(snapshot.text)
      view.sequence=snapshot.sequence
    }
    for(const output of view.pendingOutput)writeTerminalOutput(view,output)
    view.pendingOutput=null
  }else host.replaceChildren(view.el)
  if(active.value===tab.id&&view.el.isConnected) {view.fit.fit();view.term.focus()}
}
function writeTerminalOutput(view,output){
  if(output.sequence<=view.sequence)return
  view.term.write(output.text)
  view.sequence=output.sequence
}
function add(tab){tabs.value.push({...tab,terminalDirectory:tab.cwd});return switchTab(tabs.value.at(-1))}
const connectingServer=ref(false)
const connectingServerId=ref('')
const connectingServerName=computed(()=>db.servers.find(s=>s.id===connectingServerId.value)?.name||'')
async function confirmServerConnection(){
  if(connectingServer.value)return
  connectingServer.value=true
  try{
    await connect(form.value.target)
    if(!error.value&&modal.value==='connect')modal.value=''
  }finally{
    connectingServer.value=false
  }
}
function connect(s){
  return perform('正在建立 SSH 连接',async()=>{
    connectingServerId.value=s?.id||''
    try{
      await add(await api.connect(s.id))
      await sync()
    }finally{
      connectingServerId.value=''
    }
  })
}
async function remove(tab,detach=false){
  if(detach)await api.detach(tab.id)
  else if(!tab.closed)await api.close(tab.id)
  const view=views.get(tab.id);view?.observer.disconnect();view?.term.dispose();views.delete(tab.id)
  delete threads[tab.id];delete drafts[tab.id];draftQuestions.delete(tab.id)
  tabs.value=tabs.value.filter(t=>t.id!==tab.id)
  if(active.value===tab.id){
    active.value=''
    if(tabs.value.length)await switchTab(tabs.value.at(-1))
    else workspaceView.value='hosts'
  }
}
async function go(key,directory){
  page.value=key
  if(key==='terminal'){
    workspaceView.value='session'
    await mountTerm()
    return
  }
  if(key==='files'){
    workspaceView.value='session'
    leftDockOpen.value=true
    leftDockTab.value='files'
    if(!current.value||current.value.closed)return
    if(directory){
      folder.value=directory
      changeFileRoot()
      await refresh()
    }else await revealTerminalFolder()
    return
  }
  if(key==='downloads'){
    if(workspaceView.value==='session'&&current.value){
      sidePanels.assistant.collapsed=false
      rightDockTab.value='transfers'
      savePanelLayout()
    }else openHostsView('downloads')
    return
  }
  if(key==='templates'||key==='history'){
    openHostsView(key)
  }
}
const deletionProgress=ref(null)
const checkedFiles=reactive(new Set())
const expandedFolders=reactive(new Map())
const treeRootOpen=ref(true)
const treeRoot=ref('/')
const fileTree=computed(()=>{
  const root=treeRoot.value
  const rows=[{path:root,name:root.split('/').pop()||'/',dir:true,depth:0,root:true}]
  function addRows(entries,parent,depth){
    const sorted=entries.filter(entry=>entry.name!=='.'&&entry.name!=='..').sort((a,b)=>Number(b.dir)-Number(a.dir)||a.name.localeCompare(b.name,undefined,{numeric:true}))
    for(const entry of sorted){
      const path=child(parent,entry.name)
      rows.push({...entry,path,parent,depth})
      if(entry.dir&&expandedFolders.has(path))addRows(expandedFolders.get(path),path,depth+1)
    }
  }
  if(treeRootOpen.value)addRows(files.value,root,1)
  return rows
})
const uploadFolder=computed(()=>fileTree.value.find(item=>item.dir&&item.path===selected.value)?.path||folder.value)
function changeFileRoot(){
  checkedFiles.clear()
  treeRoot.value=folder.value.replace(/\/+$/,'')||'/'
  treeRootOpen.value=true
  directoryRequest++
  files.value=[]
  selected.value=''
  expandedFolders.clear()
}
async function toggleFolder(item){
  selected.value=item.path
  if(item.root){
    treeRootOpen.value=!treeRootOpen.value
    return
  }
  if(expandedFolders.has(item.path)){
    expandedFolders.delete(item.path)
    for(const path of expandedFolders.keys()){
      if(path.startsWith(item.path+'/'))expandedFolders.delete(path)
    }
    return
  }
  const tab=current.value
  const request=directoryRequest
  await perform('正在读取目录',async()=>{
    const entries=await api.list(tab.id,item.path)
    if(request===directoryRequest&&current.value===tab&&!tab.closed&&fileTree.value.some(row=>row.path===item.path)){
      expandedFolders.set(item.path,entries)
    }
  })
}
function revealTerminalFolder(){
  folder.value=current.value.terminalDirectory
  if(treeRoot.value!=='/'){
    changeFileRoot()
    treeRoot.value='/'
  }
  treeRootOpen.value=true
  return refresh({reveal:true})
}
let directoryRequest=0
const refreshingFiles=ref(false)
const refreshSpinning=ref(false)
let activeRefreshCount=0
let refreshSpinTimer
let refreshSpinStartedAt=0
const REFRESH_MIN_SPIN_MS=600
function startRefreshSpin(){
  clearTimeout(refreshSpinTimer)
  refreshSpinTimer=undefined
  refreshSpinStartedAt=Date.now()
  refreshSpinning.value=true
}
function stopRefreshSpin(){
  if(activeRefreshCount>0)return
  const remaining=REFRESH_MIN_SPIN_MS-(Date.now()-refreshSpinStartedAt)
  if(remaining<=0){
    refreshSpinning.value=false
    return
  }
  clearTimeout(refreshSpinTimer)
  refreshSpinTimer=setTimeout(()=>{
    refreshSpinTimer=undefined
    if(activeRefreshCount===0)refreshSpinning.value=false
  },remaining)
}
async function refresh({reveal=false,manual=false}={}){
  const tab=current.value
  if(!tab||tab.closed)return
  const directory=folder.value
  const rootChanged=tab.cwd!==directory&&!reveal
  if(rootChanged)changeFileRoot()
  const request=++directoryRequest
  const root=treeRoot.value
  const paths=new Set(expandedFolders.keys())
  if(reveal){
    let path=''
    for(const name of directory.split('/').filter(Boolean)){
      path+='/'+name
      paths.add(path)
    }
  }
  if(manual)error.value=''
  if(rootChanged){
    files.value=[]
    selected.value=''
  }
  const isCurrent=()=>request===directoryRequest&&current.value===tab&&!tab.closed&&folder.value===directory
  activeRefreshCount++
  refreshingFiles.value=true
  startRefreshSpin()
  try{
    const entries=await api.list(tab.id,root)
    if(!isCurrent())return
    files.value=entries
    tab.cwd=directory
    await Promise.all([...paths].map(async path=>{
      try{
        const children=await api.list(tab.id,path)
        if(isCurrent()&&(reveal||expandedFolders.has(path)))expandedFolders.set(path,children)
      }catch{
        if(isCurrent())expandedFolders.delete(path)
      }
    }))
    if(reveal&&isCurrent()){
      selected.value=directory
      await nextTick()
      if(isCurrent())document.querySelector('.file-tree-row.chosen')?.scrollIntoView({block:'nearest'})
    }
  }catch(err){
    if(isCurrent())error.value=errorMessage(err)
  }finally{
    activeRefreshCount=Math.max(0,activeRefreshCount-1)
    if(activeRefreshCount===0)refreshingFiles.value=false
    stopRefreshSpin()
  }
}
const fileMenu=ref(null)
const editorFiles=reactive(new Map())
const editorPaths=reactive(new Map())
const editor=computed(()=>editorFiles.get(JSON.stringify([active.value,editorPaths.get(active.value)])))
function openFileMenu(event,item){
  selected.value=item.path
  fileMenu.value={item,x:Math.max(8,Math.min(event.clientX,innerWidth-198)),y:Math.max(8,Math.min(event.clientY,innerHeight-330))}
}
function useFileMenu(action){
  const {item}=fileMenu.value
  fileMenu.value=null
  if(action==='open')return openFileEditor(item)
  if(action==='refresh')return refresh({manual:true})
  if(action==='copyName'||action==='copyPath'){
    return perform('',()=>navigator.clipboard.writeText(action==='copyName'?item.name:item.path))
  }
  return fileAction(action,item)
}
async function openFileEditor(item){
  selected.value=item.path
  terminalMaximized.value=false
  const session=active.value
  const key=JSON.stringify([session,item.path])
  editorPaths.set(session,item.path)
  if(editorFiles.has(key))return
  await perform('正在读取文件',async()=>{
    const {text,version}=await api.file(session,'readText',item.path)
    if(!editorFiles.has(key))editorFiles.set(key,{session,path:item.path,name:item.name,text,saved:text,version,saving:false})
  })
}
function reloadEditor(){
  const file=editor.value
  if(!file||file.saving)return
  if(file.text!==file.saved&&!window.confirm('放弃未保存的修改并重新读取远程文件？'))return
  return perform('正在重新读取文件',async()=>{
    const {text,version}=await api.file(file.session,'readText',file.path)
    file.text=file.saved=text
    file.version=version
  })
}
async function saveEditor(){
  const file=editor.value
  if(!file||file.saving||file.text===file.saved||current.value?.closed)return
  const text=file.text
  file.saving=true
  await perform('正在保存文件',async()=>{
    const result=await api.file(file.session,'saveText',file.path,{text,version:file.version})
    file.version=result.version
    file.backup=result.backup
    file.saved=text
  })
  file.saving=false
}
async function showBackups(){
  const file=editor.value
  if(!file||file.saving)return
  return perform('读取备份',async()=>{
    const backups=await api.file(file.session,'backups',file.path)
    form.value={file,backups}
    modal.value='file-backups'
  })
}
async function restoreBackup(backup){
  const file=form.value.file
  if(file.saving||!window.confirm('恢复此备份？当前远程内容会先备份，未保存的编辑将被替换。'))return
  file.saving=true
  try{await perform('恢复文件备份',async()=>{
    const result=await api.file(file.session,'restoreText',file.path,{backup:backup.path,version:file.version})
    const latest=await api.file(file.session,'readText',file.path)
    file.text=file.saved=latest.text
    file.version=latest.version
    file.backup=result.backup
    modal.value=''
  })}finally{file.saving=false}
}
function editorShortcut(event){
  if((event.metaKey||event.ctrlKey)&&event.key.toLowerCase()==='s'){
    event.preventDefault()
    saveEditor()
  }
}
function toggleCheckedFile(path){
  if(checkedFiles.has(path))checkedFiles.delete(path)
  else checkedFiles.add(path)
}
function confirmFileDeletion(paths){
  if(deletionProgress.value?.status==='running'||!paths.length||!current.value||current.value.closed||modal.value)return
  form.value={paths:[...paths].sort((a,b)=>b.length-a.length),session:active.value,server:current.value.server.name}
  modal.value='file-delete'
}
function deleteConfirmedFiles(){
  if(modal.value!=='file-delete')return
  const {paths,session}=form.value
  modal.value=''
  if(current.value?.id!==session||current.value.closed){
    error.value='原 SSH 会话已切换或断开，请重新选择'
    return
  }
  const operation=crypto.randomUUID()
  deletionProgress.value={operation,session,total:paths.length,finished:0,count:0,baseCount:0,path:paths[0],status:'running'}
  return perform('正在删除文件',async()=>{
    const failures=[]
    try{
      for(const path of paths){
        const progress=deletionProgress.value
        progress.target=progress.path=path
        progress.baseCount=progress.count
        try{
          await api.file(session,'delete',path,operation)
          if(active.value===session)checkedFiles.delete(path)
        }catch(error){failures.push(path+'：'+errorMessage(error))}
        progress.finished++
      }
      if(active.value===session)await refresh()
      if(failures.length)throw Error(failures.join('；'))
    }finally{
      const progress=deletionProgress.value
      progress.status=failures.length?'failed':'completed'
      setTimeout(()=>{
        if(deletionProgress.value?.operation===operation)deletionProgress.value=null
      },1800)
    }
  })
}
function fileAction(action,item){
  if(action==='delete')return confirmFileDeletion([item.path])
  const p=item?.path||''
  if(action==='upload'){
    const tab=current.value
    const directory=uploadFolder.value
    return perform('正在上传文件',async()=>{
      const source=await api.pick({title:'上传文件到 '+directory})
      if(!source)return
      if(current.value!==tab||tab.closed)throw Error('目标 SSH 会话已切换或断开，请重新选择文件')
      await api.file(tab.id,'upload',source,child(directory,basename(source)))
      if(current.value!==tab||tab.closed)return
      await refresh()
      if(current.value!==tab||tab.closed)return
      const target=fileTree.value.find(row=>row.dir&&row.path===directory)
      if(!target)return
      if(target.root)treeRootOpen.value=true
      else if(!expandedFolders.has(directory))await toggleFolder(target)
      selected.value=directory
    })
  }
  return perform('正在处理文件',async()=>{
    if(action==='download')await api.file(active.value,action,p)
    else {
      const creating=action==='mkdir'||action==='create'
      form.value={action,path:p,directory:creating&&item?.dir?p:item?.parent||folder.value,name:creating?'':action==='move'?p:item?.name||''}
      modal.value='file'
      return
    }
    if(action!=='download')await refresh()
  })
}
const remoteDrag=ref(null), dropTarget=ref(null)
const parentFolder=computed(()=>folder.value.replace(/\/[^/]+\/?$/,'')||'/')
function startFileDrag(event,item){
  remoteDrag.value={session:active.value,source:item.path,name:item.name}
  event.dataTransfer.setData('application/x-workbench-file','move')
  event.dataTransfer.effectAllowed='move'
}
function clearFileDrag(){
  remoteDrag.value=null
  dropTarget.value=null
}
function canDropFile(event,directory){
  if(!directory||!current.value||current.value.closed)return false
  if(event.dataTransfer.types.includes('Files'))return true
  const item=remoteDrag.value
  return event.dataTransfer.types.includes('application/x-workbench-file')&&item?.session===active.value
    &&child(directory,item.name)!==item.source&&directory!==item.source&&!directory.startsWith(item.source+'/')
}
function fileDragOver(event,directory,target=directory){
  event.stopPropagation()
  const allowed=canDropFile(event,directory)
  event.preventDefault()
  event.dataTransfer.dropEffect=allowed?(event.dataTransfer.types.includes('Files')?'copy':'move'):'none'
  dropTarget.value=allowed?target:null
}
function fileDragLeave(event){
  if(!event.relatedTarget||!event.currentTarget.contains(event.relatedTarget))dropTarget.value=null
}
function dropFiles(event,directory){
  const allowed=canDropFile(event,directory)
  const item=remoteDrag.value
  clearFileDrag()
  if(!allowed||modal.value)return
  const uploading=event.dataTransfer.types.includes('Files')
  if(uploading&&bridge?.isWails)return
  const sources=uploading?Array.from(event.dataTransfer.files,file=>api.dropPath(file)):[item.source]
  if(!sources.length||sources.some(source=>!source)){
    error.value='无法读取拖入的本地文件'
    return
  }
  form.value={session:active.value,server:current.value.server.name,directory,sources,uploading}
  modal.value='file-drop'
}
function confirmFileDrop(){
  if(modal.value!=='file-drop')return
  const {session,directory,sources,uploading}=form.value
  modal.value=''
  form.value={}
  if(current.value?.id!==session||current.value.closed){
    error.value='原 SSH 会话已切换或断开，请重新拖放'
    return
  }
  return perform(uploading?'正在上传文件':'正在移动文件',async()=>{
    try{
      if(!uploading){
        await api.file(session,'move',sources[0],child(directory,sources[0].split('/').pop()))
        return
      }
      const failures=[]
      for(const source of sources){
        const name=basename(source)
        try{await api.file(session,'upload',source,child(directory,name))}
        catch(error){failures.push(name+'：'+errorMessage(error))}
      }
      if(failures.length)throw Error(failures.join('；'))
    }finally{
      if(active.value===session)await refresh()
    }
  })
}
async function saveFile(){
  const {action,path,name,directory}=form.value
  if(action==='move'&&!name.startsWith('/'))throw Error('请输入完整目标绝对路径')
  if(action!=='move'&&(!name||name.includes('/')||['.','..'].includes(name)))throw Error('请输入有效的文件名')
  const target=child(directory,name)
  await api.file(active.value,action,['mkdir','create'].includes(action)?target:path,action==='move'?name:target)
  modal.value='';await refresh()
  if(action==='create')await openFileEditor({path:target,name})
}
let previewSession
let previewTemplateId
let previewOrigin
function show(steps,id='',origin='AI 操作',templateId){previewTemplateId=templateId;previewOrigin=origin;previewSession=active.value;preview.value=resolveFixedUploadNames(steps);retry.value=id;modal.value='preview'}
function plan(){return perform('模型正在规划',async()=>{
  if(!current.value||current.value.closed)throw Error('请先连接目标服务器')
  if(!prompt.value.trim())throw Error('请输入要执行的操作')
  const sessionId=active.value, attachment=local.value
  const raw=await api.plan({request:prompt.value,currentDirectory:folder.value,localFile:local.value?basename(local.value):null,remoteFile:selected.value||null})
  if(sessionId!==active.value)throw Error('目标会话已切换，请重新生成步骤')
  const result=JSON.parse(raw.trim().replace(/^```(?:json)?\s*|\s*```$/g,''))
  if(result.question){question.value=String(result.question);return}
  if(!Array.isArray(result.steps)||!result.steps.length||result.steps.length>10)throw Error('模型返回的任务步骤无效')
  const steps=result.steps.map(({op,source,dest,lines})=>{
    if(op==='command'||!Object.hasOwn(labels,op)|| (op==='upload'?(source!=='@local'||!attachment):typeof source!=='string'||!source.startsWith('/')) || (op!=='tail'&&(typeof dest!=='string'||!dest.startsWith('/'))))throw Error('模型返回了无效操作或路径')
    if(op==='tail')return {op,source,lines:validateLogLines(lines)}
    return {op,source:op==='upload'?attachment:source,dest}
  })
  question.value='';show(steps)
})}
const workflowEditor=ref(null)
const workflowEditorMinimized=ref(false)
const workflowEditorMeta=reactive({name:'',dirty:false,id:''})
const workflowRunStore=createWorkflowRunStore()
const runningWorkflowCount=computed(()=>workflowRunStore.runningRuns.value.length)
const hasPendingWorkflowApproval=computed(()=>workflowRunStore.hasPendingApproval.value)
const visibleFooterTransfers=computed(()=>Object.values(transfers).filter(transfer=>!(transfer.jobId&&workflowRunStore.isRunActive(transfer.jobId))))

function minimizeWorkflowEditor(){
  if(workflowEditor.value)workflowEditorMinimized.value=true
}
function restoreWorkflowEditor(){
  if(workflowEditor.value)workflowEditorMinimized.value=false
}
function closeMinimizedWorkflowEditor(){
  if(workflowEditorMeta.dirty&&!window.confirm(`放弃最小化的未保存草稿「${workflowEditorMeta.name||'未命名工作流'}」？`))return
  workflowEditor.value=null
  workflowEditorMinimized.value=false
}
function handleWorkflowEditorMeta(info){
  workflowEditorMeta.name=info?.name||''
  workflowEditorMeta.dirty=!!info?.dirty
  workflowEditorMeta.id=info?.id||''
}
function openWorkflowEditor(wf=createBlankWorkflow(),mode='edit',initialRunRecord=null,runId=''){
  const normalized=ensureWorkflowV2(wf)
  if(!normalized.serverId){
    if(!current.value||current.value.closed){
      error.value='请先连接目标服务器再创建工作流'
      return
    }
    normalized.serverId=current.value.server.id
  }
  if(workflowEditor.value&&workflowEditorMinimized.value){
    const sameWorkflow=normalized.id&&workflowEditorMeta.id&&normalized.id===workflowEditorMeta.id&&!initialRunRecord
    if(sameWorkflow){
      if(runId)workflowEditor.value.runId=runId
      workflowEditorMinimized.value=false
      return
    }
    if(workflowEditorMeta.dirty&&!window.confirm(`当前有最小化的未保存草稿「${workflowEditorMeta.name||'未命名工作流'}」，打开其他工作流将放弃该草稿，是否继续？`)){
      return
    }
  }
  const activeRun=runId?workflowRunStore.getRun(runId):(normalized.id?workflowRunStore.getActiveRunForWorkflow(normalized.id):null)
  workflowEditorMinimized.value=false
  workflowEditor.value={
    key:crypto.randomUUID(),
    workflow:JSON.parse(JSON.stringify(normalized)),
    mode:activeRun&&mode==='run'?'run':mode,
    initialRunRecord,
    runId:activeRun?.runId||runId||''
  }
}
function openWorkflowRun(run){
  if(!run)return
  if(workflowEditor.value&&workflowEditorMinimized.value){
    if(workflowEditor.value.runId===run.runId||(run.workflowId&&workflowEditorMeta.id===run.workflowId)){
      workflowEditor.value.runId=run.runId
      workflowEditorMinimized.value=false
      return
    }
    if(workflowEditorMeta.dirty&&!window.confirm(`当前有最小化的未保存草稿「${workflowEditorMeta.name||'未命名工作流'}」，查看其他运行将放弃该草稿，是否继续？`)){
      return
    }
  }
  workflowEditorMinimized.value=false
  workflowEditor.value={
    key:crypto.randomUUID(),
    workflow:JSON.parse(JSON.stringify(run.workflowSnapshot)),
    mode:'run',
    initialRunRecord:null,
    runId:run.runId
  }
}
function closeWorkflowEditor(info){
  workflowEditor.value=null
  workflowEditorMinimized.value=false
  if(info?.backgrounded){
    showNotice(`「${info.workflowName||'工作流'}」正在后台执行，可在底部状态栏随时查看进度`)
  }
}
function duplicateWorkflow(w){
  if(!current.value||current.value.closed){
    error.value='请先连接目标服务器'
    return
  }
  const copy=JSON.parse(JSON.stringify(w))
  copy.id=''
  copy.serverId=current.value.server.id
  copy.name=`${w.name} 副本`
  openWorkflowEditor(copy,'edit')
}
async function saveWorkflowFromEditor(wf){
  const saved=await api.templateSave(wf)
  await sync()
  return saved
}
function startWorkflowRun({workflow,inputs,sessionId}){
  const existing=workflow?.id?workflowRunStore.getActiveRunForWorkflow(workflow.id):null
  if(existing)return existing
  const server=db.servers.find(s=>s.id===workflow?.serverId)||(current.value?.server?.id===workflow?.serverId?current.value.server:null)
  const runId=crypto.randomUUID()
  const run=workflowRunStore.registerRun({
    runId,
    workflow,
    inputs,
    sessionId,
    serverName:server?.name||''
  })
  void api.workflowRun({runId,workflow,inputs,sessionId})
    .then(()=>sync())
    .catch(err=>{
      const msg=errorMessage(err)
      workflowRunStore.markFailed(runId,msg)
      if(workflowEditor.value?.runId!==runId){
        error.value=`工作流「${run.workflowName}」执行失败：${msg}`
      }
    })
  return run
}
async function pickLocalFileForWorkflow(){
  return (await api.pick({title:'选择本地文件'}))||''
}
function openWorkflowHistory(j){
  const wf=j.workflowSnapshot||db.templates.find(t=>t.id===j.workflowId)
  if(!wf){error.value='该工作流快照不可用';return}
  openWorkflowEditor(wf,'run',j)
}
function openTemplateGenerator(){
  if(!current.value||current.value.closed){
    error.value='请先连接目标服务器后再生成工作流'
    return
  }
  form.value={description:'',question:''}
  modal.value='generate-template'
}
function generateTemplate(){
  if(busy.value)return
  if(!current.value||current.value.closed){
    error.value='请先连接目标服务器'
    return
  }
  const targetServerId=current.value.server.id
  return perform('正在生成工作流',async()=>{
    const draft=form.value
    const request=draft.description.trim()
    if(!request)throw Error('请输入工作流描述')
    draft.question=''
    const uploadRequest=request.match(/^(?:每次\s*)?(?:(?:把|将)?(?:本地)?(?:文件|压缩包)\s*上传(?:到|至)|上传\s*(?:本地)?(?:文件|压缩包)\s*(?:到|至))\s*(?:服务器\s*)?(根目录|指定目录|`\/[^\n`{}]+`|\/[^\s`{}，。！!,;；]*?)\s*(?:目录内|目录下|里面|内|下)?(?:\s*[,，]?\s*((?:并|然后|再)\s*解压))?[。！!]?$/u)
    if(uploadRequest){
      const [,target,extract]=uploadRequest
      const directory=target==='根目录'?'/':target==='指定目录'?'{{目标目录}}':target.replace(/^`|`$/g,'')
      const destination=child(directory,'{{本地文件:文件名}}')
      const steps=[{op:'upload',source:'{{本地文件}}',dest:destination}]
      if(extract)steps.push({op:'extract',source:destination,dest:directory})
      const wf=stepsToWorkflow(steps,{name:'上传文件到'+target+(extract?'并解压':''),serverId:targetServerId})
      modal.value=''
      openWorkflowEditor(wf,'edit')
      return
    }
    const result=await api.workflowGenerate(request)
    if(modal.value!=='generate-template'||form.value!==draft)return
    if(typeof result?.question==='string'&&result.question.trim()){
      draft.question=result.question
      return
    }
    const wf=result?.workflow
    if(!wf||!Array.isArray(wf.nodes))throw Error('模型未返回有效的工作流，请重试')
    wf.serverId=targetServerId
    wf.nodes=autoLayoutWorkflow(wf.nodes,wf.edges||[])
    modal.value=''
    openWorkflowEditor(wf,'edit')
  })
}
const templateParameter=/\{\{([^{}]+?)(:文件名)?\}\}/g
function validateLogLines(value){
  const lines=Number(value)
  if(!Number.isInteger(lines)||lines<1||lines>1000)throw Error('日志行数应在 1 到 1000 之间')
  return lines
}
function cleanTemplateStep({op,source,dest,lines,command}){
  if(op==='command'){
    if(!command?.trim())throw Error('请输入自定义命令')
    return {op,command}
  }
  return op==='tail'?{op,source,lines:validateLogLines(lines)}:{op,source,dest}
}
function changeStepType(step){
  if(step.op==='tail'){
    delete step.dest
    step.lines=100
  }else delete step.lines
}
function template(t={}){form.value={id:t.id,name:t.name||'',serverId:t.serverId||'',steps:t.steps?.map(a=>({...a}))||[{op:'upload',source:'{{本地文件}}',dest:'{{上传路径}}'},{op:'extract',source:'{{上传路径}}',dest:'{{解压目录}}'}]};modal.value='template'}
function savePreview(){
  const original=db.templates.find(item=>item.id===previewTemplateId)
  const serverId=current.value&&!current.value.closed?current.value.server.id:(original?.serverId||'')
  const wf=stepsToWorkflow(preview.value.map(a=>({...a,source:a.op==='upload'?'{{本地文件}}':a.source})),{name:'新建工作流',serverId})
  modal.value=''
  openWorkflowEditor(wf,'edit')
}
function resolveFixedUploadNames(steps){
  const uploadPaths=new Map()
  const resolved=steps.map(step=>{
    const {op,source,dest}=step
    if(op!=='upload'||!source||!dest||[...source.matchAll(templateParameter)].length)return step
    const target=dest.replace(templateParameter,(token,key,filename)=>filename?basename(source):token)
    const resolvedDest=target.endsWith('/')?child(target,basename(source)):target
    if(resolvedDest!==dest){
      const previous=uploadPaths.get(dest)
      uploadPaths.set(dest,previous===undefined||previous===resolvedDest?resolvedDest:null)
    }
    return {...step,dest:resolvedDest}
  })
  return resolved.map(step=>step.op==='upload'?step:{
    ...step,source:uploadPaths.get(step.source)??step.source
  })
}
function templateScope(t){
  if(!t.serverId)return '通用'
  return '绑定 · '+(db.servers.find(server=>server.id===t.serverId)?.name||'服务器已删除')
}
function useTemplate(t){
  if(Array.isArray(t?.nodes)){
    openWorkflowEditor(t,'run')
    return
  }
  if(!current.value||current.value.closed){
    error.value='请先连接要运行模板的服务器'
    return
  }
  if(t.serverId&&t.serverId!==current.value.server.id){
    error.value='请连接此模板绑定的服务器'
    return
  }
  const steps=resolveFixedUploadNames(t.steps.map(step=>step.op==='tail'?{op:step.op,source:step.source,lines:step.lines}:step))
  const keys=[...new Set(steps.flatMap(a=>[a.source,a.dest].flatMap(v=>[...(v||'').matchAll(templateParameter)].map(x=>x[1]))))]
  if(!keys.length){
    show(steps,'','模板 / '+t.name,t.id)
    return
  }
  form.value={t:{...t,steps},keys,values:Object.fromEntries(keys.map(k=>[k,'']))}
  modal.value='params'
}
function fillTemplate(){
  const {t,values}=form.value
  if(Object.values(values).some(v=>!v.trim()))throw Error('请填写全部参数')
  const replace=v=>v?.replace(templateParameter,(_,key,filename)=>filename?basename(values[key]):values[key])
  show(t.steps.map(a=>({...a,source:replace(a.source),dest:replace(a.dest)})), '', '模板 / '+t.name,t.id)
}
async function run(){
  if(!current.value||current.value.closed)throw Error('请先连接目标服务器')
  const id=active.value, steps=preview.value, previous=retry.value
  if(id!==previewSession)throw Error('目标会话已切换，请重新预览')
  if(!previous)await api.preflight(id,steps,previewTemplateId)
  modal.value=''
  if(steps.some(step=>step.op==='command'))await go('terminal')
  else page.value='history'
  await api.run(id,steps,previous||undefined,previewOrigin,previewTemplateId)
  await sync()
}
function analyzeLog(event){
  const selection=window.getSelection()
  const excerpt=selection?.toString().trim()
  if(!excerpt||!event.currentTarget.parentElement.querySelector('pre')?.contains(selection.anchorNode)||!event.currentTarget.parentElement.querySelector('pre')?.contains(selection.focusNode)){error.value='请先选中本条日志里的文本';return}
  form.value={excerpt,result:''};modal.value='analyze'
}
function closeModalOnEscape(event){
  if(event.key!=='Escape'||event.isComposing)return
  if(fileMenu.value){
    fileMenu.value=null
    event.preventDefault()
    return
  }
  if(!modal.value)return
  event.preventDefault()
  event.stopPropagation()
  if(!connectingServer.value)modal.value=''
}
const activationStatus=ref('active')
const activationKey=ref('')
const activationError=ref('')
const activationPending=ref(false)
async function openWorkspace(){
  activationStatus.value='active'
  await nextTick()
  await perform('',async()=>{
    await sync()
    const snapshot=await api.downloads()
    downloads.value.push(...snapshot.filter(item=>!downloads.value.some(current=>current.id===item.id)))
    const id=new URLSearchParams(location.search).get('session')
    if(id)await add(await api.attach(id))
  })
}
async function submitActivation(){
  if(activationPending.value||!activationKey.value.trim())return
  activationPending.value=true
  activationError.value=''
  try{
    await api.activate(activationKey.value)
    activationKey.value=''
    await openWorkspace()
  }catch(error){activationError.value=errorMessage(error)}
  finally{activationPending.value=false}
}
const workspaceView=ref('hosts')
const hostSubTab=ref('ssh')
const selectedServerGroup=ref('全部')
const serverGroups=computed(()=>{
  const named=[...new Set(db.servers.map(s=>s.group).filter(Boolean))]
  if(!named.length)return ['全部']
  const hasUngrouped=db.servers.some(s=>!s.group)
  return ['全部',...named,...(hasUngrouped?['未分组']:[])]
})
const tableServers=computed(()=>filtered.value.filter(s=>selectedServerGroup.value==='全部'||(s.group||'未分组')===selectedServerGroup.value))
const leftDockOpen=ref(true)
const leftDockTab=ref('files')
const rightDockTab=ref('ai')
const terminalMaximized=ref(false)
const editorSplitRatio=ref(48)
const editorSplitDrag=ref(null)
function beginEditorSplitResize(event){
  if(event.button!==0||editorSplitDrag.value)return
  const center=event.currentTarget.parentElement
  if(!center)return
  event.preventDefault()
  event.currentTarget.setPointerCapture(event.pointerId)
  const rect=center.getBoundingClientRect()
  editorSplitDrag.value={id:event.pointerId,top:rect.top,height:rect.height}
}
function moveEditorSplitResize(event){
  const drag=editorSplitDrag.value
  if(!drag||drag.id!==event.pointerId||drag.height<=0)return
  const pct=((event.clientY-drag.top)/drag.height)*100
  editorSplitRatio.value=Math.min(76,Math.max(22,Math.round(pct)))
}
function finishEditorSplitResize(event){
  if(editorSplitDrag.value?.id===event.pointerId)editorSplitDrag.value=null
}
const sessionEditorTabs=computed(()=>{
  const list=[]
  for(const file of editorFiles.values()){
    if(file.session===active.value)list.push(file)
  }
  return list
})
function selectEditorTab(path){
  editorPaths.set(active.value,path)
  terminalMaximized.value=false
}
function closeEditorTab(path){
  const session=active.value
  const key=JSON.stringify([session,path])
  const file=editorFiles.get(key)
  if(file&&file.text!==file.saved&&!window.confirm(`「${file.name}」有未保存的修改，确认关闭？`))return
  editorFiles.delete(key)
  if(editorPaths.get(session)===path){
    const remaining=sessionEditorTabs.value.filter(f=>f.path!==path)
    if(remaining.length)editorPaths.set(session,remaining.at(-1).path)
    else editorPaths.delete(session)
  }
}
const editorLineNumbers=computed(()=>{
  const count=Math.max((editor.value?.text||'').split('\n').length,16)
  return Array.from({length:count},(_,i)=>i+1).join('\n')
})
function openHostsView(sub='ssh'){
  workspaceView.value='hosts'
  hostSubTab.value=sub
}
function openSessionView(){
  if(!tabs.value.length)return
  workspaceView.value='session'
  nextTick(()=>mountTerm())
}
function toggleLeftDock(tab){
  if(leftDockOpen.value&&leftDockTab.value===tab){
    leftDockOpen.value=false
    return
  }
  leftDockOpen.value=true
  leftDockTab.value=tab
  if(tab==='files'&&current.value&&!current.value.closed&&!files.value.length&&!refreshingFiles.value){
    void revealTerminalFolder()
  }
}
function toggleRightDock(tab){
  if(!sidePanels.assistant.collapsed&&rightDockTab.value===tab){
    sidePanels.assistant.collapsed=true
    savePanelLayout()
    return
  }
  sidePanels.assistant.collapsed=false
  rightDockTab.value=tab
  savePanelLayout()
}
function copyServerAddress(s){
  navigator.clipboard?.writeText(`${s.user}@${s.host}:${s.port||22}`)
    .then(()=>showNotice(`已复制 ${s.user}@${s.host}:${s.port||22}`))
    .catch(()=>{})
}
function isServerConnected(serverId){
  return tabs.value.some(t=>t.server.id===serverId&&!t.closed)
}
const selectedServerId=ref('')
function openExistingOrConnect(s){
  if(busy.value)return
  serverHover.value=null
  selectedServerId.value=s.id
  const existing=tabs.value.find(t=>t.server.id===s.id&&!t.closed)
  if(existing){
    switchTab(existing)
    return
  }
  return connect(s)
}
function connectNewSession(s){
  if(busy.value)return
  serverHover.value=null
  selectedServerId.value=s.id
  return connect(s)
}
const uploadHistory=ref([])
const transferFilter=ref('all')
const transferStatusLabels={running:'传输中',completed:'已完成',failed:'传输失败',canceled:'已取消'}
function upsertUploadRecord(data){
  if(!data?.id)return
  const entry={
    ...data,
    name:data.name||(data.localPath?basename(data.localPath):data.remotePath?basename(data.remotePath):'上传文件'),
    time:data.time||Date.now()
  }
  const index=uploadHistory.value.findIndex(item=>item.id===entry.id)
  if(index<0)uploadHistory.value.unshift(entry)
  else uploadHistory.value[index]={...uploadHistory.value[index],...entry}
}
const activeUploadCount=computed(()=>uploadHistory.value.filter(item=>item.status==='running').length)
const activeTransferTotal=computed(()=>downloadCount.value+activeUploadCount.value)
const combinedTransfers=computed(()=>{
  const uploads=uploadHistory.value.map(item=>({...item,direction:'upload'}))
  const downs=downloads.value.map(item=>({...item,direction:'download'}))
  const all=transferFilter.value==='upload'?uploads:transferFilter.value==='download'?downs:[...uploads,...downs]
  return all.sort((a,b)=>{
    const ar=a.status==='running'?0:1, br=b.status==='running'?0:1
    if(ar!==br)return ar-br
    return (b.time||0)-(a.time||0)
  })
})
const hasFinishedTransfers=computed(()=>uploadHistory.value.some(i=>i.status!=='running')||downloads.value.some(i=>i.status!=='running'))
function clearFinishedTransfers(){
  uploadHistory.value=uploadHistory.value.filter(i=>i.status==='running')
  downloads.value=downloads.value.filter(i=>i.status==='running')
}
function revealRemoteParent(remotePath){
  if(!remotePath)return
  const dir=remotePath.replace(/\/[^/]+$/,'')||'/'
  go('files',dir)
}
let unsubscribe
let unsubscribeNativeDrop
onUnmounted(()=>{
  clearNotice()
  clearTimeout(errorTimer)
  clearTimeout(refreshSpinTimer)
  window.removeEventListener('keydown',closeModalOnEscape,true)
  unsubscribe?.()
  unsubscribeNativeDrop?.()
})
onMounted(async()=>{
  window.addEventListener('keydown',closeModalOnEscape,true)
  if(bridge?.onNativeFileDrop){
    unsubscribeNativeDrop=bridge.onNativeFileDrop(({x,y,paths})=>{
      if(!paths?.length||modal.value)return
      const target=document.elementFromPoint(x,y)
      if(target?.closest('.composer')){
        local.value=paths[0]
        return
      }
      const dropZone=target?.closest('[data-drop-dir]')
      const directory=dropZone?.getAttribute('data-drop-dir')
      if(directory&&current.value&&!current.value.closed){
        form.value={session:active.value,server:current.value.server.name,directory,sources:paths,uploading:true}
        modal.value='file-drop'
      }
    })
  }
  if(!api)return
  unsubscribe=api.subscribe(event=>{
    const tab=tabs.value.find(t=>t.id===event.id)
    if(event.kind==='assistant-approval'&&commandRuns[event.id]){
      const message=commandRuns[event.id]
      message.status='waiting'
      message.approval={...event.data,session:event.id}
      startChatReply(event.id)
    }
    if(event.kind==='assistant-output'&&commandRuns[event.id])commandRuns[event.id].output=(commandRuns[event.id].output+event.data).slice(-12000)
    if(event.kind==='data'){
      const view=views.get(event.id)
      if(view?.pendingOutput)view.pendingOutput.push(event.data)
      else if(view)writeTerminalOutput(view,event.data)
    }
    if(event.kind==='cwd'&&tab){
      if(tab.id===active.value)checkedFiles.clear()
      tab.terminalDirectory=event.data
      tab.cwd=event.data
      if(tab.id===active.value){
        folder.value=event.data
        if(workspaceView.value==='session'&&leftDockOpen.value&&leftDockTab.value==='files')void revealTerminalFolder()
      }
    }
    if(event.kind==='closed'&&tab)tab.closed=true
    if(event.kind==='error')error.value=event.data
    if(event.kind==='download-start'){
      if(workspaceView.value==='session'&&current.value){
        sidePanels.assistant.collapsed=false
        rightDockTab.value='transfers'
        savePanelLayout()
      }else openHostsView('downloads')
    }
    if(event.kind==='download'){
      const index=downloads.value.findIndex(item=>item.id===event.data.id)
      if(index<0)downloads.value.unshift(event.data)
      else downloads.value[index]=event.data
    }
    if(event.kind==='delete-progress'){
      const progress=deletionProgress.value
      if(progress&&event.id===progress.session&&event.data.operation===progress.operation&&event.data.target===progress.target){
        progress.count=progress.baseCount+event.data.count
        progress.path=event.data.path
      }
    }
    if(event.kind==='transfer'){
      transfers[event.data.id]=event.data
      upsertUploadRecord({...event.data,status:'running'})
    }
    if(event.kind==='transfer-done')upsertUploadRecord(event.data)
    if(event.kind==='transfer-end')delete transfers[event.data]
    if(event.kind==='job'){
      const i=db.history.findIndex(j=>j.id===event.data.id)
      if(i<0)db.history.unshift(event.data);else db.history[i]=event.data
    }
    if(event.kind==='workflow-event'){
      const ev=event.data
      const run=workflowRunStore.applyEvent(ev)
      const viewing=workflowEditor.value?.runId===ev?.runId&&!workflowEditorMinimized.value
      if(ev?.kind==='node-approval'&&run&&!viewing){
        showNotice(`工作流「${run.workflowName}」等待人工确认：${ev.title||'请核对'}`,{label:'去确认',onClick:()=>openWorkflowRun(run)})
      }
      if(ev?.kind==='run-end'&&run){
        void sync()
        if(!viewing){
          const sec=Math.max(0.1,(run.duration||0)/1000).toFixed(1)
          if(run.status==='completed'){
            showNotice(`工作流「${run.workflowName}」已完成（${sec} 秒）`,{label:'查看结果',onClick:()=>openWorkflowRun(run)})
            if(run.sessionId)void api.notifyTaskComplete(run.sessionId,`工作流「${run.workflowName}」已完成`,`共执行 ${run.traceList.length} 个节点，耗时 ${sec} 秒`).catch(()=>{})
          }else if(run.status==='failed'){
            error.value=`工作流「${run.workflowName}」执行失败：${run.error||'未知错误'}`
          }
        }
      }
    }
  })
  try{
    await openWorkspace()
  }catch(err){
    error.value=errorMessage(err)
  }
})
</script>

<template>
<div v-if="bridge?.customTitleBar" class="window-titlebar" :class="{'window-titlebar-windows':bridge.windowsTitleBar}">yShell</div>
<div v-if="activationStatus!=='active'" class="activation-screen">
  <section class="dialog">
    <div class="pane-head"><span><ShieldCheck :size="17"/> 应用激活</span></div>
    <form class="dialog-body" @submit.prevent="submitActivation">
      <div class="brand"><img :src="brand" alt=""><div><strong>yShell</strong><small>服务器工作台</small></div></div>
      <p v-if="activationStatus==='loading'" role="status">正在读取激活状态…</p>
      <template v-else>
        <p class="muted">首次使用需验证卡密。激活成功后，本机可离线打开。</p>
        <label>卡密<input v-model="activationKey" type="password" autocomplete="off" spellcheck="false" maxlength="256" required autofocus :disabled="activationPending" @input="activationError=''"></label>
        <p class="muted">激活服务使用 HTTP，卡密会通过未加密的连接发送。</p>
        <p v-if="activationError" class="danger" role="alert">{{activationError}}</p>
        <div class="dialog-actions"><button class="primary" :disabled="activationPending||!activationKey.trim()">
          <RefreshCw v-if="activationPending" class="connection-spinner" :size="15" aria-hidden="true"/>
          {{activationPending?'正在验证…':'验证并进入'}}
        </button></div>
      </template>
    </form>
  </section>
</div>
<div v-else class="app app-shell" :style="panelLayout" :class="{'is-resizing':panelDrag||editorSplitDrag}">
  <!-- 42px Global Chrome Topbar -->
  <header class="chrome-topbar">
    <div class="tb-left">
      <div class="brand-chip" @click="openHostsView('ssh')" title="yShell">
        <img :src="brand" class="brand-chip-logo" alt="">
        <strong>yShell</strong>
      </div>
      <div class="pinned-nav">
        <button class="pin-btn" :class="{active:workspaceView==='hosts'&&hostSubTab==='ssh'}" title="主机资产列表" aria-label="主机资产列表" @click="openHostsView('ssh')"><Server :size="15"/></button>
        <button class="pin-btn" :class="{active:workspaceView==='session'}" :disabled="!tabs.length" title="会话工作台" aria-label="会话工作台" @click="openSessionView()"><Terminal :size="15"/></button>
        <button class="pin-btn" :class="{active:workspaceView==='hosts'&&hostSubTab==='templates'}" title="工作流编排" aria-label="工作流编排" @click="openHostsView('templates')">
          <Layers :size="15"/>
          <small v-if="runningWorkflowCount" class="pin-badge" :class="{'nav-badge-waiting':hasPendingWorkflowApproval}">{{runningWorkflowCount}}</small>
        </button>
        <button class="pin-btn" :class="{active:workspaceView==='hosts'&&hostSubTab==='history'}" title="运行历史" aria-label="运行历史" @click="openHostsView('history')"><History :size="15"/></button>
        <button class="pin-btn" :class="{active:workspaceView==='hosts'&&hostSubTab==='downloads'}" title="下载与传输记录" aria-label="下载与传输记录" @click="openHostsView('downloads')">
          <Download :size="15"/>
          <small v-if="activeTransferTotal" class="pin-badge">{{activeTransferTotal}}</small>
        </button>
      </div>
    </div>

    <div class="tb-tabs">
      <div v-for="tab in tabs" :key="tab.id" class="tb-tab" :class="{active:workspaceView==='session'&&tab.id===active}">
        <button class="tb-tab-main" @click="switchTab(tab)">
          <span class="status-dot" :class="{online:!tab.closed}"></span>
          <span class="tb-tab-name">{{tab.server.name}}{{tab.closed?'（断开）':''}}</span>
        </button>
        <button class="tb-tab-act" title="移到独立窗口" :disabled="tab.closed" @click="perform('',()=>remove(tab,true))"><SquareArrowOutUpRight :size="12"/></button>
        <button class="tb-tab-act" title="关闭会话" @click="perform('',()=>remove(tab))"><X :size="12"/></button>
      </div>
      <button class="tb-add-btn" :title="current?'新建同服会话':'添加服务器'" :disabled="!!busy" @click="current?connect(current.server):serverForm()"><Plus :size="15"/></button>
    </div>

    <div class="tb-right">
      <div v-if="current" class="live-pill">
        <span class="status-dot" :class="{online:!current.closed}"></span>
        <span>{{current.closed?'已断开':current.server.user+'@'+current.server.host}}</span>
      </div>
      <button v-if="tabs.length" class="tb-view-btn" @click="workspaceView==='hosts'?openSessionView():openHostsView('ssh')">
        {{workspaceView==='hosts'?'回到会话工作台':'返回主机列表'}}
      </button>
      <button class="tb-model-pill" title="模型与系统设置" @click="settings">
        <Sparkles :size="13"/>
        <span>{{db.model.model||'配置模型'}}</span>
      </button>
      <button class="pin-btn" title="凭据与设置" aria-label="凭据与设置" @click="settings"><Settings :size="15"/></button>
    </div>
  </header>

  <!-- VIEW A: Host Asset Management & Global Modules -->
  <div v-if="workspaceView==='hosts'" class="view-hosts">
    <div class="sub-nav-bar">
      <div class="proto-tabs">
        <button class="proto-tab" :class="{active:hostSubTab==='ssh'}" @click="openHostsView('ssh')">SSH 主机</button>
        <button class="proto-tab" :class="{active:hostSubTab==='templates'}" @click="openHostsView('templates')">
          工作流
          <small v-if="runningWorkflowCount" class="sub-badge" :class="{'nav-badge-waiting':hasPendingWorkflowApproval}">{{runningWorkflowCount}}</small>
        </button>
        <button class="proto-tab" :class="{active:hostSubTab==='history'}" @click="openHostsView('history')">运行历史</button>
        <button class="proto-tab" :class="{active:hostSubTab==='downloads'}" @click="openHostsView('downloads')">
          下载记录
          <small v-if="downloadCount" class="sub-badge">{{downloadCount}}</small>
        </button>
      </div>
      <div class="sub-nav-actions">
        <button v-if="hostSubTab==='ssh'" class="btn-outline" :disabled="!db.servers.length||!!busy" @click="exportServers"><Download :size="14"/> 导出配置</button>
        <button class="btn-outline" @click="settings"><KeyRound :size="14"/> 模型与凭据</button>
      </div>
    </div>

    <div v-if="hostSubTab==='ssh'" class="hosts-split" :class="{'tree-collapsed':sidePanels.servers.collapsed}">
      <aside v-show="!sidePanels.servers.collapsed" id="servers-panel" class="group-sidebar">
        <div class="group-toolbar">
          <button class="mini-tool-btn" title="收起分组树" @click="collapseServerPanel"><PanelLeftOpen :size="14" style="transform:rotate(180deg)"/> 收起</button>
          <div class="inline">
            <button class="mini-tool-btn" :disabled="!db.servers.length||!!busy" title="导出全部服务器配置" @click="exportServers"><Download :size="13"/></button>
            <button class="mini-tool-btn accent" :disabled="!!busy" title="添加服务器" @click="serverForm()"><Plus :size="13"/> SSH</button>
          </div>
        </div>
        <div class="group-tree">
          <div v-for="grp in serverGroups" :key="grp" class="grp-block">
            <button class="grp-root" :class="{active:selectedServerGroup===grp}" @click="selectedServerGroup=grp">
              <span>{{grp}}</span>
              <small>{{grp==='全部'?db.servers.length:db.servers.filter(s=>(s.group||'未分组')===grp).length}}</small>
            </button>
            <div v-if="grp==='全部'&&filtered.length" class="tree-branch">
              <button v-for="s in filtered" :key="s.id" class="tree-node"
                :class="{active:selectedServerId===s.id||current?.server.id===s.id,connected:isServerConnected(s.id),connecting:connectingServerId===s.id}"
                :disabled="!!busy"
                @click="selectedServerId=s.id"
                @dblclick="openExistingOrConnect(s)"
                @contextmenu.prevent="if(!busy){serverHover=null;serverForm(s)}"
                @mouseenter="showServerInfo($event,s)" @mouseleave="serverHover=null">
                <RefreshCw v-if="connectingServerId===s.id" :size="12" class="connection-spinner tree-connecting-icon"/>
                <span v-else class="status-dot" :class="{online:isServerConnected(s.id)}"></span>
                <span>{{s.name}}</span>
              </button>
            </div>
          </div>
        </div>
      </aside>
      <div v-if="!sidePanels.servers.collapsed" id="resize-servers" class="panel-divider panel-divider-servers"
        role="separator" tabindex="0" aria-orientation="vertical" aria-label="调整服务器侧栏宽度"
        aria-controls="servers-panel" :aria-valuemin="sidePanels.servers.min"
        :aria-valuemax="sidePanels.servers.max" :aria-valuenow="sidePanels.servers.width"
        @pointerdown="beginPanelResize($event,'servers')" @pointermove="movePanelResize"
        @pointerup="finishPanelResize" @pointercancel="finishPanelResize" @lostpointercapture="finishPanelResize"
        @keydown="resizePanelWithKey($event,'servers')"></div>

      <section class="table-stage">
        <div class="table-toolbar">
          <div class="table-toolbar-left">
            <button v-if="sidePanels.servers.collapsed" id="expand-servers" class="mini-tool-btn" title="展开分组侧栏" @click="expandPanel('servers')"><PanelLeftOpen :size="14"/> 分组</button>
            <strong>{{selectedServerGroup}}</strong>
            <label class="table-search-box">
              <Search :size="14"/>
              <input v-model="search" placeholder="搜索服务器名称、IP 或分组…">
            </label>
          </div>
          <div class="table-toolbar-right">
            <span v-if="connectingServerId" class="host-connecting-pill" role="status">
              <RefreshCw :size="13" class="connection-spinner"/>
              正在连接 {{connectingServerName}}…
            </span>
            <button class="primary" :disabled="!!busy" @click="serverForm()"><Plus :size="15"/> 新建主机</button>
          </div>
        </div>

        <div class="table-wrap">
          <div v-if="connectingServerId" class="host-loading-bar" aria-hidden="true"><span></span></div>
          <div v-if="!tableServers.length" class="host-empty">
            <div class="orbit-icon"><Server :size="36" :stroke-width="1.4"/></div>
            <h2>{{search?'没有匹配的服务器':'连接你的第一台服务器'}}</h2>
            <p>{{search?'换个关键词试试，或清除搜索条件查看全部服务器。':'支持密码与私钥安全认证，凭据由系统钥匙串加密保存。'}}</p>
            <button class="primary" :disabled="!!busy" @click="serverForm()"><Plus :size="16"/> 添加服务器</button>
          </div>
          <table v-else class="host-table">
            <thead>
              <tr>
                <th>状态</th>
                <th>名称</th>
                <th>分组</th>
                <th>地址</th>
                <th>认证方式</th>
                <th>操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="s in tableServers" :key="s.id" :class="{picked:selectedServerId===s.id||current?.server.id===s.id,connecting:connectingServerId===s.id}" @click="selectedServerId=s.id" @dblclick="openExistingOrConnect(s)">
                <td>
                  <span class="lat-badge" :class="{online:isServerConnected(s.id)&&connectingServerId!==s.id,connecting:connectingServerId===s.id}">
                    <RefreshCw v-if="connectingServerId===s.id" :size="12" class="connection-spinner"/>
                    <span v-else class="status-dot" :class="{online:isServerConnected(s.id)}"></span>
                    {{connectingServerId===s.id?'连接中…':isServerConnected(s.id)?'已连接':'就绪'}}
                  </span>
                </td>
                <td class="host-name-cell">
                  <strong>{{s.name}}</strong>
                </td>
                <td>
                  <span class="spec-pill">{{s.group||'未分组'}}</span>
                </td>
                <td>
                  <span class="addr-cell">
                    <code>{{s.user}}@{{s.host}}:{{s.port||22}}</code>
                    <button class="addr-copy-btn" title="复制连接地址" @click.stop="copyServerAddress(s)"><Copy :size="13"/></button>
                  </span>
                </td>
                <td>
                  <span class="spec-pill">{{s.keyPath?'私钥':'密码'}}</span>
                </td>
                <td>
                  <div class="table-row-actions">
                    <button class="primary btn-connect" :class="{'is-connecting':connectingServerId===s.id}" :aria-busy="connectingServerId===s.id" :disabled="!!busy" @click.stop="openExistingOrConnect(s)">
                      <RefreshCw v-if="connectingServerId===s.id" :size="13" class="connection-spinner"/>
                      {{connectingServerId===s.id?'连接中…':isServerConnected(s.id)?'进入终端':'连接'}}
                    </button>
                    <button class="btn-outline" :disabled="!!busy" @click.stop="serverForm(s)">编辑</button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </div>

    <div v-else-if="hostSubTab==='templates'" class="hosts-subpage">
      <WorkflowList
        :workflows="db.templates"
        :servers="db.servers"
        :current-session="current"
        :active-runs-by-workflow="workflowRunStore.activeRunsByWorkflow.value"
        :busy="busy"
        @create="openWorkflowEditor()"
        @generate="openTemplateGenerator"
        @edit="w=>openWorkflowEditor(w,'edit')"
        @duplicate="duplicateWorkflow"
        @delete="w=>{form={id:w.id,name:w.name};modal='delete-template'}"
        @run="w=>openWorkflowEditor(w,'run')"
      />
    </div>

    <div v-else-if="hostSubTab==='downloads'" class="hosts-subpage">
      <div class="pane-head">
        <span><ArrowLeftRight :size="17"/> 传输与下载记录</span>
        <span class="pane-actions">
          <button v-if="hasFinishedTransfers" class="btn-outline" @click="clearFinishedTransfers">清空已完成</button>
        </span>
      </div>
      <div class="xfer-filter-bar" style="padding:8px 18px;">
        <button class="xfer-filter-chip" :class="{active:transferFilter==='all'}" @click="transferFilter='all'">全部 ({{uploadHistory.length+downloads.length}})</button>
        <button class="xfer-filter-chip" :class="{active:transferFilter==='upload'}" @click="transferFilter='upload'">上传 ({{uploadHistory.length}})</button>
        <button class="xfer-filter-chip" :class="{active:transferFilter==='download'}" @click="transferFilter='download'">下载 ({{downloads.length}})</button>
      </div>
      <div class="scroll list">
        <p v-if="!combinedTransfers.length" class="muted">还没有上传或下载记录。</p>
        <div v-for="item in combinedTransfers" :key="item.direction+'-'+item.id" class="xfer-card">
          <div class="xfer-head">
            <span class="xfer-dir-tag" :class="item.direction">{{item.direction==='upload'?'↑ 上传':'↓ 下载'}}</span>
            <b :title="item.name">{{item.name}}</b>
            <small class="xfer-status" :data-status="item.status">{{item.status==='running'?transferPercent(item)+'%':transferStatusLabels[item.status]}}</small>
          </div>
          <div class="xfer-paths">
            <template v-if="item.direction==='upload'">
              <div class="xfer-path-row"><span>本机</span><code :title="item.localPath">{{item.localPath||'—'}}</code></div>
              <div class="xfer-path-row"><span>远程</span><code :title="item.remotePath">{{item.remotePath||'—'}}</code></div>
            </template>
            <template v-else>
              <div class="xfer-path-row"><span>远程</span><code :title="item.remotePath">{{item.remotePath||'—'}}</code></div>
              <div class="xfer-path-row"><span>本机</span><code :title="item.localPath||item.path">{{item.localPath||item.path||'—'}}</code></div>
            </template>
          </div>
          <template v-if="item.status==='running'">
            <progress :value="item.size?transferPercent(item):null" max="100" aria-label="传输进度"></progress>
            <div class="xfer-progress-meta">
              <small>{{formatSize(item.bytes)}} / {{item.size?formatSize(item.size):'计算中'}}</small>
              <small v-if="item.serverName">{{item.serverName}}</small>
            </div>
          </template>
          <div v-else class="xfer-progress-meta">
            <small>{{formatSize(item.size||item.bytes)}}<template v-if="item.serverName"> · {{item.serverName}}</template></small>
          </div>
          <p v-if="item.error" class="danger xfer-err">{{item.error}}</p>
          <div class="xfer-actions" v-if="item.status==='running'||item.status==='completed'">
            <button v-if="item.status==='running'" class="btn-outline" @click="api.cancel(item.id)">取消{{item.direction==='upload'?'上传':'下载'}}</button>
            <button v-else-if="item.direction==='upload'&&item.remotePath&&current&&!current.closed" class="btn-outline" @click="revealRemoteParent(item.remotePath)"><Folder :size="14"/> 定位远程目录</button>
            <button v-else-if="item.direction==='download'" class="btn-outline" @click="perform('',()=>api.revealDownload(item.id))"><Folder :size="14"/> 在文件夹中显示</button>
          </div>
        </div>
      </div>
    </div>

    <div v-else-if="hostSubTab==='history'" class="hosts-subpage">
      <HistoryView
        :history="db.history"
        :templates="db.templates"
        :current-session="current"
        :job-uploads="jobUploads"
        :labels="labels"
        :node-catalog="NODE_CATALOG"
        :transfer-percent="transferPercent"
        :format-size="formatSize"
        @open-workflow="openWorkflowHistory"
        @retry-job="j=>show(j.steps,j.id)"
        @open-dir="dir=>go('files',dir)"
        @analyze-log="analyzeLog"
      />
    </div>
  </div>

  <!-- VIEW B: IDE 4-Zone Session Workspace -->
  <div v-else class="ide-workspace" :class="{'left-closed':!leftDockOpen,'right-closed':sidePanels.assistant.collapsed}">
    <div v-if="!current" class="welcome">
      <div class="orbit"><div class="orbit-core"><Terminal :size="50" :stroke-width="1.3"/></div><i></i><i></i></div>
      <div class="protocol"><i></i> SSH / SFTP</div>
      <h1>服务器连接工作台</h1>
      <p>从主机列表选择一台服务器开启多面板 IDE 工作台，<br>或使用 AI 助手与自动化工作流高效运维。</p>
      <div class="inline">
        <button class="btn-outline" @click="openHostsView('ssh')"><Server :size="16"/> 返回主机列表</button>
        <button class="primary" :disabled="!!busy" @click="serverForm()"><Plus :size="17"/> 添加服务器</button>
      </div>
    </div>

    <template v-else>
      <!-- Far Left 38px Tool Rail -->
      <aside class="tool-rail">
        <button class="rail-icon-btn" :class="{active:leftDockOpen&&leftDockTab==='files'}" title="远程文件 (SFTP)" aria-label="远程文件 (SFTP)" @click="toggleLeftDock('files')"><Folder :size="17"/></button>
        <button class="rail-icon-btn" :class="{active:leftDockOpen&&leftDockTab==='workflows'}" title="本机工作流" aria-label="本机工作流" @click="toggleLeftDock('workflows')"><Layers :size="17"/></button>
        <button class="rail-icon-btn" :class="{active:leftDockOpen&&leftDockTab==='servers'}" title="服务器列表（点击直接新建连接）" aria-label="服务器列表" @click="toggleLeftDock('servers')"><Server :size="17"/></button>
      </aside>

      <!-- Left Dock: SFTP Tree / Quick Workflows -->
      <aside v-show="leftDockOpen" id="left-dock-panel" class="left-dock">
        <template v-if="leftDockTab==='files'">
          <div class="pane-head compact">
            <span><Folder :size="15"/> SFTP 文件</span>
            <span v-if="!current.closed" class="pane-actions">
              <button title="上一级目录" :data-drop-dir="parentFolder" :class="{'file-drop-target':dropTarget==='parent'}" @dragover="fileDragOver($event,parentFolder,'parent')" @dragleave="fileDragLeave" @drop.stop.prevent="dropFiles($event,parentFolder)" @click="folder=parentFolder;refresh()"><ArrowUp :size="14"/></button>
              <button title="刷新目录" :aria-busy="refreshingFiles" @click="refresh({manual:true})"><RefreshCw :size="14" :class="{'refresh-icon-spinning':refreshSpinning}"/></button>
              <button title="新建目录" @click="fileAction('mkdir')"><Plus :size="14"/></button>
              <button :title="'上传到 '+uploadFolder" @click="fileAction('upload')"><Upload :size="14"/></button>
            </span>
          </div>
          <template v-if="!current.closed">
            <form class="dock-path-bar" @submit.prevent="refresh({manual:true})">
              <input v-model="folder" @input="changeFileRoot" aria-label="远程目录">
              <button class="btn-outline" style="height:26px;padding:0 8px;font-size:11.5px;">打开</button>
            </form>
            <div v-if="checkedFiles.size" class="dock-batch-bar">
              <span>已选 {{checkedFiles.size}} 项</span>
              <button class="danger" @click="confirmFileDeletion([...checkedFiles])">删除所选</button>
            </div>
            <div class="scroll dock-tree-list" :data-drop-dir="folder" :class="{'file-drop-target':dropTarget===folder}" @dragover="fileDragOver($event,folder)" @dragleave="fileDragLeave" @drop.prevent="dropFiles($event,folder)">
              <div class="dock-tree-inner">
                <div v-for="f in fileTree" :key="f.path" class="file-tree-row"
                  :data-drop-dir="f.dir?f.path:undefined"
                  :class="{chosen:checkedFiles.has(f.path)||selected===f.path||(!selected&&f.root),'file-drop-target':dropTarget===f.path}"
                  :style="{paddingInlineStart:(6+f.depth*12)+'px'}"
                  @contextmenu.prevent="openFileMenu($event,f)"
                  @dragover="f.dir&&fileDragOver($event,f.path)" @dragleave="f.dir&&fileDragLeave($event)"
                  @drop="f.dir&&($event.stopPropagation(),$event.preventDefault(),dropFiles($event,f.path))">
                  <input v-if="!f.root" class="file-tree-checkbox" type="checkbox" :checked="checkedFiles.has(f.path)" :aria-label="'选择 '+f.path" @change="toggleCheckedFile(f.path)">
                  <button class="file-name" :draggable="!f.root" @dragstart="startFileDrag($event,f)" @dragend="clearFileDrag"
                    :aria-expanded="f.dir?(f.root?treeRootOpen:expandedFolders.has(f.path)):undefined" @click="f.dir?toggleFolder(f):openFileEditor(f)">
                    <span class="tree-arrow" :class="{branch:f.dir,open:f.root?treeRootOpen:expandedFolders.has(f.path)}" aria-hidden="true"></span>
                    <component :is="f.dir?Folder:File" :size="15" :class="f.dir?'tree-folder':'tree-file'"/>
                    <span class="tree-name" :title="f.path">{{f.name}}</span>
                  </button>
                  <div v-if="!f.root" class="tree-actions">
                    <small v-if="!f.dir" :title="f.size+' B'">{{formatSize(f.size)}}</small>
                    <button v-if="!f.dir" title="下载" @click="fileAction('download',f)"><Download :size="13"/></button>
                  </div>
                </div>
              </div>
              <p v-if="treeRootOpen&&!files.length" class="muted" style="padding:12px;font-size:12px;">{{refreshingFiles?'正在读取目录…':'可将本地文件拖到这里上传。'}}</p>
            </div>
          </template>
          <p v-else class="empty">连接断开，重连后浏览远程文件。</p>
        </template>

        <template v-else-if="leftDockTab==='workflows'">
          <div class="pane-head compact">
            <span><Layers :size="15"/> 快捷工作流</span>
            <span class="pane-actions">
              <button title="AI 生成工作流" :disabled="!!busy||current.closed" @click="openTemplateGenerator"><Sparkles :size="14"/></button>
              <button title="新增工作流" :disabled="!!busy||current.closed" @click="openWorkflowEditor()"><Plus :size="14"/></button>
            </span>
          </div>
          <div class="scroll dock-wf-list">
            <p v-if="!visibleTemplates.length" class="muted" style="padding:12px;">当前服务器暂无工作流。<button class="btn-outline" style="margin-top:8px;" @click="openHostsView('templates')">前往管理</button></p>
            <div v-for="t in visibleTemplates" :key="t.id" class="dock-wf-row"
              :class="{
                'is-running':!!workflowRunStore.activeRunsByWorkflow.value[t.id],
                'is-waiting':!!workflowRunStore.activeRunsByWorkflow.value[t.id]?.pendingApproval
              }">
              <button class="dock-wf-main" :disabled="!!busy||current.closed"
                title="双击运行工作流 · 右键打开画布编辑"
                @dblclick="workflowRunStore.activeRunsByWorkflow.value[t.id]?openWorkflowRun(workflowRunStore.activeRunsByWorkflow.value[t.id]):useTemplate(t)"
                @contextmenu.prevent="openWorkflowEditor(t,'edit')">
                <ShieldCheck v-if="workflowRunStore.activeRunsByWorkflow.value[t.id]?.pendingApproval" :size="15" class="dock-wf-icon warn"/>
                <RefreshCw v-else-if="workflowRunStore.activeRunsByWorkflow.value[t.id]" :size="15" class="dock-wf-icon running connection-spinner"/>
                <Layers v-else :size="15" class="dock-wf-icon"/>
                <span class="dock-wf-info">
                  <b :title="t.name">{{t.name}}</b>
                  <small v-if="workflowRunStore.activeRunsByWorkflow.value[t.id]">
                    {{workflowRunStore.activeRunsByWorkflow.value[t.id].pendingApproval?'等待人工确认':(workflowRunStore.activeRunsByWorkflow.value[t.id].activeNodeTitle||'执行中')}}
                  </small>
                  <small v-else>{{(t.nodes||[]).length}} 个节点</small>
                </span>
              </button>
              <div class="dock-wf-actions">
                <template v-if="workflowRunStore.activeRunsByWorkflow.value[t.id]">
                  <button class="primary dock-wf-mini-btn" @click.stop="openWorkflowRun(workflowRunStore.activeRunsByWorkflow.value[t.id])">
                    {{workflowRunStore.activeRunsByWorkflow.value[t.id].pendingApproval?'确认':'查看'}}
                  </button>
                  <button class="dock-wf-icon-btn" title="停止执行" @click.stop="api.workflowStop(workflowRunStore.activeRunsByWorkflow.value[t.id].runId)"><Square :size="12" fill="currentColor"/></button>
                </template>
                <template v-else>
                  <button class="dock-wf-icon-btn" title="编排工作流" @click.stop="openWorkflowEditor(t,'edit')"><Settings :size="13"/></button>
                  <button class="dock-wf-run-btn" title="运行工作流" :disabled="!!busy||current.closed" @click.stop="useTemplate(t)"><Play :size="12" fill="currentColor"/></button>
                </template>
              </div>
            </div>
          </div>
          <div class="dock-server-hint">点击 ▶ 或双击运行 · 点击齿轮编排</div>
        </template>

        <template v-else>
          <div class="pane-head compact">
            <span><Server :size="15"/> 服务器列表</span>
            <span class="pane-actions">
              <button title="添加服务器" :disabled="!!busy" @click="serverForm()"><Plus :size="14"/></button>
              <button title="打开主机管理大表" @click="openHostsView('ssh')"><ArrowUpRight :size="14"/></button>
            </span>
          </div>
          <div class="dock-path-bar">
            <input v-model="search" placeholder="搜索服务器或分组…" aria-label="搜索服务器">
          </div>
          <div class="scroll dock-server-list">
            <p v-if="!filtered.length" class="muted" style="padding:14px 10px;">{{search?'没有匹配的服务器':'还没有服务器配置'}}</p>
            <div v-for="s in filtered" :key="s.id" class="dock-server-row" :class="{picked:current?.server.id===s.id,selected:selectedServerId===s.id}">
              <button class="dock-server-main" :disabled="!!busy"
                :title="'双击新增「'+s.name+'」连接标签 · 右键编辑'"
                @click="selectedServerId=s.id"
                @dblclick="connectNewSession(s)"
                @contextmenu.prevent="if(!busy){serverHover=null;serverForm(s)}"
                @mouseenter="showServerInfo($event,s)" @mouseleave="serverHover=null">
                <RefreshCw v-if="connectingServerId===s.id" :size="12" class="connection-spinner tree-connecting-icon"/>
                <span v-else class="status-dot" :class="{online:isServerConnected(s.id)}"></span>
                <span class="dock-server-info">
                  <b>{{s.name}}</b>
                  <small>{{s.group?s.group+' / ':''}}{{s.user}}@{{s.host}}</small>
                </span>
              </button>
              <button class="dock-server-edit" title="编辑服务器" :disabled="!!busy" @click.stop="serverForm(s)"><Settings :size="13"/></button>
            </div>
          </div>
          <div class="dock-server-hint">双击任意服务器新建连接标签 · 右键编辑</div>
        </template>
      </aside>
      <div v-if="leftDockOpen" id="resize-leftDock" class="panel-divider panel-divider-left-dock"
        role="separator" tabindex="0" aria-orientation="vertical" aria-label="调整左侧停靠栏宽度"
        aria-controls="left-dock-panel" :aria-valuemin="sidePanels.leftDock.min"
        :aria-valuemax="sidePanels.leftDock.max" :aria-valuenow="sidePanels.leftDock.width"
        @pointerdown="beginPanelResize($event,'leftDock')" @pointermove="movePanelResize"
        @pointerup="finishPanelResize" @pointercancel="finishPanelResize" @lostpointercapture="finishPanelResize"
        @keydown="resizePanelWithKey($event,'leftDock')"></div>

      <!-- Center Vertical Split: Multi-tab Editor + xterm Terminal -->
      <section class="ide-center">
        <!-- Top Tabbed Code Editor -->
        <section v-if="editor&&!terminalMaximized" class="ide-editor-pane" :style="{flexBasis:editorSplitRatio+'%'}" aria-label="远程文本编辑器" @keydown="editorShortcut">
          <div class="pane-tabbar">
            <div class="pane-tabs">
              <div v-for="tabFile in sessionEditorTabs" :key="tabFile.path" class="ed-tab" :class="{active:editor.path===tabFile.path}" @click="selectEditorTab(tabFile.path)">
                <span>{{tabFile.name}}<i v-if="tabFile.text!==tabFile.saved" class="dirty-dot" title="未保存"></i></span>
                <button class="ed-tab-close" title="关闭标签" @click.stop="closeEditorTab(tabFile.path)"><X :size="12"/></button>
              </div>
            </div>
            <div class="ed-tabbar-actions">
              <button class="ed-tool-btn" :disabled="editor.saving||!!busy" @click="showBackups">备份与恢复</button>
              <button class="ed-tool-btn" aria-label="重新读取文件" title="重新读取文件" :disabled="editor.saving" @click="reloadEditor"><RefreshCw :size="13"/></button>
              <button class="primary ed-save-btn" :disabled="editor.saving||editor.text===editor.saved" @click="saveEditor">{{editor.saving?'保存中…':'保存'}}</button>
              <button class="ed-tool-btn" aria-label="隐藏编辑器" title="隐藏编辑器" @click="terminalMaximized=true"><Minimize2 :size="13"/></button>
            </div>
          </div>
          <div class="editor-subbar">
            <code :title="editor.path">{{editor.path}}</code>
            <small>保存前自动备份<span v-if="editor.backup"> · 已创建备份</span></small>
          </div>
          <div class="code-canvas">
            <pre class="editor-gutter" aria-hidden="true">{{editorLineNumbers}}</pre>
            <textarea v-model="editor.text" :key="editor.path" aria-label="文件内容" spellcheck="false" wrap="off"></textarea>
          </div>
        </section>

        <div v-if="editor&&!terminalMaximized" class="split-resizer" title="拖动调整上下高度 · 双击全屏终端"
          @pointerdown="beginEditorSplitResize" @pointermove="moveEditorSplitResize"
          @pointerup="finishEditorSplitResize" @pointercancel="finishEditorSplitResize"
          @dblclick="terminalMaximized=true"></div>

        <!-- Bottom Terminal Pane -->
        <section class="ide-term-pane">
          <div class="pane-tabbar">
            <div class="pane-tabs">
              <div class="ed-tab active">
                <Terminal :size="13"/>
                <span>终端 · {{current.server.user}}@{{current.server.host}}</span>
                <span class="status-dot" :class="{online:!current.closed}"></span>
              </div>
            </div>
            <div class="ed-tabbar-actions">
              <button v-if="current.closed" class="primary ed-save-btn" @click="connect(current.server)">重新连接</button>
              <button class="ed-tool-btn" :disabled="!!busy" title="先选中终端输出，再发送给模型分析" @mousedown.prevent @click="analyzeTerminalSelection">分析选中输出</button>
              <button class="ed-tool-btn" title="搜索终端" @click="form={query:''};modal='search'"><Search :size="13"/> 搜索</button>
              <button v-if="editor" class="ed-tool-btn" :title="terminalMaximized?'恢复编辑器分屏':'最大化终端'" @click="terminalMaximized=!terminalMaximized">
                <component :is="terminalMaximized?Minimize2:Maximize2" :size="13"/> {{terminalMaximized?'显示编辑器':'全屏'}}
              </button>
            </div>
          </div>
          <div ref="terminalHost" class="terminal"></div>
          <div v-if="drafts[active]!==undefined&&!current.closed" class="command-draft">
            <label>待执行命令<input ref="commandInput" v-model="drafts[active]" spellcheck="false" @keydown.enter="runCommand" @keydown.esc.prevent="delete drafts[active]"></label>
            <small>回车在服务器登录目录执行，并将输出交给模型分析 · Esc 清除</small>
          </div>
        </section>
      </section>

      <div v-if="!sidePanels.assistant.collapsed" id="resize-assistant" class="panel-divider panel-divider-assistant"
        role="separator" tabindex="0" aria-orientation="vertical" aria-label="调整右侧停靠栏宽度"
        aria-controls="assistant-panel" :aria-valuemin="sidePanels.assistant.min"
        :aria-valuemax="sidePanels.assistant.max" :aria-valuenow="sidePanels.assistant.width"
        @pointerdown="beginPanelResize($event,'assistant')" @pointermove="movePanelResize"
        @pointerup="finishPanelResize" @pointercancel="finishPanelResize" @lostpointercapture="finishPanelResize"
        @keydown="resizePanelWithKey($event,'assistant')"></div>

      <!-- Right Dock: AI Assistant / Transfers / Workflows -->
      <aside v-show="!sidePanels.assistant.collapsed" id="assistant-panel" class="assistant">
        <div class="pane-head compact dock-head-tabs">
          <div class="dock-tabs">
            <button class="dock-tab" :class="{active:rightDockTab==='ai'}" @click="rightDockTab='ai'">AI 助手</button>
            <button class="dock-tab" :class="{active:rightDockTab==='transfers'}" @click="rightDockTab='transfers'">
              传输 <small v-if="activeTransferTotal" class="sub-badge">{{activeTransferTotal}}</small>
            </button>
            <button class="dock-tab" :class="{active:rightDockTab==='workflows'}" @click="rightDockTab='workflows'">
              工作流 <small v-if="runningWorkflowCount" class="sub-badge" :class="{'nav-badge-waiting':hasPendingWorkflowApproval}">{{runningWorkflowCount}}</small>
            </button>
          </div>
          <span class="pane-actions">
            <template v-if="rightDockTab==='ai'">
              <button :disabled="!!busy" title="新建对话" aria-label="新建对话" @click="newChat"><Plus :size="15"/></button>
              <button title="模型配置帮助" aria-label="模型配置帮助" @click="modal='model-help'">?</button>
              <button title="模型设置" @click="settings"><Settings :size="14"/></button>
            </template>
            <button title="收起右侧栏" aria-label="收起右侧栏" @click="sidePanels.assistant.collapsed=true;savePanelLayout()"><X :size="15"/></button>
          </span>
        </div>

        <!-- Tab 1: AI Copilot -->
        <template v-if="rightDockTab==='ai'">
          <div ref="chatBody" class="ai-body" @scroll="updateChatFollow" aria-live="polite">
            <template v-if="mode!=='task'&&messages.length">
              <div v-for="(message,i) in messages" :key="i" class="chat-message" :data-role="message.role">
                <div class="chat-avatar" aria-hidden="true">
                  <component :is="message.role==='user'?UserRound:Sparkles" :size="14"/>
                </div>
                <div class="chat-content">
                  <small>{{message.role==='user'?'你':'AI 助手'}}</small>
                  <div v-if="message.completion" class="task-completion" :class="{success:message.completion.completed}" role="status">
                    <ShieldCheck v-if="message.completion.completed" :size="18"/>
                    <div><strong>{{message.completion.title}}</strong><small>共 {{message.completion.steps}} 步 · 耗时 {{Math.round(message.completion.duration/1000)}} 秒{{message.completion.completed?' · 已验证':''}}</small></div>
                  </div>
                  <p>{{message.content}}</p>
                  <div v-if="message.transfer" class="command-approval">
                    <small>服务器 · {{message.transfer.server}}</small>
                    <code v-if="message.transfer.source">{{message.transfer.source}}</code>
                    <code>{{message.transfer.path}}</code>
                    <small>{{({pending:'等待确认',running:'传输中',completed:'传输完成',canceled:'已取消',failed:'传输失败'})[message.transfer.status]}}</small>
                    <small v-if="message.transfer.error" class="danger">{{message.transfer.error}}</small>
                    <div v-if="message.transfer.status==='pending'" class="command-actions">
                      <button :disabled="!!busy" class="command-execute" @click="confirmChatTransfer(message,true)">确认{{message.transfer.action==='upload'?'上传':'下载'}}</button>
                      <button class="command-fill" @click="confirmChatTransfer(message,false)">取消</button>
                    </div>
                  </div>
                  <div v-if="message.status" class="execution-status" :data-status="message.status">
                    <span>{{commandStatus[message.status]}} · {{(message.duration/1000).toFixed(1)}} 秒<span v-if="message.exitCode!=null"> · 退出码 {{message.exitCode}}</span></span>
                  </div>
                  <code v-if="message.executedCommand">{{message.executedCommand}}</code>
                  <div v-if="message.status==='waiting'&&message.approval" class="command-approval">
                    <small>{{message.approval.reason}}</small>
                    <div class="command-actions">
                      <button class="command-execute" :disabled="message.approving" @click="approveCommand(message,true)"><Play :size="13"/>确认执行</button>
                      <button class="command-fill" :disabled="message.approving" @click="approveCommand(message,false)">取消</button>
                    </div>
                  </div>
                  <button v-if="message.failure" class="troubleshoot" :disabled="!!busy||!current||current.closed" @click="troubleshoot(message)"><Search :size="13"/>继续排查</button>
                  <pre v-if="message.output">{{message.output}}</pre>
                  <template v-if="message.command">
                    <code>{{message.command}}</code>
                    <div class="command-actions">
                      <button class="command-fill" :disabled="!!busy||!current||current.closed" title="填入终端，编辑后按回车执行" @click="fillCommand(message.command,active,message.question)"><Terminal :size="13"/>填入终端</button>
                      <button class="command-execute" :disabled="!!busy||!current||current.closed" title="立即执行此命令并分析结果" @click="executeAssistantCommand(message.command,active,message.question,true)"><Play :size="13"/>确认执行</button>
                    </div>
                  </template>
                </div>
              </div>
            </template>
            <template v-else>
              <div class="ai-icon"><Sparkles :size="22"/></div>
              <h2>告诉我你要做什么</h2>
              <p>{{mode==='chat'?(approvalMode==='full'?'询问服务器操作。生成命令后自动执行，删除操作需确认。':'询问服务器操作。生成的命令会填入终端，等你回车。'):'把操作写成一句话。助手生成步骤，你确认后再执行。'}}</p>
              <template v-if="mode==='task'">
                <p v-if="!visibleTemplates.length" class="muted">当前没有可用的工作流。<button @click="openHostsView('templates')">前往工作流</button></p>
                <template v-else>
                  <h3>已保存的工作流</h3>
                  <button v-for="t in visibleTemplates" :key="t.id" class="example" @click="useTemplate(t)">
                    <Layers :size="15"/> <span class="assistant-template-name">{{t.name}}</span> <ChevronRight :size="14"/>
                  </button>
                </template>
                <p v-if="question" class="question">{{question}}</p>
              </template>
            </template>
            <div v-if="pendingReplies[active]" class="chat-message" data-role="assistant" role="status">
              <div class="chat-avatar" aria-hidden="true"><Sparkles :size="14"/></div>
              <div class="chat-content"><small>AI 助手</small><div class="assistant-thinking"><span class="thinking-dots" aria-hidden="true"><span></span><span></span><span></span></span><span>正在思考</span></div></div>
            </div>
          </div>
          <div class="composer" @dragover.prevent @drop.prevent="local=api.dropPath($event.dataTransfer.files[0])||local">
            <div v-if="mode==='task'&&local" class="attachment"><Paperclip :size="13"/>{{basename(local)}}<button @click="local=''"><X :size="13"/></button></div>
            <div v-if="mode==='task'&&selected" class="attachment"><File :size="13"/>{{selected}}</div>
            <textarea ref="promptInput" v-model="prompt" :placeholder="mode==='chat'?'例如，怎么查看磁盘占用？':'例如，把这个文件放到 /opt/apps 并解压'" @keydown.enter="handlePromptEnter"></textarea>
            <div class="compose-actions">
              <label class="composer-permission" :class="{'full-access':approvalMode==='full'}" :title="approvalMode==='request'?'每条命令执行前请求批准':'生成命令后自动执行，删除操作仍需批准'">
                <ShieldCheck :size="14"/>
                <select v-model="approvalMode" :disabled="!!busy" aria-label="执行权限"><option value="request">请求批准</option><option value="full">完全访问</option></select>
              </label>
              <select v-if="db.model.model" class="composer-model" aria-label="当前模型" :value="db.model.model" :disabled="!!busy" @change="selectModel($event.target.value)">
                <option v-for="name in [...new Set([db.model.model,...(db.model.options||[])])]" :key="name" :value="name">{{name}}</option>
              </select>
              <button v-else type="button" class="composer-model" @click="settings">配置模型</button>
              <button v-if="mode==='task'" title="选择本地文件" @click="perform('',async()=>{local=await api.pick()||local})"><Paperclip :size="16"/></button>
              <button v-if="canStopAssistant" class="compose-stop" title="停止执行" aria-label="停止执行" @click="stopAssistant"><Square :size="12" fill="currentColor"/></button>
              <button v-else class="primary" :disabled="!!busy||!prompt.trim()" @click="send"><ArrowUp :size="13"/> {{mode==='chat'?'发送':'生成步骤'}}</button>
            </div>
          </div>
        </template>

        <!-- Tab 2: Transfers & Downloads -->
        <template v-else-if="rightDockTab==='transfers'">
          <div class="dock-xfer-summary">
            <span>↑ 上传中 {{activeUploadCount}}</span>
            <span>↓ 下载中 {{downloadCount}}</span>
            <button v-if="hasFinishedTransfers" class="dock-wf-mini-btn" style="margin-left:auto;border-color:var(--line);" @click="clearFinishedTransfers">清空已完成</button>
          </div>
          <div class="xfer-filter-bar">
            <button class="xfer-filter-chip" :class="{active:transferFilter==='all'}" @click="transferFilter='all'">全部 ({{uploadHistory.length+downloads.length}})</button>
            <button class="xfer-filter-chip" :class="{active:transferFilter==='upload'}" @click="transferFilter='upload'">上传 ({{uploadHistory.length}})</button>
            <button class="xfer-filter-chip" :class="{active:transferFilter==='download'}" @click="transferFilter='download'">下载 ({{downloads.length}})</button>
          </div>
          <div class="scroll dock-xfer-list">
            <div v-for="item in combinedTransfers" :key="item.direction+'-'+item.id" class="xfer-card">
              <div class="xfer-head">
                <span class="xfer-dir-tag" :class="item.direction">{{item.direction==='upload'?'↑ 上传':'↓ 下载'}}</span>
                <b :title="item.name">{{item.name}}</b>
                <small class="xfer-status" :data-status="item.status">{{item.status==='running'?transferPercent(item)+'%':transferStatusLabels[item.status]}}</small>
              </div>
              <div class="xfer-paths">
                <template v-if="item.direction==='upload'">
                  <div class="xfer-path-row"><span>本机</span><code :title="item.localPath">{{item.localPath||'—'}}</code></div>
                  <div class="xfer-path-row"><span>远程</span><code :title="item.remotePath">{{item.remotePath||'—'}}</code></div>
                </template>
                <template v-else>
                  <div class="xfer-path-row"><span>远程</span><code :title="item.remotePath">{{item.remotePath||'—'}}</code></div>
                  <div class="xfer-path-row"><span>本机</span><code :title="item.localPath||item.path">{{item.localPath||item.path||'—'}}</code></div>
                </template>
              </div>
              <template v-if="item.status==='running'">
                <progress :value="item.size?transferPercent(item):null" max="100" aria-label="传输进度"></progress>
                <div class="xfer-progress-meta">
                  <small>{{formatSize(item.bytes)}} / {{item.size?formatSize(item.size):'计算中'}}</small>
                  <small v-if="item.serverName">{{item.serverName}}</small>
                </div>
              </template>
              <div v-else class="xfer-progress-meta">
                <small>{{formatSize(item.size||item.bytes)}}<template v-if="item.serverName"> · {{item.serverName}}</template></small>
              </div>
              <p v-if="item.error" class="danger xfer-err">{{item.error}}</p>
              <div class="xfer-actions" v-if="item.status==='running'||item.status==='completed'">
                <button v-if="item.status==='running'" class="btn-outline" @click="api.cancel(item.id)">取消{{item.direction==='upload'?'上传':'下载'}}</button>
                <button v-else-if="item.direction==='upload'&&item.remotePath&&current&&!current.closed" class="btn-outline" @click="revealRemoteParent(item.remotePath)"><Folder :size="13"/> 定位远程目录</button>
                <button v-else-if="item.direction==='download'" class="btn-outline" @click="perform('',()=>api.revealDownload(item.id))"><Folder :size="13"/> 在文件夹中显示</button>
              </div>
            </div>
            <div v-if="!combinedTransfers.length" class="dock-empty">
              <ArrowLeftRight :size="28" :stroke-width="1.4"/>
              <p>暂无传输任务</p>
            </div>
          </div>
        </template>

        <!-- Tab 3: Workflows -->
        <template v-else>
          <div class="scroll dock-wf-list">
            <div v-for="run in workflowRunStore.runningRuns.value" :key="run.runId" class="dock-wf-row is-running" :class="{'is-waiting':!!run.pendingApproval}">
              <button class="dock-wf-main" @click="openWorkflowRun(run)">
                <ShieldCheck v-if="run.pendingApproval" :size="15" class="dock-wf-icon warn"/>
                <RefreshCw v-else :size="15" class="dock-wf-icon running connection-spinner"/>
                <span class="dock-wf-info">
                  <b :title="run.workflowName">{{run.workflowName}}</b>
                  <small>{{run.pendingApproval?'等待人工确认':(run.activeNodeTitle||'执行中')}}</small>
                </span>
              </button>
              <div class="dock-wf-actions">
                <button class="primary dock-wf-mini-btn" @click.stop="openWorkflowRun(run)">{{run.pendingApproval?'确认':'查看'}}</button>
                <button class="dock-wf-icon-btn" title="停止执行" @click.stop="api.workflowStop(run.runId)"><Square :size="12" fill="currentColor"/></button>
              </div>
            </div>
            <div v-for="t in visibleTemplates" :key="t.id" class="dock-wf-row">
              <button class="dock-wf-main" :disabled="!!busy||current.closed" @dblclick="useTemplate(t)" @contextmenu.prevent="openWorkflowEditor(t,'edit')">
                <Layers :size="15" class="dock-wf-icon"/>
                <span class="dock-wf-info">
                  <b :title="t.name">{{t.name}}</b>
                  <small>{{(t.nodes||[]).length}} 个节点</small>
                </span>
              </button>
              <div class="dock-wf-actions">
                <button class="dock-wf-icon-btn" title="编排工作流" @click.stop="openWorkflowEditor(t,'edit')"><Settings :size="13"/></button>
                <button class="dock-wf-run-btn" title="运行工作流" :disabled="!!busy||current.closed" @click.stop="useTemplate(t)"><Play :size="12" fill="currentColor"/></button>
              </div>
            </div>
            <div v-if="!visibleTemplates.length&&!workflowRunStore.runningRuns.value.length" class="dock-empty">
              <Layers :size="28" :stroke-width="1.4"/>
              <p>当前服务器暂无工作流</p>
              <button class="primary" @click="openWorkflowEditor()"><Plus :size="14"/> 新增工作流</button>
            </div>
          </div>
          <div class="dock-server-hint">点击 ▶ 或双击运行 · 点击齿轮编排</div>
        </template>
      </aside>

      <!-- Far Right 38px Tool Rail -->
      <aside class="tool-rail right">
        <button id="expand-assistant" class="rail-icon-btn" :class="{active:!sidePanels.assistant.collapsed&&rightDockTab==='ai'}" title="AI 操作助手" aria-label="AI 操作助手" @click="toggleRightDock('ai')"><Sparkles :size="17"/></button>
        <button class="rail-icon-btn" :class="{active:!sidePanels.assistant.collapsed&&rightDockTab==='transfers'}" title="传输管理" aria-label="传输管理" @click="toggleRightDock('transfers')">
          <ArrowLeftRight :size="17"/>
          <small v-if="activeTransferTotal" class="pin-badge">{{activeTransferTotal}}</small>
        </button>
        <button class="rail-icon-btn" :class="{active:!sidePanels.assistant.collapsed&&rightDockTab==='workflows'}" title="工作流面板" aria-label="工作流面板" @click="toggleRightDock('workflows')">
          <Layers :size="17"/>
          <small v-if="runningWorkflowCount" class="pin-badge" :class="{'nav-badge-waiting':hasPendingWorkflowApproval}">{{runningWorkflowCount}}</small>
        </button>
      </aside>
    </template>
  </div>

  <!-- 26px Statusbar -->
  <footer>
    <span><i :class="{connected:current&&!current.closed}"></i> {{tabs.length}} 个终端会话</span>
    <span v-if="busy||refreshingFiles">{{busy||'正在读取目录'}}</span>
    <span v-for="t in visibleFooterTransfers" :key="t.id" class="footer-transfer">
      <span>上传</span>
      <progress :value="t.size?transferPercent(t):null" max="100" aria-label="上传进度"></progress>
      <strong>{{t.size?transferPercent(t)+'%':'准备中'}}</strong>
      <button @click="api.cancel(t.id)">取消</button>
    </span>
    <span v-for="run in workflowRunStore.runningRuns.value" :key="run.runId" class="footer-transfer footer-workflow" :class="{'is-waiting':!!run.pendingApproval}" role="status">
      <ShieldCheck v-if="run.pendingApproval" :size="13"/>
      <RefreshCw v-else :size="13" class="connection-spinner"/>
      <span class="footer-workflow-name" :title="run.workflowName">{{run.workflowName}}</span>
      <span class="footer-workflow-step">{{run.pendingApproval?'等待人工确认':(run.activeNodeTitle||'执行中')}}</span>
      <template v-if="!run.pendingApproval&&run.activeProgress&&!run.activeProgress.indeterminate">
        <progress :value="run.activeProgress.percent" max="100" aria-label="工作流进度"></progress>
        <strong>{{run.activeProgress.percent}}%</strong>
      </template>
      <button @click="openWorkflowRun(run)">{{run.pendingApproval?'去确认':'查看'}}</button>
      <button @click="api.workflowStop(run.runId)">停止</button>
    </span>
    <span v-if="workflowEditor&&workflowEditorMinimized&&!workflowRunStore.isRunActive(workflowEditor.runId)" class="footer-transfer footer-workflow-draft" role="status" @click="restoreWorkflowEditor">
      <Layers :size="13"/>
      <span class="footer-workflow-name" :title="workflowEditorMeta.name">{{workflowEditorMeta.name||'未命名工作流'}}</span>
      <span class="footer-draft-tag">{{workflowEditorMeta.dirty?'草稿':'已最小化'}}</span>
      <button type="button" @click.stop="restoreWorkflowEditor"><Maximize2 :size="11"/> 展开</button>
      <button type="button" title="关闭画布" @click.stop="closeMinimizedWorkflowEditor"><X :size="12"/></button>
    </span>
    <span v-if="deletionProgress" class="footer-transfer footer-deletion" role="status" :title="deletionProgress.path">
      <span>{{deletionProgress.status==='running'?'正在删除':deletionProgress.status==='failed'?'删除有失败项':'删除完成'}}</span>
      <progress v-if="deletionProgress.status==='running'" aria-label="删除进度"></progress>
      <strong>{{deletionProgress.finished}} / {{deletionProgress.total}}</strong>
      <span>已删除 {{deletionProgress.count}} 项</span>
    </span>
    <span class="version">yShell</span>
  </footer>

  <!-- Context Menus & Tooltips -->
  <div v-if="serverHover" class="server-info-tooltip" role="tooltip" :style="{left:serverHover.x+'px',top:serverHover.y+'px'}">
    <strong>{{serverHover.server.name}}</strong>
    <span>{{serverHover.server.user}}@{{serverHover.server.host}}:{{serverHover.server.port||22}}</span>
    <span v-if="serverHover.server.group">分组 · {{serverHover.server.group}}</span>
    <small>双击连接 · 右键编辑</small>
  </div>
  <div v-if="fileMenu" class="file-menu-backdrop" @click.self="fileMenu=null" @contextmenu.prevent.self="fileMenu=null">
    <div class="file-menu" :style="{left:fileMenu.x+'px',top:fileMenu.y+'px'}" aria-label="文件操作">
      <button v-if="!fileMenu.item.dir" @click="useFileMenu('open')">打开编辑</button>
      <button @click="useFileMenu('refresh')">刷新</button>
      <template v-if="fileMenu.item.dir">
        <button @click="useFileMenu('create')">新建文件</button>
        <button @click="useFileMenu('mkdir')">新建文件夹</button>
      </template>
      <template v-if="!fileMenu.item.root">
        <button @click="useFileMenu('rename')">重命名</button>
        <button @click="useFileMenu('move')">移动</button>
      </template>
      <button v-if="!fileMenu.item.dir" @click="useFileMenu('download')">下载</button>
      <button @click="useFileMenu('copyName')">复制文件名</button>
      <button @click="useFileMenu('copyPath')">复制绝对路径</button>
      <button v-if="!fileMenu.item.root" class="danger" @click="useFileMenu('delete')">删除</button>
    </div>
  </div>
  <div v-if="modal" class="overlay">
    <section class="dialog">
      <div class="pane-head"><b>{{({server:form.id?'编辑服务器':'添加服务器',settings:'模型与设置',connect:'确认连接服务器','model-help':'如何配置 AI 模型',analyze:'分析日志片段',preview:'执行预览',template:'任务模板','generate-template':'AI 生成工作流',params:'填写运行参数',file:'远程文件操作','file-backups':'文件备份与恢复','file-delete':'确认删除','file-drop':form.uploading?'确认上传':'确认移动',search:'搜索终端输出','delete-template':'删除工作流'})[modal]}}</b><button title="关闭" :disabled="connectingServer" @click="modal=''"><X :size="19"/></button></div>
      <div class="dialog-body">
        <form v-if="modal==='connect'" @submit.prevent="confirmServerConnection">
          <p>连接到 <strong>{{form.target.name}}</strong>？</p>
          <code>{{form.target.user}}@{{form.target.host}} · 端口 {{form.target.port}}</code>
          <div class="dialog-actions">
            <button type="button" :disabled="connectingServer" @click="modal=''">取消</button>
            <button class="primary" :disabled="connectingServer">
              <RefreshCw v-if="connectingServer" class="connection-spinner" :size="15" aria-hidden="true"/>
              {{connectingServer?'连接中…':'连接'}}
            </button>
          </div>
        </form>
        <form v-if="modal==='server'" @input="connectionTest=null" @submit.prevent="perform('保存服务器',async()=>{await api.serverSave(serverPayload());modal='';await sync()})">
          <label v-for="[key,title] in [['name','连接名称'],['host','主机地址'],['port','端口'],['user','用户名'],['group','分组']] " :key="key">{{title}}<input v-model="form[key]" :required="key!=='group'"></label>
          <label>私钥文件（可选）<div class="inline"><input v-model="form.keyPath" placeholder="留空则使用密码登录"><button type="button" @click="perform('',async()=>{form.keyPath=await api.pick()||form.keyPath;connectionTest=null})">选择</button></div></label>
          <label>{{form.keyPath?'私钥口令':'SSH 密码'}}<div class="inline">
            <input v-model="form.password" @input="form.passwordError=''" :type="showServerPassword?'text':'password'" autocomplete="off" spellcheck="false" :placeholder="form.passwordError?'留空保留已保存的凭据':(form.keyPath?'私钥无口令可留空':'')">
            <button type="button" @click="showServerPassword=!showServerPassword">{{showServerPassword?'隐藏':'显示'}}</button>
          </div></label>
          <p v-if="form.passwordError" class="danger" role="alert">{{form.passwordError}}</p>
          <div v-if="connectionTest" class="connection-status" :data-status="connectionTest.status" :role="connectionTest.status==='error'?'alert':'status'">{{connectionTest.message}}</div>
          <div class="dialog-actions"><button v-if="form.id" type="button" class="danger" @click="perform('',async()=>{if(confirm('删除该服务器配置？')){await api.serverDelete(form.id);modal='';await sync()}})">删除配置</button><button type="button" :disabled="!!busy||connectionTest?.status==='pending'" @click="testConnection">
            <RefreshCw v-if="connectionTest?.status==='pending'" class="connection-spinner" :size="15" aria-hidden="true"/>
            {{connectionTest?.status==='pending'?'测试中':'测试连接'}}
          </button><button class="primary" :disabled="connectionTest?.status==='pending'">保存服务器</button></div>
        </form>
        <div v-if="modal==='model-help'" class="model-help">
          <ol>
            <li>在服务商的 API 控制台创建 API Key。</li>
            <li>打开「模型与设置」，填入服务商的 Base URL 和 API Key。</li>
            <li>点「获取模型」并选择一个支持对话的模型。如果获取不到列表，可以手动填写服务商提供的模型 ID。</li>
            <li>点「测试连接」，成功后点「保存设置」，再回到助手发送消息。</li>
          </ol>
          <h3>常用服务配置</h3>
          <div v-for="example in modelExamples" :key="example.name" class="step">
            <b>{{example.name}}</b>
            <small>Base URL</small><code>{{example.base}}</code>
            <small>创建 API Key 的页面</small><code>{{example.keyPage}}</code>
          </div>
          <p class="muted">也可以使用其他 OpenAI 兼容服务。Base URL 填服务商给的接口根地址，应用会自动添加 /models 或 /chat/completions。</p>
          <div class="dialog-actions"><button class="primary" @click="settings">打开模型设置</button></div>
        </div>
        <form v-if="modal==='settings'" @input="connectionTest=null" @submit.prevent="perform('保存模型设置',async()=>{await api.modelSave({...form,options:modelOptions});await sync();modal=''})">
          <div class="model-profile-toolbar">
            <label>模型配置<select :value="form.id||''" :disabled="!!busy" @change="editModelProfile($event.target.value)">
              <option value="" disabled>{{db.modelProfiles?.length?'新增配置':'暂无已保存配置'}}</option>
              <option v-for="profile in db.modelProfiles" :key="profile.id" :value="profile.id">{{profile.name}}{{db.model.id===profile.id?'（使用中）':''}}</option>
            </select></label>
            <button v-if="form.id&&form.id!==db.model.id" type="button" :disabled="!!busy" @click="selectModelProfile(form.id)">使用此配置</button>
            <button type="button" class="primary" :disabled="!!busy" @click="newModelProfile"><Plus :size="17"/>新增</button>
          </div>
          <label>配置名称<input v-model.trim="form.name" placeholder="例如 DeepSeek、公司模型、本地模型" required></label>
          <p class="muted">模型通过你填写的 OpenAI 兼容地址接收指令和必要的文件名、目录信息。</p>
          <label>API Base URL<input v-model.trim="form.base" @input="changeModelBase" placeholder="https://example.com/v1"></label><label>模型<div class="inline"><select v-if="modelOptions.length" v-model="form.model"><option v-for="name in modelOptions" :key="name" :value="name">{{name}}</option></select><input v-else v-model="form.model" placeholder="选择或手动填写模型 ID"><button type="button" :disabled="!!busy" @click="loadModels">获取模型</button></div></label><label>API Key<div class="inline">
            <input v-model="form.key" @input="modelOptions=[];form.savedKeyLoaded=false;form.keyError=''" :type="showModelKey?'text':'password'" autocomplete="off" spellcheck="false" placeholder="本地模型可留空">
            <button type="button" @click="showModelKey=!showModelKey">{{showModelKey?'隐藏':'显示'}}</button>
          </div></label>
          <p class="muted">模型 ID 可按服务商文档手动填写，获取列表不是必需步骤。</p>
          <p v-if="form.keyError" class="danger" role="alert">{{form.keyError}}</p>
          <div v-if="connectionTest" class="connection-status" :data-status="connectionTest.status" :role="connectionTest.status==='error'?'alert':'status'">
            {{connectionTest.message}}
          </div>
          <div class="dialog-actions">
            <button type="button" :disabled="!!busy||connectionTest?.status==='pending'" @click="testConnection">
              <RefreshCw v-if="connectionTest?.status==='pending'" class="connection-spinner" :size="15" aria-hidden="true"/>
              {{connectionTest?.status==='pending'?'测试中':'测试连接'}}
            </button>
            <button class="primary" :disabled="!!busy||connectionTest?.status==='pending'">保存设置</button>
          </div>
        </form>
        <template v-if="modal==='analyze'">
          <p class="muted">确认后会把下面这段日志发送给你配置的模型服务。</p><pre>{{form.excerpt}}</pre><pre v-if="form.result">{{form.result}}</pre><div class="dialog-actions"><button class="primary" :disabled="!!busy" @click="perform('正在分析日志',async()=>{form.result=await api.analyze(form.excerpt)})">发送并分析</button></div>
        </template>
        <template v-if="modal==='preview'">
          <p class="muted">目标服务器 {{current?.server.name||'尚未连接'}} {{current?.server.host}}</p>
          <div v-for="(a,i) in preview" :key="i" class="step"><b>{{i+1}}. {{labels[a.op]}}</b><pre v-if="a.op==='command'">{{a.command}}</pre><code v-else>{{a.source}}</code><code v-if="a.dest">→ {{a.dest}}</code><small v-if="a.op==='tail'">{{a.lines}} 行</small></div>
          <div class="dialog-actions"><button @click="savePreview">保存为工作流</button><button class="primary" :disabled="!current||current.closed||!!busy" @click="perform('正在执行任务',run)">{{retry?'确认重试':'确认执行'}}</button></div>
        </template>
        <form v-if="modal==='generate-template'" @submit.prevent="generateTemplate">
          <label>你想编排什么自动化工作流？
            <textarea v-model="form.description" rows="4" required maxlength="2000" placeholder="例如：每次选本地压缩包上传到 /opt/app 并解压，然后重启服务并检查日志，若报错就让 AI 分析原因并发送通知"></textarea>
          </label>
          <p class="muted">AI 会生成带节点和分支连线的完整工作流，生成后可在画布自由编辑调整。</p>
          <p v-if="form.question" role="status">{{form.question}}</p>
          <div class="dialog-actions">
            <button v-if="!db.model.model" type="button" @click="settings">配置模型</button>
            <button class="primary" :disabled="!!busy||!form.description.trim()">
              <RefreshCw v-if="busy==='正在生成工作流'" class="connection-spinner" :size="15" aria-hidden="true"/>
              {{busy==='正在生成工作流'?'生成中…':'生成工作流'}}
            </button>
          </div>
        </form>
        <form v-if="modal==='template'" @submit.prevent="perform('',async()=>{if(!form.steps.length)throw Error('请添加操作步骤');await api.templateSave({...form,steps:form.steps.map(cleanTemplateStep)});modal='';await sync();go('templates')})">
          <label>模板名称<input v-model="form.name" required></label>
          <label>适用服务器<select v-model="form.serverId">
            <option value="">通用 · 任意已连接服务器</option>
            <option v-if="form.serverId&&!db.servers.some(server=>server.id===form.serverId)" :value="form.serverId" disabled>绑定的服务器已删除</option>
            <option v-for="server in db.servers" :key="server.id" :value="server.id">{{server.name}} · {{server.user}}@{{server.host}}</option>
          </select></label>
          <p class="muted">用双花括号包住参数名，例如 <code v-pre>{{目标目录}}</code>。用 <code v-pre>{{本地文件:文件名}}</code> 引用所选文件的文件名。</p>
          <div v-for="(a,i) in form.steps" :key="i" class="step">
            <div class="inline"><select v-model="a.op" @change="changeStepType(a)"><option v-for="(label,key) in labels" :key="key" :value="key">{{label}}</option></select><button type="button" @click="form.steps.splice(i,1)">移除</button></div>
            <label v-if="a.op==='command'">Shell 命令
              <textarea v-model="a.command" rows="4" spellcheck="false" required></textarea>
              <small>在当前 SSH 终端执行，输出也会记录到运行历史。</small>
            </label>
            <template v-else>
            <label>源文件
              <div class="inline">
                <input v-model="a.source" required>
                <button v-if="a.op==='upload'" type="button" @click="perform('',async()=>{const file=await api.pick();if(file)a.source=file})">选择本地文件</button>
              </div>
            </label>
            <p v-if="a.op==='upload'" class="muted">直接选文件可固定来源。保留 <code v-pre>{{本地文件}}</code> 可在每次运行时选文件。目标路径以 / 结尾时，按原文件名上传到该目录。也可填写包含文件名的完整路径。</p><label v-if="a.op!=='tail'">目标路径<input v-model="a.dest" required></label><label v-else>日志行数<input v-model.number="a.lines" type="number" min="1" max="1000" required></label>
            </template>
          </div><div class="dialog-actions"><button type="button" @click="form.steps.push({op:'move',source:'',dest:''})">添加步骤</button><button class="primary">保存模板</button></div>
        </form>
        <form v-if="modal==='params'" @submit.prevent="perform('',fillTemplate)">
          <p>{{form.t.name}}</p><label v-for="key in form.keys" :key="key">{{key}}<div class="inline"><input v-model="form.values[key]" required><button v-if="form.t.steps.some(a=>a.op==='upload'&&a.source.includes('{{'+key+'}}'))" type="button" @click="perform('',async()=>{form.values[key]=await api.pick()||form.values[key]})">选文件</button></div></label><div class="dialog-actions"><button class="primary">预览任务</button></div>
        </form>
        <div v-if="modal==='file-backups'">
          <p>选择要恢复的备份。恢复前也会备份当前远程内容。</p>
          <p v-if="!form.backups.length" class="muted">暂无备份，首次保存文件时会自动创建。</p>
          <div v-for="backup in form.backups" :key="backup.path" class="backup-row"><code>{{backup.name}}</code><button :disabled="!!busy" @click="restoreBackup(backup)">恢复</button></div>
        </div>
        <form v-if="modal==='file-drop'" @submit.prevent="confirmFileDrop">
          <p>目标服务器 <strong>{{form.server}}</strong></p>
          <p>目标目录 <code>{{form.directory}}</code></p>
          <ul><li v-for="(source,index) in form.sources" :key="index"><code>{{form.uploading?basename(source):source}}</code></li></ul>
          <div class="dialog-actions">
            <button type="button" @click="modal=''">取消</button>
            <button class="primary">{{form.uploading?'确认上传':'确认移动'}}</button>
          </div>
        </form>
        <form v-if="modal==='file-delete'" @submit.prevent="deleteConfirmedFiles">
          <p>删除 <strong>{{form.server}}</strong> 上的 {{form.paths.length}} 项？选中的文件夹及其所有内容都会被删除，此操作无法撤销。</p>
          <ul class="file-delete-paths"><li v-for="path in form.paths" :key="path"><code>{{path}}</code></li></ul>
          <div class="dialog-actions"><button type="button" @click="modal=''">取消</button><button class="danger">确认删除</button></div>
        </form>
        <form v-if="modal==='file'" @submit.prevent="perform('',saveFile)">
          <label>{{form.action==='mkdir'?'目录名称':form.action==='create'?'文件名称':form.action==='move'?'目标绝对路径':'新名称'}}<input v-model="form.name" required></label><div class="dialog-actions"><button class="primary">保存</button></div>
        </form>
        <form v-if="modal==='search'" @submit.prevent="views.get(active)?.finder.findNext(form.query)"><label>搜索文本<input v-model="form.query" required></label><div class="dialog-actions"><button class="primary">查找下一个</button></div></form>
        <div v-if="modal==='delete-template'"><p>确认删除「{{form.name}}」？</p><div class="dialog-actions"><button class="danger" @click="perform('',async()=>{await api.templateDelete(form.id);modal='';await sync()})">确认删除</button></div></div>
      </div>
    </section>
  </div>
  <WorkflowEditor
    v-if="workflowEditor"
    v-show="!workflowEditorMinimized"
    :key="workflowEditor.key"
    :initial-workflow="workflowEditor.workflow"
    :initial-mode="workflowEditor.mode"
    :initial-run-record="workflowEditor.initialRunRecord"
    :active-run="workflowEditor.runId?workflowRunStore.getRun(workflowEditor.runId):null"
    :minimized="workflowEditorMinimized"
    :servers="db.servers"
    :current-session="current"
    :model-options="[...new Set([db.model.model, ...(db.model.options || [])].filter(Boolean))]"
    :current-model="db.model.model || ''"
    :pick-local-file="pickLocalFileForWorkflow"
    :save-workflow-fn="saveWorkflowFromEditor"
    :start-run-fn="startWorkflowRun"
    :stop-workflow-fn="id=>api.workflowStop(id)"
    :approve-workflow-fn="(runId,token,approved)=>api.workflowApprove(runId,token,approved)"
    :ask-ai-command="payload=>api.workflowGenerateCommand(payload)"
    :notify-error="msg=>{error=msg}"
    :notify-success="showNotice"
    @bind-run="id=>{if(workflowEditor)workflowEditor.runId=id}"
    @minimize="minimizeWorkflowEditor"
    @meta-change="handleWorkflowEditorMeta"
    @close="closeWorkflowEditor"
  />
  <div v-if="error" class="toast" role="alert">{{error}} <button title="关闭错误提示" @click="error=''"><X :size="14"/></button></div>
  <div v-else-if="notice" class="toast toast-success" role="status">{{notice}} <button v-if="noticeAction" class="toast-action" @click="noticeAction.onClick();clearNotice()">{{noticeAction.label}}</button><button title="关闭提示" @click="clearNotice"><X :size="14"/></button></div>
</div>
</template>
