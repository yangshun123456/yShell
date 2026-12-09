const fs = require('node:fs')
const path = require('node:path')
const os = require('node:os')
const { execFileSync } = require('node:child_process')

const root = path.resolve(__dirname, '..')
if (process.platform !== 'darwin') {
  throw new Error('请在 macOS 上运行此 Wails 打包命令')
}

const pkg = require(path.join(root, 'package.json'))
const wailsCfg = require(path.join(root, 'wails.json'))
const productName = pkg.productName
const wailsAppName = wailsCfg.name || productName
const wailsExecName = wailsCfg.outputfilename || productName
const archivePrefix = `yShell-${pkg.version}`
const archLabels = {
  arm64: 'macOS-Apple芯片-arm64',
  amd64: 'macOS-Intel芯片-x64',
  universal: 'macOS-通用芯片-universal'
}

function parseArgs(argv) {
  let arch = 'arm64'
  let outDir = path.join(root, 'release')
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === '--arch' && argv[i + 1]) {
      arch = argv[i + 1].trim()
      i += 1
    } else if (argv[i] === '--out' && argv[i + 1]) {
      outDir = path.resolve(argv[i + 1])
      i += 1
    }
  }
  if (!archLabels[arch]) {
    throw new Error(`不支持的架构 "${arch}"，可选值：${Object.keys(archLabels).join(', ')}`)
  }
  return { arch, outDir }
}

function resolveWailsBin() {
  const candidates = [
    path.join(os.homedir(), 'go/bin/wails'),
    '/opt/homebrew/bin/wails',
    '/usr/local/bin/wails'
  ]
  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) return candidate
  }
  return 'wails'
}

function run(command, args, options = {}) {
  const env = {
    ...process.env,
    PATH: `${path.join(os.homedir(), 'go/bin')}:${process.env.PATH || ''}`,
    ...options.env
  }
  return execFileSync(command, args, { cwd: root, stdio: 'inherit', ...options, env })
}

function main() {
  const { arch, outDir } = parseArgs(process.argv.slice(2))
  const buildIcon = path.join(root, 'build/appicon.png')
  const brandIcon = path.join(root, 'public/brand.png')
  if (!fs.existsSync(buildIcon) && fs.existsSync(brandIcon)) {
    fs.mkdirSync(path.dirname(buildIcon), { recursive: true })
    fs.copyFileSync(brandIcon, buildIcon)
  }

  const wailsBin = resolveWailsBin()
  run(wailsBin, ['build', '-platform', `darwin/${arch}`, '-clean'])

  const candidateApps = [
    path.join(root, 'build/bin', `${wailsAppName}.app`),
    path.join(root, 'build/bin', `${productName}.app`)
  ]
  const builtApp = candidateApps.find(p => fs.existsSync(p))
  if (!builtApp) {
    throw new Error(`未找到 Wails 编译输出：${candidateApps.join(' 或 ')}`)
  }

  const stagingDir = fs.mkdtempSync(path.join(os.tmpdir(), 'yoyong-wails-dmg-'))
  try {
    const dmgRoot = path.join(stagingDir, 'dmg')
    fs.mkdirSync(dmgRoot, { recursive: true })
    const stagedApp = path.join(dmgRoot, `${productName}.app`)
    run('/usr/bin/ditto', [builtApp, stagedApp])

    const mainBinary = path.join(stagedApp, 'Contents/MacOS', wailsExecName)
    run('/usr/bin/file', [mainBinary])

    run('/usr/bin/codesign', ['--force', '--deep', '--sign', '-', stagedApp])
    run('/usr/bin/codesign', ['--verify', '--deep', '--strict', stagedApp])

    fs.symlinkSync('/Applications', path.join(dmgRoot, 'Applications'))

    fs.mkdirSync(outDir, { recursive: true })
    const outDmg = path.join(outDir, `${archivePrefix}-${archLabels[arch]}.dmg`)
    fs.rmSync(outDmg, { force: true })
    run('/usr/bin/hdiutil', [
      'create',
      '-volname',
      productName,
      '-srcfolder',
      dmgRoot,
      '-ov',
      '-format',
      'ULMO',
      outDmg
    ])
    console.log('Wails 打包完成：' + outDmg)
  } finally {
    fs.rmSync(stagingDir, { recursive: true, force: true })
  }
}

main()
