<script lang="ts">
  // Last run (FR-35, automation-trace mockup): what started it, which
  // conditions passed, and each step, all in the editor's sentences.
  import {
    codeOf,
    getAutomation,
    getAutomationTrace,
    type AutomationDoc,
    type RuleNode,
    type Trace,
  } from '../api/client';
  import { when } from '../home/text';
  import type { Hub } from '../hub.svelte';
  import { errorText, t } from '../i18n';
  import { href } from '../router';
  import { EditorCtx } from './editor.svelte';
  import { actionText, conditionText, triggerText } from './sentence';
  import { depthOf, failed, nodeAt, noteText, resultText, stepText } from './trace';

  let { hub, id }: { hub: Hub; id: string } = $props();

  // svelte-ignore state_referenced_locally
  const names = new EditorCtx(hub).names;
  let trace = $state<Trace | null>(null);
  let doc = $state<AutomationDoc | null>(null);
  let missing = $state<string | null>(null);

  async function load() {
    missing = null;
    try {
      doc = (await getAutomation(id)).value.document;
    } catch (err) {
      missing = codeOf(err);
      return;
    }
    try {
      trace = await getAutomationTrace(id);
    } catch (err) {
      missing = codeOf(err) === 'not_found' ? 'never' : codeOf(err);
    }
  }
  void load();

  // a newer run replaces the page's trace
  let seen = $state<string | null | undefined>(undefined);
  $effect(() => {
    const last = hub.automations.get(id)?.last_run_at;
    if (seen !== undefined && last !== seen) void load();
    seen = last;
  });

  const started = $derived.by(() => {
    if (!trace || !doc) return '';
    const tr = trace.trigger;
    if (tr.type === 'manual') return t('auto.trace.manual');
    const index = typeof tr.index === 'number' ? tr.index : -1;
    const node = doc.triggers[index];
    return node ? triggerText(names, node) : typeof tr.type === 'string' ? tr.type : '';
  });

  const cond = (path: string) => {
    const n = doc ? nodeAt(doc, path) : undefined;
    return n ? conditionText(names, n) : path;
  };
  const step = (path: string): string => {
    const n: RuleNode | undefined = doc ? nodeAt(doc, path) : undefined;
    return n ? actionText(names, n) : path;
  };
</script>

<header class="st-top">
  <a
    class="st-back"
    href={href(
      hub.admin ? { name: 'automation', id } : { name: 'automations', view: 'automations' },
    )}
    aria-label={t('auto.trace.back')}
  >
    ‹
  </a>
  <h1>{t('auto.trace.title')}</h1>
</header>
<div class="st-content">
  {#if missing === 'never'}
    <p class="st-muted">
      {hub.automations.get(id)?.running ? t('auto.running') : t('auto.never_ran')}
    </p>
  {:else if missing}
    <p>{errorText(missing)}</p>
  {:else if trace && doc}
    <p class="au-result" class:au-bad={failed(trace.result)}>
      <b>{doc.name}</b><br />
      {resultText(trace.result)} · {when(trace.started_at)}
    </p>
    <h2>{t('auto.trace.started_by')}</h2>
    <ul class="st-list">
      <li class="st-row"><span class="st-grow">{started}</span></li>
    </ul>
    {#if trace.conditions.length > 0}
      <h2>{t('auto.only_if')}</h2>
      <ul class="st-list">
        {#each trace.conditions as c, i (i)}
          <li class="st-row">
            <span aria-hidden="true">{c.result ? '✓' : '✗'}</span>
            <span class="st-grow">
              {cond(c.path)}
              <br /><span class="st-muted">
                {c.result ? t('auto.trace.true') : t('auto.trace.false')}{#if c.reason}
                  · {c.reason}{/if}
              </span>
            </span>
          </li>
        {/each}
      </ul>
    {/if}
    {#if trace.steps.length > 0}
      <h2>{t('auto.then')}</h2>
      <ul class="st-list">
        {#each trace.steps as s, i (i)}
          <li class="st-row" style:padding-left={`${String(0.9 + depthOf(s.path) * 1.2)}rem`}>
            <span aria-hidden="true">{s.result === 'ok' || s.type === 'if' ? '✓' : '✗'}</span>
            <span class="st-grow">
              {step(s.path)}
              <br /><span class="st-muted">
                {stepText(s.result, s.type)}{#if s.started_at}
                  · {when(s.started_at)}{/if}
              </span>
            </span>
          </li>
        {/each}
      </ul>
    {/if}
    {#each trace.notes ?? [] as n (n)}
      <p class="st-muted">{noteText(n)}</p>
    {/each}
  {:else}
    <p class="st-muted">{t('auto.loading')}</p>
  {/if}
</div>
