<script lang="ts">
  // The "Name & room" step of Add device (ux.md add-device, FR-02/FR-11).
  import { removeDevice, updateDevice } from '../api/client';
  import { icon } from '../home/text';
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';
  import RoomPicker from '../settings/RoomPicker.svelte';

  let {
    hub,
    id,
    unsupported,
    ondone,
  }: {
    hub: Hub;
    id: string;
    unsupported: boolean;
    ondone: (next: 'another' | 'done') => void;
  } = $props();

  const device = $derived(hub.devices.get(id));
  const entities = $derived(hub.entitiesOf(id));
  let name = $state('');
  let area = $state<string | null>(null);
  let touched = $state(false);
  let busy = $state(false);

  // Start from the name the core gave the device until the user types.
  $effect(() => {
    if (!touched && device) {
      name = device.name;
      area = device.area_id;
    }
  });

  async function save(next: 'another' | 'done') {
    const n = name.trim();
    if (!n) return;
    busy = true;
    const ok = await hub.run(() => updateDevice(id, { name: n, area_id: area }));
    busy = false;
    if (ok) ondone(next);
  }

  async function remove() {
    busy = true;
    const ok = await hub.run(async () => {
      await removeDevice(id);
      return true;
    });
    busy = false;
    if (ok) ondone('another');
  }
</script>

<section class="card" aria-labelledby="name-h">
  <h2 id="name-h">{t('add.name_title')}</h2>
  {#if unsupported}
    <p>{t('add.unsupported')}</p>
    <p class="muted">{t('add.unsupported_help')}</p>
    <button type="button" class="btn danger block" disabled={busy} onclick={remove}>
      {t('add.remove')}
    </button>
    <button
      type="button"
      class="btn block"
      disabled={busy}
      onclick={() => {
        ondone('another');
      }}
    >
      {t('add.keep')}
    </button>
  {:else}
    <form
      onsubmit={(ev) => {
        ev.preventDefault();
        void save('done');
      }}
    >
      <label for="dev-name">{t('add.name')}</label>
      <input
        id="dev-name"
        bind:value={name}
        maxlength="64"
        required
        oninput={() => (touched = true)}
      />
      <div class="label">{t('rooms.room')}</div>
      <RoomPicker {hub} bind:value={area} />
      {#if entities.length > 0}
        <div class="label">{t('add.provides')}</div>
        <ul class="list">
          {#each entities as e (e.id)}
            <li>
              <span aria-hidden="true">{icon(e)}</span>
              {e.name}
              {#if e.hidden}<span class="muted">{t('add.hidden')}</span>{/if}
            </li>
          {/each}
        </ul>
      {/if}
      <button
        type="button"
        class="btn primary block"
        disabled={busy}
        onclick={() => void save('another')}
      >
        {t('add.save_another')}
      </button>
      <button type="submit" class="btn block" disabled={busy}>{t('add.save_done')}</button>
    </form>
  {/if}
</section>

<style>
  .card {
    padding: 0.9rem;
    border-radius: 12px;
    background: var(--tile);
    margin-bottom: 1rem;
  }
  h2 {
    font-size: 1.1rem;
    margin-top: 0;
  }
  label,
  .label {
    display: block;
    font-weight: 600;
    margin: 0.8rem 0 0.4rem;
  }
  input {
    box-sizing: border-box;
    width: 100%;
    min-height: 44px;
    padding: 0 0.6rem;
    font: inherit;
    border-radius: 8px;
    border: 1px solid var(--muted);
    background: var(--bg);
    color: var(--fg);
  }
  .list {
    list-style: none;
    padding: 0;
    margin: 0;
  }
  .list li {
    padding: 0.35rem 0;
  }
  .muted {
    color: var(--muted);
  }
  .btn {
    display: block;
    box-sizing: border-box;
    width: 100%;
    min-height: 44px;
    margin-top: 0.75rem;
    padding: 0.7rem 1rem;
    border: 1px solid var(--muted);
    border-radius: 10px;
    background: var(--tile);
    color: var(--fg);
    font: inherit;
    cursor: pointer;
  }
  .btn.primary {
    background: var(--focus);
    border-color: var(--focus);
    color: var(--bg);
  }
  .btn.danger {
    background: #b91c1c;
    border-color: #b91c1c;
    color: #fff;
  }
</style>
