// What every row of the automation editor shares: the Hub, the name lookup
// for sentences, and the latest validation errors (ux.md §3.1), handed down
// through Svelte context so nested rows (if, and/or/not) get them too.
import { getContext, setContext } from 'svelte';
import type { Hub } from '../hub.svelte';
import { t, type Key } from '../i18n';
import { rowOf } from './model';
import type { Names } from './sentence';

export interface Problem {
  path: string;
  code: string;
  message?: string;
}

export class EditorCtx {
  errors = $state<Problem[]>([]);
  readonly names: Names;

  constructor(readonly hub: Hub) {
    this.names = {
      entity: (id) => hub.entity(id),
      scene: (id) => hub.scenes.get(id)?.document.name,
    };
  }

  /** The errors that belong to one row ("" for the automation itself). */
  errorsAt(row: string): Problem[] {
    return this.errors.filter((e) => rowOf(e.path) === row);
  }
}

/** A problem in words: ours for known codes, else the server's message. */
export function problemText(p: Problem): string {
  const key = `auto.err.${p.code}`;
  const s = t(key as Key);
  return s === key ? (p.message ?? t('errors.validation_failed')) : s;
}

const KEY = Symbol('automation-editor');

export function setEditor(ctx: EditorCtx): void {
  setContext(KEY, ctx);
}

export function getEditor(): EditorCtx {
  return getContext<EditorCtx>(KEY);
}
