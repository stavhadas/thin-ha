<script lang="ts">
  // Settings › Devices (FR-04, FR-12): every device with its room, model,
  // power and status.
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';
  import { href } from '../router';
  import { devicePower, deviceStatus } from './text';

  let { hub }: { hub: Hub } = $props();
  const devices = $derived(hub.deviceList());
</script>

<header class="st-top">
  <a
    class="st-back"
    href={href({ name: 'settings', page: 'index' })}
    aria-label={t('settings.back')}
  >
    ‹
  </a>
  <h1>{t('settings.devices')}</h1>
</header>
<div class="st-content">
  <a class="st-btn primary block" href={href({ name: 'add' })}>{t('home.add')}</a>
  <h2>{t('devices.count', { n: devices.length })}</h2>
  {#if devices.length === 0}
    <p class="st-muted">{t('devices.none')}</p>
  {:else}
    <ul class="st-list">
      {#each devices as d (d.id)}
        <li>
          <a class="st-row" href={href({ name: 'device', id: d.id })}>
            <span class="st-grow">
              {d.name}<br />
              <span class="st-muted">
                {[
                  hub.areaName(d.area_id) ?? t('home.unassigned'),
                  d.model,
                  devicePower(d, hub.entitiesOf(d.id)),
                ]
                  .filter(Boolean)
                  .join(' · ')}
              </span>
            </span>
            <span class="st-muted" class:off={!d.available || d.status === 'unsupported'}>
              {deviceStatus(d)}
            </span>
          </a>
        </li>
      {/each}
    </ul>
  {/if}
</div>

<style>
  .off {
    font-weight: 600;
    color: var(--fg);
  }
</style>
