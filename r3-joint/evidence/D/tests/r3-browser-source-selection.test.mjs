// Independent evidence test. It does not modify product code.
// Run: R3_SUBJECT=<subject worktree> node --test r3-browser-source-selection.test.mjs
import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { basename, dirname, join } from 'node:path'
import { pathToFileURL } from 'node:url'
import test from 'node:test'
const { AccountLoginCookies } = await import(pathToFileURL(join(process.env.R3_SUBJECT, 'internal/cage/browser-cookies.mjs')).href)
const { ProfileBrowser } = await import(pathToFileURL(join(process.env.R3_SUBJECT, 'internal/cage/browser-profiles.mjs')).href)
const { DownloadManager } = await import(pathToFileURL(join(process.env.R3_SUBJECT, 'internal/cage/browser-downloads.mjs')).href)

const A = '00000000-0000-4000-8000-000000000001'
const B = '00000000-0000-4000-8000-000000000002'
const C = '00000000-0000-4000-8000-000000000003'
const PA = 'a1b2c3d4e5f60718293a4b5c'
const PB = 'b1b2c3d4e5f60718293a4b5c'
const sha = p => createHash('sha256').update(readFileSync(p)).digest('hex')
const exists = p => existsSync(p) && statSync(p).isFile()
const emit = (name, value) => console.log('R3EXTRA ' + JSON.stringify({ test: name, ...value }))

function tmp(prefix) {
  return mkdtempSync(join(tmpdir(), prefix))
}
function fixture(root, id, payload) {
  const dir = join(root, 'Downloads')
  mkdirSync(dir, { recursive: true })
  const path = join(dir, id)
  writeFileSync(path, payload)
  return path
}
function manifest(root, records) {
  mkdirSync(join(root, 'Downloads'), { recursive: true })
  writeFileSync(join(root, 'download-state.json'), JSON.stringify(records))
}
function failedRecord(id, name = 'report.txt') {
  return { id, name, state: 'failed', receivedBytes: 5, totalBytes: 5, updatedAt: '2026-12-17T00:00:00.000Z', sourceReady: true }
}
function cdpMock(faults = {}) {
  const calls = []
  const live = new Map()
  let seq = 0
  const cdp = async (method, params = {}, sessionId, timeout) => {
    calls.push({ method, params, sessionId, timeout })
    if (method === 'Target.createBrowserContext') return { browserContextId: 'ctx-' + (++seq) }
    if (method === 'Target.createTarget') {
      const targetId = 'target-' + (++seq)
      for (const [ctx, entry] of live) if (ctx === params.browserContextId) entry.targets.add(targetId)
      return { targetId }
    }
    if (method === 'Browser.setDownloadBehavior') {
      if (faults.allowDownload && params.behavior !== 'deny') throw new Error('simulated allowAndName failure')
      if (faults.denyDownload && params.behavior === 'deny') throw new Error('simulated deny failure')
      return {}
    }
    if (method === 'Target.getTargets') {
      const targetInfos = []
      for (const [ctx, entry] of live) for (const targetId of entry.targets) targetInfos.push({ targetId, browserContextId: ctx, type: 'page' })
      return { targetInfos }
    }
    if (method === 'Target.disposeBrowserContext') {
      live.delete(params.browserContextId)
      return {}
    }
    return {}
  }
  return { cdp, calls, live }
}
function browser(dir, cdp, faults = {}) {
  return new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, 'cookies-' + Math.random().toString(16).slice(2))), {
    downloadBase: join(dir, 'downloads'), navigateWait: 5, ...faults,
  })
}
function stagedPaths(calls) {
  return calls.filter(c => c.method === 'Browser.setDownloadBehavior' && c.params.behavior === 'allowAndName').map(c => c.params.downloadPath)
}

test('browser-profile deletion object and checksums in A/B swap', async () => {
  for (const firstCancel of [true, false]) {
    const dir = tmp('r3extra-swap-')
    try {
      const { cdp, calls } = cdpMock()
      const b = browser(dir, cdp)
      const activate = async () => 'sid'
      await b.open({ id: PA, startup_urls: ['https://example.test/a'] }, activate)
      await b.open({ id: PB, startup_urls: ['https://example.test/b'] }, activate)
      const paths = stagedPaths(calls)
      assert.equal(paths.length, 2)
      for (const p of paths) mkdirSync(p, { recursive: true })
      const fileA = join(paths[0], 'same-name.bin')
      const fileB = join(paths[1], 'same-name.bin')
      writeFileSync(fileA, 'A-内容-0001')
      writeFileSync(fileB, 'B-内容-0002')
      const hashA = sha(fileA), hashB = sha(fileB)
      assert.notEqual(hashA, hashB)
      const contexts = calls.filter(c => c.method === 'Target.createBrowserContext').map(c => c.params)
      const ids = [PA, PB]
      const cancelled = firstCancel ? PA : PB
      const completed = firstCancel ? PB : PA
      const cancelledFile = firstCancel ? fileA : fileB
      const completedFile = firstCancel ? fileB : fileA
      const before = [fileA, fileB]
      await Promise.all([
        b.remove(cancelled),
        b.close(completed, { persistCookies: true }).catch(() => {}),
      ])
      const after = before.filter(exists)
      const deleted = before.filter(p => !exists(p))
      const leftovers = []
      const cancelledHash = firstCancel ? hashA : hashB
      for (const root of new Set(paths)) {
        if (!existsSync(root)) continue
        for (const entry of readdirSyncSafe(root)) {
          const p = join(root, entry)
          if (exists(p) && sha(p) === cancelledHash) leftovers.push(p)
        }
      }
      emit('swap', {
        order: firstCancel ? 'A-cancels-B-completes' : 'B-cancels-A-completes',
        stagedPaths: paths, contexts, profileIds: ids,
        hashes: { A: hashA, B: hashB },
        deletedFiles: deleted, preservedFiles: after,
        cancelledDownloadDir: join(b.downloadBase, 'profile-' + cancelled),
        cancelledDirExistsAfter: existsSync(join(b.downloadBase, 'profile-' + cancelled)),
        completedDirExistsAfter: existsSync(join(b.downloadBase, 'profile-' + completed)),
        leftovers,
        disposeCalls: calls.filter(c => c.method === 'Target.disposeBrowserContext').map(c => c.params),
      })
      assert.equal(exists(completedFile), true, 'completed file vanished')
      assert.equal(sha(completedFile), firstCancel ? hashB : hashA)
      assert.equal(exists(cancelledFile), false, 'cancelled staged file should be removed with its profile dir')
      assert.equal(leftovers.length, 0)
    } finally { rmSync(dir, { recursive: true, force: true }) }
  }
})

function readdirSyncSafe(p) {
  try { return readdirSync(p) } catch { return [] }
}

test('duplicate display number across two distinct profiles stays isolated', async () => {
  const dir = tmp('r3extra-number-')
  try {
    const { cdp, calls } = cdpMock()
    const b = browser(dir, cdp)
    const activate = async () => 'sid'
    const first = await b.open({ id: PA, number: 7, startup_urls: ['https://example.test/a'] }, activate)
    const second = await b.open({ id: PB, number: 7, startup_urls: ['https://example.test/b'] }, activate)
    const paths = stagedPaths(calls)
    assert.equal(paths.length, 2)
    assert.notEqual(paths[0], paths[1])
    for (const p of paths) mkdirSync(p, { recursive: true })
    const fileA = join(paths[0], 'same-name.bin'), fileB = join(paths[1], 'same-name.bin')
    writeFileSync(fileA, 'A'), writeFileSync(fileB, 'B')
    emit('duplicate-display-number', {
      first: { profileId: PA, displayNumber: 7, tab_id: first.tab_id, path: paths[0], sha256: sha(fileA) },
      second: { profileId: PB, displayNumber: 7, tab_id: second.tab_id, path: paths[1], sha256: sha(fileB) },
      contexts: calls.filter(c => c.method === 'Target.createBrowserContext').map(c => c.browserContextId),
    })
    assert.equal(first.reused, undefined)
    assert.equal(second.reused, undefined)
    assert.notEqual(first.tab_id, second.tab_id)
  } finally { rmSync(dir, { recursive: true, force: true }) }
})

test('browser restart keeps deterministic per-profile download paths', async () => {
  const dir = tmp('r3extra-restart-')
  try {
    const collect = async () => {
      const { cdp, calls } = cdpMock()
      const b = browser(dir, cdp)
      await b.open({ id: PA, startup_urls: ['https://example.test/a'] }, async () => 'sid')
      await b.open({ id: PB, startup_urls: ['https://example.test/b'] }, async () => 'sid')
      await b.close(PA, { persistCookies: false }).catch(() => {})
      await b.close(PB, { persistCookies: false }).catch(() => {})
      return stagedPaths(calls)
    }
    const before = await collect()
    const after = await collect()
    emit('browser-restart', { before, after, identical: JSON.stringify(before) === JSON.stringify(after) })
    assert.deepEqual(after, before)
  } finally { rmSync(dir, { recursive: true, force: true }) }
})

test('same filename with distinct ids: JavaScript source lookup and manager delete after restart', async () => {
  const dir = tmp('r3extra-distinct-')
  try {
    const opts = { directory: dir, save: async () => { throw new Error('simulated unavailable workspace') } }
    const manager = new DownloadManager(opts)
    manager.begin(A, 'report.txt')
    manager.begin(B, 'report.txt')
    writeFileSync(fixture(dir, A, 'A'), 'A')
    writeFileSync(fixture(dir, B, 'B'), 'B')
    manager.progress({ guid: A, state: 'completed', receivedBytes: 1, totalBytes: 1 })
    manager.progress({ guid: B, state: 'completed', receivedBytes: 1, totalBytes: 1 })
    await manager.queue
    const expectedA = join(dir, 'Downloads', A), expectedB = join(dir, 'Downloads', B)
    const before = { A: { path: expectedA, sha256: sha(expectedA) }, B: { path: expectedB, sha256: sha(expectedB) } }
    const restarted = new DownloadManager(opts)
    const sourceA = restarted.sourceFile(A), sourceB = restarted.sourceFile(B)
    const selected = { A: { path: sourceA, sha256: sha(sourceA) }, B: { path: sourceB, sha256: sha(sourceB) } }
    const discardResult = restarted.discard(A)
    const after = { A_exists: exists(expectedA), B_exists: exists(expectedB), B_sha256: exists(expectedB) ? sha(expectedB) : '' }
    emit('distinct-ids', { before, selected, discardResult, after })
    assert.equal(sourceA, expectedA)
    assert.equal(sourceB, expectedB)
    assert.equal(selected.A.sha256, before.A.sha256)
    assert.equal(selected.B.sha256, before.B.sha256)
    assert.deepEqual(discardResult, { ok: true })
    assert.equal(after.A_exists, false)
    assert.equal(after.B_exists, true)
    assert.equal(after.B_sha256, before.B.sha256)
  } finally { rmSync(dir, { recursive: true, force: true }) }
})

test('artificial duplicate GUID in two profile dirs must refuse read/save/delete and preserve both candidates', async () => {
  const dir = tmp('r3extra-dup-profiles-')
  try {
    const opts = { directory: dir, save: async () => { throw new Error('must not save ambiguous source') } }
    mkdirSync(join(dir, 'Downloads'), { recursive: true })
    manifest(dir, [failedRecord(C)])
    const fileA = join(dir, 'profile-' + 'a'.repeat(24), C)
    const fileB = join(dir, 'profile-' + 'b'.repeat(24), C)
    mkdirSync(dirname(fileA), { recursive: true }); mkdirSync(dirname(fileB), { recursive: true })
    writeFileSync(fileA, 'A'); writeFileSync(fileB, 'B')
    const before = { A: sha(fileA), B: sha(fileB) }
    const restarted = new DownloadManager(opts)
    let readRefused = false, read = ''
    try { read = readFileSync(restarted.sourceFile(C), 'utf8') } catch { readRefused = true }
    let discardThrew = false, discardResult = null
    try { discardResult = restarted.discard(C) } catch { discardThrew = true }
    const after = { A_exists: exists(fileA), B_exists: exists(fileB), A: exists(fileA) ? sha(fileA) : '', B: exists(fileB) ? sha(fileB) : '' }
    const preserved = after.A === before.A && after.B === before.B
    const policyPass = readRefused && discardThrew && preserved
    emit('duplicate-in-profiles', { artificial: true, before, read, readRefused, discardThrew, discardResult, after, preserved, policyPass })
    assert.equal(policyPass, true, 'ambiguous duplicate must refuse read and delete while preserving both files')
  } finally { rmSync(dir, { recursive: true, force: true }) }
})

test('artificial duplicate GUID in shared root and profile dir must refuse read/save/delete and preserve both candidates', async () => {
  const dir = tmp('r3extra-dup-root-')
  try {
    const opts = { directory: dir, save: async () => { throw new Error('must not save ambiguous source') } }
    mkdirSync(join(dir, 'Downloads'), { recursive: true })
    manifest(dir, [failedRecord(C)])
    const rootFile = fixture(dir, C, 'A')
    const profileFile = join(dir, 'profile-' + 'a'.repeat(24), C)
    mkdirSync(dirname(profileFile), { recursive: true })
    writeFileSync(profileFile, 'B')
    const before = { root: sha(rootFile), profile: sha(profileFile) }
    const restarted = new DownloadManager(opts)
    let readRefused = false, read = ''
    try { read = readFileSync(restarted.sourceFile(C), 'utf8') } catch { readRefused = true }
    let discardThrew = false, discardResult = null
    try { discardResult = restarted.discard(C) } catch { discardThrew = true }
    const after = { root_exists: exists(rootFile), profile_exists: exists(profileFile), root: exists(rootFile) ? sha(rootFile) : '', profile: exists(profileFile) ? sha(profileFile) : '' }
    const preserved = after.root === before.root && after.profile === before.profile
    const policyPass = readRefused && discardThrew && preserved
    emit('duplicate-in-root', { artificial: true, before, read, readRefused, discardThrew, discardResult, after, preserved, policyPass })
    assert.equal(policyPass, true, 'ambiguous duplicate must refuse read and delete while preserving both files')
  } finally { rmSync(dir, { recursive: true, force: true }) }
})

test('download setup failure is honestly marked on this subject', async () => {
  const dir = tmp('r3extra-fail-')
  try {
    const { cdp } = cdpMock({ allowDownload: true })
    const b = browser(dir, cdp)
    let opened, rejected = false
    try { opened = await b.open({ id: PA, startup_urls: ['https://example.test/a'] }, async () => 'sid') } catch { rejected = true }
    emit('download-failure', { rejected, opened: opened ? { downloads_isolated: opened.downloads_isolated, downloads_denied: opened.downloads_denied } : null })
    assert.equal(rejected || opened.downloads_isolated === false || opened.downloads_denied === true, true)
  } finally { rmSync(dir, { recursive: true, force: true }) }
})
