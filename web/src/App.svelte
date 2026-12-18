<script lang="ts">
  // Decides what to show: the first-run wizard, the login page or the app.
  import { onDestroy } from 'svelte';
  import { getMe, getOnboarding, logout, onUnauthenticated } from './api/client';
  import { t } from './i18n';
  import Login from './login/Login.svelte';
  import Onboarding from './onboarding/Onboarding.svelte';
  import { Session } from './session.svelte';
  import Shell from './Shell.svelte';

  const RETRY_MS = 3000;

  const session = new Session({
    getMe: () => getMe(),
    getOnboarding: () => getOnboarding(),
    logout: () => logout(),
  });
  onUnauthenticated(() => {
    session.ended();
  });
  void session.load();

  // The hub may still be starting, for instance after a power cut.
  const retry = setInterval(() => {
    if (session.phase === 'offline') void session.load();
  }, RETRY_MS);
  onDestroy(() => {
    clearInterval(retry);
  });
</script>

{#if session.phase === 'ready'}
  <Shell {session} />
{:else if session.phase === 'login'}
  <Login {session} />
{:else if session.phase === 'onboarding'}
  <Onboarding {session} />
{:else}
  <main class="wait">
    <h1>{t('app.name')}</h1>
    <p role="status">{t(session.phase === 'offline' ? 'app.reconnecting' : 'home.loading')}</p>
  </main>
{/if}

<style>
  :global(:root) {
    color-scheme: light dark;
    --bg: #f3f4f6;
    --fg: #111827;
    --muted: #4b5563;
    --tile: #ffffff;
    --tile-on: #fde68a;
    --fg-on: #111827;
    --banner: #e5e7eb;
    --banner-err: #fecaca;
    --toast: #111827;
    --toast-fg: #f9fafb;
    --focus: #2563eb;
    --nav-h: 64px;
  }
  @media (prefers-color-scheme: dark) {
    :global(:root) {
      --bg: #111827;
      --fg: #f9fafb;
      --muted: #9ca3af;
      --tile: #1f2937;
      --tile-on: #fcd34d;
      --fg-on: #111827;
      --banner: #374151;
      --banner-err: #7f1d1d;
      --toast: #f9fafb;
      --toast-fg: #111827;
      --focus: #93c5fd;
    }
  }
  :global(body) {
    margin: 0;
    font-family: system-ui, sans-serif;
    background: var(--bg);
    color: var(--fg);
  }
  .wait {
    padding: 4rem 1rem;
    text-align: center;
  }
</style>
