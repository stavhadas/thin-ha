<script lang="ts">
  // One trigger, condition or action: its sentence, its errors, and its
  // form when opened.
  import type { RuleNode } from '../api/client';
  import { t } from '../i18n';
  import { getEditor, problemText } from './editor.svelte';
  import { iconOf, type Block } from './model';
  import NodeForm from './NodeForm.svelte';
  import { actionText, conditionText, triggerText } from './sentence';

  let {
    block,
    node,
    path,
    depth,
    first,
    last,
    open,
    onremove,
    onmove,
  }: {
    block: Block;
    node: RuleNode;
    path: string;
    depth: number;
    first: boolean;
    last: boolean;
    open: boolean;
    onremove: () => void;
    onmove: (by: -1 | 1) => void;
  } = $props();

  const ctx = getEditor();
  // svelte-ignore state_referenced_locally
  let expanded = $state(open);
  const text = $derived(
    block === 'trigger'
      ? triggerText(ctx.names, node)
      : block === 'condition'
        ? conditionText(ctx.names, node)
        : actionText(ctx.names, node),
  );
  const errs = $derived(ctx.errorsAt(path));
  const formId = $derived(`f${path.replaceAll('/', '-')}`);
</script>

<li class="au-row" class:au-bad={errs.length > 0}>
  <div class="au-head">
    <button
      type="button"
      class="au-main"
      aria-expanded={expanded}
      aria-controls={formId}
      onclick={() => (expanded = !expanded)}
    >
      <span aria-hidden="true" class="au-ico">{iconOf(block, node)}</span>
      <span class="st-grow">{text}</span>
    </button>
    {#if !(first && last)}
      <button
        type="button"
        class="st-btn au-small"
        aria-label={t('auto.move_up', { what: text })}
        disabled={first}
        onclick={() => {
          onmove(-1);
        }}
      >
        ↑
      </button>
      <button
        type="button"
        class="st-btn au-small"
        aria-label={t('auto.move_down', { what: text })}
        disabled={last}
        onclick={() => {
          onmove(1);
        }}
      >
        ↓
      </button>
    {/if}
    <button
      type="button"
      class="st-btn au-small"
      aria-label={t('auto.remove', { what: text })}
      onclick={onremove}
    >
      🗑
    </button>
  </div>
  {#each errs as e, i (i)}
    <p class="au-err">{problemText(e)}</p>
  {/each}
  {#if expanded}
    <div class="au-form" id={formId}>
      <NodeForm {block} {node} {path} {depth} />
    </div>
  {/if}
</li>
