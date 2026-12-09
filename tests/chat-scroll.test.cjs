const test=require('node:test')
const assert=require('node:assert/strict')
const fs=require('node:fs')
const path=require('node:path')
const vm=require('node:vm')
const {ref,watch,nextTick}=require('vue')
const source=fs.readFileSync(path.join(__dirname,'../src/App.vue'),'utf8')
function setup(){
  const output={scrollTop:0,scrollHeight:700}
  const body={scrollTop:0,scrollHeight:1000,clientHeight:200,querySelectorAll:()=>[output]}
  const context={ref,watch,nextTick,active:ref('session'),mode:ref('chat'),messages:ref([{content:'执行中',output:'first line',status:'running'}])}
  vm.createContext(context)
  vm.runInContext(source.slice(source.indexOf('const chatBody='),source.indexOf('const sidePanels='))+';this.bodyRef=chatBody;this.updateFollow=updateChatFollow',context)
  context.bodyRef.value=body
  return {context,body,output}
}
test('streaming updates follow both conversation and nested output without adding messages',async()=>{
  const {context,body,output}=setup()
  context.messages.value[0].output+='\nnext line'
  await nextTick()
  assert.equal(body.scrollTop,1000)
  assert.equal(output.scrollTop,700)
  body.scrollHeight=1200;output.scrollHeight=900
  context.messages.value[0].output+='\nthird line'
  await nextTick()
  assert.equal(body.scrollTop,1200)
  assert.equal(output.scrollTop,900)
})
test('reading earlier messages pauses following until scrolled back to bottom',async()=>{
  const {context,body}=setup()
  body.scrollTop=100;context.updateFollow()
  context.messages.value[0].output+='\nnext line'
  await nextTick();assert.equal(body.scrollTop,100)
  body.scrollTop=800;context.updateFollow()
  context.messages.value[0].output+='\nmore output'
  await nextTick();assert.equal(body.scrollTop,1000)
})
