// Use temporary synthetic downloads only. No real browser and no actual user directory.
import { mkdtempSync, mkdirSync, existsSync, readFileSync, writeFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { createHash } from 'node:crypto'
const src = resolve(process.argv[2], 'internal/cage/browser-downloads.mjs')
console.log('browser-downloads.mjs sha256', createHash('sha256').update(readFileSync(src)).digest('hex'))
const { DownloadManager } = await import(pathToFileURL(src))
const first = '00000000-0000-4000-8000-000000000001'
const second = '00000000-0000-4000-8000-000000000002'
let failures = 0
for (const scenario of ['same-name-distinct-ids','duplicate-in-profiles','duplicate-in-root']) {
  const directory = mkdtempSync(join(tmpdir(), 'fictional-files-'))
  try {
    const opts = {directory, save: async () => { throw new Error('simulated unavailable workspace') }}
    const m = new DownloadManager(opts)
    const d = join(directory, 'Downloads')
    const a = join(d, 'profile-' + 'a'.repeat(24))
    const b = join(d, 'profile-' + 'b'.repeat(24))
    mkdirSync(a)
    mkdirSync(b)
    const normal = scenario === 'same-name-distinct-ids'
    const target = join(b, second)
    const other = join(scenario === 'duplicate-in-root' ? d : a, normal ? first : second)
    const complete = id => m.progress({guid:id, state:'completed', receivedBytes:1, totalBytes:1})
    if (normal) m.begin(first, 'report.txt')
    m.begin(second, 'report.txt')
    writeFileSync(target, 'B')
    writeFileSync(other, 'A')
    if (normal) complete(first)
    complete(second)
    await m.queue
    const recovered = new DownloadManager(opts)
    let choice = 'refused'
    try { choice = readFileSync(recovered.sourceFile(second), 'utf8') } catch {}
    let discarded = false
    try { discarded = recovered.discard(second)?.ok === true } catch {}
    const keptOther = existsSync(other)
    const keptTarget = existsSync(target)
    const ok = normal ? choice === 'B' && discarded && keptOther && !keptTarget :
      choice === 'refused' && !discarded && keptOther && keptTarget
    console.log(scenario, 'selected='+choice, 'discardAccepted='+discarded, 'A_retained='+keptOther, 'B_retained='+keptTarget, ok?'PASS':'FAIL')
    if (!ok) failures++
  } finally {
    rmSync(directory, {recursive:true,force:true})
  }
}
process.exitCode = failures ? 1 : 0
