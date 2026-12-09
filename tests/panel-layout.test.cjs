const test=require('node:test')
const assert=require('node:assert/strict')
const vm=require('node:vm')
const fs=require('node:fs')
const path=require('node:path')
const source=fs.readFileSync(path.join(__dirname,'../src/App.vue'),'utf8')
function load(storage){
  const context={reactive:value=>value,localStorage:{getItem:key=>storage[key]??null,setItem:(key,value)=>{storage[key]=value}}}
  vm.createContext(context)
  vm.runInContext(source.slice(source.indexOf('const sidePanels='),source.indexOf('const panelLayout=computed'))+';this.panels=sidePanels;this.save=savePanelLayout',context)
  return context
}
test('default stays 440 and resized columns and collapsed states survive reopening',()=>{
  const storage={};const first=load(storage)
  assert.equal(first.panels.assistant.width,440)
  assert.equal(first.panels.assistant.max,720)
  first.panels.assistant.width=680;first.panels.servers.width=300
  first.panels.servers.collapsed=true;first.save()
  const reopened=load(storage)
  assert.equal(reopened.panels.assistant.width,680)
  assert.equal(reopened.panels.servers.width,300)
  assert.equal(reopened.panels.servers.collapsed,true)
})
test('malformed settings fall back safely and restored widths respect bounds',()=>{
  const key='ssh-workbench-panel-layout-v1'
  assert.equal(load({[key]:'invalid'}).panels.assistant.width,440)
  const restored=load({[key]:JSON.stringify({assistant:{width:9999,max:9999},servers:{width:-10,collapsed:'false'}})})
  assert.equal(restored.panels.assistant.width,720)
  assert.equal(restored.panels.assistant.max,720)
  assert.equal(restored.panels.servers.width,176)
  assert.equal(restored.panels.servers.collapsed,false)
})
