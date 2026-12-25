<script lang="ts">
  // Settings › Remote access (FR-73, decisions 0015 and 0017): who can reach
  // the hub from outside, the steps in Tailscale, and the address as a QR code.
  import { onMount } from 'svelte';
  import {
    getSettings,
    logoutRemote,
    setRemoteMode,
    updateSettings,
    type Remote,
    type RemoteMode,
  } from '../api/client';
  import type { Hub } from '../hub.svelte';
  import { t, type Key } from '../i18n';
  import { href } from '../router';

  let { hub }: { hub: Hub } = $props();

  const DEVICES = 'https://login.tailscale.com/admin/machines';
  const MODES: { mode: RemoteMode; title: Key; hint: Key }[] = [
    { mode: 'off', title: 'remote.off', hint: 'remote.off_hint' },
    { mode: 'public', title: 'remote.public', hint: 'remote.public_hint' },
    { mode: 'tailnet', title: 'remote.tailnet', hint: 'remote.tailnet_hint' },
  ];
  const QUIET = 4; // the light border a QR code needs

  let st = $state<Remote | null>(null);
  let choice = $state<RemoteMode>('off');
  let admins = $state(true);
  let copied = $state(false);
  let leaving = $state(false);
  let code = $state<{ url: string; size: number; path: string } | null>(null);
  // a change that may cut off the person making it, until they confirm
  let risky = $state<(() => Promise<void>) | null>(null);
  const canCopy = window.isSecureContext && 'clipboard' in navigator;

  function show(r: Remote | undefined) {
    if (!r) return;
    st = r;
    if (!risky) choice = r.mode;
  }
  onMount(() => {
    void hub.run(() => getSettings()).then((s) => (admins = s?.value.remote.allow_admin ?? admins));
    return hub.watchRemote(show);
  });

  const url = $derived(st?.status === 'online' ? st.url : undefined);
  $effect(() => {
    const u = url;
    copied = false;
    if (!u) {
      code = null;
      return;
    }
    void import('../qr').then((qr) => {
      const m = qr.encode(u);
      if (u === url) code = { url: u, size: m.length + 2 * QUIET, path: qr.path(m) };
    });
  });

  /** Runs a change now, or asks first if it can cut off this connection. */
  function change(run: () => Promise<void>) {
    if (hub.away) risky = run;
    else void run();
  }

  function pick(mode: RemoteMode) {
    choice = mode;
    risky = null;
    if (st && mode !== st.mode) {
      change(async () => {
        show(await hub.run(() => setRemoteMode(mode)));
        choice = st?.mode ?? 'off';
      });
    }
  }

  async function saveAdmins(on: boolean) {
    const s = await hub.run(() => updateSettings({ remote: { allow_admin: on } }, ''));
    admins = s ? s.value.remote.allow_admin : !on;
  }

  function setAdmins(on: boolean) {
    admins = on;
    if (on) void saveAdmins(on);
    else change(() => saveAdmins(on));
  }

  function confirm() {
    const run = risky;
    risky = null;
    void run?.();
  }

  function cancel() {
    // both possible changes go back to how they were
    risky = null;
    choice = st?.mode ?? 'off';
    void hub.run(() => getSettings()).then((s) => (admins = s?.value.remote.allow_admin ?? admins));
  }

  async function signOut() {
    leaving = false;
    show(await hub.run(() => logoutRemote()));
  }

  async function copy(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      copied = true;
    } catch {
      // the address is selectable on the page
    }
  }

  const day = (ts: string) =>
    new Date(ts).toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' });
</script>

<header class="st-top">
  <a
    class="st-back"
    href={href({ name: 'settings', page: 'index' })}
    aria-label={t('settings.back')}
  >
    ‹
  </a>
  <h1>{t('settings.remote')}</h1>
</header>
<div class="st-content">
  {#if st === null}
    <p class="st-muted">{t('home.loading')}</p>
  {:else if !st.available}
    <p>{t('remote.missing')}</p>
  {:else}
    <p class="st-muted">{t('remote.intro')}</p>
    <fieldset>
      <legend>{t('remote.who')}</legend>
      <div class="st-list">
        {#each MODES as m (m.mode)}
          <label class="st-row">
            <input
              type="radio"
              name="mode"
              value={m.mode}
              aria-describedby="hint-{m.mode}"
              bind:group={choice}
              onchange={() => {
                pick(m.mode);
              }}
            />
            <span class="st-grow">
              {t(m.title)}<br />
              <span class="st-muted" id="hint-{m.mode}">{t(m.hint)}</span>
            </span>
          </label>
        {/each}
      </div>
    </fieldset>
    {#if risky}
      <div class="st-confirm" role="alertdialog" aria-labelledby="away-text">
        <p id="away-text">{t('remote.away_confirm')}</p>
        <button type="button" class="st-btn danger block" onclick={confirm}>
          {t('remote.away_button')}
        </button>
        <button type="button" class="st-btn block" onclick={cancel}>{t('common.cancel')}</button>
      </div>
    {/if}

    {#if st.status !== 'off'}
      <h2>{t('remote.status')}</h2>
      <div class="au-block">
        <div role="status">
          {#if st.mode === 'off'}
            <p>{t('remote.turning_off')}</p>
          {:else if st.status === 'needs_login'}
            <p>{t(st.login_url ? 'remote.login' : 'remote.login_wait')}</p>
          {:else if st.status === 'needs_funnel_approval'}
            <p>{t(st.mode === 'public' ? 'remote.approve_public' : 'remote.approve_tailnet')}</p>
          {:else if st.status === 'online'}
            <p>{t(st.mode === 'public' ? 'remote.online_public' : 'remote.online_tailnet')}</p>
          {:else if st.status === 'unreachable'}
            <p>
              {t(st.reason === 'no_connection' ? 'remote.no_connection' : 'remote.unreachable')}
            </p>
          {:else}
            <p>{t('remote.starting')}</p>
          {/if}
        </div>
        {#if st.mode !== 'off' && st.status === 'needs_login' && st.login_url}
          <a class="st-btn primary block" href={st.login_url} target="_blank" rel="noreferrer">
            {t('remote.login_button')}
          </a>
        {:else if st.mode !== 'off' && st.status === 'needs_funnel_approval'}
          <a
            class="st-btn primary block"
            href={st.approval_url ?? DEVICES}
            target="_blank"
            rel="noreferrer"
          >
            {t('remote.approve_button')}
          </a>
        {:else if url && st.mode !== 'off'}
          <p class="st-muted">{t('remote.address')}</p>
          <p><a class="url" href={url}>{url}</a></p>
          {#if canCopy}
            {@const text = url}
            <button type="button" class="st-btn" onclick={() => void copy(text)}>
              {t(copied ? 'access.copied' : 'remote.copy')}
            </button>
          {/if}
          {#if code}
            <svg
              role="img"
              aria-label={t('remote.qr')}
              data-url={code.url}
              viewBox="{-QUIET} {-QUIET} {code.size} {code.size}"
              shape-rendering="crispEdges"
            >
              <rect x={-QUIET} y={-QUIET} width={code.size} height={code.size} fill="#fff" />
              <path d={code.path} fill="#000" />
            </svg>
          {/if}
          <p>{t('remote.phone')}</p>
          <p class="st-muted">{t('remote.first_time')}</p>
        {/if}
      </div>
    {/if}
    {#if st.mode !== 'off' && st.sign_in_expires_at}
      <p class="st-muted">{t('remote.expires', { date: day(st.sign_in_expires_at) })}</p>
      <p>
        <a class="out" href={DEVICES} target="_blank" rel="noreferrer">{t('remote.devices')}</a>
      </p>
    {/if}

    <h2>{t('remote.rules')}</h2>
    <ul class="st-list">
      <li class="st-row">
        <label class="st-grow" for="admins">
          {t('remote.allow_admin')}<br />
          <span class="st-muted">{t('remote.allow_admin_hint')}</span>
        </label>
        <input
          id="admins"
          type="checkbox"
          role="switch"
          checked={admins}
          onchange={(ev) => {
            setAdmins(ev.currentTarget.checked);
          }}
        />
      </li>
    </ul>

    {#if st.signed_in}
      {#if leaving}
        <div class="st-confirm" role="alertdialog" aria-labelledby="out-text">
          <p id="out-text">{t('remote.sign_out_confirm')}</p>
          <button type="button" class="st-btn danger block" onclick={() => void signOut()}>
            {t('remote.sign_out_button')}
          </button>
          <button type="button" class="st-btn block" onclick={() => (leaving = false)}>
            {t('common.cancel')}
          </button>
        </div>
      {:else}
        <button type="button" class="st-btn block" onclick={() => (leaving = true)}>
          {t('remote.sign_out')}
        </button>
      {/if}
    {/if}
  {/if}
</div>

<style>
  fieldset {
    margin: 0;
    padding: 0;
    border: 0;
  }
  legend {
    margin: 1.25rem 0 0.5rem;
    padding: 0;
    font-size: 0.95rem;
    font-weight: 600;
    color: var(--muted);
  }
  .st-row + .st-row {
    border-top: 1px solid var(--bg);
  }
  .st-row input[type='radio'] {
    flex: none;
    width: 1.4rem;
    height: 1.4rem;
    accent-color: var(--focus);
  }
  .url,
  .out {
    color: inherit;
    overflow-wrap: anywhere;
  }
  svg {
    display: block;
    width: min(100%, 16rem);
    margin: 1rem auto;
    border-radius: 8px;
  }
</style>
