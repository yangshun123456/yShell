const test=require('node:test')
const assert=require('node:assert/strict')
const fs=require('node:fs')
const vm=require('node:vm')
const {EventEmitter}=require('node:events')
const {StringDecoder}=require('node:string_decoder')
const source=fs.readFileSync(require('node:path').join(__dirname,'../desktop/main.cjs'),'utf8')
function execution(){
  const channel=new EventEmitter();channel.stderr=new EventEmitter()
  const context={StringDecoder,setTimeout,clearTimeout,call:async()=>channel}
  vm.createContext(context)
  vm.runInContext(source.slice(source.indexOf('async function exec('),source.indexOf('const exists='))+';this.execute=exec',context)
  return {channel,execute:context.execute}
}
test('failed commands retain stdout, stderr and exit code',async()=>{
  const {channel,execute}=execution()
  const result=execute({client:{}},'false',{structured:true})
  await new Promise(resolve=>setImmediate(resolve))
  channel.emit('data',Buffer.from('partial output'))
  channel.stderr.emit('data',Buffer.from('permission denied'))
  channel.emit('exit',7);channel.emit('close')
  const value=await result
  assert.equal(value.exitCode,7)
  assert.equal(value.output,'partial output\npermission denied')
})
test('signal termination retains output and is distinguishable from success',async()=>{
  const {channel,execute}=execution()
  const result=execute({client:{}},'sleep 100',{structured:true,onChannel:c=>{
    c.emit('data',Buffer.from('started'));c.emit('exit',null,'INT');c.emit('close')
  }})
  const value=await result
  assert.equal(value.signal,'INT');assert.equal(value.output,'started')
})
test('legacy execution still rejects nonzero exits',async()=>{
  const {channel,execute}=execution()
  const result=execute({client:{}},'false')
  await new Promise(resolve=>setImmediate(resolve));channel.emit('exit',2);channel.emit('close')
  await assert.rejects(result,/远程命令失败 2/)
})
function saving({changed=false,backupFails=false}={}){
  const calls=[];const original={text:'old\ntext',bom:true,newline:'\r\n',version:'v1',attrs:{uid:1,gid:1,mode:0o100644}}
  const context={Buffer,Date,posix:require('node:path').posix,randomUUID:()=> 'uuid',textFileLimit:1024,textFileVersion:()=> 'v2',readTextFile:async()=>({...original,version:changed?'changed':'v1'}),call:async(_,method,...args)=>{
    calls.push({method,args})
    if(method==='open'&&args[0].includes('backup')&&backupFails)throw Error('backup failed')
    if(method==='open')return args[0]
    if(method==='fstat')return original.attrs
  }}
  vm.createContext(context)
  vm.runInContext(source.slice(source.indexOf('async function saveTextFile('),source.indexOf('function authenticate('))+';this.save=saveTextFile',context)
  return {calls,save:()=>context.save({},'/etc/app.conf','new text','v1')}
}
test('save writes original BOM and newline to private backup before replacement',async()=>{
  const {calls,save}=saving();const result=await save()
  const backupWrite=calls.find(c=>c.method==='write'&&c.args[0].includes('backup'))
  assert.equal(backupWrite.args[1].toString(),'\uFEFFold\r\ntext')
  assert.ok(calls.indexOf(backupWrite)<calls.findIndex(c=>c.method==='ext_openssh_rename'))
  assert.equal(result.version,'v2');assert.match(result.backup,/app.conf.workbench-backup-/)
})
test('backup failure prevents replacing original file',async()=>{
  const {calls,save}=saving({backupFails:true});await assert.rejects(save(),/backup failed/)
  assert.equal(calls.some(c=>c.method==='ext_openssh_rename'),false)
})
test('concurrent remote changes prevent save',async()=>{
  const {calls,save}=saving({changed:true});await assert.rejects(save(),/远程文件已更改/)
  assert.equal(calls.length,0)
})
function runner({answer=0,manual=false}={}){
  const calls=[];const session={server:{name:'test'},shellCwd:'/tmp'}
  let executions=0
  const context={owned:()=>session,Date,setTimeout,clearTimeout,randomUUID:()=> 'approval-token',terminalOutput:()=>{},quote:v=>JSON.stringify(v),emit:(_,kind,options)=>{
    if(kind==='assistant-approval'){
      calls.push(options)
      if(!manual)session.assistantRun.approval.finish(answer===1)
    }
  },exec:async()=>{executions++;return {output:'ok',exitCode:0}}}
  vm.createContext(context)
  vm.runInContext('this.handlers={'+source.slice(source.indexOf('  runAssistantCommand:'),source.indexOf('  deploymentStep:'))+'}',context)
  return {calls,session,get executions(){return executions},run:(command,mode)=>context.handlers.runAssistantCommand({sender:{}},'session',command,mode),approve:(token,accepted)=>context.handlers.approveAssistantCommand({sender:{}},'session',token,accepted),stop:()=>context.handlers.stopAssistantCommand({sender:{}},'session')}
}
test('request mode asks approval for read-only commands and cancel prevents execution',async()=>{
  const {calls,run}=runner();const result=await run('ls -la /','request')
  assert.equal(calls.length,1);assert.equal(result.canceled,true)
})
test('full mode runs non-deletion operations without approval',async()=>{
  const {calls,run}=runner()
  for(const command of [
    'ls -la /','docker --version','git --version && docker --version',
    "if [ -d /opt/ssh-demo/welcome-to-docker ]; then echo 'EXISTS'; else echo 'NOT_EXISTS'; fi",
    'systemctl restart nginx','echo x > /etc/app.conf','bash deploy.sh','npm install',
    'chmod 777 /tmp/app','docker build -t demo .','docker run -d -p 8088:3000 demo',
    'ls /opt/rm/demo','cat /tmp/docker-notes'
  ])assert.equal((await run(command,'full')).exitCode,0,command)
  assert.equal(calls.length,0)
})
test('full mode asks approval for deletion commands and cancel prevents execution',async()=>{
  const {calls,run}=runner()
  const commands=['rm -rf /opt/app','sudo rm -rf /opt/app','/bin/rm /tmp/a',
    'echo done && rm /tmp/a','if true; then rm /tmp/a; fi','rmdir /tmp/a','unlink /tmp/a',
    'find /tmp/app -type f -delete','docker rm demo','docker volume prune -f','git clean -fd',
    `python3 -c "import shutil; shutil.rmtree('/tmp/app')"`]
  for(const command of commands)assert.equal((await run(command,'full')).canceled,true,command)
  assert.equal(calls.length,commands.length)
})
function conversationExecution(result){
  const continued=[]
  const context={busy:{value:''},active:{value:'session'},current:{value:{closed:false}},drafts:{},draftQuestions:new Map(),mode:{value:'chat'},threads:{},commandRuns:{},approvalMode:{value:'full'},singleLine:()=>true,reactive:v=>v,startChatReply:()=>{},setInterval,clearInterval,Date,commandStatus:{failed:'执行失败',completed:'已完成',stopped:'已停止'},api:{runAssistantCommand:async()=>result,analyzeCommand:async()=> 'analysis'},errorMessage:e=>String(e),troubleshoot:async record=>continued.push(record),perform:async(_,fn)=>{
    context.busy.value='running'
    try{return await fn()}finally{context.busy.value=''}
  }}
  vm.createContext(context)
  vm.runInContext(sourceUI.slice(sourceUI.indexOf('async function executeAssistantCommand('),sourceUI.indexOf('function analyzeTerminalSelection('))+';this.execute=executeAssistantCommand',context)
  return {continued,context,run:()=>context.execute('ls /missing','session','查看目录')}
}
const sourceUI=fs.readFileSync(require('node:path').join(__dirname,'../src/App.vue'),'utf8')
test('conversation execution automatically continues after failure once busy clears',async()=>{
  const {continued,context,run}=conversationExecution({output:'missing directory',exitCode:2,duration:5})
  await run()
  assert.equal(context.busy.value,'')
  assert.equal(continued.length,1)
  assert.equal(continued[0].failure.exitCode,2)
  assert.equal(continued[0].failure.question,'查看目录')
})
test('canceled and stopped commands do not automatically continue',async()=>{
  for(const result of [{canceled:true},{stopped:true,exitCode:null,output:'',duration:5}]){
    const {continued,run}=conversationExecution(result)
    await run();assert.equal(continued.length,0)
  }
})
function chatSending(permission,{command='ls -la /tmp',switchSession=false,pendingTask=null,history=[],execute=false}={}){
  const executions=[],fills=[],requests=[]
  const context={busy:{value:''},prompt:{value:'查看目录'},mode:{value:'chat'},active:{value:'session'},deploymentContext:pendingTask?{session:pendingTask}:{},threads:{session:history},folder:{value:''},approvalMode:{value:permission},drafts:{},startChatReply:()=>{},hasRelativeDeleteGlob:()=>false,singleLine:value=>typeof value==='string'&&!!value,api:{chat:async messages=>{
    requests.push(messages)
    if(switchSession)context.active.value='other'
    return JSON.stringify({reply:'查看目录',command,execute})
  }},fillCommand:async(...args)=>fills.push(args),executeAssistantCommand:async(...args)=>{
    assert.equal(context.busy.value,'')
    executions.push(args)
  },perform:async(_,fn)=>{context.busy.value='replying';try{return await fn()}finally{context.busy.value=''}}}
  vm.createContext(context)
  vm.runInContext(sourceUI.slice(sourceUI.indexOf('async function send('),sourceUI.indexOf('async function switchTab('))+';this.sendChat=send',context)
  return {executions,fills,requests,context,send:context.sendChat}
}
test('full access automatically executes generated chat command after reply finishes',async()=>{
  const {executions,fills,send}=chatSending('full');await send()
  assert.equal(executions.length,1);assert.equal(executions[0][0],'ls -la /tmp');assert.equal(fills.length,0)
})
test('request approval mode keeps generated command as terminal draft',async()=>{
  const {executions,fills,send}=chatSending('request');await send()
  assert.equal(executions.length,0);assert.equal(fills.length,1)
})
test('switching sessions during reply prevents automatic execution',async()=>{
  const {executions,send}=chatSending('full',{switchSession:true});await send()
  assert.equal(executions.length,0)
})

test('inline approval pauses execution until the matching token is approved',async()=>{
  const runnerState=runner({manual:true})
  const pending=runnerState.run('rm /tmp/test','full')
  assert.equal(runnerState.executions,0)
  assert.equal(runnerState.calls.length,1)
  assert.throws(()=>runnerState.approve('outdated',true),/确认已失效/)
  assert.equal(runnerState.executions,0)
  runnerState.approve(runnerState.calls[0].token,true)
  assert.equal((await pending).exitCode,0)
  assert.equal(runnerState.executions,1)
  assert.throws(()=>runnerState.approve(runnerState.calls[0].token,true),/确认已失效/)
})
test('stopping a command awaiting inline approval cancels without executing',async()=>{
  const runnerState=runner({manual:true})
  const pending=runnerState.run('rm /tmp/test','full')
  runnerState.stop()
  assert.equal((await pending).canceled,true)
  assert.equal(runnerState.executions,0)
})

test('pending task context does not hijack ordinary follow-up messages',async()=>{
  const {requests,context,send}=chatSending('request',{command:null,pendingTask:{goal:'部署仓库',steps:[]}})
  context.prompt.value='你好'
  await send()
  assert.equal(requests.length,1)
  assert.equal(context.threads.session.at(-2).content,'你好')
  assert.equal(context.threads.session.some(m=>m.content.includes('已执行步骤：')),false)
})
test('chat follow-up includes command results when answering deployment status',async()=>{
  const {requests,send}=chatSending('request',{command:null,history:[{role:'assistant',content:'验证服务',executedCommand:'curl -f http://localhost:8088',status:'completed',exitCode:0,output:'Welcome to Docker'}]})
  await send()
  assert.match(requests[0][0].content,/curl -f http/)
  assert.match(requests[0][0].content,/退出码：0/)
  assert.match(requests[0][0].content,/Welcome to Docker/)
})
function completion(goal,steps,next={verified:true,reply:'服务检查通过'}){
  const context={};vm.createContext(context)
  vm.runInContext(sourceUI.slice(sourceUI.indexOf('function taskCompletion('),sourceUI.indexOf('function deploy('))+';this.complete=taskCompletion',context)
  return context.complete(goal,steps,next,1500)
}
test('verified deployment ends with explicit project completion message',()=>{
  const message=completion('部署 https://github.com/docker/welcome-to-docker.git',[{verification:true,exitCode:0}])
  assert.equal(message.completion.title,'welcome-to-docker 部署完成')
  assert.equal(message.completion.completed,true)
})
test('failed or missing verification never reports task completed',()=>{
  for(const steps of [[],[{verification:false,exitCode:0}],[{verification:true,exitCode:1}],[{verification:true,exitCode:0,signal:'INT'}]]){
    const message=completion('部署项目',steps)
    assert.equal(message.completion.completed,false)
    assert.equal(message.completion.title,'任务尚未确认成功')
  }
})
test('verified repair ends with explicit repair completion message',()=>{
  assert.equal(completion('纠错并修复服务',[{verification:true,exitCode:0}]).completion.title,'问题已修复')
})

test('explicit command execution enters execution flow in request approval mode',async()=>{
  const command='if docker container inspect ssh-demo-welcome >/dev/null 2>&1; then docker rm -f ssh-demo-welcome; fi'
  const {executions,fills,send}=chatSending('request',{command,execute:true})
  await send()
  assert.equal(executions.length,1)
  assert.equal(executions[0][0],command)
  assert.equal(fills.length,0)
})
