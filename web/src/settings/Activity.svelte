<script lang="ts">
  // Settings › Activity (FR-52): the logbook, newest first, filtered by
  // room, device and time.
  import { getLogbook, type LogbookItem } from '../api/client';
  import { when } from '../home/text';
  import type { Hub } from '../hub.svelte';
  import { t, type Key } from '../i18n';
  import { href } from '../router';

  let { hub }: { hub: Hub } = $props();

  const PERIODS: { hours: number; key: Key }[] = [
    { hours: 1, key: 'activity.last_hour' },
    { hours: 24, key: 'activity.last_day' },
    { hours: 168, key: 'activity.last_week' },
    { hours: 0, key: 'activity.all' },
  ];

  let area = $state('');
  let device = $state('');
  let hours = $state(24);
  let items = $state<LogbookItem[] | null>(null);
  let cursor = $state<string | null>(null);
  let seq = 0;
  let filters = { area: '', device: '', hours: 24 };

  async function load(more: boolean) {
    const mine = ++seq;
    const f = filters;
    if (!more) {
      items = null;
      cursor = null;
    }
    const page = await hub.run(() =>
      getLogbook({
        area_id: f.area || undefined,
        device_id: f.device || undefined,
        from: f.hours ? new Date(Date.now() - f.hours * 3600_000) : undefined,
        limit: 50,
        cursor: more ? (cursor ?? undefined) : undefined,
      }),
    );
    if (mine !== seq) return;
    items = [...(more ? (items ?? []) : []), ...(page?.items ?? [])];
    cursor = page?.next_cursor ?? null;
  }

  $effect(() => {
    // Reload whenever a filter changes.
    filters = { area, device, hours };
    void load(false);
  });

  const name = (item: LogbookItem) =>
    (item.entity_id ? hub.entity(item.entity_id)?.name : undefined) ??
    (item.device_id ? hub.devices.get(item.device_id)?.name : undefined);
</script>

<header class="st-top">
  <a
    class="st-back"
    href={href({ name: 'settings', page: 'index' })}
    aria-label={t('settings.back')}
  >
    ‹
  </a>
  <h1>{t('settings.activity')}</h1>
</header>
<div class="st-content">
  <div class="filters">
    <label>
      <span class="st-muted">{t('rooms.room')}</span>
      <select class="st-select" bind:value={area}>
        <option value="">{t('activity.all_rooms')}</option>
        {#each hub.areas as a (a.id)}<option value={a.id}>{a.name}</option>{/each}
      </select>
    </label>
    <label>
      <span class="st-muted">{t('activity.device')}</span>
      <select class="st-select" bind:value={device}>
        <option value="">{t('activity.all_devices')}</option>
        {#each hub.deviceList() as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
      </select>
    </label>
    <label>
      <span class="st-muted">{t('activity.period')}</span>
      <select class="st-select" bind:value={hours}>
        {#each PERIODS as p (p.hours)}<option value={p.hours}>{t(p.key)}</option>{/each}
      </select>
    </label>
  </div>

  {#if items === null}
    <p class="st-muted">{t('history.loading')}</p>
  {:else if items.length === 0}
    <p class="st-muted">{t('activity.none')}</p>
  {:else}
    <ul class="st-list">
      {#each items as item, i (i)}
        {@const who = name(item)}
        <li class="st-row">
          <span class="st-grow">
            {#if who}<b>{who}</b><br />{/if}
            {item.message}
          </span>
          <span class="st-muted">{when(item.t)}</span>
        </li>
      {/each}
    </ul>
    {#if cursor}
      <button type="button" class="st-btn block" onclick={() => void load(true)}>
        {t('activity.more')}
      </button>
    {/if}
  {/if}
</div>

<style>
  .filters {
    display: flex;
    flex-wrap: wrap;
    gap: 0.75rem;
    margin-bottom: 1rem;
  }
  .filters label {
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
    flex: 1 1 10rem;
  }
</style>
