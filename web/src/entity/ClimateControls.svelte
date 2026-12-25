<script lang="ts">
  // An air conditioner's or thermostat's controls (entity-model §4.7). The
  // tile holds the optimistic values, so every change shows at once.
  import { t } from '../i18n';
  import type { HomeModel, Tile } from '../home/model.svelte';
  import { measurement, optionWord, word } from '../home/text';
  import { climateInfo, hasTarget, nextTarget, setTarget } from './controls';

  let { home, tile }: { home: HomeModel; tile: Tile } = $props();

  const id = $derived(tile.entity.id);
  const c = $derived(climateInfo(tile.entity));

  /** The slider's value while it is dragged; it is set on release. */
  let draft = $state<number | null>(null);
  const target = $derived(draft ?? c.target);
  const targetText = $derived(target === null ? t('state.unknown') : measurement(target, '°C'));

  function step(by: number) {
    setTarget(home, id, nextTarget(c, by));
  }
</script>

<div class="row">
  <span>{t('entity.current_temp')}</span>
  <span>{c.current === null ? t('state.unknown') : measurement(c.current, '°C')}</span>
</div>
{#if c.action}
  <div class="row">
    <span>{t('entity.hvac_action')}</span><span>{word(c.action)}</span>
  </div>
{/if}

{#if hasTarget(c, tile.state)}
  <div class="stepper">
    <button
      type="button"
      class="btn"
      aria-label={t('entity.colder')}
      disabled={c.target !== null && c.target <= c.min}
      onclick={() => {
        step(-1);
      }}
    >
      −
    </button>
    <div class="target">
      <label class="muted" for="target">{t('entity.target_temp')}</label>
      <div class="big">{targetText}</div>
    </div>
    <button
      type="button"
      class="btn"
      aria-label={t('entity.warmer')}
      disabled={c.target !== null && c.target >= c.max}
      onclick={() => {
        step(1);
      }}
    >
      ＋
    </button>
  </div>
  <div>
    <input
      id="target"
      type="range"
      min={c.min}
      max={c.max}
      step={c.step}
      value={target ?? nextTarget(c, 0)}
      aria-valuetext={targetText}
      oninput={(ev) => (draft = Number(ev.currentTarget.value))}
      onchange={(ev) => {
        setTarget(home, id, Number(ev.currentTarget.value));
        draft = null;
      }}
      onpointercancel={() => (draft = null)}
      onblur={() => (draft = null)}
    />
    <div class="ends muted" aria-hidden="true">
      <span>{measurement(c.min, '°C')}</span><span>{measurement(c.max, '°C')}</span>
    </div>
  </div>
{:else}
  <p class="muted">{t('entity.no_target')}</p>
{/if}

{#if c.modes.length > 0}
  <div class="chips" role="group" aria-label={t('entity.mode')}>
    {#each c.modes as m (m)}
      <button
        type="button"
        class="chip"
        aria-pressed={tile.state === m}
        onclick={() => {
          home.set(id, { command: 'set_mode', param: 'mode', field: 'state', value: m });
        }}
      >
        {word(m)}
      </button>
    {/each}
  </div>
{/if}

{#each c.options as o (o.attr)}
  <div class="row">
    <label for={o.attr}>{t(`entity.${o.attr}`)}</label>
    <select
      id={o.attr}
      value={o.current ?? ''}
      onchange={(ev) => {
        home.set(id, {
          command: o.command,
          param: o.attr,
          field: o.attr,
          value: ev.currentTarget.value,
        });
      }}
    >
      {#if o.current === null}<option value="" disabled>{t('state.unknown')}</option>{/if}
      {#each o.choices as choice (choice)}
        <option value={choice}>{optionWord(choice)}</option>
      {/each}
    </select>
  </div>
{/each}

<style>
  .row,
  .stepper,
  .ends {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
  }
  .row {
    min-height: 44px;
  }
  .muted {
    color: var(--muted);
  }
  .target {
    text-align: center;
  }
  .big {
    font-size: 2.2rem;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }
  .btn {
    min-width: 64px;
    min-height: 56px;
    border: 1px solid var(--muted);
    border-radius: 10px;
    background: var(--tile);
    color: var(--fg);
    font: inherit;
    font-size: 1.4rem;
    cursor: pointer;
    touch-action: manipulation;
  }
  .btn:disabled {
    opacity: 0.4;
    cursor: default;
  }
  input[type='range'] {
    display: block;
    width: 100%;
    min-height: 44px;
    margin: 0;
    accent-color: var(--focus);
    /* Scrolling the page over the slider doesn't change the temperature. */
    touch-action: pan-y;
  }
  .ends {
    font-size: 0.85rem;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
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
  .chip[aria-pressed='true'] {
    background: var(--focus);
    border-color: var(--focus);
    color: var(--bg);
  }
  select {
    min-width: 10rem;
    min-height: 44px;
    padding: 0 0.6rem;
    border: 1px solid var(--muted);
    border-radius: 8px;
    background: var(--tile);
    color: var(--fg);
    font: inherit;
  }
</style>
