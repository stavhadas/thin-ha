<script lang="ts">
  // Linked devices on the entity page (rule-format §11): for a light or
  // switch, what it is linked with, "Link with…" and "Control with a
  // button…"; for a button, which devices its presses control.
  import { createLink, deleteLink, replaceLink, type Link, type LinkDoc } from '../api/client';
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';
  import type { Entity } from '../home/model.svelte';
  import { href } from '../router';
  import {
    byRoom,
    LINKABLE,
    linkOf,
    newLink,
    pressesOf,
    pressWord,
    withButton,
    withEntity,
    withoutButton,
    withoutEntity,
  } from './links';

  let { hub, entity }: { hub: Hub; entity: Entity } = $props();

  type Step =
    | { kind: 'idle' }
    | { kind: 'device' } // pick a device to link with, or for this button to control
    | { kind: 'button' } // pick a button to control this device
    | { kind: 'press'; button: string } // pick the press
    | { kind: 'unlink' };

  let step = $state<Step>({ kind: 'idle' });
  let press = $state<string | null>(null); // the press chosen on a button's page
  let waiting = $state<{ button: string; since: unknown } | null>(null);
  let busy = $state(false);

  const isButton = $derived(entity.domain === 'event');
  const links = $derived([...hub.links.values()]);
  const mine = $derived(isButton ? undefined : linkOf(links, entity.id));
  const presses = $derived(isButton ? pressesOf(links, entity.id) : []);

  const name = (id: string) => hub.entity(id)?.name ?? id;
  const typesOf = (id: string): string[] => {
    const v = hub.entity(id)?.attributes.event_types;
    return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [];
  };

  const grouped = (list: Entity[]) => byRoom(list, hub.areas, t('home.unassigned'));

  const devices = $derived(
    grouped(
      hub.home.list().filter((e) => {
        if (!LINKABLE.includes(e.domain) || e.id === entity.id) return false;
        if (isButton) return true; // a button can control any device
        const other = linkOf(links, e.id);
        return other === undefined; // in no link yet (members of mine are already linked)
      }),
    ),
  );
  const buttons = $derived(
    grouped(hub.home.list().filter((e) => e.domain === 'event' && typesOf(e.id).length > 0)),
  );

  // "Press it now": the next press of the button picks the press.
  $effect(() => {
    if (!waiting) return;
    const b = hub.entity(waiting.button);
    if (b && b.state !== waiting.since && typeof b.attributes.event_type === 'string') {
      const type = b.attributes.event_type;
      const button = waiting.button;
      waiting = null;
      void choosePress(button, type);
    }
  });

  async function save(link: Link | undefined, doc: LinkDoc | null): Promise<boolean> {
    busy = true;
    try {
      if (link && doc === null) {
        const ok = await hub.run(async () => {
          await deleteLink(link.id);
          return true;
        });
        if (ok) hub.links.delete(link.id);
        return ok === true;
      }
      if (doc === null) return false;
      const saved = await hub.run(() => (link ? replaceLink(link.id, doc) : createLink(doc)));
      if (saved) hub.links.set(saved.id, saved);
      return saved !== undefined;
    } finally {
      busy = false;
    }
  }

  function done() {
    step = { kind: 'idle' };
    press = null;
    waiting = null;
  }

  async function pickDevice(target: Entity) {
    let ok: boolean;
    if (isButton && press) {
      const b = { entity: entity.id, event_type: press };
      const theirs = linkOf(links, target.id);
      ok = await save(
        theirs,
        theirs
          ? withButton(theirs.document, b)
          : newLink(`${entity.name} + ${target.name}`, [target.id], [b]),
      );
    } else {
      ok = await save(
        mine,
        mine
          ? withEntity(mine.document, target.id)
          : newLink(`${entity.name} + ${target.name}`, [entity.id, target.id]),
      );
    }
    if (ok) done();
  }

  async function choosePress(button: string, type: string) {
    if (isButton) {
      press = type;
      step = { kind: 'device' };
      return;
    }
    const b = { entity: button, event_type: type };
    const ok = await save(
      mine,
      mine
        ? withButton(mine.document, b)
        : newLink(`${name(button)} + ${entity.name}`, [entity.id], [b]),
    );
    if (ok) done();
  }

  function startWaiting(button: string) {
    waiting = { button, since: hub.entity(button)?.state };
  }
</script>

<section class="links" aria-labelledby="links-h">
  <h2 id="links-h">{isButton ? t('links.controls') : t('links.title')}</h2>

  {#if isButton}
    {#if presses.length === 0}
      <p class="muted">{t('links.button_none')}</p>
    {:else}
      <ul class="list">
        {#each presses as p (p.link.id + p.eventType)}
          <li>
            <span>
              {t('links.press_controls', {
                press: pressWord(p.eventType),
                names: p.link.document.entities.map(name).join(', '),
              })}
            </span>
            <button
              type="button"
              class="btn small"
              disabled={busy}
              aria-label={t('links.remove_press', { press: pressWord(p.eventType) })}
              onclick={() =>
                void save(
                  p.link,
                  withoutButton(p.link.document, { entity: entity.id, event_type: p.eventType }),
                )}
            >
              {t('links.remove')}
            </button>
          </li>
        {/each}
      </ul>
    {/if}
  {:else if mine}
    {#if mine.paused}
      <div class="banner" role="status">
        <span>{t('links.paused')}</span>
        <button
          type="button"
          class="btn small"
          disabled={busy}
          onclick={() => void save(mine, mine.document)}
        >
          {t('links.resume')}
        </button>
      </div>
    {/if}
    {#if (mine.problems ?? []).length > 0}
      <p class="muted">{t('links.missing')}</p>
    {/if}
    <ul class="list">
      {#each mine.document.entities.filter((m) => m !== entity.id) as m (m)}
        <li>
          <a href={href({ name: 'entity', id: m })}>{name(m)}</a>
        </li>
      {/each}
      {#each mine.document.buttons ?? [] as b (b.entity + b.event_type)}
        <li>
          <span>
            {t('links.button_item', { name: name(b.entity), press: pressWord(b.event_type) })}
          </span>
          <button
            type="button"
            class="btn small"
            disabled={busy}
            aria-label={t('links.remove_press', { press: pressWord(b.event_type) })}
            onclick={() => void save(mine, withoutButton(mine.document, b))}
          >
            {t('links.remove')}
          </button>
        </li>
      {/each}
    </ul>
  {:else}
    <p class="muted">{t('links.none')}</p>
  {/if}

  {#if step.kind === 'idle'}
    <div class="actions">
      {#if isButton}
        {#if typesOf(entity.id).length > 0}
          <button
            type="button"
            class="btn"
            onclick={() => (step = { kind: 'press', button: entity.id })}
          >
            {t('links.control_device')}
          </button>
        {/if}
      {:else}
        <button type="button" class="btn" onclick={() => (step = { kind: 'device' })}>
          {t('links.link_with')}
        </button>
        <button type="button" class="btn" onclick={() => (step = { kind: 'button' })}>
          {t('links.control_with_button')}
        </button>
        {#if mine}
          <button type="button" class="btn" onclick={() => (step = { kind: 'unlink' })}>
            {t('links.unlink')}
          </button>
        {/if}
      {/if}
    </div>
  {:else}
    <div class="picker">
      {#if step.kind === 'unlink' && mine}
        <div class="confirm" role="alertdialog" aria-labelledby="unlink-q">
          <p id="unlink-q">{t('links.unlink_confirm', { name: entity.name })}</p>
          <div class="actions">
            <button
              type="button"
              class="btn danger"
              disabled={busy}
              onclick={async () => {
                if (await save(mine, withoutEntity(mine.document, entity.id))) done();
              }}
            >
              {t('links.unlink')}
            </button>
            <button type="button" class="btn" onclick={done}>{t('common.cancel')}</button>
          </div>
        </div>
      {:else if step.kind === 'device'}
        <h3>{t('links.pick_device')}</h3>
        {#if devices.length === 0}
          <p class="muted">{t('links.none_available')}</p>
        {/if}
        {#each devices as g (g.room)}
          <div class="group" role="group" aria-label={g.room}>
            <div class="muted room">{g.room}</div>
            {#each g.items as d (d.id)}
              <button type="button" class="pick" disabled={busy} onclick={() => void pickDevice(d)}>
                {d.name}
              </button>
            {/each}
          </div>
        {/each}
      {:else if step.kind === 'button'}
        <h3>{t('links.pick_button')}</h3>
        {#if buttons.length === 0}
          <p class="muted">{t('links.no_buttons')}</p>
        {/if}
        {#each buttons as g (g.room)}
          <div class="group" role="group" aria-label={g.room}>
            <div class="muted room">{g.room}</div>
            {#each g.items as d (d.id)}
              <button
                type="button"
                class="pick"
                onclick={() => (step = { kind: 'press', button: d.id })}
              >
                {d.name}
              </button>
            {/each}
          </div>
        {/each}
      {:else if step.kind === 'press'}
        {@const button = step.button}
        <h3>{t('links.pick_press')}</h3>
        <button
          type="button"
          class="btn block"
          aria-pressed={waiting !== null}
          onclick={() => {
            startWaiting(button);
          }}
        >
          {waiting ? t('links.waiting') : t('links.press_now')}
        </button>
        <div class="chips" role="group" aria-label={t('links.pick_press')}>
          {#each typesOf(button) as type (type)}
            <button
              type="button"
              class="chip"
              disabled={busy}
              onclick={() => void choosePress(button, type)}
            >
              {pressWord(type)}
            </button>
          {/each}
        </div>
      {/if}
      {#if step.kind !== 'unlink'}
        <button type="button" class="btn" onclick={done}>{t('common.cancel')}</button>
      {/if}
    </div>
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
    margin: 0 0 0.5rem;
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
    justify-content: space-between;
    align-items: center;
    gap: 0.5rem;
    min-height: 44px;
    border-bottom: 1px solid var(--tile);
  }
  .list a {
    color: var(--fg);
  }
  .actions,
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
  }
  .picker {
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
    padding: 0.9rem;
    border-radius: 12px;
    background: var(--tile);
  }
  .room {
    font-size: 0.85rem;
    margin-top: 0.4rem;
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
  .banner,
  .confirm {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
    margin-bottom: 0.5rem;
    padding: 0.6rem 0.8rem;
    border-radius: 8px;
    background: var(--banner-err);
  }
  .confirm p {
    margin: 0;
    font-weight: 600;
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
    cursor: pointer;
  }
  .btn.small {
    min-height: 44px;
    padding: 0 0.7rem;
  }
  .btn.block {
    width: 100%;
  }
  .btn.danger {
    background: #b91c1c;
    border-color: #b91c1c;
    color: #fff;
  }
</style>
