<script lang="ts">
  // The automation editor (ux.md §3.1, automation-editor mockup): When /
  // Only if / Then, validated on the server while editing; only a valid
  // automation saves, and a 412 never overwrites silently.
  import {
    codeOf,
    createAutomation,
    deleteAutomation,
    getAutomation,
    replaceAutomation,
    runAutomation,
    validateAutomation,
    type Automation,
    type AutomationDoc,
  } from '../api/client';
  import { when } from '../home/text';
  import type { Hub } from '../hub.svelte';
  import { errorText, t } from '../i18n';
  import { href } from '../router';
  import { EditorCtx, problemText, setEditor } from './editor.svelte';
  import { clean, newAutomation } from './model';
  import NodeList from './NodeList.svelte';
  import { resultText } from './trace';

  let { hub, id }: { hub: Hub; id: string } = $props();

  // svelte-ignore state_referenced_locally
  const ctx = new EditorCtx(hub);
  setEditor(ctx);

  let doc = $state<AutomationDoc | null>(null);
  let record = $state<Automation | null>(null);
  let etag = '';
  let loadError = $state<string | null>(null);
  let conflict = $state(false);
  let valid = $state(false);
  let checking = $state(false);
  let saving = $state(false);
  let note = $state<string | null>(null);
  let confirmDelete = $state(false);
  // svelte-ignore state_referenced_locally
  const isNew = id === 'new';

  async function load() {
    conflict = false;
    if (isNew) {
      doc = newAutomation(t('auto.new_name'));
      return;
    }
    try {
      const r = await getAutomation(id);
      record = r.value;
      etag = r.etag;
      doc = { conditions: [], ...r.value.document };
      ctx.errors = r.value.problems;
    } catch (err) {
      loadError = codeOf(err);
    }
  }
  void load();

  // Validation while editing, debounced 500 ms (ux.md §3.1).
  const body = $derived(doc ? JSON.stringify(clean(doc)) : '');
  $effect(() => {
    const b = body;
    if (!b) return;
    checking = true;
    const handle = setTimeout(() => {
      validateAutomation(JSON.parse(b)).then(
        (r) => {
          if (b !== body) return;
          valid = r.valid;
          ctx.errors = r.errors;
          checking = false;
        },
        () => {
          valid = false;
          checking = false;
        },
      );
    }, 500);
    return () => {
      clearTimeout(handle);
    };
  });

  async function save() {
    if (!doc) return;
    saving = true;
    note = null;
    try {
      if (isNew) {
        const r = await createAutomation(clean(doc));
        hub.automations.set(r.value.id, r.value);
        location.hash = href({ name: 'automation', id: r.value.id });
        return;
      }
      const r = await replaceAutomation(id, clean(doc), etag);
      etag = r.etag;
      record = r.value;
      hub.automations.set(r.value.id, r.value);
      note = t('common.saved');
    } catch (err) {
      const code = codeOf(err);
      if (code === 'conflict') conflict = true;
      else hub.fail(code);
    } finally {
      saving = false;
    }
  }

  async function run() {
    note = null;
    const started = await hub.run(() => runAutomation(id));
    if (started) note = t('auto.started');
  }

  async function remove() {
    confirmDelete = false;
    const ok = await hub.run(async () => {
      await deleteAutomation(id);
      return true;
    });
    if (ok) {
      hub.automations.delete(id);
      location.hash = href({ name: 'automations', view: 'automations' });
    }
  }

  const top = $derived(ctx.errorsAt(''));
  const live = $derived(isNew ? undefined : hub.automations.get(id));
</script>

<header class="st-top">
  <a
    class="st-back"
    href={href({ name: 'automations', view: 'automations' })}
    aria-label={t('auto.back')}
  >
    ‹
  </a>
  <h1 class="st-grow">{doc?.name || t('auto.title_new')}</h1>
  <button
    type="button"
    class="st-btn primary"
    disabled={!doc || !valid || checking || saving}
    onclick={() => void save()}
  >
    {t('common.save')}
  </button>
</header>

<div class="st-content">
  {#if loadError}
    <p>{errorText(loadError)}</p>
  {:else if doc}
    {#if conflict}
      <div class="st-confirm" role="alert">
        <p>{t('auto.conflict')}</p>
        <button type="button" class="st-btn" onclick={() => void load()}>{t('auto.reload')}</button>
      </div>
    {/if}
    {#if note}
      <p class="st-muted" role="status">{note}</p>
    {/if}
    {#if top.length > 0}
      <div class="au-problems" role="status">
        {#each top as e, i (i)}
          <p class="au-err">{problemText(e)}</p>
        {/each}
      </div>
    {/if}

    <label class="au-name">
      <span>{t('auto.name')}</span>
      <input id="au-name" class="st-input st-grow" maxlength="100" bind:value={doc.name} />
    </label>

    <section class="au-block" aria-labelledby="au-when">
      <h2 id="au-when">{t('auto.when')} <span class="st-muted">{t('auto.when_hint')}</span></h2>
      <NodeList block="trigger" list={doc.triggers} path="/triggers" depth={1} />
    </section>

    <section class="au-block" aria-labelledby="au-if">
      <h2 id="au-if">{t('auto.only_if')} <span class="st-muted">{t('auto.only_if_hint')}</span></h2>
      <NodeList block="condition" list={doc.conditions ?? []} path="/conditions" depth={1} />
    </section>

    <section class="au-block" aria-labelledby="au-then">
      <h2 id="au-then">{t('auto.then')} <span class="st-muted">{t('auto.then_hint')}</span></h2>
      <NodeList block="action" list={doc.actions} path="/actions" depth={1} />
    </section>

    <h2>{t('auto.options')}</h2>
    <ul class="st-list">
      <li>
        <label class="st-row au-wrap">
          <span class="st-grow">{t('auto.mode')}</span>
          <select class="st-select" bind:value={doc.mode}>
            <option value="single">{t('auto.mode_single')}</option>
            <option value="restart">{t('auto.mode_restart')}</option>
          </select>
        </label>
      </li>
      <li>
        <label class="st-row">
          <span class="st-grow">{t('auto.enabled')}</span>
          <input type="checkbox" role="switch" bind:checked={doc.enabled} />
        </label>
      </li>
      {#if !isNew}
        <li>
          <a class="st-row" href={href({ name: 'trace', id })}>
            <span class="st-grow">
              {t('auto.last_run')}<br />
              <span class="st-muted">
                {#if live?.running}
                  {t('auto.running')}
                {:else if live?.last_run_at}
                  {when(live.last_run_at)} · {resultText(live.last_result ?? '')}
                {:else}
                  {t('auto.never_ran')}
                {/if}
              </span>
            </span>
            <span aria-hidden="true">›</span>
          </a>
        </li>
      {/if}
    </ul>
    {#if !isNew && record}
      <div class="st-field">
        <button type="button" class="st-btn" onclick={() => void run()}>{t('auto.run_now')}</button>
        <button type="button" class="st-btn" onclick={() => (confirmDelete = true)}>
          {t('auto.delete')}
        </button>
      </div>
      {#if confirmDelete}
        <div class="st-confirm">
          <p>{t('auto.delete_confirm', { name: record.document.name })}</p>
          <button type="button" class="st-btn danger" onclick={() => void remove()}>
            {t('auto.delete')}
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
