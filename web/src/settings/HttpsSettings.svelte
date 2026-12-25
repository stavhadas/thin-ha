<script lang="ts">
  // Settings › HTTPS (FR-64, decision 0016): the certificate in use, trusting
  // the hub on a phone, uploading a certificate, and plain HTTP.
  import { onMount } from 'svelte';
  import {
    ApiError,
    CA_URL,
    codeOf,
    getSettings,
    getTls,
    resetTls,
    updateSettings,
    uploadTls,
    type TlsInfo,
  } from '../api/client';
  import type { Hub } from '../hub.svelte';
  import { errorText, t, type Key } from '../i18n';
  import { href } from '../router';

  let { hub }: { hub: Hub } = $props();

  let info = $state<TlsInfo | null>(null);
  let off = $state(false);
  let plain = $state(false);
  let cert = $state<FileList | null>(null);
  let key = $state<FileList | null>(null);
  let busy = $state(false);
  let problem = $state('');
  let message = $state('');

  async function load() {
    try {
      info = await getTls();
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) off = true;
      else hub.fail(codeOf(err));
    }
    const s = await hub.run(() => getSettings());
    plain = s?.value.network.http_enabled ?? false;
  }
  onMount(() => void load());

  const REASONS: Record<string, Key> = {
    format: 'https.bad_format',
    encrypted: 'https.bad_encrypted',
    mismatch: 'https.bad_mismatch',
    expired: 'https.bad_expired',
    not_yet_valid: 'https.bad_early',
  };

  async function change(call: () => Promise<TlsInfo>, done: Key) {
    busy = true;
    problem = message = '';
    try {
      info = await call();
      message = t(done);
    } catch (err) {
      const reason = err instanceof ApiError ? REASONS[err.reason] : undefined;
      problem = reason ? t(reason) : errorText(codeOf(err));
    } finally {
      busy = false;
    }
  }

  async function upload(ev: SubmitEvent) {
    ev.preventDefault();
    const c = cert?.[0];
    const k = key?.[0];
    if (c && k) await change(() => uploadTls(c, k), 'https.uploaded');
  }

  async function setPlain(on: boolean) {
    plain = on;
    const s = await hub.run(() => updateSettings({ network: { http_enabled: on } }, ''));
    plain = s ? s.value.network.http_enabled : !on;
  }

  const day = (ts: string) =>
    new Date(ts).toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' });
  // "AB:CD:…", as phones and browsers show it
  const print = (hex: string) => (hex.match(/../g) ?? []).join(':').toUpperCase();
</script>

<header class="st-top">
  <a
    class="st-back"
    href={href({ name: 'settings', page: 'index' })}
    aria-label={t('settings.back')}
  >
    ‹
  </a>
  <h1>{t('settings.https')}</h1>
</header>
<div class="st-content">
  {#if off}
    <p>{t('https.off')}</p>
  {:else if info === null}
    <p class="st-muted">{t('home.loading')}</p>
  {:else}
    <h2>{t('https.certificate')}</h2>
    <ul class="st-list">
      <li class="st-row">
        <span class="st-grow">
          {t(info.self_signed ? 'https.own' : 'https.custom')}<br />
          <span class="st-muted">
            {info.sans.join(', ')}<br />
            {t(info.self_signed ? 'https.renews' : 'https.until', { date: day(info.not_after) })}
          </span>
        </span>
      </li>
    </ul>
    <details>
      <summary>{t('https.fingerprint')}</summary>
      <code class="print">{print(info.fingerprint_sha256)}</code>
    </details>

    <!-- the certificate is for the address at home; the download works only there -->
    {#if info.self_signed && !hub.away}
      <h2>{t('https.trust')}</h2>
      <p class="st-muted">{t('https.trust_body')}</p>
      <a class="st-btn primary block" href={CA_URL}>{t('https.download')}</a>
      <details>
        <summary>{t('https.ios')}</summary>
        <ol>
          <li>{t('https.ios_1')}</li>
          <li>{t('https.ios_2')}</li>
          <li>{t('https.ios_3')}</li>
        </ol>
      </details>
      <details>
        <summary>{t('https.android')}</summary>
        <ol>
          <li>{t('https.android_1')}</li>
          <li>{t('https.android_2')}</li>
        </ol>
      </details>
      <p class="st-muted">{t('https.limits')}</p>
    {/if}

    <h2>{t('https.upload')}</h2>
    <p class="st-muted">{t('https.upload_body')}</p>
    <form onsubmit={upload}>
      <label class="gate-field">
        <span>{t('https.file_cert')}</span>
        <input type="file" accept=".pem,.crt,.cer" required bind:files={cert} />
      </label>
      <label class="gate-field">
        <span>{t('https.file_key')}</span>
        <input type="file" accept=".pem,.key" required bind:files={key} />
      </label>
      <button type="submit" class="st-btn block" disabled={busy}>{t('https.upload_button')}</button>
    </form>
    {#if !info.self_signed}
      <button
        type="button"
        class="st-btn block"
        disabled={busy}
        onclick={() => void change(() => resetTls(), 'https.reset_done')}
      >
        {t('https.reset')}
      </button>
    {/if}
    {#if problem}<p class="gate-error" role="alert">{problem}</p>{/if}
    {#if message}<p role="status">{message}</p>{/if}

    <h2>{t('https.http')}</h2>
    <ul class="st-list">
      <li class="st-row">
        <label class="st-grow" for="plain">
          {t('https.http_allow')}<br /><span class="st-muted">{t('https.http_hint')}</span>
        </label>
        <input
          id="plain"
          type="checkbox"
          role="switch"
          checked={plain}
          onchange={(ev) => void setPlain(ev.currentTarget.checked)}
        />
      </li>
    </ul>
  {/if}
</div>

<style>
  details {
    margin: 0.75rem 0;
  }
  summary {
    min-height: 44px;
    line-height: 44px;
    cursor: pointer;
  }
  .print {
    overflow-wrap: anywhere;
  }
</style>
