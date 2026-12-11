// Words for a run's trace (rule-format §6.4, automation-trace mockup).
import type { AutomationDoc, RuleNode } from '../api/client';
import { errorText, t, type Key } from '../i18n';

/** "Completed", "Conditions not met", …; unknown results as they are. */
export function resultText(result: string): string {
  const key = `auto.result.${result}`;
  const s = t(key as Key);
  return s === key ? result : s;
}

/** Whether a result is a failure worth flagging. */
export function failed(result: string | null | undefined): boolean {
  return (
    result === 'stopped_on_error' ||
    result === 'wait_timeout' ||
    result === 'dropped_after_restart' ||
    result === 'disabled_by_loop_protection'
  );
}

/** A step's outcome: "Done", "Took the Then branch", or the error in words. */
export function stepText(result: string, type: string): string {
  switch (result) {
    case 'ok':
      return t('auto.step.ok');
    case 'then':
      return t('auto.step.then');
    case 'else':
      return t('auto.step.else');
    case 'none':
      return t('auto.step.none');
    case 'timeout':
      return t('auto.step.timeout');
  }
  return type === 'if' ? result : errorText(result);
}

/** A trace note in words. */
export function noteText(note: string): string {
  const key = `auto.note.${note}`;
  const s = t(key as Key);
  return s === key ? note : s;
}

/** The trigger, condition or action at a trace path such as "actions/1/then/0". */
export function nodeAt(doc: AutomationDoc, path: string): RuleNode | undefined {
  let cur: unknown = doc;
  for (const seg of path.replace(/^\//, '').split('/')) {
    if (Array.isArray(cur)) cur = cur[Number(seg)];
    else if (typeof cur === 'object' && cur !== null) cur = (cur as Record<string, unknown>)[seg];
    else return undefined;
  }
  return typeof cur === 'object' && cur !== null && 'type' in cur ? (cur as RuleNode) : undefined;
}

/** How deep a step is nested, for indenting: "actions/1/then/0" → 1. */
export function depthOf(path: string): number {
  return Math.max(0, (path.match(/\/(then|else)\//g) ?? []).length);
}
