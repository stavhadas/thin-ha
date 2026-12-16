<script lang="ts">
  // Settings › Sensibo (decision 0014): the API key of the Sensibo account.
  // The key is sent once and never shown again; the hub reports only
  // whether one is set.
  import { onMount } from 'svelte';
  import {
    ApiError,
    listAdapters,
    removeAdapterCredential,
    setAdapterCredential,
    type AdapterInfo,
  } from '../api/client';
  import type { Hub } from '../hub.svelte';
  import { t, type Key } from '../i18n';
  import { href } from '../router';

  let { hub }: { hub: Hub } = $props();

  let info = $state<AdapterInfo | null>(null);
  let key = $state('');
  let busy = $state(false);
  let message = $state<Key | null>(null);
  let problem = $state<Key | null>(null);

  async function load() {
    const list = await hub.run(() => listAdapters());
    info = list?.find((a) => a.name === 'sensibo') ?? null;
  }
  onMount(() => void load());

  const status = $derived.by((): Key => {
    if (!info?.credential?.set) return 'sensibo.status_none';
    if (info.adapter_status === 'ready') return 'sensibo.status_ready';
    if (info.reason === 'credential_refused') return 'sensibo.status_refused';
    if (info.reason === 'cloud_unreachable') return 'sensibo.status_unreachable';
    return 'sensibo.status_waiting';
  });

  async function save(ev: SubmitEvent) {
    ev.preventDefault();
    const secret = key.trim();
    if (!secret) return;
    busy = true;
    message = problem = null;
    try {
      await setAdapterCredential('sensibo', secret);
      key = '';
      message = 'sensibo.saved';
    } catch (err) {
      if (err instanceof ApiError && err.status === 400) problem = 'sensibo.refused';
      else if (err instanceof ApiError && err.status === 503) problem = 'sensibo.unreachable';
      else hub.fail(err instanceof ApiError && err.code ? err.code : 'internal');
    } finally {
      busy = false;
    }
    await load();
  }

  async function remove() {
    busy = true;
    message = problem = null;
    const ok = await hub.run(async () => {
      await removeAdapterCredential('sensibo');
      return true;
    });
    busy = false;
    if (ok) message = 'sensibo.removed';
    await load();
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
  <h1>{t('settings.sensibo')}</h1>
</header>
<div class="st-content">
  <p class="st-muted">{t('sensibo.intro')}</p>
  {#if info === null}
    <p class="st-muted">{t('home.loading')}</p>
  {:else}
    <p role="status">{t(status)}</p>
    <form onsubmit={save}>
      <div class="st-field">
        <label for="sensibo-key">{t('sensibo.key')}</label>
        <input
          id="sensibo-key"
          class="st-input"
          type="password"
          autocomplete="off"
          spellcheck="false"
          maxlength="512"
          required
          bind:value={key}
        />
      </div>
      <p class="st-muted">{t('sensibo.key_help')}</p>
      <button type="submit" class="st-btn primary block" disabled={busy}>
        {t(info.credential?.set ? 'sensibo.replace' : 'sensibo.save')}
      </button>
    </form>
    {#if info.credential?.set}
      <button type="button" class="st-btn block" disabled={busy} onclick={() => void remove()}>
        {t('sensibo.remove')}
      </button>
    {/if}
    {#if problem}<p role="alert">{t(problem)}</p>{/if}
    {#if message}<p role="status">{t(message)}</p>{/if}
  {/if}
</div>
