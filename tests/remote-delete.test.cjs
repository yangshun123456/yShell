const test = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const vm = require('node:vm')

const mainSource = fs.readFileSync(path.join(__dirname, '../desktop/main.cjs'), 'utf8')

function loadDeleteHelpers({ lstatMap = {}, readdirMap = {}, execFn, existsFn, unlinkFn, rmdirFn } = {}) {
  const sftpCalls = []
  const execCalls = []
  const context = {
    posix: path.posix,
    quote: str => "'" + String(str).replaceAll("'", "'\\''") + "'",
    call: async (_sftp, method, ...args) => {
      sftpCalls.push({ method, args })
      if (method === 'lstat') {
        const entry = lstatMap[args[0]]
        if (!entry) throw Object.assign(Error('ENOENT'), { code: 2 })
        return entry
      }
      if (method === 'readdir') return readdirMap[args[0]] || []
      if (method === 'unlink') return unlinkFn ? unlinkFn(args[0]) : undefined
      if (method === 'rmdir') return rmdirFn ? rmdirFn(args[0]) : undefined
      throw Error('unexpected method ' + method)
    },
    exec: async (_s, cmd) => {
      execCalls.push(cmd)
      if (execFn) return execFn(cmd)
      return ''
    },
    exists: async (_s, p) => (existsFn ? existsFn(p) : true)
  }
  vm.createContext(context)
  const slice = mainSource.slice(
    mainSource.indexOf('async function deleteRemoteEntry('),
    mainSource.indexOf('function stepDestination(')
  )
  vm.runInContext(`${slice}\nthis.deleteRemoteEntry=deleteRemoteEntry;this.deleteRemoteFast=deleteRemoteFast;`, context)
  return {
    sftpCalls,
    execCalls,
    deleteRemoteEntry: context.deleteRemoteEntry,
    deleteRemoteFast: context.deleteRemoteFast
  }
}

test('deleteRemoteFast unlinks single files directly via SFTP without exec', async () => {
  const deleted = []
  const { sftpCalls, execCalls, deleteRemoteFast } = loadDeleteHelpers({
    lstatMap: { '/tmp/app.log': { isDirectory: () => false } }
  })

  await deleteRemoteFast({ sftp: {} }, '/tmp/app.log', p => deleted.push(p))
  assert.deepEqual(execCalls, [])
  assert.deepEqual(
    sftpCalls.map(c => c.method),
    ['lstat', 'unlink']
  )
  assert.deepEqual(deleted, ['/tmp/app.log'])
})

test('deleteRemoteFast deletes directories in one escaped rm -rf exec call', async () => {
  const deleted = []
  const { sftpCalls, execCalls, deleteRemoteFast } = loadDeleteHelpers({
    lstatMap: { "/opt/dir with space/a'b": { isDirectory: () => true } }
  })

  await deleteRemoteFast({ sftp: {} }, "/opt/dir with space/a'b", p => deleted.push(p))
  assert.deepEqual(execCalls, ["rm -rf -- '/opt/dir with space/a'\\''b'"])
  assert.deepEqual(
    sftpCalls.map(c => c.method),
    ['lstat']
  )
  assert.deepEqual(deleted, ["/opt/dir with space/a'b"])
})

test('deleteRemoteFast propagates permission errors without falling back to slow traversal', async () => {
  const { sftpCalls, deleteRemoteFast } = loadDeleteHelpers({
    lstatMap: { '/root/locked': { isDirectory: () => true } },
    execFn: async () => {
      throw Error('rm: cannot remove /root/locked: Permission denied')
    }
  })

  await assert.rejects(
    deleteRemoteFast({ sftp: {} }, '/root/locked', () => {}),
    err => err.remotePath === '/root/locked' && /Permission denied/i.test(err.message)
  )
  assert.equal(
    sftpCalls.some(c => c.method === 'readdir'),
    false
  )
})

test('deleteRemoteFast falls back to concurrent SFTP deletion without redundant lstat when exec is disabled', async () => {
  const deleted = []
  let activeUnlinks = 0
  let maxConcurrentUnlinks = 0

  const files = Array.from({ length: 24 }, (_, i) => ({
    filename: `f${i}.txt`,
    attrs: { isDirectory: () => false }
  }))
  const subFiles = [
    { filename: 'nested.js', attrs: { isDirectory: () => false } }
  ]

  const { sftpCalls, deleteRemoteFast } = loadDeleteHelpers({
    lstatMap: { '/var/www/site': { isDirectory: () => true } },
    readdirMap: {
      '/var/www/site': [
        { filename: '.', attrs: { isDirectory: () => true } },
        { filename: '..', attrs: { isDirectory: () => true } },
        ...files,
        { filename: 'sub', attrs: { isDirectory: () => true } }
      ],
      '/var/www/site/sub': subFiles
    },
    execFn: async () => {
      throw Error('exec disabled for sftp-only account')
    },
    existsFn: async () => true,
    unlinkFn: async () => {
      activeUnlinks++
      maxConcurrentUnlinks = Math.max(maxConcurrentUnlinks, activeUnlinks)
      await new Promise(resolve => setTimeout(resolve, 10))
      activeUnlinks--
    }
  })

  await deleteRemoteFast({ sftp: {} }, '/var/www/site', p => deleted.push(p))

  // Only the single initial lstat on the target root; zero lstat calls on readdir children!
  const lstatCount = sftpCalls.filter(c => c.method === 'lstat').length
  assert.equal(lstatCount, 1)
  assert.ok(maxConcurrentUnlinks > 1, `expected concurrent unlinks > 1, got ${maxConcurrentUnlinks}`)
  assert.equal(deleted.length, 24 + 1 + 2)
  assert.equal(deleted.at(-1), '/var/www/site')
})
