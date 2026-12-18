<script lang="ts">
  // The entity page (ux.md entity-light, entity-sensor): the controls this
  // device supports, rename, Favorite and Hide, history and recent activity.
  import { getLogbook, updateEntity, type EntityPatch, type LogbookItem } from '../api/client';
  import { t } from '../i18n';
  import { icon, measurement, optionWord, stateText, when, word, eventWord } from '../home/text';
  import type { Hub } from '../hub.svelte';
  import { href } from '../router';
  import { climateInfo, coverPosition, css, lightCaps, nextTarget, SWATCHES } from './controls';
  import HistoryChart from './HistoryChart.svelte';
  import LinkSection from './LinkSection.svelte';
  import { LINKABLE } from './links';
  import { usesEntity } from '../automation/model';

  let { hub, id }: { hub: Hub; id: string } = $props();

  const tile = $derived(hub.home.tile(id));
  const e = $derived(tile?.entity);
  const caps = $derived(e?.domain === 'light' ? lightCaps(e) : null);
  const climate = $derived(e?.domain === 'climate' ? climateInfo(e) : null);
  const position = $derived(e?.domain === 'cover' ? coverPosition(e) : null);
  const device = $derived(e?.device_id ? hub.devices.get(e.device_id) : undefined);
  const graphed = $derived(
    e !== undefined && ['sensor', 'binary_sensor', 'light', 'switch'].includes(e.domain),
  );

  // FR-24: the automations that use this entity
  const usedIn = $derived(hub.automationList().filter((a) => usesEntity(a.document, id)));

  let renaming = $state(false);
  let draft = $state('');
  let confirmUnlock = $state(false);
  let recent = $state<LogbookItem[] | null>(null);

  $effect(() => {
    const entityId = id;
    recent = null;
    getLogbook({ entity_id: entityId, limit: 10 }).then(
      (p) => (recent = p.items),
      () => (recent = []),
    );
  });

  async function patch(p: EntityPatch) {
    await hub.run(() => updateEntity(id, p));
  }

  async function saveName(ev: SubmitEvent) {
    ev.preventDefault();
    const name = draft.trim();
    if (name && name !== e?.name) await patch({ name });
    renaming = false;
  }

  function cmd(command: string, params?: Record<string, unknown>) {
    void hub.command(id, command, params);
  }

  const num = (v: unknown) => (typeof v === 'number' ? v : 0);
</script>

<header class="top">
  <a class="back" href={href({ name: 'home' })} aria-label={t('entity.back')}>‹</a>
  {#if e && renaming}
    <form class="rename" onsubmit={saveName}>
      <label class="sr" for="rename">{t('entity.name')}</label>
      <!-- svelte-ignore a11y_autofocus -->
      <input id="rename" bind:value={draft} maxlength="64" autofocus />
      <button type="submit" class="btn primary">{t('common.save')}</button>
      <button type="button" class="btn" onclick={() => (renaming = false)}>
        {t('common.cancel')}
      </button>
    </form>
  {:else}
    <h1>{e?.name ?? t('entity.not_found')}</h1>
    {#if e && hub.admin}
      <button
        type="button"
        class="icon-btn"
        aria-label={t('entity.rename')}
        onclick={() => {
          draft = e.name;
          renaming = true;
        }}
      >
        ✎
      </button>
    {/if}
  {/if}
</header>

{#if !hub.home.loaded}
  <p class="content muted">{t('home.loading')}</p>
{:else if !e || !tile}
  <div class="content">
    <p>{t('entity.gone')}</p>
    <a class="btn" href={href({ name: 'home' })}>{t('entity.back')}</a>
  </div>
{:else}
  <div class="content">
    <div class="hero">
      <span class="ico" aria-hidden="true">{icon(e)}</span>
      <div>
        <div class="big" aria-live="polite">{stateText(tile)}</div>
        <div class="muted">
          {hub.areaName(e.area_id) ?? t('home.unassigned')}
          {#if device}· {device.name}{/if}
        </div>
      </div>
    </div>

    {#if !e.available}
      <div class="banner err" role="status">
        {t('entity.unavailable_since', { time: when(e.last_changed) })}
      </div>
    {/if}

    <fieldset class="controls" disabled={!e.available}>
      <legend class="sr">{t('entity.controls')}</legend>
      {#if e.domain === 'light' || e.domain === 'switch'}
        <button
          type="button"
          class="btn primary block"
          aria-pressed={tile.state === 'on'}
          onclick={() => {
            hub.home.toggle(id);
          }}
        >
          {tile.state === 'on' ? t('entity.turn_off') : t('entity.turn_on')}
        </button>
      {/if}

      {#if caps?.brightness}
        <label class="row" for="bri">
          <span>{t('entity.brightness')}</span>
          <output for="bri">{num(e.attributes.brightness_pct)}%</output>
        </label>
        <input
          id="bri"
          type="range"
          min="1"
          max="100"
          value={num(e.attributes.brightness_pct) || 100}
          onchange={(ev) => {
            cmd('turn_on', { brightness_pct: Number(ev.currentTarget.value) });
          }}
        />
      {/if}

      {#if caps?.colorTemp}
        <label class="row" for="ct">
          <span>{t('entity.color_temp')}</span>
          <output for="ct">
            {t('entity.kelvin', { value: num(e.attributes.color_temp_kelvin) })}
          </output>
        </label>
        <input
          id="ct"
          class="ct"
          type="range"
          min={caps.colorTemp.min}
          max={caps.colorTemp.max}
          step="50"
          value={num(e.attributes.color_temp_kelvin) || caps.colorTemp.min}
          onchange={(ev) => {
            cmd('turn_on', { color_temp_kelvin: Number(ev.currentTarget.value) });
          }}
        />
      {/if}

      {#if caps?.rgb}
        <div class="row"><span>{t('entity.color')}</span></div>
        <div class="swatches" role="group" aria-label={t('entity.color')}>
          {#each SWATCHES as s (s.key)}
            <button
              type="button"
              class="swatch"
              style:background={css(s.rgb)}
              aria-label={t(s.key)}
              onclick={() => {
                cmd('turn_on', { rgb: s.rgb });
              }}
            ></button>
          {/each}
        </div>
      {/if}

      {#if e.domain === 'cover'}
        <div class="buttons">
          <button
            type="button"
            class="btn"
            onclick={() => {
              cmd('open');
            }}
          >
            {t('entity.open')}
          </button>
          <button
            type="button"
            class="btn"
            onclick={() => {
              cmd('stop');
            }}
          >
            {t('entity.stop')}
          </button>
          <button
            type="button"
            class="btn"
            onclick={() => {
              cmd('close');
            }}
          >
            {t('entity.close')}
          </button>
        </div>
        {#if position !== null}
          <label class="row" for="pos">
            <span>{t('entity.position')}</span>
            <output for="pos">{position}%</output>
          </label>
          <input
            id="pos"
            type="range"
            min="0"
            max="100"
            value={position}
            onchange={(ev) => {
              cmd('set_position', { position: Number(ev.currentTarget.value) });
            }}
          />
        {/if}
      {/if}

      {#if climate}
        <div class="row">
          <span>{t('entity.current_temp')}</span>
          <span>
            {climate.current === null ? t('state.unknown') : measurement(climate.current, '°C')}
          </span>
        </div>
        {#if climate.action}
          <div class="row">
            <span>{t('entity.hvac_action')}</span><span>{word(climate.action)}</span>
          </div>
        {/if}
        <div class="stepper">
          <button
            type="button"
            class="btn"
            aria-label={t('entity.colder')}
            onclick={() => {
              cmd('set_temperature', { temperature: nextTarget(climate, -1) });
            }}
          >
            −
          </button>
          <div class="target">
            <div class="muted">{t('entity.target_temp')}</div>
            <div class="big">
              {climate.target === null ? t('state.unknown') : measurement(climate.target, '°C')}
            </div>
          </div>
          <button
            type="button"
            class="btn"
            aria-label={t('entity.warmer')}
            onclick={() => {
              cmd('set_temperature', { temperature: nextTarget(climate, 1) });
            }}
          >
            ＋
          </button>
        </div>
        {#if climate.modes.length > 0}
          <div class="chips" role="group" aria-label={t('entity.mode')}>
            {#each climate.modes as m (m)}
              <button
                type="button"
                class="chip"
                aria-pressed={e.state === m}
                onclick={() => {
                  cmd('set_mode', { mode: m });
                }}
              >
                {word(m)}
              </button>
            {/each}
          </div>
        {/if}
        {#each climate.options as o (o.attr)}
          <div class="muted">{t(`entity.${o.attr}`)}</div>
          <div class="chips" role="group" aria-label={t(`entity.${o.attr}`)}>
            {#each o.choices as c (c)}
              <button
                type="button"
                class="chip"
                aria-pressed={o.current === c}
                onclick={() => {
                  cmd(o.command, { [o.attr]: c });
                }}
              >
                {optionWord(c)}
              </button>
            {/each}
          </div>
        {/each}
      {/if}

      {#if e.domain === 'lock'}
        {#if e.state === 'locked' || e.state === 'jammed'}
          <button type="button" class="btn primary block" onclick={() => (confirmUnlock = true)}>
            {t('entity.unlock')}
          </button>
        {/if}
        {#if e.state !== 'locked'}
          <button
            type="button"
            class="btn primary block"
            onclick={() => {
              cmd('lock');
            }}
          >
            {t('entity.lock')}
          </button>
        {/if}
        {#if confirmUnlock}
          <div class="confirm" role="alertdialog" aria-labelledby="unlock-q">
            <p id="unlock-q">{t('entity.unlock_confirm', { name: e.name })}</p>
            <div class="buttons">
              <button
                type="button"
                class="btn danger"
                onclick={() => {
                  confirmUnlock = false;
                  cmd('unlock');
                }}
              >
                {t('entity.unlock')}
              </button>
              <button type="button" class="btn" onclick={() => (confirmUnlock = false)}>
                {t('common.cancel')}
              </button>
            </div>
          </div>
        {/if}
      {/if}

      {#if e.domain === 'event' && e.state !== 'unknown' && typeof e.state === 'string'}
        <p class="muted">
          {t('entity.last_event', {
            what: eventWord(e.attributes.event_type),
            time: when(e.state),
          })}
        </p>
      {/if}
    </fieldset>

    {#if hub.admin}
      <section class="opts" aria-label={t('entity.options')}>
        <label class="row switch">
          <span>{t('entity.favorite')}</span>
          <input
            type="checkbox"
            role="switch"
            checked={e.favorite}
            onchange={(ev) => void patch({ favorite: ev.currentTarget.checked })}
          />
        </label>
        <label class="row switch">
          <span>{t('entity.hide')}</span>
          <input
            type="checkbox"
            role="switch"
            checked={e.hidden}
            onchange={(ev) => void patch({ hidden: ev.currentTarget.checked })}
          />
        </label>
        {#if e.device_id}
          <a class="row link" href={href({ name: 'device', id: e.device_id })}>
            <span>{t('entity.device')}</span><span aria-hidden="true">›</span>
          </a>
        {/if}
      </section>
    {/if}

    {#if hub.admin && (LINKABLE.includes(e.domain) || e.domain === 'event')}
      <LinkSection {hub} entity={e} />
    {/if}

    <h2>{t('auto.used_in')}</h2>
    {#if usedIn.length === 0}
      <p class="muted">{t('auto.used_in_none')}</p>
    {:else}
      <ul class="opts used">
        {#each usedIn as a (a.id)}
          <li>
            <a class="row link" href={href({ name: hub.admin ? 'automation' : 'trace', id: a.id })}>
              <span>{a.document.name}</span><span aria-hidden="true">›</span>
            </a>
          </li>
        {/each}
      </ul>
    {/if}

    {#if graphed}
      <h2>{t('history.title')}</h2>
      <HistoryChart
        entityId={id}
        unit={typeof e.attributes.unit === 'string' ? e.attributes.unit : undefined}
      />
    {/if}

    <h2>{t('entity.recent')}</h2>
    {#if recent === null}
      <p class="muted">{t('history.loading')}</p>
    {:else if recent.length === 0}
      <p class="muted">{t('entity.no_recent')}</p>
    {:else}
      <ul class="log">
        {#each recent as item, i (i)}
          <li><span class="muted">{when(item.t)}</span> {item.message}</li>
        {/each}
      </ul>
    {/if}
  </div>
{/if}

<style>
  .top {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    padding: 1rem 1rem 0.5rem;
  }
  h1 {
    font-size: 1.5rem;
    margin: 0;
    overflow-wrap: anywhere;
  }
  h2 {
    font-size: 0.95rem;
    font-weight: 600;
    color: var(--muted);
    margin: 1.5rem 0 0.5rem;
  }
  .content {
    padding: 0 1rem 2rem;
  }
  .hero {
    display: flex;
    align-items: center;
    gap: 0.8rem;
    margin-bottom: 1rem;
  }
  .ico {
    font-size: 2.4rem;
  }
  .big {
    font-size: 1.4rem;
    font-weight: 600;
  }
  .muted {
    color: var(--muted);
  }
  .controls {
    border: 0;
    padding: 0;
    margin: 0;
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
  }
  .row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    min-height: 44px;
  }
  .opts {
    margin-top: 1rem;
    border-radius: 12px;
    background: var(--tile);
    padding: 0 0.9rem;
  }
  .opts .row + .row,
  .used li + li {
    border-top: 1px solid var(--bg);
  }
  .used {
    list-style: none;
    margin-top: 0;
  }
  .link {
    color: var(--fg);
    text-decoration: none;
  }
  input[type='range'] {
    width: 100%;
    min-height: 44px;
    accent-color: var(--focus);
  }
  .ct {
    accent-color: #f59e0b;
  }
  input[type='checkbox'] {
    width: 1.4rem;
    height: 1.4rem;
    accent-color: var(--focus);
  }
  .swatches,
  .chips,
  .buttons {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
  }
  .buttons .btn {
    flex: 1;
  }
  .swatch {
    width: 44px;
    height: 44px;
    border-radius: 50%;
    border: 2px solid var(--muted);
    cursor: pointer;
  }
  .stepper {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
  }
  .stepper .btn {
    min-width: 64px;
    font-size: 1.4rem;
  }
  .target {
    text-align: center;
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
  .confirm {
    padding: 0.9rem;
    border-radius: 12px;
    background: var(--banner-err);
  }
  .confirm p {
    margin-top: 0;
    font-weight: 600;
  }
  .banner {
    margin: 0 0 0.75rem;
    padding: 0.6rem 0.8rem;
    border-radius: 8px;
    background: var(--banner-err);
  }
  .log {
    list-style: none;
    padding: 0;
    margin: 0;
  }
  .log li {
    padding: 0.5rem 0;
    border-bottom: 1px solid var(--tile);
  }
  .rename {
    display: flex;
    flex: 1;
    gap: 0.4rem;
  }
  .rename input {
    flex: 1;
    min-height: 44px;
    padding: 0 0.6rem;
    font: inherit;
    border-radius: 8px;
    border: 1px solid var(--muted);
    background: var(--tile);
    color: var(--fg);
  }
  .back,
  .icon-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 44px;
    min-height: 44px;
    font-size: 1.4rem;
    color: var(--fg);
    background: transparent;
    border: 0;
    text-decoration: none;
    cursor: pointer;
  }
  .back {
    font-size: 1.8rem;
  }
  .btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    box-sizing: border-box;
    min-height: 44px;
    padding: 0 1rem;
    border: 1px solid var(--muted);
    border-radius: 10px;
    background: var(--tile);
    color: var(--fg);
    font: inherit;
    text-decoration: none;
    cursor: pointer;
  }
  .btn.block {
    width: 100%;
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
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
    white-space: nowrap;
  }
</style>
