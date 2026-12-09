const test=require('node:test')
const assert=require('node:assert/strict')
const fs=require('node:fs')
const os=require('node:os')
const path=require('node:path')
const vm=require('node:vm')
const Module=require('node:module')

const mainPath=path.join(__dirname,'../desktop/main.cjs')
const preloadPath=path.join(__dirname,'../desktop/preload.cjs')

function loadMainServerHandlers({initialServers=[],saveDialogResult={canceled:true},decryptOverrides={}}={}){
  const source=fs.readFileSync(mainPath,'utf8')
  const state={servers:structuredClone(initialServers)}
  let nextId=0
  let savedCount=0
  const saveDialogCalls=[]
  const authCalls=[]
  const open=(value,recoveryMessage)=>{
    if(!value)return undefined
    if(Object.hasOwn(decryptOverrides,value)){
      const override=decryptOverrides[value]
      if(override instanceof Error)throw Error(recoveryMessage||override.message)
      return override
    }
    if(value.startsWith('enc:'))return value.slice(4)
    throw Error(recoveryMessage||'decrypt failed')
  }
  const seal=value=>'enc:'+value
  class FakeClient{
    once(){}
    on(){}
    connect(){}
    end(){}
  }
  const context={
    state,
    open,
    seal,
    save:async()=>{savedCount++},
    randomUUID:()=>`uuid-${++nextId}`,
    testedHosts:new WeakMap(),
    Client:FakeClient,
    authenticate:async(_client,_event,server)=>{authCalls.push(structuredClone(server))},
    BrowserWindow:{fromWebContents:sender=>({sender})},
    dialog:{showSaveDialog:async(win,options)=>{saveDialogCalls.push({win,options});return saveDialogResult}},
    fs,
    Date,
    Buffer,
    JSON,
    Number,
    Error,
    quitting:false
  }
  vm.createContext(context)
  const serverHelpers=source.slice(source.indexOf('const publicServer'),source.indexOf('function windowFor('))
  const serverHandlers=source.slice(source.indexOf('  serverSave:'),source.indexOf('  modelKey:'))
  vm.runInContext(
    `${serverHelpers}\nconst handlers={\n${serverHandlers}\n}\nthis.publicServer=publicServer;this.buildServerExportPayload=buildServerExportPayload;this.handlers=handlers;`,
    context
  )
  return {
    state,
    saveDialogCalls,
    authCalls,
    get savedCount(){return savedCount},
    publicServer:context.publicServer,
    buildServerExportPayload:context.buildServerExportPayload,
    handlers:context.handlers
  }
}

test('publicServer strips secret and exposes hasSecret flag',()=>{
  const {publicServer}=loadMainServerHandlers()
  assert.deepEqual(
    structuredClone(publicServer({id:'s1',name:'prod',host:'1.2.3.4',port:22,user:'root',secret:'enc:pw'})),
    {id:'s1',name:'prod',host:'1.2.3.4',port:22,user:'root',hasSecret:true}
  )
  assert.deepEqual(
    structuredClone(publicServer({id:'s2',name:'key',host:'1.2.3.5',port:22,user:'root'})),
    {id:'s2',name:'key',host:'1.2.3.5',port:22,user:'root',hasSecret:false}
  )
})

test('serverSecret decrypts saved credentials, returns empty when unset, and reports errors clearly',()=>{
  const {handlers}=loadMainServerHandlers({
    initialServers:[
      {id:'s1',name:'pw-host',host:'10.0.0.1',port:22,user:'root',secret:'enc:  pass word  '},
      {id:'s2',name:'key-host',host:'10.0.0.2',port:22,user:'root',keyPath:'/k',secret:'broken'},
      {id:'s3',name:'empty-host',host:'10.0.0.3',port:22,user:'root'}
    ]
  })
  assert.equal(handlers.serverSecret({},'s1'),'  pass word  ')
  assert.equal(handlers.serverSecret({},'s3'),'')
  assert.equal(handlers.serverSecret({},'missing'),'')
  assert.throws(()=>handlers.serverSecret({},'s2'),/无法读取已保存的私钥口令/)
})

test('serverSave preserves whitespace passwords, clears when clearSecret is true, and retains secret when decryption failed',async()=>{
  const {state,handlers}=loadMainServerHandlers({
    initialServers:[
      {id:'s1',name:'srv1',host:'10.0.0.1',port:22,user:'root',group:'',keyPath:'',secret:'enc:old',fingerprint:'fp1'},
      {id:'s2',name:'srv2',host:'10.0.0.2',port:22,user:'root',group:'',keyPath:'',secret:'broken',fingerprint:'fp2'}
    ]
  })
  await handlers.serverSave({sender:{}},{id:'s1',name:'srv1',host:'10.0.0.1',port:22,user:'root',group:'',keyPath:'',password:'  spaced  '})
  assert.equal(state.servers[0].secret,'enc:  spaced  ')

  await handlers.serverSave({sender:{}},{id:'s1',name:'srv1',host:'10.0.0.1',port:22,user:'root',group:'',keyPath:'',password:'',clearSecret:true})
  assert.equal(state.servers[0].secret,undefined)

  await handlers.serverSave({sender:{}},{id:'s2',name:'srv2-renamed',host:'10.0.0.2',port:22,user:'root',group:'',keyPath:'',password:'',clearSecret:false})
  assert.equal(state.servers[1].secret,'broken')
  assert.equal(state.servers[1].name,'srv2-renamed')

  await handlers.serverSave({sender:{}},{id:'s2',name:'srv2-moved',host:'10.0.0.9',port:22,user:'root',group:'',keyPath:'',password:'',clearSecret:false})
  assert.equal(state.servers[1].secret,undefined)
})

test('serverTest drops old secret when clearSecret is true and keeps it when false on same target',async()=>{
  const {handlers,authCalls}=loadMainServerHandlers({
    initialServers:[
      {id:'s1',name:'srv1',host:'10.0.0.1',port:22,user:'root',keyPath:'',secret:'enc:old',fingerprint:'fp1'}
    ]
  })
  await handlers.serverTest({sender:{}},{id:'s1',host:'10.0.0.1',port:22,user:'root',keyPath:'',password:'',clearSecret:true})
  await handlers.serverTest({sender:{}},{id:'s1',host:'10.0.0.1',port:22,user:'root',keyPath:'',password:'',clearSecret:false})
  assert.equal(authCalls.length,2)
  assert.equal(authCalls[0].secret,undefined)
  assert.equal(authCalls[1].secret,'enc:old')
})

test('buildServerExportPayload includes all server fields with plaintext password and rejects empty or undecryptable lists',()=>{
  const {buildServerExportPayload}=loadMainServerHandlers()
  const open=(value,msg)=>{
    if(!value)return undefined
    if(value==='broken')throw Error(msg)
    return value.replace(/^enc:/,'')
  }
  assert.throws(()=>buildServerExportPayload([],open),/暂无可导出的服务器配置/)
  assert.throws(
    ()=>buildServerExportPayload([{id:'s1',name:'生产库',host:'1.1.1.1',port:22,user:'root',secret:'broken'}],open),
    /生产库/
  )

  const payload=buildServerExportPayload([
    {id:'s1',name:'Web',host:'203.0.113.10',port:22,user:'root',group:'prod',keyPath:'',secret:'enc:s3cr3t',fingerprint:'abc123'},
    {id:'s2',name:'KeyOnly',host:'10.0.0.8',port:2222,user:'ubuntu',keyPath:'/Users/me/.ssh/id_ed25519'}
  ],open)
  assert.equal(payload.version,1)
  assert.ok(!Number.isNaN(Date.parse(payload.exportedAt)))
  assert.deepEqual(structuredClone(payload.servers),[
    {id:'s1',name:'Web',host:'203.0.113.10',port:22,user:'root',group:'prod',keyPath:'',password:'s3cr3t',fingerprint:'abc123'},
    {id:'s2',name:'KeyOnly',host:'10.0.0.8',port:2222,user:'ubuntu',group:'',keyPath:'/Users/me/.ssh/id_ed25519',password:'',fingerprint:''}
  ])
})

test('serverExport saves 0600 JSON file on confirm, skips dialog on validation failure, and handles cancel',async()=>{
  const tmpDir=fs.mkdtempSync(path.join(os.tmpdir(),'ssh-export-'))
  try{
    const targetFile=path.join(tmpDir,'servers.json')
    fs.writeFileSync(targetFile,'{"stale":true}',{mode:0o644})
    fs.chmodSync(targetFile,0o644)
    const confirmed=loadMainServerHandlers({
      initialServers:[{id:'s1',name:'Web',host:'1.2.3.4',port:22,user:'root',group:'g',keyPath:'',secret:'enc:pw123',fingerprint:'fp'}],
      saveDialogResult:{canceled:false,filePath:targetFile}
    })
    const result=await confirmed.handlers.serverExport({sender:{id:1}})
    assert.deepEqual(structuredClone(result),{canceled:false,filePath:targetFile,count:1})
    const stat=fs.statSync(targetFile)
    assert.equal(stat.mode&0o777,0o600)
    const exported=JSON.parse(fs.readFileSync(targetFile,'utf8'))
    assert.equal(exported.servers[0].password,'pw123')
    assert.equal(exported.servers[0].fingerprint,'fp')

    const canceled=loadMainServerHandlers({
      initialServers:[{id:'s1',name:'Web',host:'1.2.3.4',port:22,user:'root',secret:'enc:pw123'}],
      saveDialogResult:{canceled:true}
    })
    assert.deepEqual(structuredClone(await canceled.handlers.serverExport({sender:{id:2}})),{canceled:true})

    const broken=loadMainServerHandlers({
      initialServers:[{id:'s1',name:'坏凭据服',host:'1.2.3.4',port:22,user:'root',secret:'broken'}],
      saveDialogResult:{canceled:false,filePath:targetFile}
    })
    await assert.rejects(()=>broken.handlers.serverExport({sender:{id:3}}),/坏凭据服/)
    assert.equal(broken.saveDialogCalls.length,0)
  }finally{
    fs.rmSync(tmpDir,{recursive:true,force:true})
  }
})

test('preload exposes serverSecret and serverExport IPC methods',async()=>{
  const invocations=[]
  let exposedApi=null
  const originalLoad=Module._load
  Module._load=function(request,parent,isMain){
    if(request==='electron'){
      return {
        contextBridge:{exposeInMainWorld:(name,api)=>{if(name==='workbench')exposedApi=api}},
        ipcRenderer:{invoke:(method,...args)=>{invocations.push({method,args});return Promise.resolve(method)},on:()=>{},removeListener:()=>{}},
        webUtils:{getPathForFile:()=>''}
      }
    }
    return originalLoad.apply(this,arguments)
  }
  try{
    delete require.cache[preloadPath]
    require(preloadPath)
  }finally{
    Module._load=originalLoad
  }
  assert.equal(typeof exposedApi.serverSecret,'function')
  assert.equal(typeof exposedApi.serverExport,'function')
  await exposedApi.serverSecret('srv-1')
  await exposedApi.serverExport()
  assert.deepEqual(invocations,[
    {method:'serverSecret',args:['srv-1']},
    {method:'serverExport',args:[]}
  ])
})

function loadAppServerActions({secretResult='',secretError=null,secretHandler=null,exportResult={canceled:true}}={}){
  const appSource=fs.readFileSync(path.join(__dirname,'../src/App.vue'),'utf8')
  const {ref,watch}=require('vue')
  const secretCalls=[]
  let exportCalls=0
  const timers=[]
  const context={
    ref,
    watch,
    error:ref(''),
    busy:ref(''),
    modal:ref(''),
    form:ref({}),
    connectionTest:ref(null),
    errorMessage:err=>String(err?.message??err),
    setTimeout:(fn,ms)=>{const id=timers.length+1;timers.push({id,fn,ms,cleared:false});return id},
    clearTimeout:id=>{const item=timers.find(t=>t.id===id);if(item)item.cleared=true},
    api:{
      serverSecret:async id=>{
        secretCalls.push(id)
        if(secretHandler)return secretHandler(id)
        if(secretError)throw secretError
        return secretResult
      },
      serverExport:async()=>{
        exportCalls++
        return exportResult
      }
    }
  }
  vm.createContext(context)
  const slice=appSource.slice(appSource.indexOf('const showServerPassword='),appSource.indexOf('const modelExamples='))
  vm.runInContext(
    `${slice}\nthis.showServerPassword=showServerPassword;this.notice=notice;this.serverForm=serverForm;this.serverPayload=serverPayload;this.exportServers=exportServers;`,
    context
  )
  return {
    context,
    secretCalls,
    timers,
    get exportCalls(){return exportCalls}
  }
}

test('serverForm resets password visibility and opens synchronously for new server',()=>{
  const {context,secretCalls}=loadAppServerActions()
  context.showServerPassword.value=true
  context.serverForm()
  assert.equal(context.showServerPassword.value,false)
  assert.equal(context.modal.value,'server')
  assert.equal(context.form.value.password,'')
  assert.equal(context.form.value.savedPasswordLoaded,false)
  assert.equal(secretCalls.length,0)
})

test('serverForm loads saved password on edit and handles decryption failures safely',async()=>{
  const loaded=loadAppServerActions({secretResult:'saved-pw'})
  loaded.context.showServerPassword.value=true
  await loaded.context.serverForm({id:'s1',name:'srv',host:'1.2.3.4',port:22,user:'root',hasSecret:true})
  assert.deepEqual(structuredClone(loaded.secretCalls),['s1'])
  assert.equal(loaded.context.showServerPassword.value,false)
  assert.equal(loaded.context.modal.value,'server')
  assert.equal(loaded.context.form.value.password,'saved-pw')
  assert.equal(loaded.context.form.value.passwordError,'')
  assert.equal(loaded.context.form.value.savedPasswordLoaded,true)
  loaded.context.form.value.password=''
  assert.equal(loaded.context.serverPayload().clearSecret,true)

  const failed=loadAppServerActions({secretError:Error('无法读取已保存的 SSH 密码')})
  await failed.context.serverForm({id:'s1',name:'srv',host:'1.2.3.4',port:22,user:'root',hasSecret:true})
  assert.equal(failed.context.modal.value,'server')
  assert.equal(failed.context.form.value.password,'')
  assert.equal(failed.context.form.value.passwordError,'无法读取已保存的 SSH 密码')
  assert.equal(failed.context.form.value.savedPasswordLoaded,false)
  failed.context.form.value.passwordError=''
  assert.equal(failed.context.serverPayload().clearSecret,false)
})

test('exportServers shows success notice when exported and stays silent when canceled',async()=>{
  const exported=loadAppServerActions({exportResult:{canceled:false,filePath:'/tmp/servers.json',count:3}})
  await exported.context.exportServers()
  assert.equal(exported.exportCalls,1)
  assert.match(exported.context.notice.value,/3/)
  assert.match(exported.context.notice.value,/\/tmp\/servers\.json/)

  exported.context.error.value='异步会话错误'
  await Promise.resolve()
  assert.equal(exported.context.notice.value,'')
  assert.equal(exported.timers[0].cleared,true)

  const canceled=loadAppServerActions({exportResult:{canceled:true}})
  await canceled.context.exportServers()
  assert.equal(canceled.exportCalls,1)
  assert.equal(canceled.context.notice.value,'')
})

test('serverForm skips serverSecret when hasSecret is false and ignores overlapping calls while busy',async()=>{
  const noSecret=loadAppServerActions()
  await noSecret.context.serverForm({id:'s0',name:'key-only',host:'1.1.1.1',port:22,user:'root',hasSecret:false})
  assert.equal(noSecret.secretCalls.length,0)
  assert.equal(noSecret.context.modal.value,'server')

  let resolveSecret
  const pending=loadAppServerActions({secretHandler:()=>new Promise(resolve=>{resolveSecret=resolve})})
  const first=pending.context.serverForm({id:'s1',name:'srv1',host:'1.1.1.1',port:22,user:'root',hasSecret:true})
  assert.equal(pending.context.busy.value,'读取服务器设置')
  pending.context.serverForm()
  assert.equal(pending.context.modal.value,'')
  pending.context.serverForm({id:'s2',name:'srv2',host:'2.2.2.2',port:22,user:'root',hasSecret:true})
  assert.deepEqual(structuredClone(pending.secretCalls),['s1'])
  resolveSecret('pw1')
  await first
  assert.equal(pending.context.modal.value,'server')
  assert.equal(pending.context.form.value.id,'s1')
})

