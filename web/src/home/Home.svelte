<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { getZigbee, listAreas, type Area } from '../api/client';
  import type { Connection, WsStatus } from '../api/ws';
  import { errorText, t } from '../i18n';
  import { HomeModel } from './model.svelte';
  import { icon, stateText, zigbeeBanner } from './text';

  let { conn, status }: { conn: Connection; status: WsStatus } = $props();

  const TOAST_MS = 5000;
  let areas: Area[] = $state([]);
  let toast = $state<string | null>(null);
  let zigbee = $state<{ status: string; reason?: string | null } | null>(null);
  let toastTimer: ReturnType<typeof setTimeout> | undefined;

  const model = new HomeModel({
    command: (id, command) => conn.request({ type: 'command', entity: id, command }),
    onError: (code) => {
      toast = errorText(code);
      clearTimeout(toastTimer);
      toastTimer = setTimeout(() => (toast = null), TOAST_MS);
    },
    setTimeout: (fn, ms) => setTimeout(fn, ms),
    clearTimeout: (h) => {
      clearTimeout(h as ReturnType<typeof setTimeout>);
    },
  });
  const sections = $derived(model.sections(areas));
  const banner = $derived(zigbee ? zigbeeBanner(zigbee.status, zigbee.reason) : null);

  const stops: (() => void)[] = [];
  onMount(() => {
    listAreas().then(
      (a) => (areas = a),
      () => undefined, // without areas, every tile is in Unassigned
    );
    stops.push(
      conn.subscribe(
        { type: 'subscribe_states' },
        (data) => {
          model.snapshot(data);
        },
        (ev) => {
          model.event(ev);
        },
      ),
      conn.subscribe(
        { type: 'subscribe_events', topics: ['zigbee'] },
        () => {
          getZigbee().then(
            (z) => (zigbee = { status: z.adapter_status, reason: z.reason }),
            () => undefined,
          );
        },
        (ev) => {
          if (ev.type === 'adapter_status') {
            zigbee = { status: ev.status as string, reason: ev.reason as string | undefined };
          }
        },
      ),
    );
  });
  onDestroy(() => {
    for (const stop of stops) stop();
    clearTimeout(toastTimer);
  });
</script>

<header class="top">
  <h1>{t('home.title')}</h1>
  <a class="btn" href="#/add">{t('home.add')}</a>
</header>
{#if status === 'reconnecting'}
  <div class="banner" role="status">{t('app.reconnecting')}</div>
{/if}
{#if banner}
  <div class="banner err" role="status">{banner}</div>
{/if}
<div class="content" class:stale={status !== 'open'}>
  {#if !model.loaded}
    <p class="muted">{t('home.loading')}</p>
    <div class="grid" aria-hidden="true">
      <div class="tile skeleton"></div>
      <div class="tile skeleton"></div>
      <div class="tile skeleton"></div>
    </div>
  {:else if model.empty}
    <div class="empty">
      <div class="big" aria-hidden="true">🏠</div>
      <h2>{t('home.empty_title')}</h2>
      <p class="muted">{t('home.empty_body')}</p>
      <a class="btn primary" href="#/add">{t('home.add_first')}</a>
    </div>
  {:else}
    {#each sections as s (s.key)}
      <section aria-labelledby={`h-${s.key}`}>
        <h2 id={`h-${s.key}`}>
          {s.name ?? t(s.key === 'favorites' ? 'home.favorites' : 'home.unassigned')}
        </h2>
        <div class="grid">
          {#each s.tiles as tile (tile.entity.id)}
            {#if tile.toggles}
              <button
                type="button"
                class="tile"
                class:on={tile.state === 'on'}
                class:unavailable={!tile.entity.available}
                class:pending={tile.pending}
                aria-pressed={tile.state === 'on'}
                disabled={!tile.entity.available}
                onclick={() => {
                  model.toggle(tile.entity.id);
                }}
              >
                <span class="ico" aria-hidden="true">{icon(tile.entity)}</span>
                <span class="name">{tile.entity.name}</span>
                <span class="state">{stateText(tile)}</span>
              </button>
            {:else}
              <div
                class="tile"
                class:on={tile.state === 'on'}
                class:unavailable={!tile.entity.available}
              >
                <span class="ico" aria-hidden="true">{icon(tile.entity)}</span>
                <span class="name">{tile.entity.name}</span>
                <span class="state">{stateText(tile)}</span>
              </div>
            {/if}
          {/each}
        </div>
      </section>
    {/each}
  {/if}
</div>
{#if toast}
  <div class="toast" role="alert">{toast}</div>
{/if}

<style>
  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 1rem 1rem 0.5rem;
  }
  h1 {
    font-size: 1.5rem;
    margin: 0;
  }
  h2 {
    font-size: 0.95rem;
    font-weight: 600;
    color: var(--muted);
    margin: 1.25rem 0 0.5rem;
  }
  .content {
    padding: 0 1rem 5rem;
    transition: opacity 0.2s;
  }
  .stale {
    opacity: 0.6;
  }
  .banner {
    margin: 0 1rem 0.5rem;
    padding: 0.6rem 0.8rem;
    border-radius: 8px;
    background: var(--banner);
    color: var(--fg);
  }
  .banner.err {
    background: var(--banner-err);
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
    gap: 0.6rem;
  }
  .tile {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 0.2rem;
    min-height: 88px;
    padding: 0.75rem;
    border: 2px solid transparent;
    border-radius: 14px;
    background: var(--tile);
    color: var(--fg);
    font: inherit;
    text-align: left;
    box-sizing: border-box;
  }
  button.tile {
    cursor: pointer;
  }
  button.tile:focus-visible {
    outline: 3px solid var(--focus);
    outline-offset: 2px;
  }
  .tile.on {
    background: var(--tile-on);
    color: var(--fg-on);
  }
  .tile.unavailable {
    border: 2px dashed var(--muted);
    background: transparent;
    color: var(--fg);
    cursor: not-allowed;
  }
  .tile.pending .state {
    font-style: italic;
  }
  .tile.skeleton {
    background: var(--tile);
    opacity: 0.5;
  }
  .ico {
    font-size: 1.4rem;
  }
  .name {
    font-weight: 600;
  }
  .state {
    font-size: 0.9rem;
  }
  .muted {
    color: var(--muted);
  }
  .empty {
    text-align: center;
    padding-top: 3rem;
  }
  .big {
    font-size: 3rem;
  }
  .btn {
    display: inline-flex;
    align-items: center;
    min-height: 44px;
    padding: 0 1rem;
    border: 1px solid var(--muted);
    border-radius: 10px;
    color: var(--fg);
    text-decoration: none;
  }
  .btn.primary {
    background: var(--focus);
    border-color: var(--focus);
    color: var(--bg);
  }
  .toast {
    position: fixed;
    left: 1rem;
    right: 1rem;
    bottom: 1rem;
    padding: 0.8rem 1rem;
    border-radius: 10px;
    background: var(--toast);
    color: var(--toast-fg);
  }
</style>
