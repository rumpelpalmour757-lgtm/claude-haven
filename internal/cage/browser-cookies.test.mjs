import assert from 'node:assert/strict';
import test from 'node:test';
import { browserCookies } from './browser-cookies.mjs';
import { BrowserVault } from './browser-vault.mjs';

const tab = { targetId: 'tab', url: 'https://sub.example.test/page', browserContextId: 'private-context', incognito: true };
const cookie = (domain, extra = {}) => ({ name: 'session', value: 'fixture-secret', domain, path: '/', expires: -1, session: true, ...extra });

function storage(initial) {
  let cookies = initial;
  const deletions = [];
  const cdp = async (method, params, session) => {
    if (method === 'Storage.getCookies') {
      assert.deepEqual(params, { browserContextId: 'private-context' });
      return { cookies };
    }
    assert.equal(method, 'Network.deleteCookies');
    assert.equal(session, 'sid');
    deletions.push(params);
    cookies = cookies.filter(item => !(item.name === params.name && item.domain === params.domain && item.path === params.path &&
      JSON.stringify(item.partitionKey) === JSON.stringify(params.partitionKey)));
    return {};
  };
  return { cdp, deletions, run: input => browserCookies(cdp, async () => 'sid', tab, { scope: 'all', ...input }) };
}

test('all search results expose selectable keys across pages and batch deletion preserves unmatched cookies', async () => {
  const f = storage([
    ...Array.from({ length: 57 }, (_, i) => cookie('sub.example.test', { name: `batch-${i}` })),
    cookie('sub.example.test', { name: 'unmatched' }),
    cookie('other.test', { name: 'batch-other-site' }),
    cookie('sub.example.test', { name: 'batch-opaque', partitionKeyOpaque: true }),
  ]);
  const result = await f.run({ mode: 'list', scope: 'site', query: 'BATCH-', page: 1 });
  assert.equal(result.total, 58);
  assert.equal(result.cookies.length, 8);
  assert.equal(result.selectableKeys.length, 57);
  assert.equal(new Set(result.selectableKeys).size, 57);
  const after = await f.run({ mode: 'delete-selected', scope: 'site', query: 'BATCH-', page: 1, cookieKeys: result.selectableKeys });
  assert.equal(f.deletions.length, 57);
  assert.equal(after.total, 1);
  assert.equal(after.page, 0);
  assert.deepEqual(after.selectableKeys, []);
  assert.deepEqual((await f.run({ mode: 'list' })).cookies.map(item => item.name).sort(), ['batch-opaque', 'batch-other-site', 'unmatched']);
});

test('batch selection keeps exact paths and partition keys and deduplicates requested keys', async () => {
  const partitionKey = { topLevelSite: 'https://example.test', hasCrossSiteAncestor: true };
  const f = storage([cookie('sub.example.test'), cookie('sub.example.test', { path: '/nested' }), cookie('sub.example.test', { partitionKey })]);
  const { cookies } = await f.run({ mode: 'list' });
  const selected = cookies.filter(item => item.path === '/nested' || item.partitionKey).map(item => item.key);
  const after = await f.run({ mode: 'delete-selected', cookieKeys: [...selected, selected[0]] });
  assert.equal(after.total, 1);
  assert.equal(after.cookies[0].path, '/');
  assert.equal(after.cookies[0].partitionKey, undefined);
  assert.equal(f.deletions.length, 2);
  assert.ok(f.deletions.some(item => item.path === '/nested'));
  assert.ok(f.deletions.some(item => item.partitionKey === partitionKey));
});

test('invalid, stale, out-of-scope or opaque batches fail before deleting any selected cookies', async () => {
  const f = storage([cookie('sub.example.test'), cookie('other.test'), cookie('sub.example.test', { name: 'opaque', partitionKeyOpaque: true })]);
  const { cookies } = await f.run({ mode: 'list' });
  const valid = cookies.find(item => item.name === 'session' && item.domain === 'sub.example.test').key;
  const other = cookies.find(item => item.domain === 'other.test').key;
  const opaque = cookies.find(item => item.partitionKeyOpaque).key;
  for (const cookieKeys of [undefined, [], 'not-an-array', [null], ['bad'], [valid, '0'.repeat(64)], [valid, opaque]]) {
    await assert.rejects(f.run({ mode: 'delete-selected', cookieKeys }));
  }
  await assert.rejects(f.run({ mode: 'delete-selected', scope: 'site', cookieKeys: [valid, other] }), /已变化/);
  await assert.rejects(f.run({ mode: 'delete-selected', query: 'opaque', cookieKeys: [opaque, valid] }), /已变化/);
  await assert.rejects(f.run({ mode: 'delete-selected', url: 'https://previous.test/', cookieKeys: [valid] }), /网页已切换/);
  assert.deepEqual(f.deletions, []);
});

test('a transport failure during a batch reports partial deletion and requests a refresh', async () => {
  const f = storage([cookie('sub.example.test', { name: 'first' }), cookie('sub.example.test', { name: 'second' })]);
  const result = await f.run({ mode: 'list' });
  let attempts = 0;
  const cdp = async (...args) => {
    if (args[0] === 'Network.deleteCookies' && ++attempts === 2) throw new Error('connection closed');
    return f.cdp(...args);
  };
  await assert.rejects(browserCookies(cdp, async () => 'sid', tab, {
    mode: 'delete-selected', scope: 'all', cookieKeys: result.selectableKeys,
  }), /部分 Cookie 可能已删除.*刷新列表/);
  assert.equal(f.deletions.length, 1);
  assert.equal((await f.run({ mode: 'list' })).total, 1);
});

test('site scope includes parent domain cookies and excludes host-only parent and lookalikes', async () => {
  const calls = [];
  const cdp = async (method, params) => {
    calls.push({ method, params });
    return { cookies: [cookie('.example.test'), cookie('example.test'), cookie('sub.example.test'), cookie('.notexample.test'), cookie('other.example.test')] };
  };
  const result = await browserCookies(cdp, async () => 'sid', tab, { mode: 'list', scope: 'site' });
  assert.deepEqual(result.cookies.map(cookie => cookie.domain), ['.example.test', 'sub.example.test']);
  assert.equal(result.incognito, true);
  assert.ok(result.cookies.every(cookie => !('value' in cookie)));
  assert.deepEqual(calls, [{ method: 'Storage.getCookies', params: { browserContextId: 'private-context' } }]);
});

test('opaque partitions refuse site-wide and individual deletion before any mutation', async () => {
  const calls = [];
  const cdp = async method => { calls.push(method); return { cookies: [cookie('sub.example.test'), cookie('sub.example.test', { partitionKeyOpaque: true })] }; };
  const data = await browserCookies(cdp, async () => 'sid', tab, { mode: 'list', scope: 'site' });
  await assert.rejects(browserCookies(cdp, async () => 'sid', tab, { mode: 'delete', scope: 'site', cookieKey: data.cookies.find(cookie => cookie.partitionKeyOpaque).key }), /分区/);
  await assert.rejects(browserCookies(cdp, async () => 'sid', tab, { mode: 'clear', scope: 'site' }), /分区/);
  assert.ok(calls.every(method => method === 'Storage.getCookies'));
});

test('stale page or authorization tabs cannot reach cookie storage', async () => {
  const cdp = () => { throw new Error('must not contact cookie storage'); };
  await assert.rejects(browserCookies(cdp, null, tab, { mode: 'clear', scope: 'all', url: 'https://previous.test/' }), /网页已切换/);
  await assert.rejects(browserCookies(cdp, null, { ...tab, login: true }, { mode: 'list', scope: 'all' }), /不可管理/);
});

test('an omitted page address forwarded as empty still lists cookies', async () => {
  const cdp = async () => ({ cookies: [cookie('sub.example.test')] });
  const data = await browserCookies(cdp, null, tab, { url: '', mode: 'list', scope: 'all', query: '', page: 0 });
  assert.equal(data.cookies.length, 1);
});

test('vault never attaches credential observers to private or authorization tabs', async () => {
  for (const mode of ['incognito', 'login']) {
    const vault = new BrowserVault({ cdp: () => { throw new Error('must not install credential observer'); }, active: () => 'tab', tab: () => ({ [mode]: true }) });
    await vault.attach('tab', 'sid');
    assert.equal(vault.sessions.size, 0);
    await vault.request({ action: 'status', lease: 'f'.repeat(64), tab: 'tab' });
    await assert.rejects(vault.request({ action: 'fill', lease: 'f'.repeat(64), tab: 'tab' }), /网页已切换/);
  }
});

// A cookie store that follows Chromium's CDP conventions: a bare domain is
// host-only, a leading dot is a domain cookie, and a domain on the public
// suffix list is silently stored host-only on that suffix.
function writableStorage(initial, { suffixes = ['co.uk'], reject = () => false, drop = () => false } = {}) {
  let cookies = initial.map(item => ({ ...item }));
  const calls = [];
  const identity = item => JSON.stringify([item.name, item.domain, item.path, item.partitionKey || null]);
  const cdp = async (method, params, session) => {
    calls.push(method);
    if (method === 'Storage.getCookies') {
      assert.deepEqual(params, { browserContextId: 'private-context' });
      return { cookies: cookies.map(item => ({ ...item })) };
    }
    if (method === 'Storage.setCookies') {
      assert.equal(params.browserContextId, 'private-context');
      for (const param of params.cookies) {
        if (reject(param)) throw new Error('Invalid cookie fields');
        const stored = { ...param, session: !param.expires, expires: param.expires || -1, size: param.name.length + param.value.length };
        if (suffixes.includes(param.domain.slice(1))) stored.domain = param.domain.slice(1);
        if (drop(param)) continue;
        cookies = cookies.filter(item => identity(item) !== identity(stored)).concat(stored);
      }
      return {};
    }
    assert.equal(method, 'Network.deleteCookies');
    assert.equal(session, 'sid');
    cookies = cookies.filter(item => !(item.name === params.name && item.domain === params.domain && item.path === params.path &&
      JSON.stringify(item.partitionKey) === JSON.stringify(params.partitionKey)));
    return {};
  };
  const run = (input, target = tab) => browserCookies(cdp, async () => 'sid', target, { scope: 'site', ...input });
  return { cdp, calls, run, cookies: () => cookies };
}
const fresh = (extra = {}) => ({ name: 'added', value: 'fixture-secret', domain: 'sub.example.test', path: '/', secure: true, httpOnly: false, ...extra });

test('set adds host-only and parent-domain cookies in the tab context and never returns values', async () => {
  const f = writableStorage([]);
  const result = await f.run({ mode: 'set', cookie: fresh({ httpOnly: true, sameSite: 'Lax', expires: Date.now() / 1000 + 3600 }) });
  assert.equal(result.total, 1);
  assert.ok(result.cookies.every(item => !('value' in item)));
  await f.run({ mode: 'set', cookie: fresh({ name: 'parent', domain: '.EXAMPLE.test ', secure: false }) });
  const stored = f.cookies();
  assert.deepEqual(stored.map(item => [item.name, item.domain, item.secure, item.sourceScheme]),
    [['added', 'sub.example.test', true, 'Secure'], ['parent', '.example.test', false, 'Secure']]);
  assert.equal(stored[0].httpOnly, true);
  assert.equal(stored[0].sameSite, 'Lax');
  assert.equal(stored[0].session, false);
  assert.equal(stored[1].session, true);
  const insecure = writableStorage([]);
  await insecure.run({ mode: 'set', cookie: fresh({ secure: false }) }, { ...tab, url: 'http://sub.example.test/' });
  assert.equal(insecure.cookies()[0].sourceScheme, 'NonSecure');
});

test('set refuses other sites, public suffix rewrites, prefixes and invalid fields without leaving changes', async () => {
  const f = writableStorage([cookie('other.test')]);
  const refused = [
    [{ domain: 'other.test' }, /当前网站/], [{ domain: '.notexample.test' }, /当前网站/], [{ domain: 'example.test' }, /当前网站/],
    [{ domain: '.test' }, /当前网站/], [{ domain: '.deeper.sub.example.test' }, /当前网站/],
    [{ name: '' }, /名称/], [{ name: 'a=b' }, /名称/], [{ name: ' padded' }, /名称/], [{ name: 'line\nbreak' }, /名称/],
    [{ value: 'a;b' }, /值/], [{ value: 'tab\there' }, /值/], [{ value: 'x'.repeat(4096) }, /4096/],
    [{ path: 'relative' }, /路径/], [{ path: '/' + 'p'.repeat(1024) }, /路径/],
    [{ sameSite: 'Loose' }, /SameSite/], [{ sameSite: 'None', secure: false }, /SameSite=None/],
    [{ expires: Date.now() / 1000 - 1 }, /过期时间/], [{ expires: 'tomorrow' }, /过期时间/],
    [{ name: '__Secure-a', secure: false }, /__Secure-/], [{ name: '__host-a', domain: '.example.test' }, /__Host-/],
    [{ name: '__Host-a', path: '/nested' }, /__Host-/], [{ name: '__Http-a' }, /HttpOnly/],
    [{ partitioned: true }, /分区/], [{ secure: 'yes' }, /无效/],
  ];
  for (const [extra, pattern] of refused) await assert.rejects(f.run({ mode: 'set', cookie: fresh(extra) }), pattern, JSON.stringify(extra));
  await assert.rejects(f.run({ mode: 'set' }), /无效/);
  await assert.rejects(f.run({ mode: 'set', scope: 'all', cookie: fresh() }, { ...tab, url: 'cage://settings#privacy' }), /网站页面/);
  await assert.rejects(f.run({ mode: 'set', cookie: fresh() }, { ...tab, login: true }), /不可管理/);
  await assert.rejects(f.run({ mode: 'set', url: 'https://previous.test/', cookie: fresh() }), /网页已切换/);
  assert.ok(f.calls.every(method => method === 'Storage.getCookies'));
  const ip = writableStorage([]);
  await assert.rejects(ip.run({ mode: 'set', cookie: fresh({ domain: '.0.0.1' }) }, { ...tab, url: 'http://127.0.0.1/' }), /当前网站/);
  const suffix = writableStorage([], { suffixes: ['example.test'] });
  await assert.rejects(suffix.run({ mode: 'set', cookie: fresh({ domain: '.example.test' }) }), /公共后缀/);
  assert.deepEqual(suffix.cookies(), []);
  const dropped = writableStorage([cookie('sub.example.test', { name: 'added' })], { drop: param => param.value === 'dropped' });
  const before = dropped.cookies();
  await assert.rejects(dropped.run({ mode: 'set', cookieKey: (await dropped.run({ mode: 'list' })).cookies[0].key,
    cookie: fresh({ secure: false, value: 'dropped' }) }), /未接受/);
  assert.deepEqual(dropped.cookies(), before);
  const failing = writableStorage([], { reject: () => true });
  await assert.rejects(failing.run({ mode: 'set', cookie: fresh() }), /浏览器拒绝/);
});

test('set edits a listed cookie in place or moves it, and refuses stale, duplicate or partitioned targets', async () => {
  const partitionKey = { topLevelSite: 'https://example.test', hasCrossSiteAncestor: true };
  const f = writableStorage([cookie('sub.example.test', { priority: 'High' }), cookie('sub.example.test', { name: 'taken' }),
    cookie('sub.example.test', { name: 'shared', partitionKey }), cookie('other.test', { name: 'elsewhere' })]);
  const listed = (await f.run({ mode: 'list', scope: 'all' })).cookies;
  const keyOf = name => listed.find(item => item.name === name).key;
  await f.run({ mode: 'set', cookieKey: keyOf('session'), cookie: fresh({ name: 'session', value: 'changed' }) });
  let stored = f.cookies().find(item => item.name === 'session');
  assert.equal(stored.value, 'changed');
  assert.equal(stored.priority, 'High');
  const renamed = await f.run({ mode: 'set', scope: 'all', cookieKey: keyOf('session'), cookie: fresh({ name: 'renamed', path: '/app' }) });
  assert.deepEqual(f.cookies().filter(item => item.domain === 'sub.example.test' && !item.partitionKey).map(item => item.name).sort(), ['renamed', 'taken']);
  assert.equal(renamed.total, 4);
  await assert.rejects(f.run({ mode: 'set', cookieKey: keyOf('session'), cookie: fresh() }), /已变化/);
  await assert.rejects(f.run({ mode: 'set', cookie: fresh({ name: 'taken' }) }), /已存在/);
  await assert.rejects(f.run({ mode: 'set', cookieKey: keyOf('shared'), cookie: fresh({ name: 'shared' }) }), /分区/);
  await assert.rejects(f.run({ mode: 'set', scope: 'all', cookieKey: keyOf('elsewhere'), cookie: fresh({ name: 'elsewhere' }) }), /已变化/);
  await assert.rejects(f.run({ mode: 'set', cookieKey: 'bad', cookie: fresh() }), /已变化/);
  stored = f.cookies().find(item => item.name === 'elsewhere');
  assert.equal(stored.domain, 'other.test');
});

test('wave16: corrupt cookie jar is quarantined, not bricking the profile', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp, writeFile, readdir } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = await mkdtemp(join(tmpdir(), 'wave16-jar-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'a'.repeat(24);
  await jar.save(account, [{ name: 's', value: 'v', domain: 'example.test', path: '/' }]);
  assert.equal((await jar.load(account)).length, 1);
  await writeFile(join(dir, account), Buffer.from('torn'));
  assert.deepEqual(await jar.load(account), []);
  assert.ok((await readdir(dir)).some(name => name.includes('.corrupt-')));
});

test('wave33: key read error does not quarantine a healthy jar', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp, mkdir, readdir, readFile, rename, rm } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = await mkdtemp(join(tmpdir(), 'wave33-key-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'b'.repeat(24);
  await jar.save(account, [{ name: 's', value: 'v', domain: 'example.test', path: '/' }]);
  // Simulate a transient key problem: .key becomes a directory (EISDIR).
  await rename(join(dir, '.key'), join(dir, '.key.bak'));
  await mkdir(join(dir, '.key'));
  await assert.rejects(jar.load(account));
  const names = await readdir(dir);
  assert.ok(names.includes(account), 'healthy jar must stay in place');
  assert.ok(!names.some(name => name.includes('.corrupt-')), 'healthy jar must not be quarantined');
  // Key restored: the original identity loads again.
  await rm(join(dir, '.key'), { recursive: true });
  await rename(join(dir, '.key.bak'), join(dir, '.key'));
  assert.equal((await jar.load(account)).length, 1);
});

test('wave33: concurrent first saves on a fresh directory all succeed', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp, readdir } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  for (let round = 0; round < 30; round++) {
    const dir = await mkdtemp(join(tmpdir(), 'wave33-race-'));
    const jar = new AccountLoginCookies(dir);
    const accounts = Array.from({ length: 8 }, (_, i) => String(i).repeat(24));
    await Promise.all(accounts.map(account =>
      jar.save(account, [{ name: 's', value: account, domain: 'example.test', path: '/' }])));
    for (const account of accounts) assert.equal((await jar.load(account))[0].value, account);
    assert.equal((await readdir(dir)).filter(name => name === '.key').length, 1);
  }
});

test('wave34: missing key does not quarantine healthy jar or cascade on save', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp, readdir, rename } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = await mkdtemp(join(tmpdir(), 'wave34-key-'));
  const jar = new AccountLoginCookies(dir);
  const a = 'a'.repeat(24), b = 'b'.repeat(24);
  await jar.save(a, [{ name: 's', value: 'a', domain: 'example.test', path: '/' }]);
  await jar.save(b, [{ name: 's', value: 'b', domain: 'example.test', path: '/' }]);
  await rename(join(dir, '.key'), join(dir, '.key.bak'));
  await assert.rejects(jar.load(a), (e) => e.code === 'cookie_key_missing');
  await assert.rejects(jar.save(a, []), (e) => e.code === 'cookie_key_missing');
  const names = await readdir(dir);
  assert.ok(names.includes(a) && names.includes(b), 'healthy jars must stay in place');
  assert.ok(!names.some(name => name.includes('.corrupt-')), 'healthy jars must not be quarantined');
  await rename(join(dir, '.key.bak'), join(dir, '.key'));
  assert.equal((await jar.load(a))[0].value, 'a');
  assert.equal((await jar.load(b))[0].value, 'b');
});

test('wave35: load isolates malformed stored cookies, keeps good ones', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = await mkdtemp(join(tmpdir(), 'wave35-load-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'c'.repeat(24);
  await jar.save(account, [
    { name: 'good', value: '1', url: 'https://example.test/', path: '/', secure: true },
    null,
    { name: 'bad', value: '1', url: 'https://example.test/', path: '/', secure: true, sameSite: 'Bogus' },
    { name: 'sp', value: '1', url: 'https://example.test/', path: '/', sameParty: true, secure: false },
    { name: 'old', value: '1', url: 'https://example.test/', path: '/', secure: true, expires: 1000 },
    { name: 'nodomain', value: '1', path: '/' },
  ]);
  assert.deepEqual((await jar.load(account)).map(c => c.name), ['good']);
});

test('wave35: load of new account fails fast when key missing but jars exist', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp, rename } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = await mkdtemp(join(tmpdir(), 'wave35-new-'));
  const jar = new AccountLoginCookies(dir);
  await jar.save('a'.repeat(24), [{ name: 's', value: 'a', domain: 'example.test', path: '/' }]);
  await rename(join(dir, '.key'), join(dir, '.key.bak'));
  await assert.rejects(jar.load('d'.repeat(24)), (e) => e.code === 'cookie_key_missing');
});

test('wave35: serialize rejects sameParty without secure/Lax-or-None and oversize cookies', async () => {
  const { serializeCookies } = await import('./browser-cookies.mjs');
  const base = { name: 's', value: 'v', domain: 'example.test', path: '/', secure: false, httpOnly: false, session: true };
  assert.throws(() => serializeCookies([{ ...base, sameParty: true, secure: false }]), /malformed/);
  assert.throws(() => serializeCookies([{ ...base, sameParty: true, secure: true, sameSite: 'Strict' }]), /malformed/);
  assert.throws(() => serializeCookies([{ ...base, value: 'x'.repeat(5000) }]), /malformed/);
  assert.equal(serializeCookies([{ ...base, sameParty: true, secure: true, sameSite: 'Lax' }]).cookies.length, 1);
});

test('wave37: load isolates stored cookies save-side validation would reject', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = await mkdtemp(join(tmpdir(), 'wave37-load-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'e'.repeat(24);
  await jar.save(account, [
    { name: 'good', value: '1', url: 'https://example.test/', path: '/', secure: true },
    { name: '', value: '', domain: '.example.test', path: '/' },
    { name: 'insecure-partition', value: '1', domain: '.example.test', path: '/', secure: false, sameSite: 'Lax',
      partitionKey: { topLevelSite: 'https://example.test', hasCrossSiteAncestor: true } },
    { name: '__Host-good', value: '1', url: 'https://example.test/', path: '/', secure: true },
    { name: 'p', value: '1', url: 'https://example.test/', path: '/', secure: true, priority: 'Bogus' },
    { name: 'ss', value: '1', url: 'https://example.test/', path: '/', secure: true, sourceScheme: 'Bogus' },
    { name: 'sp', value: '1', url: 'https://example.test/', path: '/', secure: true, sourcePort: '443' },
    { name: 'sp0', value: '1', url: 'https://example.test/', path: '/', secure: true, sourcePort: 0 },
    { name: '__Secure-x', value: '1', url: 'https://example.test/', path: '/', secure: false },
    { name: '__Host-x', value: '1', domain: '.example.test', path: '/', secure: true },
    { name: '__Http-x', value: '1', url: 'https://example.test/', path: '/', secure: true, httpOnly: false },
    { name: 'pk', value: '1', url: 'https://example.test/', path: '/', secure: true, sameSite: 'None',
      partitionKey: { topLevelSite: 'https://example.test', hasCrossSiteAncestor: 'yes' } },
  ]);
  assert.deepEqual((await jar.load(account)).map(c => c.name), ['good', '__Host-good']);
});

test('wave41: load isolates non-canonical stored cookie urls', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = await mkdtemp(join(tmpdir(), 'wave41-url-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'f'.repeat(24);
  await jar.save(account, [
    { name: 'good', value: '1', url: 'https://example.test/', path: '/', secure: true },
    { name: 'ipv6', value: '1', url: 'http://[::1]/', path: '/', secure: false },
    { name: 'under_score', value: '1', url: 'https://my_host.test/', path: '/', secure: true },
    { name: 'wild', value: '1', url: 'https://*.example.test/', path: '/', secure: true },
    { name: 'creds', value: '1', url: 'https://user:pass@example.test/', path: '/', secure: true },
    { name: 'port0', value: '1', url: 'https://example.test:0/', path: '/', secure: true },
    { name: 'port', value: '1', url: 'https://example.test:8443/', path: '/', secure: true },
    { name: 'deep', value: '1', url: 'https://example.test/login', path: '/', secure: true },
    { name: 'query', value: '1', url: 'https://example.test/?x=1', path: '/', secure: true },
    { name: 'upper', value: '1', url: 'https://EXAMPLE.test/', path: '/', secure: true },
  ]);
  assert.deepEqual((await jar.load(account)).map(c => c.name), ['good', 'ipv6', 'under_score']);
});

test('wave42: load strips unknown fields and isolates malformed opposite url/domain', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = await mkdtemp(join(tmpdir(), 'wave42-load-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'a'.repeat(24);
  await jar.save(account, [
    { name: 'good', value: '1', url: 'https://example.test/', path: '/', secure: true, evil: { x: 1 }, size: 9 },
    { name: 'badurl', value: '1', url: 123, domain: '.example.test', path: '/' },
    { name: 'baddomain', value: '1', domain: 123, url: 'https://example.test/', path: '/', secure: true },
    { name: 'emptyurl', value: '1', url: '', domain: '.example.test', path: '/' },
    { name: 'emptydomain', value: '1', domain: '', url: 'https://example.test/', path: '/', secure: true },
    { name: 'pkextra', value: '1', url: 'https://example.test/', path: '/', secure: true, sameSite: 'None',
      partitionKey: { topLevelSite: 'https://example.test', hasCrossSiteAncestor: true, evil: 1 } },
  ]);
  const loaded = await jar.load(account);
  assert.deepEqual(loaded.map(c => c.name), ['good', 'pkextra']);
  assert.equal('evil' in loaded[0], false, 'unknown field passed through to setCookies');
  assert.equal('size' in loaded[0], false);
  assert.deepEqual(loaded[1].partitionKey, { topLevelSite: 'https://example.test', hasCrossSiteAncestor: true });
});

test('serialization still rejects empty name/value pairs and insecure partitioned cookies', async () => {
  const { serializeCookies } = await import('./browser-cookies.mjs');
  const base = cookie('example.test', { secure: false, httpOnly: false });
  assert.throws(() => serializeCookies([{ ...base, name: '', value: '' }]), /malformed/);
  const partitionKey = { topLevelSite: 'https://other.test', hasCrossSiteAncestor: true };
  assert.throws(() => serializeCookies([{ ...base, sameSite: 'Lax', partitionKey }]), /malformed/);
});

async function roundTripCookies(t, incoming) {
  const { AccountLoginCookies, serializeCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp, rm } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const { cookies, droppedPartitioned } = serializeCookies(incoming);
  assert.equal(droppedPartitioned, 0);
  const dir = await mkdtemp(join(tmpdir(), 'cookie-roundtrip-'));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const account = 'b'.repeat(24);
  await new AccountLoginCookies(dir).save(account, cookies);
  const loaded = await new AccountLoginCookies(dir).load(account);
  assert.deepEqual(loaded, cookies);
  return loaded;
}

test('nameless cookies survive save and load alongside named cookies', async t => {
  const base = cookie('example.test', { secure: true, httpOnly: false });
  // Chromium reports Set-Cookie: B as an empty name and a nonempty value.
  const loaded = await roundTripCookies(t, [base, { ...base, name: '', value: 'B' }]);
  assert.deepEqual(loaded.map(c => [c.name, c.value]), [[base.name, base.value], ['', 'B']]);
});

test('wave42: partitioned cookies preserve SameSite on save and load', async t => {
  const base = cookie('example.test', { secure: true, httpOnly: false });
  const partitionKey = { topLevelSite: 'https://other.test', hasCrossSiteAncestor: true };
  const variants = ['Lax', 'Strict', 'None', undefined];
  const loaded = await roundTripCookies(t, [base, ...variants.map(sameSite => ({
    ...base, name: sameSite || 'unspecified', sameSite, partitionKey,
  }))]);
  assert.equal(loaded[0].name, base.name);
  assert.deepEqual(loaded.slice(1).map(c => [c.sameSite, c.partitionKey]), variants.map(s => [s, partitionKey]));
});

test('wave42: serialize canonicalizes host so saved cookies survive load', async () => {
  const { AccountLoginCookies, serializeCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const { cookies } = serializeCookies([
    { name: 'upper', value: '1', domain: 'EXAMPLE.test', path: '/', secure: false, httpOnly: false, session: true },
    { name: 'dotupper', value: '1', domain: '.EXAMPLE.test', path: '/', secure: false, httpOnly: false, session: true },
    { name: 'v6', value: '1', domain: '[0:0:0:0:0:0:0:1]', path: '/', secure: false, httpOnly: false, session: true },
    { name: 'v6u', value: '1', domain: '[FE80::1]', path: '/', secure: false, httpOnly: false, session: true },
  ]);
  assert.deepEqual(cookies.map(c => c.url || c.domain),
    ['http://example.test/', '.example.test', 'http://[::1]/', 'http://[fe80::1]/']);
  const dir = await mkdtemp(join(tmpdir(), 'wave42-canon-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'c'.repeat(24);
  await jar.save(account, cookies);
  assert.deepEqual((await jar.load(account)).map(c => c.name), ['upper', 'dotupper', 'v6', 'v6u']);
});

test('wave45: load drops opaque partitioned cookies instead of washing them first-party', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = await mkdtemp(join(tmpdir(), 'wave45-opaque-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'd'.repeat(24);
  await jar.save(account, [
    { name: 'good', value: '1', url: 'https://example.test/', path: '/', secure: true },
    { name: 'opaque-only', value: '1', url: 'https://example.test/', path: '/', secure: true, partitionKeyOpaque: true },
    { name: 'opaque-part', value: '1', url: 'https://example.test/', path: '/', secure: true, sameSite: 'None',
      partitionKey: { topLevelSite: 'https://example.test' }, partitionKeyOpaque: true },
    { name: 'opaque-bad-type', value: '1', url: 'https://example.test/', path: '/', secure: true, partitionKeyOpaque: 'yes' },
  ]);
  assert.deepEqual((await jar.load(account)).map(c => c.name), ['good']);
});

test('wave46: malformed cookie domain shapes rejected on save, isolated on load', async () => {
  const { serializeCookies, AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const bad = ['.999.999.999.999', '.example.123', '.1.2.3', '.2130706433', '.0x7f.0.0.1',
    '.com', '.localhost', '.127.0.0.1', '0177.0.0.1', 'a'.repeat(1100) + '.test'];
  for (const domain of bad) {
    assert.throws(
      () => serializeCookies([{ name: 'n', value: '1', domain, path: '/', secure: false, httpOnly: false, session: true }]),
      /malformed/, `domain ${domain.slice(0, 40)} accepted on save`);
  }
  for (const domain of ['EXAMPLE.test', '.EXAMPLE.test', 'my_host.test', 'localhost', '127.0.0.1', '[::1]']) {
    assert.equal(serializeCookies([{ name: 'n', value: '1', domain, path: '/', secure: false, httpOnly: false, session: true }]).cookies.length, 1,
      `legit domain ${domain} rejected`);
  }
  const dir = await mkdtemp(join(tmpdir(), 'wave46-domain-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'e'.repeat(24);
  await jar.save(account, [
    { name: 'good', value: '1', url: 'https://example.test/', path: '/', secure: true },
    ...bad.map((domain, i) => ({ name: `bad-${i}`, value: '1', domain, path: '/' })),
  ]);
  assert.deepEqual((await jar.load(account)).map(c => c.name), ['good']);
});

test('wave47: profile/private tab without browserContextId fails closed, never default context', async () => {
  const calls = [];
  const cdp = async (method, params) => { calls.push({ method, params }); return { cookies: [] }; };
  for (const bad of [
    { targetId: 't', url: 'https://example.test/', profileId: 'a'.repeat(24) },
    { targetId: 't', url: 'https://example.test/', incognito: true },
    { targetId: 't', url: 'https://example.test/', routeScoped: true },
  ]) {
    await assert.rejects(browserCookies(cdp, async () => 'sid', bad, { mode: 'clear', scope: 'all' }), /不可管理|上下文/);
  }
  assert.deepEqual(calls, []);
});

test('wave47: delete/clear void failure and surviving cookie are not reported success', async () => {
  const jar = [cookie('sub.example.test')];
  const cdp = async (method) => {
    if (method === 'Storage.getCookies') return { cookies: jar };
    if (method === 'Network.deleteCookies') return { success: false };
    if (method === 'Storage.clearCookies') return undefined;
    throw new Error(method);
  };
  const data = await browserCookies(cdp, async () => 'sid', tab, { mode: 'list', scope: 'all' });
  await assert.rejects(browserCookies(cdp, async () => 'sid', tab,
    { mode: 'delete', scope: 'all', cookieKey: data.cookies[0].key }));
  await assert.rejects(browserCookies(cdp, async () => 'sid', tab, { mode: 'clear', scope: 'all' }));
});

test('wave47: overlong cookie domain label/total rejected on save', async () => {
  const { serializeCookies } = await import('./browser-cookies.mjs');
  for (const domain of ['.' + 'a'.repeat(64) + '.test',
    '.' + Array(4).fill('a'.repeat(63)).join('.')]) {
    assert.throws(() => serializeCookies([{ name: 'n', value: '1', domain, path: '/', secure: false, httpOnly: false, session: true }]), /malformed/);
  }
});

test('wave48: set undo is verified and page-concurrent cookies are left alone', async () => {
  // (a) Restore write returning void-malformed must not report success.
  {
    let jar = [cookie('sub.example.test', { name: 'added', value: 'old' })];
    let writes = 0;
    const cdp = async (method, params) => {
      if (method === 'Storage.getCookies') return { cookies: jar.map(c => ({ ...c })) };
      if (method === 'Storage.setCookies') {
        writes++;
        // Value landed but Secure was degraded: accepted=false, and the
        // value proves the write is ours to undo (wave55 value gate;
        // a foreign value is now left alone as a page rotation).
        if (writes === 1) { jar = [{ ...jar[0], value: 'new', secure: false }]; return {}; }
        return undefined; // restore never lands
      }
      throw new Error(method);
    };
    const list = await browserCookies(cdp, async () => 'sid', tab, { mode: 'list', scope: 'all' });
    await assert.rejects(browserCookies(cdp, async () => 'sid', tab,
      { mode: 'set', scope: 'site', cookieKey: list.cookies[0].key, cookie: fresh({ value: 'new' }) }),
      /撤销|恢复|部分/);
  }
  // (b) Undo delete that no-ops (suffix-moved cookie survives) must say so.
  {
    let jar = [];
    const cdp = async (method, params) => {
      if (method === 'Storage.getCookies') return { cookies: jar.map(c => ({ ...c })) };
      if (method === 'Storage.setCookies') {
        jar = params.cookies.map(p => ({ ...p, domain: p.domain.slice(1), session: true, expires: -1 }));
        return {};
      }
      if (method === 'Network.deleteCookies') return {}; // no-op
      throw new Error(method);
    };
    await assert.rejects(browserCookies(cdp, async () => 'sid', tab,
      { mode: 'set', scope: 'site', cookie: fresh({ domain: '.example.test' }) }),
      /撤销|恢复|部分/);
  }
  // (c) A same-name parent cookie the page sets during the write is not ours to delete.
  {
    let jar = [];
    const cdp = async (method, params) => {
      if (method === 'Storage.getCookies') return { cookies: jar.map(c => ({ ...c })) };
      if (method === 'Storage.setCookies') {
        jar = params.cookies.map(p => ({ ...p, session: true, expires: -1 }))
          .concat([cookie('.example.test', { name: 'added', value: 'page-rotated' })]);
        return {};
      }
      if (method === 'Network.deleteCookies') {
        jar = jar.filter(c => !(c.name === params.name && c.domain === params.domain && c.path === params.path));
        return {};
      }
      throw new Error(method);
    };
    await browserCookies(cdp, async () => 'sid', tab, { mode: 'set', scope: 'site', cookie: fresh() });
    assert.ok(jar.some(c => c.domain === '.example.test' && c.value === 'page-rotated'),
      'page-concurrent cookie deleted by undo');
  }
  // (d) sameParty/priority dropped by Chromium is not an accepted edit.
  {
    const f = writableStorage([cookie('sub.example.test', { name: 'added', sameParty: true, priority: 'High', secure: true })]);
    const keyOf = (await f.run({ mode: 'list' })).cookies[0].key;
    // writableStorage stores param verbatim; strip sameParty via a wrapper instead:
    let wrote = false;
    const cdp = async (method, params, session) => {
      const result = await f.cdp(method, params, session);
      if (method === 'Storage.setCookies') wrote = true;
      if (method === 'Storage.getCookies' && wrote) {
        return { cookies: result.cookies.map(c => ({ ...c, sameParty: undefined })) };
      }
      return result;
    };
    await assert.rejects(browserCookies(cdp, async () => 'sid', tab,
      { mode: 'set', scope: 'site', cookieKey: keyOf, cookie: fresh({ value: 'changed' }) }),
      /未接受|撤销|恢复|部分/);
  }
});

test('wave48: expires range enforced on save, expired dropped, session -1 kept', async () => {
  const { serializeCookies, AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const base = { name: 'n', value: '1', domain: 'example.test', path: '/', secure: false, httpOnly: false };
  assert.throws(() => serializeCookies([{ ...base, session: false, expires: 1e308 }]), /malformed/);
  assert.deepEqual(serializeCookies([{ ...base, session: false, expires: 1000 }]).cookies, [],
    'already-expired cookie persisted only to be dropped on load');
  const session = serializeCookies([{ ...base, session: true, expires: -1 }]).cookies;
  assert.equal(session.length, 1);
  assert.equal(session[0].expires, undefined);
  const dir = await mkdtemp(join(tmpdir(), 'wave48-expires-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'e'.repeat(24);
  await jar.save(account, [
    { name: 'good', value: '1', url: 'https://example.test/', path: '/', secure: true },
    { name: 'huge', value: '1', url: 'https://example.test/', path: '/', secure: true, expires: 1e308 },
  ]);
  assert.deepEqual((await jar.load(account)).map(c => c.name), ['good'],
    'huge-expires stored cookie reaches whole-batch setCookies');
});

test('wave48: non-string account id rejected, not coerced', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const jar = new AccountLoginCookies('/tmp/wave48-never-created');
  await assert.rejects(jar.file(['a'.repeat(24)]), /无效/);
  await assert.rejects(jar.file(new String('a'.repeat(24))), /无效/);
});

test('wave49: concurrent jar saves land in call order, old snapshot cannot win', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtempSync, rmSync } = await import('node:fs');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = mkdtempSync(join(tmpdir(), 'nc-wave49-save-'));
  try {
    const jar = new AccountLoginCookies(join(dir, 'c'));
    const account = 'a'.repeat(24);
    await jar.save(account, [{ name: 'sid', value: '0', url: 'https://example.test/', path: '/', secure: true }]);
    const big = [{ name: 'sid', value: 'x'.repeat(8_000_000), url: 'https://example.test/', path: '/', secure: true }];
    const first = jar.save(account, big);
    await new Promise((r) => setTimeout(r, 20));
    const second = jar.save(account, [{ name: 'sid', value: 'rotated', url: 'https://example.test/', path: '/', secure: true }]);
    await Promise.all([first, second]);
    const loaded = await jar.load(account);
    assert.equal(loaded[0]?.value, 'rotated', 'older concurrent save overwrote newer rotation');
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test('wave50: jar delete queues behind in-flight saves, wiped identity cannot resurrect', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtempSync, rmSync, existsSync } = await import('node:fs');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = mkdtempSync(join(tmpdir(), 'nc-wave50-wipe-'));
  try {
    const jar = new AccountLoginCookies(join(dir, 'c'));
    const account = 'b'.repeat(24);
    await jar.save(account, [{ name: 'sid', value: '0', url: 'https://example.test/', path: '/', secure: true }]);
    const big = [{ name: 'sid', value: 'x'.repeat(8_000_000), url: 'https://example.test/', path: '/', secure: true }];
    const first = jar.save(account, big);
    await new Promise((r) => setTimeout(r, 20));
    const second = jar.save(account, [{ name: 'sid', value: 'old-identity', url: 'https://example.test/', path: '/', secure: true }]);
    await jar.delete(account);
    await Promise.allSettled([first, second]);
    assert.deepEqual(await jar.load(account), [], 'queued save resurrected wiped jar');
    assert.equal(existsSync(join(dir, 'c', account)), false, 'jar file back on disk after delete');
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test('wave50: load quarantine cannot move a jar saved concurrently', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtempSync, rmSync, writeFileSync } = await import('node:fs');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = mkdtempSync(join(tmpdir(), 'nc-wave50-loadq-'));
  try {
    const jar = new AccountLoginCookies(join(dir, 'c'));
    for (let i = 0; i < 20; i++) {
      const account = i.toString(16).padStart(24, '0');
      await jar.save(account, [{ name: 'sid', value: '0', url: 'https://example.test/', path: '/', secure: true }]);
      writeFileSync(join(dir, 'c', account), 'corrupt-not-encrypted');
      const loading = jar.load(account);
      const saving = jar.save(account, [{ name: 'sid', value: 'rotated', url: 'https://example.test/', path: '/', secure: true }]);
      await Promise.allSettled([loading, saving]);
      const loaded = await jar.load(account);
      assert.equal(loaded[0]?.value, 'rotated', `concurrent save lost to quarantine (iter ${i})`);
    }
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test('wave52: set edit verifies old cookie actually deleted, no-op delete not success', async () => {
  let jar = [cookie('sub.example.test', { name: 'added', value: 'old', path: '/' })];
  const cdp = async (method, params) => {
    if (method === 'Storage.getCookies') return { cookies: jar.map(c => ({ ...c })) };
    if (method === 'Storage.setCookies') {
      jar = jar.concat(params.cookies.map(p => ({ ...p, session: true, expires: -1 })));
      return {};
    }
    if (method === 'Network.deleteCookies') return {}; // no-op: old entry survives
    throw new Error(method);
  };
  const list = await browserCookies(cdp, async () => 'sid', tab, { mode: 'list', scope: 'all' });
  await assert.rejects(browserCookies(cdp, async () => 'sid', tab,
    { mode: 'set', scope: 'site', cookieKey: list.cookies[0].key, cookie: fresh({ path: '/new' }) }),
    /未能删除原来的 Cookie/);
});

test('wave54: serialize/load dedupe identity and cap path length', async () => {
  const { AccountLoginCookies, serializeCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const base = { name: 's', domain: '.example.test', path: '/', secure: true, httpOnly: true, session: true, expires: -1 };
  const { cookies } = serializeCookies([{ ...base, value: 'old' }, { ...base, value: 'new' }]);
  assert.equal(cookies.length, 1, 'duplicate identity kept on save');
  assert.equal(cookies[0].value, 'new');
  assert.throws(() => serializeCookies([{ ...base, value: 'v', path: '/' + 'a'.repeat(2000) }]), /malformed/);
  const dir = await mkdtemp(join(tmpdir(), 'wave54-dedupe-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'f'.repeat(24);
  await jar.save(account, [
    { name: 's', value: 'old', domain: '.example.test', path: '/' },
    { name: 's', value: 'new', domain: '.EXAMPLE.test', path: '/' },
    { name: 'long', value: 'v', domain: '.example.test', path: '/' + 'a'.repeat(2000) },
  ]);
  const loaded = await jar.load(account);
  assert.deepEqual(loaded.map(c => [c.name, c.value]), [['s', 'new']]);
});

test('wave54: key temp residue cleaned and corrupt jar blocks key minting', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp, writeFile, rename, unlink, access } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = await mkdtemp(join(tmpdir(), 'wave54-key-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'a'.repeat(24);
  await jar.save(account, [{ name: 's', value: 'v', domain: '.example.test', path: '/' }]);
  const temp = join(dir, '.key.' + '12345678-1234-1234-1234-123456789abc');
  await writeFile(temp, Buffer.alloc(32, 7), { mode: 0o600 });
  await jar.load(account);
  await assert.rejects(access(temp), (e) => e.code === 'ENOENT', 'plaintext key temp left behind');
  await rename(join(dir, account), join(dir, account + '.corrupt-123'));
  await unlink(join(dir, '.key'));
  await assert.rejects(jar.load(account), (e) => e.code === 'cookie_key_missing',
    'new key minted over corrupt-only jar');
});

test('wave55: set undo does not clobber a page rotation that landed during the write', async () => {
  // User edit is dropped by the browser while the page rotates the same
  // cookie: undo must not restore the stale value over the rotation,
  // and a dropped create must not delete the page's own new cookie.
  let cookies = [{ name: 'added', value: 'old', domain: 'sub.example.test', path: '/', secure: true, httpOnly: false, session: true, expires: -1 }];
  const cdp = async (method, params) => {
    if (method === 'Storage.getCookies') return { cookies: cookies.map(c => ({ ...c })) };
    if (method === 'Storage.setCookies') {
      cookies = cookies.map(c => c.name === 'added' ? { ...c, value: 'page-rotated' } : c);
      return {};
    }
    if (method === 'Network.deleteCookies') {
      cookies = cookies.filter(c => !(c.name === params.name && c.domain === params.domain && c.path === params.path));
      return {};
    }
    return {};
  };
  const listed = await browserCookies(cdp, async () => 'sid', tab, { mode: 'list', scope: 'site' });
  await assert.rejects(browserCookies(cdp, async () => 'sid', tab,
    { mode: 'set', scope: 'site', cookieKey: listed.cookies[0].key, cookie: fresh({ value: 'user-new' }) }), /未接受/);
  assert.equal(cookies.find(c => c.name === 'added')?.value, 'page-rotated',
    'undo restored stale value over page rotation');
  // Create path: page creates the same identity during a dropped write.
  cookies = [];
  const cdp2 = async (method, params) => {
    if (method === 'Storage.getCookies') return { cookies: cookies.map(c => ({ ...c })) };
    if (method === 'Storage.setCookies') {
      cookies = [{ name: 'added', value: 'page-created', domain: 'sub.example.test', path: '/', secure: true, httpOnly: false, session: true, expires: -1 }];
      return {};
    }
    if (method === 'Network.deleteCookies') { cookies = []; return {}; }
    return {};
  };
  await assert.rejects(browserCookies(cdp2, async () => 'sid', tab,
    { mode: 'set', scope: 'site', cookie: fresh({ value: 'user-new' }) }), /未接受/);
  assert.equal(cookies[0]?.value, 'page-created', 'undo deleted the page-created cookie');
});

test('wave55: rename does not delete an original the page rotated during the write', async () => {
  let cookies = [{ name: 'added', value: 'old', domain: 'sub.example.test', path: '/', secure: true, httpOnly: false, session: true, expires: -1 }];
  const cdp = async (method, params) => {
    if (method === 'Storage.getCookies') return { cookies: cookies.map(c => ({ ...c })) };
    if (method === 'Storage.setCookies') {
      for (const param of params.cookies) {
        cookies = cookies.map(c => c.name === 'added' ? { ...c, value: 'page-rotated' } : c)
          .filter(c => !(c.name === param.name && c.domain === param.domain && c.path === param.path))
          .concat({ ...param, session: !param.expires, expires: param.expires || -1 });
      }
      return {};
    }
    if (method === 'Network.deleteCookies') {
      cookies = cookies.filter(c => !(c.name === params.name && c.domain === params.domain && c.path === params.path));
      return {};
    }
    return {};
  };
  const listed = await browserCookies(cdp, async () => 'sid', tab, { mode: 'list', scope: 'site' });
  await assert.rejects(browserCookies(cdp, async () => 'sid', tab,
    { mode: 'set', scope: 'site', cookieKey: listed.cookies[0].key, cookie: fresh({ name: 'renamed' }) }), /原来的 Cookie 已变化/);
  assert.equal(cookies.find(c => c.name === 'added')?.value, 'page-rotated',
    'rotated original deleted after rename');
  assert.ok(cookies.some(c => c.name === 'renamed'), 'new cookie lost');
});

test('wave55: partitioned dedupe keeps hasCrossSiteAncestor variants; corrupt-uuid jar blocks key minting', async () => {
  const { AccountLoginCookies, serializeCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp, rename, unlink } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const base = { name: 's', domain: 'sub.example.test', path: '/', secure: true, httpOnly: false, sameSite: 'None', session: true };
  const { cookies } = serializeCookies([
    { ...base, value: 'cross', partitionKey: { topLevelSite: 'https://example.test', hasCrossSiteAncestor: true } },
    { ...base, value: 'same', partitionKey: { topLevelSite: 'https://example.test', hasCrossSiteAncestor: false } },
  ]);
  assert.deepEqual(cookies.map(c => c.value).sort(), ['cross', 'same'],
    'ancestor-bit variants deduped into one cookie');
  const dir = await mkdtemp(join(tmpdir(), 'wave55-part-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'a'.repeat(24);
  await jar.save(account, cookies);
  assert.equal((await jar.load(account)).length, 2, 'load dedupe dropped ancestor variant');
  await rename(join(dir, account), join(dir, account + '.corrupt-12345678-1234-1234-1234-123456789abc'));
  await unlink(join(dir, '.key'));
  await assert.rejects(jar.load(account), (e) => e.code === 'cookie_key_missing',
    'new key minted over corrupt-<uuid> jar');
});

test('wave55: serialize rejects missing/empty path and persistent cookie without expiry', async () => {
  const { serializeCookies } = await import('./browser-cookies.mjs');
  const base = { name: 's', value: 'v', domain: 'example.test', path: '/', secure: false, httpOnly: false, session: true };
  assert.throws(() => serializeCookies([{ ...base, path: undefined }]), /malformed/, 'missing path widened to /');
  assert.throws(() => serializeCookies([{ ...base, path: '' }]), /malformed/, 'empty path persisted verbatim');
  assert.throws(() => serializeCookies([{ ...base, session: false }]), /malformed/,
    'persistent cookie without expiry restored as never-expiring session cookie');
  assert.equal(serializeCookies([base]).cookies.length, 1);
  assert.equal(serializeCookies([{ ...base, session: false, expires: Date.now() / 1000 + 3600 }]).cookies.length, 1);
});

test('wave57: serialize requires secure/httpOnly/session booleans; load enforces url-form secure match', async () => {
  const { AccountLoginCookies, serializeCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const base = { name: 's', value: 'v', domain: 'example.test', path: '/',
    secure: true, httpOnly: true, session: true, expires: -1 };
  for (const field of ['secure', 'httpOnly', 'session']) {
    assert.throws(() => serializeCookies([{ ...base, [field]: undefined }]), /malformed/,
      `missing ${field} silently downgraded`);
  }
  // Missing session with expires -1 was dropped pre-validation as expired.
  assert.throws(() => serializeCookies([{ ...base, session: undefined }]), /malformed/);
  assert.equal(serializeCookies([base]).cookies.length, 1);
  assert.equal(serializeCookies([{ ...base, secure: false, httpOnly: false }]).cookies[0].url,
    'http://example.test/');
  const dir = await mkdtemp(join(tmpdir(), 'wave57-urlsecure-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'a'.repeat(24);
  await jar.save(account, [
    { name: 'https-secure', value: '1', url: 'https://example.test/', path: '/', secure: true },
    { name: 'https-missing', value: '1', url: 'https://example.test/', path: '/' },
    { name: 'https-false', value: '1', url: 'https://example.test/', path: '/', secure: false },
    { name: 'http-false', value: '1', url: 'http://example.test/', path: '/', secure: false },
    { name: 'http-missing', value: '1', url: 'http://example.test/', path: '/' },
    { name: 'http-true', value: '1', url: 'http://example.test/', path: '/', secure: true },
    { name: 'domain-omitted', value: '1', domain: '.example.test', path: '/' },
  ]);
  assert.deepEqual((await jar.load(account)).map(c => c.name),
    ['https-secure', 'http-false', 'domain-omitted']);
});

test('wave61: cross-instance same-dir delete queues behind other instance saves', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtempSync, rmSync, existsSync } = await import('node:fs');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = mkdtempSync(join(tmpdir(), 'nc-wave61-xinst-'));
  try {
    const jarA = new AccountLoginCookies(join(dir, 'c'));
    // Same directory, different spelling: queues must still be shared.
    const jarB = new AccountLoginCookies(join(dir, 'c', '.'));
    const account = 'c'.repeat(24);
    await jarA.save(account, [{ name: 'sid', value: '0', url: 'https://example.test/', path: '/', secure: true }]);
    const big = [{ name: 'sid', value: 'x'.repeat(8_000_000), url: 'https://example.test/', path: '/', secure: true }];
    const first = jarA.save(account, big);
    await new Promise((r) => setTimeout(r, 20));
    const second = jarA.save(account, [{ name: 'sid', value: 'old-identity', url: 'https://example.test/', path: '/', secure: true }]);
    await jarB.delete(account);
    await Promise.allSettled([first, second]);
    assert.deepEqual(await jarB.load(account), [], 'other instance queued save resurrected wiped jar');
    assert.equal(existsSync(join(dir, 'c', account)), false, 'jar file back on disk after cross-instance delete');
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test('wave62: symlinked-alias directory shares jar/key queues across instances', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtempSync, rmSync, existsSync, mkdirSync, symlinkSync } = await import('node:fs');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = mkdtempSync(join(tmpdir(), 'nc-wave62-alias-'));
  try {
    mkdirSync(join(dir, 'real'));
    // Same directory reached through a symlink alias (data-dir migration
    // link, mount point): lexical resolve() differs, so the wave61
    // shared queue split in two and a delete through the alias bypassed
    // saves queued through the real path, resurrecting the wiped jar.
    symlinkSync(join(dir, 'real'), join(dir, 'alias'), 'dir');
    const jarA = new AccountLoginCookies(join(dir, 'real'));
    const jarB = new AccountLoginCookies(join(dir, 'alias'));
    const account = 'd'.repeat(24);
    await jarA.save(account, [{ name: 'sid', value: '0', url: 'https://example.test/', path: '/', secure: true }]);
    const big = [{ name: 'sid', value: 'x'.repeat(8_000_000), url: 'https://example.test/', path: '/', secure: true }];
    const first = jarA.save(account, big);
    await new Promise((r) => setTimeout(r, 20));
    const second = jarA.save(account, [{ name: 'sid', value: 'old-identity', url: 'https://example.test/', path: '/', secure: true }]);
    await jarB.delete(account);
    await Promise.allSettled([first, second]);
    assert.deepEqual(await jarB.load(account), [], 'alias-instance delete bypassed queued saves, wiped jar resurrected');
    assert.equal(existsSync(join(dir, 'real', account)), false, 'jar file back on disk after alias delete');
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test('wave66: cookie path cap counts bytes, not chars, on save and load', async () => {
  const { AccountLoginCookies, serializeCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const base = { name: 's', value: 'v', domain: '.example.test', secure: true, httpOnly: true, session: true, expires: -1 };
  // 601 chars but 1201 UTF-8 bytes: char-count cap let it into the jar,
  // where the manager-side byte cap (and Chromium) reject the batch.
  const wide = '/' + 'é'.repeat(600);
  assert.equal(Buffer.byteLength(wide), 1201);
  assert.throws(() => serializeCookies([{ ...base, path: wide }]), /malformed/,
    'multibyte path over byte cap serialized');
  // Exactly 1024 bytes still passes.
  const edge = '/' + 'é'.repeat(511) + 'a';
  assert.equal(Buffer.byteLength(edge), 1024);
  assert.equal(serializeCookies([{ ...base, path: edge }]).cookies.length, 1);
  const dir = await mkdtemp(join(tmpdir(), 'wave66-path-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'e'.repeat(24);
  await jar.save(account, [
    { name: 'ok', value: '1', domain: '.example.test', path: '/' },
    { name: 'wide', value: 'v', domain: '.example.test', path: wide },
  ]);
  const loaded = await jar.load(account);
  assert.deepEqual(loaded.map(c => c.name), ['ok'], 'multibyte path over byte cap loaded');
});

test('wave67: load drops stored cookies with missing or empty path', async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = await mkdtemp(join(tmpdir(), 'wave67-path-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'f'.repeat(24);
  // serializeCookies has always required a string path starting with
  // "/" (wave57-era), so a canonical jar never lacks one. Load-side
  // exempted missing and "" paths, letting a non-canonical stored
  // entry reach whole-batch setCookies (and dedupe masked it as "/").
  await jar.save(account, [
    { name: 'good', value: '1', url: 'https://example.test/', path: '/', secure: true },
    { name: 'url-no-path', value: '2', url: 'https://example.test/', secure: true },
    { name: 'domain-empty-path', value: '3', domain: '.example.test', path: '' },
    { name: 'domain-no-path', value: '4', domain: '.example.test' },
  ]);
  const loaded = await jar.load(account);
  assert.deepEqual(loaded.map(c => c.name), ['good'],
    'missing/empty-path stored cookie loaded');
});

test('wave68: set-branch getCookies validates elements like read()', async () => {
  // read() rejects malformed elements, but the set branch's all()
  // only checked Array.isArray: a staged [null] crashed key() with a
  // bare TypeError, pre-write and post-write alike.
  const staged = responses => {
    let writes = 0;
    const cdp = async method => {
      if (method === 'Storage.getCookies') return { cookies: responses.shift() };
      assert.equal(method, 'Storage.setCookies');
      writes++;
      return {};
    };
    return { cdp, writes: () => writes };
  };
  // Malformed before-write snapshot: reject as malformed, no write.
  const pre = staged([[], [null]]);
  await assert.rejects(
    browserCookies(pre.cdp, async () => 'sid', tab, { mode: 'set', scope: 'site', cookie: fresh() }),
    /Storage\.getCookies response malformed/);
  assert.equal(pre.writes(), 0, 'write attempted on malformed snapshot');
  // Malformed post-write readback: reject as malformed (not a bare
  // TypeError); the write already landed, no blind undo is attempted.
  const post = staged([[], [], [null]]);
  await assert.rejects(
    browserCookies(post.cdp, async () => 'sid', tab, { mode: 'set', scope: 'site', cookie: fresh() }),
    /Storage\.getCookies response malformed/);
  assert.equal(post.writes(), 1);
  // Element missing identity fields is malformed too.
  const partial = staged([[], [{ name: 'x' }]]);
  await assert.rejects(
    browserCookies(partial.cdp, async () => 'sid', tab, { mode: 'set', scope: 'site', cookie: fresh() }),
    /Storage\.getCookies response malformed/);
  assert.equal(partial.writes(), 0);
});

test('wave71: unpaired surrogates in cookie name/value/path rejected on save, dropped on load', async () => {
  const { AccountLoginCookies, serializeCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const base = { name: 's', value: 'v', domain: '.example.test', path: '/', secure: true, httpOnly: true, session: true, expires: -1 };
  // A lone surrogate survives JSON.stringify/parse verbatim, so it
  // passed every save check, persisted, and then could not be
  // rebuilt by Chromium's whole-batch setCookies on next open
  // (UTF-8 encoding replaces it), poisoning the jar.
  for (const bad of [
    { ...base, name: 'a\ud800b' },
    { ...base, value: 'a\udc00b' },
    { ...base, path: '/a\ud800' },
  ]) {
    assert.throws(() => serializeCookies([bad]), /malformed/,
      'unpaired surrogate serialized');
  }
  // A well-formed astral pair is legitimate and still passes.
  assert.equal(serializeCookies([{ ...base, value: 'a\u{1f600}b' }]).cookies.length, 1);
  const dir = await mkdtemp(join(tmpdir(), 'wave71-surrogate-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'a'.repeat(24);
  await jar.save(account, [
    { name: 'good', value: '1', domain: '.example.test', path: '/' },
    { name: 'bad-value', value: 'x\ud800', domain: '.example.test', path: '/' },
    { name: 'bad\udc00name', value: '2', domain: '.example.test', path: '/' },
    { name: 'bad-path', value: '3', domain: '.example.test', path: '/\ud800' },
  ]);
  const loaded = await jar.load(account);
  assert.deepEqual(loaded.map(c => c.name), ['good'],
    'unpaired-surrogate stored cookie loaded');
});

test('wave74: manager set rejects unpaired surrogates before any CDP write', async () => {
  // wave71 closed save/load, but siteCookie (manager input) still let a
  // lone surrogate in name/value/path through to Storage.setCookies,
  // where UTF-8 encoding mangles it: the write either lands corrupted
  // or fails with a misleading generic rejection.
  let writes = 0;
  const cdp = async (method) => {
    if (method === 'Storage.getCookies') return { cookies: [] };
    if (method === 'Storage.setCookies') { writes++; return {}; }
    throw new Error('unexpected ' + method);
  };
  const base = { name: 's', value: 'v', domain: 'sub.example.test', path: '/', secure: true, httpOnly: true };
  for (const bad of [
    { ...base, name: 'a\ud800b' },
    { ...base, value: 'a\udc00b' },
    { ...base, path: '/a\ud800' },
  ]) {
    await assert.rejects(
      browserCookies(cdp, async () => 'sid', tab, { mode: 'set', scope: 'site', cookie: bad }),
      /Cookie (名称|值|路径)/, 'unpaired surrogate accepted by manager');
  }
  assert.equal(writes, 0, 'unpaired surrogate reached Storage.setCookies');
});

test('wave75: delete fsyncs the directory so a crash cannot resurrect the wiped jar', { skip: process.platform === 'win32' }, async () => {
  const { AccountLoginCookies } = await import('./browser-cookies.mjs');
  const { mkdtemp, open } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = await mkdtemp(join(tmpdir(), 'wave75-delete-fsync-'));
  const jar = new AccountLoginCookies(dir);
  const account = 'b'.repeat(24);
  await jar.save(account, [{ name: 's', value: 'v', domain: '.example.test', path: '/' }]);
  // save()/key() fsync the directory after rename/link, but delete()
  // only unlinked: without a directory fsync the unlink is not durable
  // and a crash can resurrect the wiped identity after delete reported
  // success. Count FileHandle.sync calls during delete only.
  const probe = await open(dir, 'r');
  const proto = Object.getPrototypeOf(probe);
  await probe.close();
  const original = proto.sync;
  let syncs = 0;
  proto.sync = async function (...args) { syncs++; return original.apply(this, args); };
  try {
    await jar.delete(account);
  } finally {
    proto.sync = original;
  }
  assert.ok(syncs >= 1, 'delete did not fsync the directory');
  assert.deepEqual(await jar.load(account), []);
});
