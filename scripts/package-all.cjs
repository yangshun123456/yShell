const fs = require('node:fs')
const path = require('node:path')
const os = require('node:os')
const { execFileSync } = require('node:child_process')
const { downloadArtifact } = require('@electron/get')

const root = path.resolve(__dirname, '..')
if (process.platform !== 'darwin') {
  throw new Error('请在 macOS 上运行此打包命令')
}

const pkg = require(path.join(root, 'package.json'))
const electronVersion = require(path.join(root, 'node_modules/electron/package.json')).version
const productName = pkg.productName
const archivePrefix = `有用小铺-服务器工作台-${pkg.version}`
const targetLabels = {
  'macos-arm64': 'macOS-Apple芯片-arm64',
  'macos-x64': 'macOS-Intel芯片-x64',
  'win32-x64': 'Windows-64位-x64-安装包'
}
const allTargets = ['macos-arm64', 'macos-x64', 'win32-x64']
const appId = 'com.yoyong.ssh'
const defaultMirror = process.env.ELECTRON_MIRROR || 'https://npmmirror.com/mirrors/electron/'

function parseArgs(argv) {
  let outDir = path.join(root, 'release')
  let copyToDir = ''
  const requestedTargets = []
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === '--out' && argv[i + 1]) {
      outDir = path.resolve(argv[i + 1])
      i += 1
    } else if (argv[i] === '--copy-to' && argv[i + 1]) {
      copyToDir = path.resolve(argv[i + 1])
      i += 1
    } else if (argv[i] === '--target' && argv[i + 1]) {
      for (const item of argv[i + 1].split(',')) {
        const trimmed = item.trim()
        if (trimmed) {
          requestedTargets.push(trimmed)
        }
      }
      i += 1
    }
  }
  for (const target of requestedTargets) {
    if (!allTargets.includes(target)) {
      throw new Error(`未知打包目标 "${target}"，可选值：${allTargets.join(', ')}`)
    }
  }
  const targets = requestedTargets.length > 0 ? [...new Set(requestedTargets)] : allTargets
  return { outDir, copyToDir, targets }
}

function run(command, args, options = {}) {
  return execFileSync(command, args, { cwd: root, stdio: 'inherit', ...options })
}

async function resolveElectronZip(platform, arch) {
  return downloadArtifact({
    version: electronVersion,
    artifactName: 'electron',
    platform,
    arch,
    mirrorOptions: { mirror: defaultMirror }
  })
}

/**
 * Generate macOS .icns and Windows .ico containers from public/brand.png.
 */
function generateIcons(stagingDir) {
  const brandPng = path.join(root, 'public/brand.png')
  const iconsetDir = path.join(stagingDir, 'electron.iconset')
  fs.mkdirSync(iconsetDir, { recursive: true })

  for (const size of [16, 32, 128, 256, 512]) {
    run('sips', ['-z', String(size), String(size), brandPng, '--out', path.join(iconsetDir, `icon_${size}x${size}.png`)], { stdio: 'ignore' })
    run('sips', ['-z', String(size * 2), String(size * 2), brandPng, '--out', path.join(iconsetDir, `icon_${size}x${size}@2x.png`)], { stdio: 'ignore' })
  }

  const icnsPath = path.join(stagingDir, 'electron.icns')
  run('iconutil', ['-c', 'icns', iconsetDir, '-o', icnsPath])

  const png256 = path.join(stagingDir, 'icon-256.png')
  const icoPath = path.join(stagingDir, 'app.ico')
  run('sips', ['-z', '256', '256', brandPng, '--out', png256], { stdio: 'ignore' })
  run('sips', ['-s', 'format', 'ico', png256, '--out', icoPath], { stdio: 'ignore' })

  return { icnsPath, icoPath }
}

/**
 * Build a single platform-neutral app payload using pure-JS dependencies
 * (--ignore-scripts skips optional native addons so the payload runs across arm64/x64/win32).
 */
function preparePayload(stagingDir) {
  const payloadDir = path.join(stagingDir, 'payload')
  fs.mkdirSync(payloadDir, { recursive: true })
  for (const entry of ['package.json', 'package-lock.json', 'desktop', 'dist', 'public']) {
    fs.cpSync(path.join(root, entry), path.join(payloadDir, entry), { recursive: true })
  }
  run(
    'npm',
    ['ci', '--omit=dev', '--ignore-scripts', '--offline', '--no-audit', '--no-fund', '--no-bin-links'],
    { cwd: payloadDir }
  )
  return payloadDir
}

function patchMacInfoPlist(appPath) {
  const plistPath = path.join(appPath, 'Contents/Info.plist')
  const entries = {
    CFBundleDisplayName: productName,
    CFBundleName: productName,
    CFBundleIdentifier: appId,
    CFBundleShortVersionString: pkg.version,
    CFBundleVersion: pkg.version
  }
  for (const [key, value] of Object.entries(entries)) {
    run('/usr/libexec/PlistBuddy', ['-c', `Set :${key} ${value}`, plistPath])
  }
}

async function packageMacTarget(arch, payloadDir, icnsPath, stagingDir, outDir) {
  const targetDir = path.join(stagingDir, `macos-${arch}`)
  const dmgRoot = path.join(targetDir, 'dmg')
  fs.mkdirSync(dmgRoot, { recursive: true })
  const appPath = path.join(dmgRoot, `${productName}.app`)

  const localElectronApp = path.join(root, 'node_modules/electron/dist/Electron.app')
  if (arch === process.arch && fs.existsSync(localElectronApp)) {
    run('/usr/bin/ditto', [localElectronApp, appPath])
  } else {
    const zipPath = await resolveElectronZip('darwin', arch)
    // Use unzip rather than ditto/extract-zip to preserve macOS Framework symlinks cleanly.
    run('/usr/bin/unzip', ['-q', zipPath, '-d', dmgRoot])
    fs.renameSync(path.join(dmgRoot, 'Electron.app'), appPath)
  }

  const resourcesDir = path.join(appPath, 'Contents/Resources')
  fs.rmSync(path.join(resourcesDir, 'default_app.asar'), { force: true })
  fs.copyFileSync(icnsPath, path.join(resourcesDir, 'electron.icns'))
  const appPayload = path.join(resourcesDir, 'app')
  fs.cpSync(payloadDir, appPayload, { recursive: true })

  patchMacInfoPlist(appPath)
  run('/usr/bin/codesign', ['--force', '--deep', '--sign', '-', appPath])
  run('/usr/bin/codesign', ['--verify', '--deep', '--strict', appPath])

  const electronBin = path.join(appPath, 'Contents/MacOS/Electron')
  const verifyScript = "require('ssh2');require('fs').accessSync('dist/index.html');console.log('Packaged runtime verified')"
  if (arch === process.arch || arch === 'x64') {
    run(electronBin, ['-e', verifyScript], {
      cwd: appPayload,
      env: { ...process.env, ELECTRON_RUN_AS_NODE: '1' }
    })
  }

  fs.symlinkSync('/Applications', path.join(dmgRoot, 'Applications'))

  const label = targetLabels[`macos-${arch}`] || `macOS-${arch}`
  const outDmg = path.join(outDir, `${archivePrefix}-${label}.dmg`)
  fs.rmSync(outDmg, { force: true })
  run('/usr/bin/hdiutil', [
    'create',
    '-volname',
    productName,
    '-srcfolder',
    dmgRoot,
    '-ov',
    '-format',
    'UDZO',
    outDmg
  ])
  return outDmg
}

function buildNsisScript({ appDir, icoPath, outExe }) {
  const productExe = `${productName}.exe`
  return `Unicode True
ManifestDPIAware true
RequestExecutionLevel user
SetCompressor /SOLID lzma

!include "MUI2.nsh"
!include "x64.nsh"
!include "FileFunc.nsh"

!define APP_NAME "${productName}"
!define APP_ID "${appId}"
!define APP_VERSION "${pkg.version}"
!define PRODUCT_EXE "${productExe}"
!define UNINSTALL_KEY "Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\\${APP_ID}"

Name "\${APP_NAME}"
OutFile "${outExe}"
InstallDir "$LOCALAPPDATA\\Programs\\\${APP_NAME}"
InstallDirRegKey HKCU "Software\\\${APP_ID}" "InstallLocation"
BrandingText "有用小铺"

VIProductVersion "${pkg.version}.0"
VIAddVersionKey /LANG=2052 "ProductName" "\${APP_NAME}"
VIAddVersionKey /LANG=2052 "CompanyName" "有用小铺"
VIAddVersionKey /LANG=2052 "FileDescription" "\${APP_NAME} 安装程序"
VIAddVersionKey /LANG=2052 "FileVersion" "\${APP_VERSION}"
VIAddVersionKey /LANG=2052 "ProductVersion" "\${APP_VERSION}"

!define MUI_ICON "${icoPath}"
!define MUI_UNICON "${icoPath}"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN "$INSTDIR\\\${PRODUCT_EXE}"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "SimpChinese"

Function .onInit
  \${IfNot} \${RunningX64}
    MessageBox MB_OK|MB_ICONSTOP "此安装包仅支持 64 位 Windows 系统。"
    Abort
  \${EndIf}
FunctionEnd

Section "Install"
  SetShellVarContext current
  SetOutPath "$INSTDIR"
  File /r "${appDir}/*"
  File "${icoPath}"
  WriteUninstaller "$INSTDIR\\Uninstall.exe"

  CreateDirectory "$SMPROGRAMS\\\${APP_NAME}"
  CreateShortCut "$SMPROGRAMS\\\${APP_NAME}\\\${APP_NAME}.lnk" "$INSTDIR\\\${PRODUCT_EXE}" "" "$INSTDIR\\app.ico" 0
  CreateShortCut "$SMPROGRAMS\\\${APP_NAME}\\卸载 \${APP_NAME}.lnk" "$INSTDIR\\Uninstall.exe" "" "$INSTDIR\\app.ico" 0
  CreateShortCut "$DESKTOP\\\${APP_NAME}.lnk" "$INSTDIR\\\${PRODUCT_EXE}" "" "$INSTDIR\\app.ico" 0

  WriteRegStr HKCU "Software\\\${APP_ID}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "\${UNINSTALL_KEY}" "DisplayName" "\${APP_NAME}"
  WriteRegStr HKCU "\${UNINSTALL_KEY}" "DisplayVersion" "\${APP_VERSION}"
  WriteRegStr HKCU "\${UNINSTALL_KEY}" "Publisher" "有用小铺"
  WriteRegStr HKCU "\${UNINSTALL_KEY}" "DisplayIcon" "$INSTDIR\\app.ico"
  WriteRegStr HKCU "\${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\\Uninstall.exe"'
  WriteRegDWORD HKCU "\${UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "\${UNINSTALL_KEY}" "NoRepair" 1
  \${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD HKCU "\${UNINSTALL_KEY}" "EstimatedSize" "$0"
SectionEnd

Section "Uninstall"
  SetShellVarContext current
  Delete "$DESKTOP\\\${APP_NAME}.lnk"
  RMDir /r "$SMPROGRAMS\\\${APP_NAME}"
  DeleteRegKey HKCU "\${UNINSTALL_KEY}"
  DeleteRegKey HKCU "Software\\\${APP_ID}"
  RMDir /r "$INSTDIR"
SectionEnd
`
}

async function packageWindowsTarget(arch, payloadDir, icoPath, stagingDir, outDir) {
  const targetDir = path.join(stagingDir, `win32-${arch}`)
  const appDir = path.join(targetDir, 'app')
  fs.mkdirSync(appDir, { recursive: true })

  const zipPath = await resolveElectronZip('win32', arch)
  run('/usr/bin/unzip', ['-q', zipPath, '-d', appDir])

  fs.renameSync(path.join(appDir, 'electron.exe'), path.join(appDir, `${productName}.exe`))
  const resourcesDir = path.join(appDir, 'resources')
  fs.rmSync(path.join(resourcesDir, 'default_app.asar'), { force: true })
  const appPayload = path.join(resourcesDir, 'app')
  fs.cpSync(payloadDir, appPayload, { recursive: true })

  fs.accessSync(path.join(appDir, `${productName}.exe`))
  fs.accessSync(path.join(appPayload, 'dist/index.html'))
  fs.accessSync(path.join(appPayload, 'desktop/main.cjs'))
  fs.accessSync(path.join(appPayload, 'node_modules/ssh2/package.json'))

  const label = targetLabels[`win32-${arch}`] || `Windows-${arch}-安装包`
  const outExe = path.join(outDir, `${archivePrefix}-${label}.exe`)
  fs.rmSync(outExe, { force: true })

  const nsiPath = path.join(targetDir, 'installer.nsi')
  fs.writeFileSync(nsiPath, buildNsisScript({ appDir, icoPath, outExe }), 'utf8')
  run('makensis', [nsiPath])

  return outExe
}

async function main() {
  const { outDir, copyToDir, targets } = parseArgs(process.argv.slice(2))
  const stagingDir = fs.mkdtempSync(path.join(os.tmpdir(), 'yoyong-ssh-package-all-'))

  try {
    run('npm', ['run', 'build'])
    const payloadDir = preparePayload(stagingDir)
    const { icnsPath, icoPath } = generateIcons(stagingDir)

    fs.mkdirSync(outDir, { recursive: true })
    const artifacts = []
    for (const target of targets) {
      if (target === 'macos-arm64') {
        artifacts.push(await packageMacTarget('arm64', payloadDir, icnsPath, stagingDir, outDir))
      } else if (target === 'macos-x64') {
        artifacts.push(await packageMacTarget('x64', payloadDir, icnsPath, stagingDir, outDir))
      } else if (target === 'win32-x64') {
        artifacts.push(await packageWindowsTarget('x64', payloadDir, icoPath, stagingDir, outDir))
      }
    }

    if (copyToDir) {
      fs.mkdirSync(copyToDir, { recursive: true })
      for (const src of artifacts) {
        const dest = path.join(copyToDir, path.basename(src))
        fs.copyFileSync(src, dest)
        console.log('已复制到：' + dest)
      }
    }

    for (const file of artifacts) {
      console.log('打包完成：' + file)
    }
  } finally {
    fs.rmSync(stagingDir, { recursive: true, force: true })
  }
}

main().catch((error) => {
  console.error(error)
  process.exit(1)
})
