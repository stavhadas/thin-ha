<script lang="ts">
  // One block of rows (When / Only if / Then, or a nested list) with its
  // "＋ Add" picker. Nesting stops at 3 levels (rule-format §2).
  import type { RuleNode } from '../api/client';
  import { t } from '../i18n';
  import { getEditor } from './editor.svelte';
  import { ACTION_KINDS, blank, CONDITION_KINDS, TRIGGER_KINDS, type Block } from './model';
  import NodeRow from './NodeRow.svelte';

  let {
    block,
    list,
    path,
    depth,
  }: { block: Block; list: RuleNode[]; path: string; depth: number } = $props();

  const ctx = getEditor();
  let picking = $state(false);
  let fresh = $state<RuleNode | null>(null);

  const NESTING = new Set(['and', 'or', 'not', 'if']);
  const kinds = $derived(
    (block === 'trigger'
      ? TRIGGER_KINDS
      : block === 'condition'
        ? CONDITION_KINDS
        : ACTION_KINDS
    ).filter((k) => depth < 3 || !NESTING.has(k.id)),
  );
  const addLabel = $derived(
    block === 'trigger'
      ? t('auto.add_trigger')
      : block === 'condition'
        ? t('auto.add_condition')
        : t('auto.add_action'),
  );

  function first(kind: string): string {
    if (kind === 'scene') return ctx.hub.sceneList()[0]?.id ?? '';
    if (kind === 'helper') {
      return (
        ctx.hub.home.list().find((e) => e.domain === 'toggle' || e.domain === 'timer')?.id ?? ''
      );
    }
    return '';
  }

  function add(kind: string) {
    list.push(blank(block, kind, first(kind)));
    fresh = list[list.length - 1] ?? null;
    picking = false;
  }

  function move(i: number, by: -1 | 1) {
    const [n] = list.splice(i, 1);
    if (n) list.splice(i + by, 0, n);
  }
</script>

{#if list.length > 0}
  <ul class="au-rows">
    {#each list as node, i (node)}
      <NodeRow
        {block}
        {node}
        path={`${path}/${String(i)}`}
        {depth}
        first={i === 0}
        last={i === list.length - 1}
        open={node === fresh}
        onremove={() => list.splice(i, 1)}
        onmove={(by: -1 | 1) => {
          move(i, by);
        }}
      />
    {/each}
  </ul>
{/if}
<button
  type="button"
  class="st-btn au-add"
  aria-expanded={picking}
  onclick={() => (picking = !picking)}
>
  {addLabel}
</button>
{#if picking}
  <div class="au-picker" role="group" aria-label={addLabel}>
    {#each kinds as k (k.id)}
      <button
        type="button"
        class="au-kind"
        onclick={() => {
          add(k.id);
        }}
      >
        <span aria-hidden="true" class="au-ico">{k.icon}</span>
        <span class="st-grow">
          {t(k.label)}{#if k.hint}<br /><span class="st-muted">{t(k.hint)}</span>{/if}
        </span>
      </button>
    {/each}
  </div>
{/if}
