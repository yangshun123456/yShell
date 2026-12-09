const test=require('node:test')
const assert=require('node:assert/strict')
const vm=require('node:vm')
const fs=require('node:fs')
const path=require('node:path')
const source=fs.readFileSync(path.join(__dirname,'../src/App.vue'),'utf8')
const styleSource=fs.readFileSync(path.join(__dirname,'../src/style.css'),'utf8')
function load(storage){
  const context={reactive:value=>value,localStorage:{getItem:key=>storage[key]??null,setItem:(key,value)=>{storage[key]=value}}}
  vm.createContext(context)
  vm.runInContext(source.slice(source.indexOf('const sidePanels='),source.indexOf('const panelLayout=computed'))+';this.panels=sidePanels;this.save=savePanelLayout',context)
  return context
}
test('default stays 440/260 and resized columns and collapsed states survive reopening',()=>{
  const storage={};const first=load(storage)
  assert.equal(first.panels.assistant.width,440)
  assert.equal(first.panels.assistant.max,720)
  assert.equal(first.panels.leftDock.width,260)
  assert.equal(first.panels.leftDock.min,190)
  assert.equal(first.panels.leftDock.max,600)
  first.panels.assistant.width=680;first.panels.servers.width=300;first.panels.leftDock.width=420
  first.panels.servers.collapsed=true;first.save()
  const reopened=load(storage)
  assert.equal(reopened.panels.assistant.width,680)
  assert.equal(reopened.panels.servers.width,300)
  assert.equal(reopened.panels.leftDock.width,420)
  assert.equal(reopened.panels.servers.collapsed,true)
})
test('malformed settings fall back safely and restored widths respect bounds',()=>{
  const key='ssh-workbench-panel-layout-v1'
  assert.equal(load({[key]:'invalid'}).panels.assistant.width,440)
  assert.equal(load({[key]:'invalid'}).panels.leftDock.width,260)
  const restored=load({[key]:JSON.stringify({assistant:{width:9999,max:9999},leftDock:{width:9999},servers:{width:-10,collapsed:'false'}})})
  assert.equal(restored.panels.assistant.width,720)
  assert.equal(restored.panels.assistant.max,720)
  assert.equal(restored.panels.leftDock.width,600)
  assert.equal(restored.panels.servers.width,176)
  assert.equal(restored.panels.servers.collapsed,false)
})
test('left dock resize divider and SFTP horizontal scroll styles are wired cleanly',()=>{
  assert.match(source,/id="resize-leftDock"/)
  assert.match(source,/--left-dock-width/)
  assert.match(source,/class="dock-tree-inner"/)
  assert.match(styleSource,/\.panel-divider-left-dock/)
  assert.match(styleSource,/var\(--left-dock-width,\s*260px\)/)
  assert.match(styleSource,/\.dock-tree-inner\s*\{[^}]*width:\s*max-content/)
})
