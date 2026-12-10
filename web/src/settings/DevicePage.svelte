<script lang="ts">
  // Settings › Devices › one device (FR-04, FR-11, FR-12): rename, room,
  // its entities, the raw details, and remove with a confirm.
  import { ApiError, removeDevice, updateDevice } from '../api/client';
  import { icon, stateText, when } from '../home/text';
  import type { Hub } from '../hub.svelte';
  import { errorText, t } from '../i18n';
  import { href } from '../router';
  import RoomPicker from './RoomPicker.svelte';
  import { devicePower, deviceStatus } from './text';

  let { hub, id }: { hub: Hub; id: string } = $props();

  const device = $derived(hub.devices.get(id));
  const entities = $derived(hub.entitiesOf(id));
  let name = $state('');
  let area = $state<string | null>(null);
  let synced = $state(false);
  let confirming = $state(false);
  let removeError = $state<string | null>(null);
  let busy = $state(false);

  $effect(() => {
    if (device && !synced) {
      name = device.name;
      area = device.area_id;
      synced = true;
    }
  });

  async function rename(ev: SubmitEvent) {
    ev.preventDefault();
    const n = name.trim();
    if (n && n !== device?.name) await hub.run(() => updateDevice(id, { name: n }));
  }

  async function setArea(a: string | null) {
    area = a;
    if (a !== device?.area_id) await hub.run(() => updateDevice(id, { area_id: a }));
  }

  async function remove(force: boolean) {
    busy = true;
    removeError = null;
    try {
      await removeDevice(id, force);
      location.hash = href({ name: 'settings', page: 'devices' });
    } catch (err) {
      removeError = err instanceof ApiError && err.code ? err.code : 'internal';
    } finally {
      busy = false;
    }
  }

  const tileOf = (eid: string) => hub.home.tile(eid);
</script>

<header class="st-top">
  <a
    class="st-back"
    href={href({ name: 'settings', page: 'devices' })}
    aria-label={t('settings.back')}
  >
    ‹
  </a>
  <h1>{device?.name ?? t('devices.title_unknown')}</h1>
</header>
<div class="st-content">
  {#if !device}
    <p class="st-muted">{hub.devices.size === 0 ? t('home.loading') : t('devices.gone')}</p>
  {:else}
    <p class="st-muted">
      {[deviceStatus(device), devicePower(device, entities)].filter(Boolean).join(' · ')}
    </p>

    <h2>{t('devices.name')}</h2>
    <form class="st-field" onsubmit={rename}>
      <label class="st-sr" for="dev-name">{t('devices.name')}</label>
      <input id="dev-name" class="st-input st-grow" bind:value={name} maxlength="64" required />
      <button type="submit" class="st-btn" disabled={name.trim() === device.name}>
        {t('common.save')}
      </button>
    </form>

    <h2>{t('rooms.room')}</h2>
    <RoomPicker {hub} bind:value={() => area, (v) => void setArea(v)} />

    {#if entities.length > 0}
      <h2>{t('devices.entities')}</h2>
      <ul class="st-list">
        {#each entities as e (e.id)}
          {@const tl = tileOf(e.id)}
          <li>
            <a class="st-row" href={href({ name: 'entity', id: e.id })}>
              <span aria-hidden="true">{icon(e)}</span>
              <span class="st-grow">
                {e.name}
                {#if e.hidden}<span class="st-muted">{t('add.hidden')}</span>{/if}
              </span>
              <span class="st-muted">{tl ? stateText(tl) : ''}</span>
            </a>
          </li>
        {/each}
      </ul>
    {/if}

    <h2>{t('devices.details')}</h2>
    <dl class="st-list details">
      <div class="st-row">
        <dt>{t('devices.manufacturer')}</dt>
        <dd>{device.manufacturer ?? '—'}</dd>
      </div>
      <div class="st-row">
        <dt>{t('devices.model')}</dt>
        <dd>{device.model ?? '—'}</dd>
      </div>
      <div class="st-row">
        <dt>{t('devices.firmware')}</dt>
        <dd>{device.firmware ?? '—'}</dd>
      </div>
      <div class="st-row">
        <dt>{t('devices.address')}</dt>
        <dd><code>{device.id}</code></dd>
      </div>
      <div class="st-row">
        <dt>{t('devices.link_quality')}</dt>
        <dd>{device.link_quality ?? '—'}</dd>
      </div>
      <div class="st-row">
        <dt>{t('devices.last_seen')}</dt>
        <dd>{device.last_seen_at ? when(device.last_seen_at) : '—'}</dd>
      </div>
    </dl>

    {#if !confirming}
      <button type="button" class="st-btn danger block" onclick={() => (confirming = true)}>
        {t('devices.remove')}
      </button>
    {:else}
      <div class="st-confirm" role="alertdialog" aria-labelledby="rm-q">
        <p id="rm-q">{t('devices.remove_confirm', { name: device.name })}</p>
        <p>{t('devices.remove_help')}</p>
        {#if removeError}
          <p role="alert">{errorText(removeError)}</p>
          <button
            type="button"
            class="st-btn danger block"
            disabled={busy}
            onclick={() => void remove(true)}
          >
            {t('devices.remove_force')}
          </button>
        {:else}
          <button
            type="button"
            class="st-btn danger block"
            disabled={busy}
            onclick={() => void remove(false)}
          >
            {t('devices.remove')}
          </button>
        {/if}
        <button type="button" class="st-btn block" onclick={() => (confirming = false)}>
          {t('common.cancel')}
        </button>
      </div>
    {/if}
  {/if}
</div>

<style>
  .details {
    margin: 0;
  }
  .details .st-row + .st-row {
    border-top: 1px solid var(--bg);
  }
  dt {
    color: var(--muted);
  }
  dd {
    margin: 0;
    text-align: right;
    overflow-wrap: anywhere;
  }
</style>
