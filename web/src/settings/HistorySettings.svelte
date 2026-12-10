<script lang="ts">
  // Settings › History (FR-50): how many days of history to keep.
  import { onMount } from 'svelte';
  import { getSettings, updateSettings } from '../api/client';
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';
  import { href } from '../router';

  let { hub }: { hub: Hub } = $props();

  let days = $state<number | null>(null);
  let etag = '';
  let saved = $state(false);

  async function load() {
    const s = await hub.run(() => getSettings());
    if (!s) return;
    days = s.value.history.retention_days;
    etag = s.etag;
  }
  onMount(() => void load());

  async function save(ev: SubmitEvent) {
    ev.preventDefault();
    if (days === null) return;
    saved = false;
    const s = await hub.run(() => updateSettings({ history: { retention_days: days } }, etag));
    if (s) {
      etag = s.etag;
      days = s.value.history.retention_days;
      saved = true;
    } else {
      await load(); // a conflict: show what is saved now
    }
  }
</script>

<header class="st-top">
  <a
    class="st-back"
    href={href({ name: 'settings', page: 'index' })}
    aria-label={t('settings.back')}
  >
    ‹
  </a>
  <h1>{t('settings.history')}</h1>
</header>
<div class="st-content">
  {#if days === null}
    <p class="st-muted">{t('home.loading')}</p>
  {:else}
    <form onsubmit={save}>
      <div class="st-field">
        <label for="keep">{t('history.keep')}</label>
        <input
          id="keep"
          class="st-input"
          type="number"
          min="1"
          max="30"
          required
          bind:value={days}
        />
        <span>{t('history.days')}</span>
      </div>
      <p class="st-muted">{t('history.keep_help')}</p>
      <button type="submit" class="st-btn primary block">{t('common.save')}</button>
      {#if saved}<p role="status">{t('common.saved')}</p>{/if}
    </form>
  {/if}
</div>
