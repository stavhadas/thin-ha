<script lang="ts">
  // Settings › Zigbee (FR-05): when a silent device is shown as offline.
  import { onMount } from 'svelte';
  import { getSettings, updateSettings } from '../api/client';
  import { zigbeeBanner } from '../home/text';
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';
  import { href } from '../router';

  let { hub }: { hub: Hub } = $props();

  let mains = $state<number | null>(null);
  let battery = $state<number | null>(null);
  let etag = '';
  let saved = $state(false);

  async function load() {
    const s = await hub.run(() => getSettings());
    if (!s) return;
    mains = s.value.zigbee.availability.mains_timeout_min;
    battery = s.value.zigbee.availability.battery_timeout_h;
    etag = s.etag;
  }
  onMount(() => void load());

  async function save(ev: SubmitEvent) {
    ev.preventDefault();
    if (mains === null || battery === null) return;
    saved = false;
    const s = await hub.run(() =>
      updateSettings(
        { zigbee: { availability: { mains_timeout_min: mains, battery_timeout_h: battery } } },
        etag,
      ),
    );
    if (s) {
      etag = s.etag;
      saved = true;
    } else {
      await load();
    }
  }
</script>

<header class="st-top">
  <a
    class="st-back"
    href={href({ name: 'settings', page: 'index' })}
    aria-label={t('settings.back')}
  >
    ‹
  </a>
  <h1>{t('settings.zigbee')}</h1>
</header>
<div class="st-content">
  {#if hub.zigbee}
    <p class="st-muted">
      {zigbeeBanner(hub.zigbee.status, hub.zigbee.reason) ?? t('zigbee.ready')}
    </p>
  {/if}
  {#if mains === null || battery === null}
    <p class="st-muted">{t('home.loading')}</p>
  {:else}
    <form onsubmit={save}>
      <h2>{t('zigbee.offline_after')}</h2>
      <div class="st-field">
        <label for="mains">{t('zigbee.mains')}</label>
        <input
          id="mains"
          class="st-input"
          type="number"
          min="1"
          max="1440"
          required
          bind:value={mains}
        />
        <span>{t('zigbee.minutes')}</span>
      </div>
      <div class="st-field">
        <label for="battery">{t('zigbee.battery')}</label>
        <input
          id="battery"
          class="st-input"
          type="number"
          min="1"
          max="168"
          required
          bind:value={battery}
        />
        <span>{t('zigbee.hours')}</span>
      </div>
      <p class="st-muted">{t('zigbee.restart_note')}</p>
      <button type="submit" class="st-btn primary block">{t('common.save')}</button>
      {#if saved}<p role="status">{t('common.saved')}</p>{/if}
    </form>
  {/if}
</div>
