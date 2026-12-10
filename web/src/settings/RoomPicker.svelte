<script lang="ts">
  // Room chips with "＋ New room" (ux.md add-device, settings): picks an area
  // id, or null for no room.
  import { createArea } from '../api/client';
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';

  let { hub, value = $bindable() }: { hub: Hub; value: string | null } = $props();

  let adding = $state(false);
  let name = $state('');

  async function add(ev: SubmitEvent) {
    ev.preventDefault();
    const n = name.trim();
    if (!n) return;
    const a = await hub.run(() => createArea(n));
    if (!a) return;
    await hub.reloadAreas();
    value = a.id;
    name = '';
    adding = false;
  }
</script>

<div class="chips" role="radiogroup" aria-label={t('rooms.room')}>
  <button
    type="button"
    role="radio"
    class="chip"
    aria-checked={value === null}
    onclick={() => (value = null)}
  >
    {t('rooms.none')}
  </button>
  {#each hub.areas as a (a.id)}
    <button
      type="button"
      role="radio"
      class="chip"
      aria-checked={value === a.id}
      onclick={() => (value = a.id)}
    >
      {a.name}
    </button>
  {/each}
  {#if !adding}
    <button type="button" class="chip add" onclick={() => (adding = true)}>{t('rooms.new')}</button>
  {/if}
</div>
{#if adding}
  <form class="new" onsubmit={add}>
    <label class="sr" for="new-room">{t('rooms.new_name')}</label>
    <!-- svelte-ignore a11y_autofocus -->
    <input
      id="new-room"
      bind:value={name}
      maxlength="64"
      placeholder={t('rooms.new_name')}
      autofocus
    />
    <button type="submit" class="chip">{t('rooms.add')}</button>
    <button type="button" class="chip" onclick={() => (adding = false)}>
      {t('common.cancel')}
    </button>
  </form>
{/if}

<style>
  .chips,
  .new {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
  }
  .new {
    margin-top: 0.5rem;
  }
  .new input {
    flex: 1;
    min-width: 8rem;
    min-height: 44px;
    padding: 0 0.6rem;
    font: inherit;
    border-radius: 8px;
    border: 1px solid var(--muted);
    background: var(--tile);
    color: var(--fg);
  }
  .chip {
    min-height: 44px;
    padding: 0 1rem;
    border: 1px solid var(--muted);
    border-radius: 999px;
    background: transparent;
    color: var(--fg);
    font: inherit;
    cursor: pointer;
  }
  .chip[aria-checked='true'] {
    background: var(--focus);
    border-color: var(--focus);
    color: var(--bg);
  }
  .chip.add {
    border-style: dashed;
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
    white-space: nowrap;
  }
</style>
