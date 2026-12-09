const test=require('node:test')
const assert=require('node:assert/strict')
const vm=require('node:vm')
const fs=require('node:fs')
const path=require('node:path')

const appSource=fs.readFileSync(path.join(__dirname,'../src/App.vue'),'utf8')
const styleSource=fs.readFileSync(path.join(__dirname,'../src/style.css'),'utf8')

function loadSftpContext({listImpl,connectImpl,initialBusy=''}={}){
  const listCalls=[]
  const connectCalls=[]
  const tabs={value:[]}
  const active={value:''}
  const files={value:[]}
  const selected={value:''}
  const folder={value:''}
  const error={value:''}
  const busy={value:initialBusy}
  const modal={value:''}
  const form={value:{}}
  const page={value:'terminal'}
  const workspaceView={value:'hosts'}
  const leftDockOpen={value:true}
  const leftDockTab={value:'files'}
  const current={get value(){return tabs.value.find(t=>t.id===active.value)}}

  let now=1000
  let nextTimerId=1
  const timers=[]
  function fakeSetTimeout(fn,delay){
    const entry={id:nextTimerId++,fn,delay,fireAt:now+Math.max(0,delay||0),cleared:false}
    timers.push(entry)
    return entry.id
  }
  function fakeClearTimeout(id){
    const entry=timers.find(t=>t.id===id)
    if(entry)entry.cleared=true
  }
  function advanceTime(ms){
    const target=now+ms
    while(true){
      const due=timers
        .filter(t=>!t.cleared&&t.fireAt<=target)
        .sort((a,b)=>a.fireAt-b.fireAt||a.id-b.id)[0]
      if(!due)break
      due.cleared=true
      now=due.fireAt
      due.fn()
    }
    now=target
  }

  const context={
    ref:v=>({value:v}),
    reactive:v=>v,
    computed:fn=>({get value(){return fn()}}),
    nextTick:()=>Promise.resolve(),
    Set,
    Map,
    Promise,
    Math,
    Date:{now:()=>now},
    setTimeout:fakeSetTimeout,
    clearTimeout:fakeClearTimeout,
    document:{querySelector:()=>null},
    tabs,
    active,
    current,
    files,
    selected,
    folder,
    error,
    busy,
    modal,
    form,
    page,
    workspaceView,
    leftDockOpen,
    leftDockTab,
    child:(dir,name)=>dir.replace(/\/$/,'')+'/'+name,
    clearNotice:()=>{},
    errorMessage:e=>String(e?.message??e),
    sync:async()=>{},
    mountTerm:async()=>{},
    api:{
      connect:async id=>{
        connectCalls.push(id)
        if(connectImpl)return connectImpl(id)
        return {id:'tab-1',server:{id,name:'prod'},cwd:'/'}
      },
      list:async(id,dir)=>{
        listCalls.push({id,dir,busyDuringList:busy.value})
        if(listImpl)return listImpl(id,dir)
        if(dir==='/')return [{name:'etc',dir:true,size:4096},{name:'var',dir:true,size:4096}]
        return []
      }
    }
  }

  const performSlice=appSource.slice(
    appSource.indexOf('async function perform('),
    appSource.indexOf('function serverForm(')
  )
  const switchTabSlice=appSource.slice(
    appSource.indexOf('async function switchTab('),
    appSource.indexOf('async function mountTerm(')
  )
  const connectSlice=appSource.slice(
    appSource.indexOf('function add('),
    appSource.indexOf('async function remove(')
  )
  const treeSlice=appSource.slice(
    appSource.indexOf('const checkedFiles='),
    appSource.indexOf('const fileMenu=')
  )
  const toggleDockSlice=appSource.slice(
    appSource.indexOf('function toggleLeftDock('),
    appSource.indexOf('function toggleRightDock(')
  )

  vm.createContext(context)
  vm.runInContext(
    `${performSlice}\n${switchTabSlice}\n${connectSlice}\n${treeSlice}\n${toggleDockSlice}
    this.connect=connect;
    this.switchTab=switchTab;
    this.refresh=refresh;
    this.revealTerminalFolder=revealTerminalFolder;
    this.toggleLeftDock=toggleLeftDock;
    this.refreshingFiles=typeof refreshingFiles!=='undefined'?refreshingFiles:undefined;
    this.refreshSpinning=typeof refreshSpinning!=='undefined'?refreshSpinning:undefined;`,
    context
  )

  return {context,listCalls,connectCalls,advanceTime}
}

async function flushMicrotasks(count=8){
  for(let i=0;i<count;i++)await Promise.resolve()
}

test('首次连接进入会话时自动加载左侧文件列表且不破坏外层 busy',async()=>{
  let resolveList
  const listPromise=new Promise(resolve=>{resolveList=resolve})
  let busyAfterConnectStart=''
  let busyRightAfterSync=''
  const {context,listCalls}=loadSftpContext({
    listImpl:()=>listPromise
  })
  const origSync=context.sync
  context.sync=async()=>{
    busyRightAfterSync=context.busy.value
    return origSync()
  }

  const connectPromise=context.connect({id:'srv-1',name:'prod'})
  await flushMicrotasks()
  busyAfterConnectStart=context.busy.value
  assert.equal(busyAfterConnectStart,'正在建立 SSH 连接')
  assert.equal(listCalls.length,1,'首次连接 switchTab 应立即触发 api.list')
  assert.equal(listCalls[0].dir,'/')

  resolveList([{name:'home',dir:true,size:4096},{name:'app.log',dir:false,size:128}])
  await connectPromise
  await flushMicrotasks()

  assert.equal(busyRightAfterSync,'正在建立 SSH 连接','目录读取不应提前清空外层 connect 的 busy 状态')
  assert.equal(context.busy.value,'')
  assert.equal(context.files.value.length,2)
  assert.deepEqual(context.files.value.map(f=>f.name),['home','app.log'])
})

test('文件列表为空且存在全局 busy 时切换回文件栏仍触发加载',async()=>{
  const {context,listCalls}=loadSftpContext()
  context.tabs.value=[{id:'tab-1',server:{id:'srv-1'},cwd:'/',terminalDirectory:'/',closed:false}]
  context.active.value='tab-1'
  context.folder.value='/'
  context.leftDockOpen.value=false
  context.leftDockTab.value='workflows'
  context.files.value=[]
  context.busy.value='正在执行其他任务'

  context.toggleLeftDock('files')
  await flushMicrotasks()

  assert.equal(listCalls.length,1)
  assert.equal(context.files.value.length,2)
})

test('刷新按钮点击后即使快速返回也至少旋转 600ms，慢请求则持续旋转至完成',async()=>{
  // 场景1：快速返回（10ms）
  const fast=loadSftpContext({
    listImpl:async()=>[{name:'etc',dir:true,size:4096}]
  })
  fast.context.tabs.value=[{id:'tab-1',server:{id:'srv-1'},cwd:'/',terminalDirectory:'/',closed:false}]
  fast.context.active.value='tab-1'
  fast.context.folder.value='/'

  const fastReq=fast.context.refresh({manual:true})
  assert.ok(fast.context.refreshSpinning,'refreshSpinning 状态应存在')
  assert.ok(fast.context.refreshingFiles,'refreshingFiles 状态应存在')
  assert.equal(fast.context.refreshSpinning.value,true)
  assert.equal(fast.context.refreshingFiles.value,true)

  fast.advanceTime(10)
  await fastReq
  assert.equal(fast.context.refreshingFiles.value,false)
  assert.equal(fast.context.refreshSpinning.value,true,'快速返回后未满 600ms 应继续旋转')

  fast.advanceTime(589)
  assert.equal(fast.context.refreshSpinning.value,true)
  fast.advanceTime(1)
  assert.equal(fast.context.refreshSpinning.value,false,'满 600ms 后停止旋转')

  // 场景2：慢请求（750ms）
  let resolveSlow
  const slow=loadSftpContext({
    listImpl:()=>new Promise(resolve=>{resolveSlow=resolve})
  })
  slow.context.tabs.value=[{id:'tab-1',server:{id:'srv-1'},cwd:'/',terminalDirectory:'/',closed:false}]
  slow.context.active.value='tab-1'
  slow.context.folder.value='/'

  const slowReq=slow.context.refresh({manual:true})
  assert.equal(slow.context.refreshSpinning.value,true)

  slow.advanceTime(750)
  await flushMicrotasks()
  assert.equal(slow.context.refreshSpinning.value,true,'慢请求未完成前应持续旋转')

  resolveSlow([{name:'opt',dir:true,size:4096}])
  await slowReq
  assert.equal(slow.context.refreshingFiles.value,false)
  assert.equal(slow.context.refreshSpinning.value,false,'超过 600ms 的慢请求结束后立即停止旋转')
})

test('模板绑定刷新图标旋转状态与 CSS 动画规则',()=>{
  assert.match(appSource,/title="刷新目录"[^>]*@click="refresh\(\{manual:true\}\)"/)
  assert.match(appSource,/<RefreshCw[^>]*:class="\{'refresh-icon-spinning':refreshSpinning\}"/)
  assert.match(styleSource,/\.refresh-icon-spinning\s*\{[^}]*animation:\s*connection-spin/)
})
