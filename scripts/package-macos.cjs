const fs=require('node:fs')
const path=require('node:path')
const os=require('node:os')
const {execFileSync}=require('node:child_process')
const root=path.resolve(__dirname,'..')
if(process.platform!=='darwin')throw Error('请在 macOS 上运行此打包命令')
const pkg=require(path.join(root,'package.json'))
const name=pkg.productName
const output=path.join(root,'release')
const staging=fs.mkdtempSync(path.join(os.tmpdir(),'yoyong-ssh-package-'))
function run(command,args,options={}){return execFileSync(command,args,{cwd:root,stdio:'inherit',...options})}
try{
  run('npm',['run','build'])
  const app=path.join(staging,name+'.app')
  run('/usr/bin/ditto',[path.join(root,'node_modules/electron/dist/Electron.app'),app])
  const resources=path.join(app,'Contents/Resources')
  fs.rmSync(path.join(resources,'default_app.asar'),{force:true})
  const payload=path.join(resources,'app')
  fs.mkdirSync(payload,{recursive:true})
  for(const entry of ['package.json','package-lock.json','desktop','dist','public']){
    fs.cpSync(path.join(root,entry),path.join(payload,entry),{recursive:true})
  }
  run('npm',['ci','--omit=dev','--ignore-scripts','--offline','--no-audit','--no-fund'],{cwd:payload})
  const plist=path.join(app,'Contents/Info.plist')
  for(const [key,value] of Object.entries({CFBundleDisplayName:name,CFBundleName:name,CFBundleIdentifier:'com.yoyong.ssh',CFBundleShortVersionString:pkg.version,CFBundleVersion:pkg.version})){
    run('/usr/libexec/PlistBuddy',['-c',`Set :${key} ${value}`,plist])
  }
  run('/usr/bin/codesign',['--force','--deep','--sign','-',app])
  run('/usr/bin/codesign',['--verify','--deep','--strict',app])
  run(path.join(app,'Contents/MacOS/Electron'),['-e',"require('ssh2');require('fs').accessSync('dist/index.html');console.log('Packaged runtime verified')"],{cwd:payload,env:{...process.env,ELECTRON_RUN_AS_NODE:'1'}})
  fs.mkdirSync(output,{recursive:true})
  const zip=path.join(output,`${pkg.name}-${pkg.version}-macos-${process.arch}.zip`)
  fs.rmSync(zip,{force:true})
  run('/usr/bin/ditto',['-c','-k','--sequesterRsrc','--keepParent',app,zip])
  console.log('打包完成：'+zip)
}finally{fs.rmSync(staging,{recursive:true,force:true})}
