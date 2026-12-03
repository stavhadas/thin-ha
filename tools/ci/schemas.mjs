// CT-1: every schemas/*.json is a valid JSON Schema 2020-12 and every $ref resolves.
// CT-2: every schemas/examples/valid/* validates; every invalid/* fails.
//
// Usage: node schemas.mjs [schemas-dir] [examples-dir]
// The examples dir defaults to <schemas-dir>/examples. CT-5 reuses this with
// the current schemas and the valid examples of the last release.
import { readdirSync, readFileSync } from 'node:fs';
import { basename, join, resolve } from 'node:path';
import { Ajv2020 } from 'ajv/dist/2020.js';
import addFormats from 'ajv-formats';

const root = resolve(import.meta.dirname, '../..');
const schemaDir = resolve(process.argv[2] ?? join(root, 'schemas'));
const exampleDir = resolve(process.argv[3] ?? join(schemaDir, 'examples'));

// Strict: unknown keywords and formats fail. strictTypes and strictRequired
// are Ajv style rules that reject valid idioms used in schemas/ (a parent
// `required` with the properties in oneOf branches; `pattern` in an allOf
// branch of a string), so they are off.
const ajv = new Ajv2020({ strict: true, strictTypes: false, strictRequired: false, allErrors: true });
addFormats.default(ajv);

let failures = 0;
const fail = (msg) => {
  failures++;
  console.error(`FAIL ${msg}`);
};
const readJSON = (file) => JSON.parse(readFileSync(file, 'utf8'));

// CT-1: load everything first so cross-file $refs resolve, then compile each.
const schemaFiles = readdirSync(schemaDir).filter((f) => f.endsWith('.json'));
for (const f of schemaFiles) ajv.addSchema(readJSON(join(schemaDir, f)), f);
const validators = {};
for (const f of schemaFiles) {
  try {
    validators[f] = ajv.getSchema(f);
    if (!validators[f]) fail(`${f}: not compiled`);
  } catch (err) {
    fail(`${f}: ${err.message}`);
  }
}
console.log(`CT-1 ${schemaFiles.length} schemas compiled`);

// CT-2: the schema is chosen by file name prefix (schemas/examples/README.md).
function schemaFor(file) {
  const prefix = basename(file).split('-')[0];
  return validators[`${prefix}.v1.json`];
}

// CT_VALID_ONLY=1 (CT-5): only valid examples matter; a schema may accept more.
const kinds = [
  ['valid', true],
  ['invalid', false],
].filter(([kind]) => kind === 'valid' || !process.env.CT_VALID_ONLY);
for (const [kind, want] of kinds) {
  let dir;
  try {
    dir = readdirSync(join(exampleDir, kind)).filter((f) => f.endsWith('.json'));
  } catch {
    if (kind === 'valid') fail(`${exampleDir}/${kind}: missing`);
    continue;
  }
  for (const f of dir) {
    const validate = schemaFor(f);
    if (!validate) {
      fail(`${kind}/${f}: no schema for prefix`);
      continue;
    }
    const ok = validate(readJSON(join(exampleDir, kind, f)));
    if (ok !== want) {
      const why = ok ? 'validates but must fail' : ajv.errorsText(validate.errors);
      fail(`${kind}/${f}: ${why}`);
    }
  }
  console.log(`CT-2 ${dir.length} ${kind} examples checked`);
}

if (failures > 0) {
  console.error(`${failures} failure(s)`);
  process.exit(1);
}
