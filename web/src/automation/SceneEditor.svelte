<script lang="ts">
  // A scene (FR-40, scenes mockup): choose devices and capture how they are
  // now, remove rows, "Try it", save.
  import {
    applyScene,
    captureScene,
    codeOf,
    createScene,
    deleteScene,
    getScene,
    replaceScene,
    type SceneDoc,
  } from '../api/client';
  import { byRoom } from '../entity/links';
  import type { Hub } from '../hub.svelte';
  import { errorText, t } from '../i18n';
  import { href } from '../router';
  import { EditorCtx } from './editor.svelte';
  import { CONTROLLABLE } from './model';
  import { actionText } from './sentence';

  let { hub, id }: { hub: Hub; id: string } = $props();

  // svelte-ignore state_referenced_locally
  const isNew = id === 'new';
  // svelte-ignore state_referenced_locally
  const names = new EditorCtx(hub).names;
  let doc = $state<SceneDoc | null>(null);
  let etag = '';
  let picking = $state(false);
  let chosen = $state<string[]>([]);
  let note = $state<string | null>(null);
  let error = $state<string | null>(null);
  let skipped = $state<string[]>([]);
  let confirmDelete = $state(false);
  let busy = $state(false);

  async function load() {
    error = null;
    if (isNew) {
      doc = { version: 1, name: t('scenes.new_name'), targets: [] };
      picking = true;
      return;
    }
    try {
      const r = await getScene(id);
      doc = r.value.document;
      etag = r.etag;
    } catch (err) {
      error = codeOf(err);
    }
  }
  void load();

  const groups = $derived(
    byRoom(
      hub.home.list().filter((e) => CONTROLLABLE.includes(e.domain) && e.domain !== 'timer'),
      hub.areas,
      t('home.unassigned'),
    ),
  );

  function flip(entityId: string, on: boolean) {
    chosen = on ? [...chosen, entityId] : chosen.filter((x) => x !== entityId);
  }

  async function capture() {
    if (!doc || chosen.length === 0) return;
    busy = true;
    const r = await hub.run(() => captureScene(doc?.name ?? '', chosen));
    busy = false;
    if (!r) return;
    const taken = new Set(r.document.targets.map((x) => x.entity));
    doc.targets = [...doc.targets.filter((x) => !taken.has(x.entity)), ...r.document.targets];
    skipped = r.skipped.map((s) => hub.entity(s.entity_id)?.name ?? s.entity_id);
    chosen = [];
    picking = false;
  }

  async function save() {
    if (!doc) return;
    busy = true;
    note = null;
    error = null;
    const body: SceneDoc = { version: 1, name: doc.name.trim(), targets: doc.targets };
    try {
      if (isNew) {
        const s = await createScene(body);
        hub.scenes.set(s.id, s);
        location.hash = href({ name: 'scene', id: s.id });
        return;
      }
      const s = await replaceScene(id, body, etag);
      hub.scenes.set(s.id, s);
      const r = await getScene(id);
      etag = r.etag;
      note = t('common.saved');
    } catch (err) {
      error = codeOf(err);
    } finally {
      busy = false;
    }
  }

  async function tryIt() {
    note = null;
    const failed = await hub.run(() => applyScene(id));
    if (failed === undefined) return;
    const n = failed.map((x) => hub.entity(x)?.name ?? x);
    note = n.length ? t('scenes.applied_failed', { names: n.join(', ') }) : t('scenes.applied');
  }

  async function remove() {
    confirmDelete = false;
    const ok = await hub.run(async () => {
      await deleteScene(id);
      return true;
    });
    if (ok) {
      hub.scenes.delete(id);
      location.hash = href({ name: 'automations', view: 'scenes' });
    }
  }
</script>

<header class="st-top">
  <a
    class="st-back"
    href={href({ name: 'automations', view: 'scenes' })}
    aria-label={t('scenes.back')}
  >
    ‹
  </a>
  <h1 class="st-grow">{doc?.name || t('scenes.title_new')}</h1>
  <button
    type="button"
    class="st-btn primary"
    disabled={!doc || !doc.name.trim() || doc.targets.length === 0 || busy}
    onclick={() => void save()}
  >
    {t('common.save')}
  </button>
</header>
<div class="st-content">
  {#if error && !doc}
    <p>{errorText(error)}</p>
  {:else if doc}
    {#if error}
      <p class="au-err" role="alert">{errorText(error)}</p>
    {/if}
    {#if note}
      <p class="st-muted" role="status">{note}</p>
    {/if}
    <label class="au-name">
      <span>{t('scenes.name')}</span>
      <input id="scene-name" class="st-input st-grow" maxlength="100" bind:value={doc.name} />
    </label>

    <h2>{t('scenes.targets')}</h2>
    {#if doc.targets.length === 0}
      <p class="st-muted">{t('scenes.no_targets')}</p>
    {:else}
      <ul class="st-list">
        {#each doc.targets as target, i (target.entity)}
          {@const text = actionText(names, { type: 'command', ...target })}
          <li class="st-row">
            <span class="st-grow">{text}</span>
            <button
              type="button"
              class="st-btn"
              aria-label={t('auto.remove', { what: text })}
              onclick={() => doc?.targets.splice(i, 1)}
            >
              🗑
            </button>
          </li>
        {/each}
      </ul>
    {/if}
    {#if skipped.length > 0}
      <p class="st-muted">{t('scenes.skipped', { names: skipped.join(', ') })}</p>
    {/if}

    {#if picking}
      <fieldset class="au-block">
        <legend>{t('scenes.pick')}</legend>
        <p class="st-muted">{t('scenes.pick_hint')}</p>
        {#each groups as g (g.room)}
          <h3 class="au-sub">{g.room}</h3>
          {#each g.items as e (e.id)}
            <label class="au-check">
              <input
                type="checkbox"
                checked={chosen.includes(e.id)}
                onchange={(ev) => {
                  flip(e.id, ev.currentTarget.checked);
                }}
              />
              <span>{e.name}</span>
            </label>
          {/each}
        {/each}
        <div class="st-field">
          <button
            type="button"
            class="st-btn primary"
            disabled={chosen.length === 0 || busy}
            onclick={() => void capture()}
          >
            {t('scenes.capture')}
          </button>
          {#if !isNew || doc.targets.length > 0}
            <button type="button" class="st-btn" onclick={() => (picking = false)}>
              {t('common.cancel')}
            </button>
          {/if}
        </div>
      </fieldset>
    {:else}
      <button type="button" class="st-btn block" onclick={() => (picking = true)}>
        {t('scenes.add_devices')}
      </button>
    {/if}

    {#if !isNew}
      <div class="st-field">
        <button type="button" class="st-btn" onclick={() => void tryIt()}>{t('scenes.try')}</button>
        <button type="button" class="st-btn" onclick={() => (confirmDelete = true)}>
          {t('scenes.delete')}
        </button>
      </div>
      {#if confirmDelete}
        <div class="st-confirm">
          <p>{t('scenes.delete_confirm', { name: doc.name })}</p>
          <button type="button" class="st-btn danger" onclick={() => void remove()}>
            {t('scenes.delete')}
          </button>
          <button type="button" class="st-btn" onclick={() => (confirmDelete = false)}>
            {t('common.cancel')}
          </button>
        </div>
      {/if}
    {/if}
  {:else}
    <p class="st-muted">{t('auto.loading')}</p>
  {/if}
</div>
