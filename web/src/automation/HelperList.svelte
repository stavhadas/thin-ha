<script lang="ts">
  // Helpers (FR-41, settings mockup #helpers): toggles and timers that
  // automations can read and set. The slug becomes the entity ID and can't
  // be changed.
  import { codeOf, createHelper, deleteHelper, type Helper, type HelperDoc } from '../api/client';
  import { valueWord } from '../home/text';
  import type { Hub } from '../hub.svelte';
  import { errorText, t } from '../i18n';
  import DurationInput from './DurationInput.svelte';
  import { slugOf } from './model';
  import { durationText } from './sentence';

  let { hub }: { hub: Hub } = $props();

  let adding = $state(false);
  let kind = $state<'toggle' | 'timer'>('toggle');
  let name = $state('');
  let initial = $state<'on' | 'off' | 'restore'>('restore');
  let duration = $state<string | undefined>('5m');
  let restore = $state(true);
  let error = $state<string | null>(null);
  let deleting = $state<string | null>(null);

  const list = $derived(
    [...hub.helpers.values()].sort((a, b) => a.document.name.localeCompare(b.document.name)),
  );
  const slug = $derived(slugOf(name));

  async function add(ev: SubmitEvent) {
    ev.preventDefault();
    error = null;
    const doc: HelperDoc =
      kind === 'toggle'
        ? { version: 1, type: 'toggle', name: name.trim(), slug, initial }
        : {
            version: 1,
            type: 'timer',
            name: name.trim(),
            slug,
            default_duration: duration ?? '5m',
            restore,
          };
    try {
      const h = await createHelper(doc);
      hub.helpers.set(h.entity_id, h);
      name = '';
      adding = false;
    } catch (err) {
      error = codeOf(err);
    }
  }

  async function remove(h: Helper) {
    deleting = null;
    const ok = await hub.run(async () => {
      await deleteHelper(h.entity_id);
      return true;
    });
    if (ok) hub.helpers.delete(h.entity_id);
  }

  const stateOf = (h: Helper) => {
    const e = hub.entity(h.entity_id);
    return typeof e?.state === 'string' ? e.state : '';
  };
  const remaining = (h: Helper) => {
    const r = hub.entity(h.entity_id)?.attributes.remaining;
    return typeof r === 'string' ? durationText(r) : '';
  };
</script>

<p class="st-muted">{t('helpers.intro')}</p>
{#if list.length > 0}
  <ul class="st-list">
    {#each list as h (h.entity_id)}
      <li>
        <div class="st-row">
          <span class="st-grow">
            <b>{h.document.name}</b><br />
            <span class="st-muted">
              {h.document.type === 'toggle' ? t('helpers.toggle') : t('helpers.timer')} ·
              {valueWord(undefined, stateOf(h))}{#if remaining(h)}
                · {t('helpers.left', { time: remaining(h) })}{/if}
            </span>
          </span>
          {#if h.document.type === 'toggle'}
            <input
              type="checkbox"
              role="switch"
              aria-label={h.document.name}
              checked={stateOf(h) === 'on'}
              onchange={(ev) =>
                void hub.command(h.entity_id, ev.currentTarget.checked ? 'turn_on' : 'turn_off')}
            />
          {:else}
            {#if stateOf(h) === 'active'}
              <button
                type="button"
                class="st-btn"
                onclick={() => void hub.command(h.entity_id, 'pause')}
              >
                {t('auto.cmd.pause')}
              </button>
            {:else}
              <button
                type="button"
                class="st-btn"
                onclick={() => void hub.command(h.entity_id, 'start')}
              >
                {t('auto.cmd.start')}
              </button>
            {/if}
            {#if stateOf(h) !== 'idle'}
              <button
                type="button"
                class="st-btn"
                onclick={() => void hub.command(h.entity_id, 'cancel')}
              >
                {t('auto.cmd.cancel')}
              </button>
            {/if}
          {/if}
          {#if hub.admin}
            <button
              type="button"
              class="st-btn"
              aria-label={t('helpers.delete_named', { name: h.document.name })}
              onclick={() => (deleting = h.entity_id)}
            >
              🗑
            </button>
          {/if}
        </div>
        {#if deleting === h.entity_id}
          <div class="st-confirm">
            <p>{t('helpers.delete_confirm', { name: h.document.name })}</p>
            <button type="button" class="st-btn danger" onclick={() => void remove(h)}>
              {t('helpers.delete')}
            </button>
            <button type="button" class="st-btn" onclick={() => (deleting = null)}>
              {t('common.cancel')}
            </button>
          </div>
        {/if}
      </li>
    {/each}
  </ul>
{:else}
  <p class="st-muted">{t('helpers.none')}</p>
{/if}

{#if adding}
  <form class="au-block" onsubmit={add}>
    <h2>{t('helpers.new')}</h2>
    <label class="au-field">
      <span>{t('helpers.kind')}</span>
      <select class="st-select" bind:value={kind}>
        <option value="toggle">{t('helpers.toggle')}</option>
        <option value="timer">{t('helpers.timer')}</option>
      </select>
    </label>
    <label class="au-field">
      <span>{t('helpers.name')}</span>
      <input class="st-input st-grow" maxlength="100" bind:value={name} />
    </label>
    {#if slug}
      <p class="st-muted">{t('helpers.id', { id: `${kind}.${slug}` })}</p>
    {/if}
    {#if kind === 'toggle'}
      <label class="au-field">
        <span>{t('helpers.initial')}</span>
        <select class="st-select" bind:value={initial}>
          <option value="restore">{t('helpers.initial_restore')}</option>
          <option value="on">{t('state.on')}</option>
          <option value="off">{t('state.off')}</option>
        </select>
      </label>
    {:else}
      <label class="au-field">
        <span>{t('helpers.default_duration')}</span>
        <DurationInput
          id="helper-dur"
          label={t('helpers.default_duration')}
          bind:value={duration}
        />
      </label>
      <label class="au-check">
        <input type="checkbox" bind:checked={restore} />
        <span>{t('helpers.restore')}</span>
      </label>
    {/if}
    {#if error}
      <p class="au-err" role="alert">{errorText(error)}</p>
    {/if}
    <div class="st-field">
      <button type="submit" class="st-btn primary" disabled={!slug}>{t('helpers.create')}</button>
      <button type="button" class="st-btn" onclick={() => (adding = false)}>
        {t('common.cancel')}
      </button>
    </div>
  </form>
{:else if hub.admin}
  <button type="button" class="st-btn block" onclick={() => (adding = true)}>
    {t('helpers.add')}
  </button>
{/if}
