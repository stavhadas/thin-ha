// FE-7: the initial load (index.html plus the JS and CSS it references) must be
// ≤ 150 KB gzipped. Lazily loaded chunks (such as uPlot) are not counted.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { gzipSync } from 'node:zlib';

const LIMIT = 150 * 1024;
const dist = fileURLToPath(new URL('../../internal/web/dist/', import.meta.url));

const html = readFileSync(join(dist, 'index.html'));
const refs = [...html.toString().matchAll(/(?:src|href)="\/(assets\/[^"]+\.(?:js|css))"/g)].map(
  (m) => m[1],
);

let total = gzipSync(html, { level: 9 }).length;
const rows = [['index.html', total]];
for (const ref of new Set(refs)) {
  const size = gzipSync(readFileSync(join(dist, ref)), { level: 9 }).length;
  rows.push([ref, size]);
  total += size;
}

for (const [name, size] of rows) console.log(`${(size / 1024).toFixed(1).padStart(8)} KB  ${name}`);
const pass = total <= LIMIT;
console.log(
  `${(total / 1024).toFixed(1).padStart(8)} KB  total (limit ${LIMIT / 1024} KB) ${pass ? 'ok' : 'OVER BUDGET'}`,
);
process.exit(pass ? 0 : 1);
