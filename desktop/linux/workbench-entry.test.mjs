import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { workbenchEntry } from './workbench-entry.mjs';

// All addresses and tokens here are fictional.
const token = 'fictional-session-token';

function rejected(address, port) {
  assert.throws(() => workbenchEntry(address, port), error => {
    assert.equal(error.message, 'Backend returned an invalid loopback entry.');
    assert.ok(!error.message.includes(token), 'the token must never reach an error');
    return true;
  }, address);
}

test('the address the backend prints is accepted', () => {
  const url = workbenchEntry(`http://127.0.0.1:23456/#${token}`);
  assert.equal(url.origin, 'http://127.0.0.1:23456');
  assert.equal(url.hash.slice(1), token);
  assert.equal(workbenchEntry(`http://127.0.0.1:23456/#${token}`, 23456).port, '23456');
});

test('a different host is refused, localhost included', () => {
  for (const host of ['localhost', 'localhost.evil.test', '127.0.0.2', '[::1]', '0.0.0.0', 'example.invalid'])
    rejected(`http://${host}:23456/#${token}`);
});

test('a missing or one-character token is refused', () => {
  rejected('http://127.0.0.1:23456/');
  rejected('http://127.0.0.1:23456/#');
  rejected('http://127.0.0.1:23456/#x');
});

test('the scheme, credentials and port stay checked', () => {
  rejected(`https://127.0.0.1:23456/#${token}`);
  rejected(`http://user@127.0.0.1:23456/#${token}`);
  rejected(`http://user:secret@127.0.0.1:23456/#${token}`);
  rejected(`http://127.0.0.1/#${token}`);
  rejected(`http://127.0.0.1:80/#${token}`);
  rejected(`http://127.0.0.1:1023/#${token}`);
  rejected(`http://127.0.0.1:23457/#${token}`, 23456);
  rejected(`file:///tmp/workbench.html#${token}`);
  rejected(`javascript:alert(1)#${token}`);
  rejected('not an address');
  rejected(undefined);
});

test('the check gives the native client\'s own answers for its entry cases', async () => {
  const source = await readFile(new URL('./cage-desktop.c', import.meta.url), 'utf8');
  const cases = [...source.matchAll(/g_assert_(true|false)\(valid_workbench\("([^"]*)", (\d+), TRUE\)\);/g)];
  assert.ok(cases.length >= 6, 'the client self-test cases were found');
  for (const [, expected, address, port] of cases) {
    let accepted = true;
    try { workbenchEntry(address, Number(port)); } catch { accepted = false; }
    assert.equal(accepted, expected === 'true', address);
  }
});

test('the backend still prints the numeric loopback origin', async () => {
  const source = await readFile(new URL('../../internal/workbench/control_port.go', import.meta.url), 'utf8');
  assert.match(source, /func controllerAddress\(port int\) string \{ return fmt\.Sprintf\("127\.0\.0\.1:%d", port\) \}/);
});

test('the installed-package smoke test uses this check', async () => {
  const source = await readFile(new URL('./test-smoke.mjs', import.meta.url), 'utf8');
  assert.match(source, /import \{ workbenchEntry \} from '\.\/workbench-entry\.mjs';/);
  assert.match(source, /const url = workbenchEntry\(entry\.url\);/);
  assert.doesNotMatch(source, /hostname !== 'localhost'/);
});
