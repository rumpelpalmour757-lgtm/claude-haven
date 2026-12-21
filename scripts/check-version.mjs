import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
const root=fileURLToPath(new URL('../',import.meta.url));
const version=fs.readFileSync(path.join(root,'VERSION'),'utf8').trim();
assert.match(version,/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/);
assert.equal(JSON.parse(fs.readFileSync(path.join(root,'package.json'),'utf8')).version,version,'npm launcher version differs from VERSION');
for(const directory of ['ui','www']){
 const pkg=JSON.parse(fs.readFileSync(path.join(root,directory,'package.json'),'utf8'));
 const lock=JSON.parse(fs.readFileSync(path.join(root,directory,'package-lock.json'),'utf8'));
 for(const actual of [pkg.version,lock.version,lock.packages[''].version]) assert.equal(actual,version,`${directory}: version differs from VERSION`);
}
if (/^\d+\.\d+\.\d+-parallel\.\d+$/.test(version)) {
 for (const doc of ['README.md','docs/releases/haven-parallel.md']) {
  const header = fs.readFileSync(path.join(root,doc),'utf8').split('\n').slice(0,5).join('\n');
  assert.equal(header.match(/\b\d+\.\d+\.\d+-parallel\.\d+\b/)?.[0],version,`${doc}: current version differs from VERSION`);
 }
}
console.log(`Application package versions match VERSION: ${version}`);
