<script lang="ts">
  // Settings › Rooms (FR-12): add, rename, reorder and delete. Deleting a
  // room moves its devices to Unassigned.
  import { createArea, deleteArea, renameArea, setAreaOrder } from '../api/client';
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';
  import { href } from '../router';
  import { move } from './text';

  let { hub }: { hub: Hub } = $props();

  let newName = $state('');
  let editing = $state<string | null>(null);
  let draft = $state('');
  let deleting = $state<string | null>(null);

  async function add(ev: SubmitEvent) {
    ev.preventDefault();
    const n = newName.trim();
    if (!n) return;
    if (await hub.run(() => createArea(n))) {
      newName = '';
      await hub.reloadAreas();
    }
  }

  async function rename(ev: SubmitEvent, id: string) {
    ev.preventDefault();
    const n = draft.trim();
    if (n) {
      await hub.run(() => renameArea(id, n));
      await hub.reloadAreas();
    }
    editing = null;
  }

  async function reorder(index: number, by: -1 | 1) {
    const ids = move(
      hub.areas.map((a) => a.id),
      index,
      by,
    );
    hub.areas = ids.flatMap((id, i) => {
      const a = hub.areas.find((x) => x.id === id);
      return a ? [{ ...a, order: i }] : [];
    });
    await hub.run(() => setAreaOrder(ids));
    await hub.reloadAreas();
  }

  async function remove(id: string) {
    deleting = null;
    await hub.run(() => deleteArea(id));
    await hub.reloadAreas();
  }

  const count = (id: string) => hub.deviceList().filter((d) => d.area_id === id).length;
</script>

<header class="st-top">
  <a
    class="st-back"
    href={href({ name: 'settings', page: 'index' })}
    aria-label={t('settings.back')}
  >
    ‹
  </a>
  <h1>{t('settings.rooms')}</h1>
</header>
<div class="st-content">
  <form class="st-field" onsubmit={add}>
    <label class="st-sr" for="room-new">{t('rooms.new_name')}</label>
    <input
      id="room-new"
      class="st-input st-grow"
      bind:value={newName}
      maxlength="64"
      placeholder={t('rooms.new_name')}
    />
    <button type="submit" class="st-btn primary" disabled={!newName.trim()}>
      {t('rooms.add')}
    </button>
  </form>

  {#if hub.areas.length === 0}
    <p class="st-muted">{t('rooms.none_yet')}</p>
  {:else}
    <ul class="st-list">
      {#each hub.areas as a, i (a.id)}
        <li>
          {#if editing === a.id}
            <form class="st-row" onsubmit={(ev) => void rename(ev, a.id)}>
              <label class="st-sr" for={`rn-${a.id}`}>{t('rooms.rename')}</label>
              <!-- svelte-ignore a11y_autofocus -->
              <input
                id={`rn-${a.id}`}
                class="st-input st-grow"
                bind:value={draft}
                maxlength="64"
                autofocus
              />
              <button type="submit" class="st-btn primary">{t('common.save')}</button>
              <button type="button" class="st-btn" onclick={() => (editing = null)}>
                {t('common.cancel')}
              </button>
            </form>
          {:else}
            <div class="st-row">
              <span class="st-grow">
                {a.name}<br /><span class="st-muted">{t('devices.count', { n: count(a.id) })}</span>
              </span>
              <button
                type="button"
                class="st-btn"
                aria-label={t('rooms.move_up', { name: a.name })}
                disabled={i === 0}
                onclick={() => void reorder(i, -1)}
              >
                ↑
              </button>
              <button
                type="button"
                class="st-btn"
                aria-label={t('rooms.move_down', { name: a.name })}
                disabled={i === hub.areas.length - 1}
                onclick={() => void reorder(i, 1)}
              >
                ↓
              </button>
              <button
                type="button"
                class="st-btn"
                aria-label={t('rooms.rename_named', { name: a.name })}
                onclick={() => {
                  draft = a.name;
                  editing = a.id;
                }}
              >
                ✎
              </button>
              <button
                type="button"
                class="st-btn"
                aria-label={t('rooms.delete_named', { name: a.name })}
                onclick={() => (deleting = a.id)}
              >
                🗑
              </button>
            </div>
            {#if deleting === a.id}
              <div class="st-confirm" role="alertdialog" aria-labelledby={`del-${a.id}`}>
                <p id={`del-${a.id}`}>{t('rooms.delete_confirm', { name: a.name })}</p>
                <button type="button" class="st-btn danger block" onclick={() => void remove(a.id)}>
                  {t('rooms.delete')}
                </button>
                <button type="button" class="st-btn block" onclick={() => (deleting = null)}>
                  {t('common.cancel')}
                </button>
              </div>
            {/if}
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
</div>
