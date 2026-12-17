// Independent G-specific evidence test. It does not modify product code.
// Run: R3_SUBJECT=<G worktree> node --test r3-G-source-selection.test.mjs
import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { pathToFileURL } from 'node:url'
import test from 'node:test'

const subject = process.env.R3_SUBJECT
const { AccountLoginCookies } = await import(pathToFileURL(join(subject, 'internal/cage/browser-cookies.mjs')).href)
const { ProfileBrowser } = await import(pathToFileURL(join(subject, 'internal/cage/browser-profiles.mjs')).href)
const { DownloadManager } = await import(pathToFileURL(join(subject, 'internal/cage/browser-downloads.mjs')).href)

const GUID_A = '00000000-0000-4000-8000-000000000001'
const GUID_B = '00000000-0000-4000-8000-000000000002'
const GUID_X = '00000000-0000-4000-8000-000000000003'
const PA = 'a1b2c3d4e5f60718293a4b5c'
const PB = 'b1b2c3d4e5f60718293a4b5c'
const sha = p => createHash('sha256').update(readFileSync(p)).digest('hex')
const isFile = p => existsSync(p) && statSync(p).isFile()
const emit = (name, value) => console.log('R3G ' + JSON.stringify({ test: name, ...value }))
const tmp = prefix => mkdtempSync(join(tmpdir(), prefix))

function cdpMock(faults = {}) {
  const calls = []
  const live = new Map()
  let seq = 0
  const cdp = async (method, params = {}) => {
    calls.push({ method, params })
    if (method === 'Target.createBrowserContext') return { browserContextId: 'ctx-' + (++seq) }
    if (method === 'Target.createTarget') {
      const targetId = 'target-' + (++seq)
      for (const [ctx, entry] of live) if (ctx === params.browserContextId) entry.targets.add(targetId)
      return { targetId }
    }
    if (method === 'Browser.setDownloadBehavior') {
      if (faults.allowDownload && params.behavior === 'allowAndName') throw new Error('simulated allowAndName failure')
      return {}
    }
    if (method === 'Target.getTargets') {
      const targetInfos = []
      for (const [ctx, entry] of live) for (const targetId of entry.targets) targetInfos.push({ targetId, browserContextId: ctx, type: 'page' })
      return { targetInfos }
    }
    if (method === 'Target.disposeBrowserContext') { live.delete(params.browserContextId); return {} }
    return {}
  }
  return { cdp, calls, live }
}
function newBrowser(dir, cdp, faults = {}) {
  return new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, 'cookies-' + Math.random().toString(16).slice(2))), {
    downloadBase: join(dir, 'downloads'), navigateWait: 5, ...faults,
  })
}
function staged(calls) {
  return calls.filter(c => c.method === 'Browser.setDownloadBehavior' && c.params.behavior === 'allowAndName').map(c => c.params.downloadPath)
}
function manifest(dir, records) {
  mkdirSync(join(dir, 'Downloads'), { recursive: true })
  writeFileSync(join(dir, 'download-state.json'), JSON.stringify(records))
}
function failedRecord(id, name = 'report.txt') {
  return { id, name, state: 'failed', receivedBytes: 5, totalBytes: 5, updatedAt: '2026-12-17T00:00:00.000Z', sourceReady: true }
}

test('shared-root GUID staging: A/B swap leaves cancelled GUID file, deletes only profile dir', async () => {
  for (const firstCancel of [true, false]) {
    const dir = tmp('r3g-swap-')
    try {
      const { cdp, calls } = cdpMock()
      const b = newBrowser(dir, cdp)
      const activate = async () => 'sid'
      await b.open({ id: PA, startup_urls: ['https://example.test/a'] }, activate)
      await b.open({ id: PB, startup_urls: ['https://example.test/b'] }, activate)
      const paths = staged(calls)
      assert.equal(paths.length, 2)
      assert.equal(paths[0], paths[1], 'G must use one shared download root')
      const root = paths[0]
      mkdirSync(root, { recursive: true })
      const fileA = join(root, GUID_A), fileB = join(root, GUID_B)
      writeFileSync(fileA, 'A-内容-0001')
      writeFileSync(fileB, 'B-内容-0002')
      const hashA = sha(fileA), hashB = sha(fileB)
      const cancelled = firstCancel ? PA : PB
      const completed = firstCancel ? PB : PA
      const cancelledFile = firstCancel ? fileA : fileB
      const completedFile = firstCancel ? fileB : fileA
      const cancelledProfileDir = join(b.downloadBase, 'profile-' + cancelled)
      mkdirSync(cancelledProfileDir, { recursive: true })
      writeFileSync(join(cancelledProfileDir, 'profile-marker'), cancelled)
      const before = [fileA, fileB, join(cancelledProfileDir, 'profile-marker')]
      await Promise.all([
        b.remove(cancelled),
        b.close(completed, { persistCookies: true }).catch(() => {}),
      ])
      const deleted = before.filter(p => !existsSync(p) || !isFile(p))
      const after = {
        cancelledFileExists: isFile(cancelledFile),
        completedFileExists: isFile(completedFile),
        completedSha256: isFile(completedFile) ? sha(completedFile) : '',
        cancelledProfileDirExists: existsSync(cancelledProfileDir),
      }
      emit('shared-root-swap', {
        order: firstCancel ? 'A-cancels-B-completes' : 'B-cancels-A-completes',
        sharedPath: root,
        files: { A: fileA, B: fileB },
        hashes: { A: hashA, B: hashB },
        deletedObjects: deleted,
        after,
        leftovers: isFile(cancelledFile) ? [cancelledFile] : [],
        disposeCalls: calls.filter(c => c.method === 'Target.disposeBrowserContext').map(c => c.params),
      })
      assert.equal(after.completedFileExists, true)
      assert.equal(after.completedSha256, firstCancel ? hashB : hashA)
      assert.equal(after.cancelledFileExists, true, 'G leaves cancelled GUID file in shared root')
      assert.equal(after.cancelledProfileDirExists, false, 'G removes only the profile marker dir')
    } finally { rmSync(dir, { recursive: true, force: true }) }
  }
})

test('two duplicate display numbers in G still share one GUID root but keep distinct GUID files', async () => {
  const dir = tmp('r3g-number-')
  try {
    const { cdp, calls } = cdpMock()
    const b = newBrowser(dir, cdp)
    const first = await b.open({ id: PA, number: 7, startup_urls: ['https://example.test/a'] }, async () => 'sid')
    const second = await b.open({ id: PB, number: 7, startup_urls: ['https://example.test/b'] }, async () => 'sid')
    const paths = staged(calls)
    assert.equal(paths[0], paths[1])
    mkdirSync(paths[0], { recursive: true })
    const fA = join(paths[0], GUID_A), fB = join(paths[0], GUID_B)
    writeFileSync(fA, 'A'); writeFileSync(fB, 'B')
    emit('duplicate-display-number', {
      sharedPath: paths[0],
      first: { profileId: PA, displayNumber: 7, tab_id: first.tab_id, guid: GUID_A, sha256: sha(fA) },
      second: { profileId: PB, displayNumber: 7, tab_id: second.tab_id, guid: GUID_B, sha256: sha(fB) },
      contexts: calls.filter(c => c.method === 'Target.createBrowserContext').map(c => c.params),
    })
    assert.notEqual(first.tab_id, second.tab_id)
    assert.notEqual(sha(fA), sha(fB))
  } finally { rmSync(dir, { recursive: true, force: true }) }
})

test('G browser restart keeps the same shared download root', async () => {
  const dir = tmp('r3g-restart-')
  try {
    const collect = async () => {
      const { cdp, calls } = cdpMock()
      const b = newBrowser(dir, cdp)
      await b.open({ id: PA, startup_urls: ['https://example.test/a'] }, async () => 'sid')
      await b.open({ id: PB, startup_urls: ['https://example.test/b'] }, async () => 'sid')
      return staged(calls)
    }
    const before = await collect(), after = await collect()
    emit('browser-restart', { before, after, identical: JSON.stringify(before) === JSON.stringify(after) })
    assert.deepEqual(after, before)
    assert.equal(before[0], before[1])
  } finally { rmSync(dir, { recursive: true, force: true }) }
})

test('same display name distinct GUID: source lookup and discard after restart', async () => {
  const dir = tmp('r3g-distinct-')
  try {
    const opts = { directory: dir, save: async () => { throw new Error('simulated unavailable workspace') } }
    const m = new DownloadManager(opts)
    m.begin(GUID_A, 'report.txt')
    m.begin(GUID_B, 'report.txt')
    mkdirSync(join(dir, 'Downloads'), { recursive: true })
    const fA = join(dir, 'Downloads', GUID_A), fB = join(dir, 'Downloads', GUID_B)
    writeFileSync(fA, 'A'); writeFileSync(fB, 'B')
    m.progress({ guid: GUID_A, state: 'completed', receivedBytes: 1, totalBytes: 1 })
    m.progress({ guid: GUID_B, state: 'completed', receivedBytes: 1, totalBytes: 1 })
    await m.queue
    const before = { A: sha(fA), B: sha(fB) }
    const restarted = new DownloadManager(opts)
    const sourceA = restarted.sourceFile(GUID_A), sourceB = restarted.sourceFile(GUID_B)
    const selected = { A: { path: sourceA, sha256: sha(sourceA) }, B: { path: sourceB, sha256: sha(sourceB) } }
    const result = restarted.discard(GUID_A)
    const after = { A_deleted: !isFile(fA), B_exists: isFile(fB), B_sha256: isFile(fB) ? sha(fB) : '' }
    emit('distinct-ids', { before, selected, discardResult: result, deletedObject: fA, after })
    assert.equal(selected.A.sha256, before.A)
    assert.equal(selected.B.sha256, before.B)
    assert.deepEqual(result, { ok: true })
    assert.equal(after.A_deleted, true)
    assert.equal(after.B_sha256, before.B)
  } finally { rmSync(dir, { recursive: true, force: true }) }
})

test('G artificial duplicate GUID in two profile dirs: read refused but discard still accepted', async () => {
  const dir = tmp('r3g-dup-profiles-')
  try {
    const opts = { directory: dir, save: async () => { throw new Error('must not save ambiguous source') } }
    mkdirSync(join(dir, 'Downloads'), { recursive: true })
    manifest(dir, [failedRecord(GUID_X)])
    const fA = join(dir, 'profile-' + 'a'.repeat(24), GUID_X)
    const fB = join(dir, 'profile-' + 'b'.repeat(24), GUID_X)
    mkdirSync(dirname(fA), { recursive: true }); mkdirSync(dirname(fB), { recursive: true })
    writeFileSync(fA, 'A'); writeFileSync(fB, 'B')
    const before = { A: sha(fA), B: sha(fB) }
    const m = new DownloadManager(opts)
    let readRefused = false, read = ''
    try { read = readFileSync(m.sourceFile(GUID_X), 'utf8') } catch { readRefused = true }
    let discardThrew = false, discardResult = null
    try { discardResult = m.discard(GUID_X) } catch { discardThrew = true }
    const after = { A_exists: isFile(fA), B_exists: isFile(fB), A: isFile(fA) ? sha(fA) : '', B: isFile(fB) ? sha(fB) : '' }
    const preserved = after.A === before.A && after.B === before.B
    const policyPass = readRefused && discardThrew && preserved
    emit('duplicate-in-profiles', {
      artificial: true, before, read, readRefused, discardThrew, discardResult,
      deletedObjects: [], after, preserved, policyPass,
    })
    assert.equal(policyPass, true, 'ambiguous duplicate must refuse read and delete while preserving both files')
  } finally { rmSync(dir, { recursive: true, force: true }) }
})

test('G artificial duplicate GUID in shared root and profile dir: root file deleted, profile file kept', async () => {
  const dir = tmp('r3g-dup-root-')
  try {
    const opts = { directory: dir, save: async () => { throw new Error('must not save ambiguous source') } }
    mkdirSync(join(dir, 'Downloads'), { recursive: true })
    manifest(dir, [failedRecord(GUID_X)])
    const rootFile = join(dir, 'Downloads', GUID_X)
    const profileFile = join(dir, 'profile-' + 'a'.repeat(24), GUID_X)
    writeFileSync(rootFile, 'A')
    mkdirSync(dirname(profileFile), { recursive: true })
    writeFileSync(profileFile, 'B')
    const before = { root: sha(rootFile), profile: sha(profileFile) }
    const m = new DownloadManager(opts)
    let readRefused = false, read = ''
    try { read = readFileSync(m.sourceFile(GUID_X), 'utf8') } catch { readRefused = true }
    let discardThrew = false, discardResult = null
    try { discardResult = m.discard(GUID_X) } catch { discardThrew = true }
    const after = {
      root_exists: isFile(rootFile), profile_exists: isFile(profileFile),
      root: isFile(rootFile) ? sha(rootFile) : '', profile: isFile(profileFile) ? sha(profileFile) : '',
    }
    const preserved = after.root === before.root && after.profile === before.profile
    const policyPass = readRefused && discardThrew && preserved
    emit('duplicate-in-root', {
      artificial: true, before, read, readRefused, discardThrew, discardResult,
      deletedObjects: isFile(rootFile) ? [] : [rootFile], after, preserved, policyPass,
    })
    assert.equal(policyPass, true, 'ambiguous duplicate must refuse read and delete while preserving both files')
  } finally { rmSync(dir, { recursive: true, force: true }) }
})

test('G download setup failure is resolved without isolation/denied markers', async () => {
  const dir = tmp('r3g-fail-')
  try {
    const { cdp } = cdpMock({ allowDownload: true })
    const b = newBrowser(dir, cdp)
    let opened = null, rejected = false
    try { opened = await b.open({ id: PA, startup_urls: ['https://example.test/a'] }, async () => 'sid') } catch { rejected = true }
    const observed = { rejected, opened }
    emit('download-failure', observed)
    assert.equal(rejected || opened?.downloads_isolated === false || opened?.downloads_denied === true, true,
      'G must reject or mark the failed download setup')
  } finally { rmSync(dir, { recursive: true, force: true }) }
})
