// G-13 / DP-1 / FE-8: every direct dependency in a manifest is listed in
// docs/dependencies.md, web runtime dependencies are in its Runtime table,
// and the Runtime table has at most 15 rows.
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const LIMIT = 15;
const root = resolve(import.meta.dirname, '../..');
const read = (p) => readFileSync(resolve(root, p), 'utf8');

const doc = read('docs/dependencies.md');
const section = (title) => {
  const start = doc.indexOf(`## ${title}`);
  if (start < 0) throw new Error(`docs/dependencies.md: no "## ${title}" section`);
  const end = doc.indexOf('\n## ', start + 1);
  return doc.slice(start, end < 0 ? undefined : end);
};
const names = (text) => new Set([...text.matchAll(/`([^`]+)`/g)].map((m) => m[1]));
const tableRows = (text) => text.split('\n').filter((l) => /^\|\s*\d+\s*\|/.test(l));

const runtime = section('Runtime');
const runtimeNames = names(runtime);
const allNames = names(doc);

let failures = 0;
const fail = (msg) => {
  failures++;
  console.error(`FAIL ${msg}`);
};

// go.mod: direct requires (not "// indirect").
const gomod = JSON.parse(execFileSync('go', ['mod', 'edit', '-json'], { cwd: root, encoding: 'utf8' }));
const goDirect = (gomod.Require ?? []).filter((r) => !r.Indirect).map((r) => r.Path);
for (const m of goDirect) if (!allNames.has(m)) fail(`go.mod: ${m} is not in docs/dependencies.md`);

// npm manifests: runtime deps must be in the Runtime table; dev deps anywhere.
for (const manifest of ['web/package.json', 'tools/ci/package.json']) {
  const pkg = JSON.parse(read(manifest));
  for (const d of Object.keys(pkg.dependencies ?? {})) {
    if (!runtimeNames.has(d)) fail(`${manifest}: runtime dependency ${d} is not in the Runtime table`);
  }
  for (const d of Object.keys(pkg.devDependencies ?? {})) {
    if (!allNames.has(d)) fail(`${manifest}: ${d} is not in docs/dependencies.md`);
  }
}

const count = tableRows(runtime).length;
if (count > LIMIT) fail(`G-13: ${count} runtime dependencies, limit ${LIMIT}`);

console.log(
  `G-13 ${count}/${LIMIT} runtime; ${goDirect.length} Go direct requires checked`,
);
if (failures > 0) process.exit(1);
