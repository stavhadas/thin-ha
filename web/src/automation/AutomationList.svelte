<script lang="ts">
  // The automations list (FR-30, FR-35): a "Needs attention" group for
  // broken references and failed runs, then all others; a switch turns each
  // on or off.
  import { setAutomationEnabled, type Automation } from '../api/client';
  import { when } from '../home/text';
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';
  import { href } from '../router';
  import { EditorCtx } from './editor.svelte';
  import { needsAttention } from './model';
  import { summary } from './sentence';
  import { failed, resultText } from './trace';

  let { hub }: { hub: Hub } = $props();

  // svelte-ignore state_referenced_locally
  const names = new EditorCtx(hub).names;
  const all = $derived(hub.automationList());
  const attention = $derived(all.filter(needsAttention));
  const rest = $derived(all.filter((a) => !needsAttention(a)));

  async function setEnabled(a: Automation, on: boolean) {
    const r = await hub.run(() => setAutomationEnabled(a.id, on));
    if (r) hub.automations.set(r.value.id, r.value);
  }

  // Who can't edit an automation sees its last run instead.
  const page = (id: string) => href({ name: hub.admin ? 'automation' : 'trace', id });

  function badge(a: Automation): string {
    if (a.problems.length > 0) return t('auto.badge_problem');
    if (a.running) return t('auto.running');
    if (!a.document.enabled) return t('auto.badge_off');
    if (a.last_run_at) {
      return t('auto.badge_ran', {
        result: resultText(a.last_result ?? ''),
        time: when(a.last_run_at),
      });
    }
    return t('auto.never_ran');
  }
</script>

{#snippet rows(list: Automation[])}
  <ul class="st-list">
    {#each list as a (a.id)}
      <li class="st-row">
        <a class="st-grow au-link" href={page(a.id)}>
          <b>{a.document.name}</b><br />
          <span class="st-muted">{summary(names, a.document)}</span><br />
          <span class="au-badge" class:au-bad={a.problems.length > 0 || failed(a.last_result)}>
            {badge(a)}
          </span>
        </a>
        {#if hub.admin}
          <input
            type="checkbox"
            role="switch"
            aria-label={t('auto.enabled_named', { name: a.document.name })}
            checked={a.document.enabled}
            onchange={(ev) => void setEnabled(a, ev.currentTarget.checked)}
          />
        {/if}
      </li>
    {/each}
  </ul>
{/snippet}

{#if all.length === 0}
  <div class="au-empty">
    <div class="au-big" aria-hidden="true">⚡</div>
    <h2>{t('auto.empty_title')}</h2>
    <p class="st-muted">{t('auto.empty_body')}</p>
    {#if hub.admin}
      <a class="st-btn primary block" href={href({ name: 'automation', id: 'new' })}>
        {t('auto.empty_action')}
      </a>
    {/if}
  </div>
{:else}
  {#if attention.length > 0}
    <h2>{t('auto.attention')}</h2>
    {@render rows(attention)}
  {/if}
  {#if rest.length > 0}
    <h2>{t('auto.all')}</h2>
    {@render rows(rest)}
  {/if}
{/if}
