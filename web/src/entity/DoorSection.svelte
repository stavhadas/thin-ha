<script lang="ts">
  // Door lights on the entity page: for a light or switch, the door that
  // turns it on; for a door sensor, the lights it controls. Each one is an
  // ordinary automation (door.ts).
  import { onMount } from 'svelte';
  import {
    createAutomation,
    deleteAutomation,
    getAutomation,
    getSettings,
    replaceAutomation,
  } from '../api/client';
  import DurationInput from '../automation/DurationInput.svelte';
  import { durationText } from '../automation/sentence';
  import type { Entity } from '../home/model.svelte';
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';
  import { href } from '../router';
  import {
    doorRule,
    doorRules,
    doorRulesOf,
    freeLights,
    isDoor,
    parseDoorRule,
    validHold,
    type DoorAutomation,
    type DoorRule,
  } from './door';
  import { byRoom } from './links';

  let { hub, entity }: { hub: Hub; entity: Entity } = $props();

  interface Form {
    id: string | null; // null for a new one
    etag: string;
    door: string;
    light: string;
    hold: string | undefined;
    dark: boolean;
  }

  let picking = $state(false);
  let form = $state<Form | null>(null);
  let removing = $state<string | null>(null);
  let busy = $state(false);
  let located = $state(true);

  const door = $derived(isDoor(entity));
  const all = $derived(doorRules(hub.automationList()));
  const mine = $derived(doorRulesOf(all, entity.id));
  const choices = $derived(
    byRoom(
      door ? freeLights(hub.home.list(), all) : hub.home.list().filter(isDoor),
      hub.areas,
      t('home.unassigned'),
    ),
  );
  const holdOk = $derived(validHold(form?.hold ?? ''));

  // Edits made on another device send no event, so refresh on opening.
  onMount(() => void hub.reloadAutomations());

  const name = (id: string) => hub.entity(id)?.name ?? id;

  function text({ rule }: DoorAutomation): string {
    const p = { name: name(door ? rule.light : rule.door), time: durationText(rule.hold) };
    if (door) return rule.hold ? t('door.item_light', p) : t('door.item_light_now', p);
    return rule.hold ? t('door.item_door', p) : t('door.item_door_now', p);
  }

  function close() {
    picking = false;
    form = null;
    removing = null;
  }

  async function open(f: Form) {
    picking = false;
    form = f;
    const s = await hub.run(() => getSettings());
    // 0, 0 is "not set" (as in Settings › Location and time)
    if (s) located = s.value.location.latitude !== 0 || s.value.location.longitude !== 0;
  }

  function pick(id: string) {
    void open({
      id: null,
      etag: '',
      door: door ? entity.id : id,
      light: door ? id : entity.id,
      hold: '5m',
      dark: false,
    });
  }

  async function edit(id: string) {
    close();
    busy = true;
    const r = await hub.run(() => getAutomation(id));
    busy = false;
    if (!r) return;
    hub.automations.set(id, r.value);
    const rule = parseDoorRule(r.value.document); // null if changed elsewhere meanwhile
    if (rule) await open({ id, etag: r.etag, ...rule, hold: rule.hold || '0m' });
  }

  async function save(ev: SubmitEvent) {
    ev.preventDefault();
    if (!form || !holdOk) return;
    const { id, etag } = form;
    const rule: DoorRule = {
      door: form.door,
      light: form.light,
      hold: form.hold ?? '',
      dark: form.dark,
    };
    const doc = doorRule(rule, `${name(rule.door)} → ${name(rule.light)}`);
    const old = id === null ? undefined : hub.automations.get(id)?.document;
    busy = true;
    const saved = await hub.run(() =>
      id === null
        ? createAutomation(doc)
        : // the name, description and on/off switch stay
          replaceAutomation(
            id,
            { ...old, ...doc, name: old?.name ?? doc.name, enabled: old?.enabled ?? true },
            etag,
          ),
    );
    busy = false;
    if (saved) {
      hub.automations.set(saved.value.id, saved.value);
      close();
    } else if (id !== null) {
      // changed or deleted elsewhere: show the latest instead of overwriting it
      close();
      await hub.reloadAutomations();
    }
  }

  async function remove(id: string) {
    busy = true;
    const ok = await hub.run(async () => {
      await deleteAutomation(id);
      return true;
    });
    busy = false;
    if (ok) hub.automations.delete(id);
    close();
  }
</script>

<section aria-labelledby="door-h">
  <h2 id="door-h">{door ? t('door.controls') : t('door.title')}</h2>

  {#if mine.length === 0}
    <p class="muted">{door ? t('door.none_door') : t('door.none_light')}</p>
  {:else}
    <ul class="list">
      {#each mine as m (m.automation.id)}
        {@const other = name(door ? m.rule.light : m.rule.door)}
        <li>
          <div class="what">
            <div>{text(m)}</div>
            {#if m.rule.dark}<div class="muted">{t('door.dark')}</div>{/if}
            {#if !m.automation.document.enabled}
              <div class="muted">{t('door.disabled')}</div>
            {/if}
            {#if m.automation.problems.length > 0}
              <div class="muted">{t('auto.badge_problem')}</div>
            {/if}
          </div>
          <div class="actions">
            <button
              type="button"
              class="st-btn"
              disabled={busy}
              aria-label={t('door.edit_named', { name: other })}
              onclick={() => void edit(m.automation.id)}
            >
              {t('door.edit')}
            </button>
            <button
              type="button"
              class="st-btn"
              disabled={busy}
              aria-label={t('door.remove_named', { name: other })}
              onclick={() => {
                close();
                removing = m.automation.id;
              }}
            >
              {t('links.remove')}
            </button>
          </div>
        </li>
      {/each}
    </ul>
  {/if}

  {#if removing !== null}
    {@const id = removing}
    <div class="st-confirm" role="alertdialog" aria-labelledby="door-remove-q">
      <p id="door-remove-q">{t('door.remove_confirm')}</p>
      <div class="actions">
        <button type="button" class="st-btn danger" disabled={busy} onclick={() => void remove(id)}>
          {t('links.remove')}
        </button>
        <button type="button" class="st-btn" onclick={close}>{t('common.cancel')}</button>
      </div>
    </div>
  {:else if form}
    <form class="panel" onsubmit={save}>
      <h3>{t('door.form', { door: name(form.door), light: name(form.light) })}</h3>
      <div class="st-field">
        <label for="door-hold">{t('door.hold')}</label>
        <DurationInput id="door-hold" label={t('door.hold')} bind:value={form.hold} />
      </div>
      <p class="muted" role={holdOk ? undefined : 'alert'}>
        {holdOk ? t('door.hold_hint') : t('door.hold_max')}
      </p>
      <label class="check">
        <input type="checkbox" bind:checked={form.dark} disabled={!located && !form.dark} />
        <span>{t('door.dark')}</span>
      </label>
      {#if !located}
        <p class="muted">
          {t('door.no_location')}
          <a href={href({ name: 'settings', page: 'place' })}>{t('settings.place')}</a>
        </p>
      {/if}
      <p class="muted">{t('door.already_on')}</p>
      <div class="actions">
        <button type="submit" class="st-btn" disabled={busy || !holdOk}>{t('common.save')}</button>
        <button type="button" class="st-btn" onclick={close}>{t('common.cancel')}</button>
      </div>
    </form>
  {:else if picking}
    <div class="panel">
      <h3>{door ? t('links.pick_device') : t('door.pick_door')}</h3>
      {#if choices.length === 0}
        <p class="muted">{door ? t('door.no_lights') : t('door.no_doors')}</p>
      {/if}
      {#each choices as g (g.room)}
        <div class="group" role="group" aria-label={g.room}>
          <div class="muted">{g.room}</div>
          {#each g.items as d (d.id)}
            <button
              type="button"
              class="pick"
              onclick={() => {
                pick(d.id);
              }}
            >
              {d.name}
            </button>
          {/each}
        </div>
      {/each}
      <button type="button" class="st-btn" onclick={close}>{t('common.cancel')}</button>
    </div>
  {:else if door || mine.length === 0}
    <button type="button" class="st-btn" onclick={() => (picking = true)}>
      {door ? t('door.add_light') : t('door.add_door')}
    </button>
  {/if}
</section>

<style>
  h2 {
    font-size: 0.95rem;
    font-weight: 600;
    color: var(--muted);
    margin: 1.5rem 0 0.5rem;
  }
  h3 {
    font-size: 1rem;
    margin: 0;
    overflow-wrap: anywhere;
  }
  .muted {
    color: var(--muted);
  }
  .list {
    list-style: none;
    padding: 0;
    margin: 0 0 0.5rem;
  }
  .list li {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    align-items: center;
    gap: 0.5rem;
    padding: 0.4rem 0;
    border-bottom: 1px solid var(--tile);
  }
  .what {
    flex: 1 1 12rem;
    overflow-wrap: anywhere;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
  }
  .panel {
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
    padding: 0.9rem;
    border-radius: 12px;
    background: var(--tile);
  }
  .panel p {
    margin: 0;
  }
  .panel a {
    color: var(--fg);
  }
  .check {
    display: flex;
    align-items: center;
    gap: 0.6rem;
    min-height: 44px;
  }
  .check input {
    width: 1.4rem;
    height: 1.4rem;
    accent-color: var(--focus);
  }
  .group {
    display: flex;
    flex-direction: column;
  }
  .pick {
    min-height: 44px;
    text-align: left;
    padding: 0 0.6rem;
    border: 0;
    border-bottom: 1px solid var(--bg);
    background: transparent;
    color: var(--fg);
    font: inherit;
    cursor: pointer;
  }
</style>
