// Writes manifest.json for a staged package tree (package.md §4).
// Usage: node manifest.mjs <stage-dir> <version> <commit> <source-date-epoch> [ci-run-url]
// Node.js and Z2M entries come from NODE_VERSION and Z2M_VERSION in the
// environment; a core-only dev package leaves them out. TAILSCALE_VERSION too.
import { createHash } from 'node:crypto';
import { readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs';
import { join, relative, sep } from 'node:path';

const [stage, version, commit, epoch, ciRun = ''] = process.argv.slice(2);
if (!stage || !version || !commit || !epoch) {
  console.error('usage: manifest.mjs <stage-dir> <version> <commit> <source-date-epoch> [ci-run-url]');
  process.exit(2);
}

function walk(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const p = join(dir, e.name);
    if (e.isSymbolicLink()) throw new Error(`symlinks are not allowed in a package: ${p}`);
    return e.isDirectory() ? walk(p) : [p];
  });
}

const files = walk(stage)
  .map((p) => relative(stage, p).split(sep).join('/'))
  .filter((p) => p !== 'manifest.json' && p !== 'manifest.sig')
  .sort()
  .map((path) => {
    const full = join(stage, path);
    const st = statSync(full);
    return {
      path,
      sha256: createHash('sha256').update(readFileSync(full)).digest('hex'),
      size: st.size,
      mode: (st.mode & 0o777).toString(8).padStart(4, '0'),
    };
  });

const installed = files.reduce((n, f) => n + f.size, 0);
const built = new Date(Number(epoch) * 1000).toISOString().replace('.000Z', 'Z');
const goVersion = readFileSync(join(import.meta.dirname, '../../go.mod'), 'utf8').match(
  /^toolchain (\S+)/m,
)?.[1];

const manifest = {
  package_format: 1,
  name: 'thin-ha',
  version,
  channel: 'beta',
  arch: 'arm64',
  os: 'linux',
  min_upgrade_from: '0.0.0',
  released: built,
  schema_version: 0,
  api_version: 1,
  rule_format: 1,
  backup_format: 1,
  components: {
    core: { version, commit },
    ...(process.env.Z2M_VERSION ? { z2m: { version: process.env.Z2M_VERSION } } : {}),
    ...(process.env.NODE_VERSION ? { node: { version: process.env.NODE_VERSION } } : {}),
    ...(process.env.TAILSCALE_VERSION ? { tailscale: { version: process.env.TAILSCALE_VERSION } } : {}),
  },
  build: { date: built, go_version: goVersion, ci_run: ciRun, source_date_epoch: Number(epoch) },
  installed_size: installed,
  requirements: { min_free_disk: installed * 3, min_ram: 900000000 },
  files,
};

writeFileSync(join(stage, 'manifest.json'), JSON.stringify(manifest, null, 2) + '\n');
console.log(`manifest: ${files.length} files, ${installed} bytes installed`);
