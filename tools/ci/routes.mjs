// CT-3: routes in the Go router ↔ operations in api/openapi.yaml.
// Reads the router's routes as JSON on stdin (go run ./tools/routes).
//
// CT3_MODE=subset (M0–M4): every API route is in the spec with the same x-role.
// CT3_MODE=equal  (from M5): additionally, every spec operation has a route.
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { parse } from 'yaml';

const API_PREFIX = '/api/v1';
const METHODS = ['get', 'put', 'post', 'delete', 'patch', 'head', 'options'];
const mode = process.env.CT3_MODE ?? 'subset';

const specFile = resolve(import.meta.dirname, '../../api/openapi.yaml');
const spec = parse(readFileSync(specFile, 'utf8'));
const routes = JSON.parse(readFileSync(0, 'utf8')).filter((r) => r.api);

// Operations keyed by "METHOD /full/path". Paths with their own root-level
// servers entry (like /health) are served outside /api/v1.
const ops = new Map();
for (const [path, item] of Object.entries(spec.paths ?? {})) {
  const atRoot = (item.servers ?? []).some((s) => !new URL(s.url).pathname.startsWith(API_PREFIX));
  const full = atRoot ? path : API_PREFIX + path;
  for (const m of METHODS) {
    if (item[m]) ops.set(`${m.toUpperCase()} ${full}`, item[m]['x-role']);
  }
}

let failures = 0;
const fail = (msg) => {
  failures++;
  console.error(`FAIL ${msg}`);
};

for (const r of routes) {
  const key = `${r.method} ${r.path}`;
  if (!ops.has(key)) fail(`${key}: route is not in api/openapi.yaml`);
  else if (ops.get(key) !== r.role) fail(`${key}: router role ${r.role}, spec x-role ${ops.get(key)}`);
}
if (mode === 'equal') {
  const have = new Set(routes.map((r) => `${r.method} ${r.path}`));
  for (const key of ops.keys()) if (!have.has(key)) fail(`${key}: in the spec but not routed`);
}

console.log(`CT-3 (${mode}) ${routes.length} API routes, ${ops.size} spec operations`);
if (failures > 0) process.exit(1);
