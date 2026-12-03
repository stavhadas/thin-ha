// PR checks. Inputs come from the environment, never from the command line.
//   title: TITLE is a Conventional Commit (GT-2, versioning.md §9.3)
//   body:  BODY has every "## " section of .github/pull_request_template.md (GT-5)
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const TYPES = ['feat', 'fix', 'docs', 'style', 'refactor', 'perf', 'test', 'build', 'ci', 'chore', 'revert'];
const TITLE_RE = new RegExp(`^(${TYPES.join('|')})(\\([a-z0-9-]+\\))?!?: \\S.{0,99}$`);

function checkTitle(title) {
  return TITLE_RE.test(title)
    ? []
    : [`PR title "${title}" is not a Conventional Commit: <type>[(scope)][!]: <summary>, type one of ${TYPES.join(', ')}`];
}

function checkBody(body, template) {
  const sections = template.split('\n').filter((l) => l.startsWith('## ')).map((l) => l.trim());
  const have = new Set((body ?? '').split(/\r?\n/).map((l) => l.trim()));
  return sections.filter((s) => !have.has(s)).map((s) => `PR body is missing the template section "${s}"`);
}

{
  const what = process.argv[2];
  let errors;
  if (what === 'title') {
    errors = checkTitle(process.env.TITLE ?? '');
  } else if (what === 'body') {
    const template = readFileSync(resolve(import.meta.dirname, '../../.github/pull_request_template.md'), 'utf8');
    errors = checkBody(process.env.BODY ?? '', template);
  } else {
    console.error('usage: pr-check.mjs title|body');
    process.exit(2);
  }
  for (const e of errors) console.error(`::error::${e}`);
  if (errors.length === 0) console.log(`${what} ok`);
  process.exit(errors.length ? 1 : 0);
}
