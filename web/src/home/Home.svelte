<script lang="ts">
  import type { WsStatus } from '../api/ws';
  import { t } from '../i18n';
  import type { Hub } from '../hub.svelte';
  import { href } from '../router';
  import { icon, stateText } from './text';

  let { hub, status }: { hub: Hub; status: WsStatus } = $props();

  const model = $derived(hub.home);
  const sections = $derived(model.sections(hub.areas));
</script>

<header class="top">
  <h1>{t('home.title')}</h1>
  {#if hub.admin}<a class="btn" href={href({ name: 'add' })}>{t('home.add')}</a>{/if}
</header>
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
      {#if hub.admin}<a class="btn primary" href="#/add">{t('home.add_first')}</a>{/if}
    </div>
  {:else}
    {#each sections as s (s.key)}
      <section aria-labelledby={`h-${s.key}`}>
        <h2 id={`h-${s.key}`}>
          {s.name ?? t(s.key === 'favorites' ? 'home.favorites' : 'home.unassigned')}
        </h2>
        <div class="grid">
          {#each s.tiles as tile (tile.entity.id)}
            {@const detail = href({ name: 'entity', id: tile.entity.id })}
            {#if tile.toggles}
              <div class="cell">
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
                  <span class="name">
                    {tile.entity.name}{#if hub.linked(tile.entity.id)}<span
                        class="linked"
                        role="img"
                        aria-label={t('links.linked')}
                      >
                        🔗
                      </span>{/if}
                  </span>
                  <span class="state">{stateText(tile)}</span>
                </button>
                <a
                  class="more"
                  class:on={tile.state === 'on' && tile.entity.available}
                  href={detail}
                  aria-label={t('home.details', { name: tile.entity.name })}
                >
                  ⋯
                </a>
              </div>
            {:else}
              <a
                class="tile"
                class:on={tile.state === 'on' || tile.state === 'open' || tile.state === 'unlocked'}
                class:unavailable={!tile.entity.available}
                href={detail}
              >
                <span class="ico" aria-hidden="true">{icon(tile.entity)}</span>
                <span class="name">
                  {tile.entity.name}{#if hub.linked(tile.entity.id)}<span
                      class="linked"
                      role="img"
                      aria-label={t('links.linked')}
                    >
                      🔗
                    </span>{/if}
                </span>
                <span class="state">{stateText(tile)}</span>
              </a>
            {/if}
          {/each}
        </div>
      </section>
    {/each}
  {/if}
</div>

<style>
  .linked {
    margin-left: 0.3rem;
    font-size: 0.8em;
  }
  .cell {
    position: relative;
    display: flex;
  }
  .cell .tile {
    flex: 1;
  }
  .more {
    position: absolute;
    top: 0.25rem;
    right: 0.25rem;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 44px;
    min-height: 44px;
    border-radius: 10px;
    color: var(--fg);
    font-size: 1.3rem;
    text-decoration: none;
  }
  .more.on {
    color: var(--fg-on);
  }
  .more:focus-visible,
  a.tile:focus-visible {
    outline: 3px solid var(--focus);
    outline-offset: 2px;
  }
  a.tile {
    text-decoration: none;
  }
  a.tile.unavailable {
    cursor: pointer;
  }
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
    transition: filter 0.2s;
  }
  /* Stale while the WebSocket is not open: greyed, but text keeps AA contrast (FE-6). */
  .stale {
    filter: saturate(0.2);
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
</style>
