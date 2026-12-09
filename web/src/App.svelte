<script lang="ts">
  import { onDestroy } from 'svelte';
  import { Connection, defaultUrl, type WsStatus } from './api/ws';
  import AddDevice from './add/AddDevice.svelte';
  import Home from './home/Home.svelte';

  let status: WsStatus = $state('connecting');
  const conn = new Connection({
    url: defaultUrl(),
    onStatus: (s) => (status = s),
  });
  conn.start();

  // Hash routes keep every screen bookmarkable without server-side routing.
  let route = $state(location.hash);
  const onHash = () => (route = location.hash);
  addEventListener('hashchange', onHash);
  onDestroy(() => {
    removeEventListener('hashchange', onHash);
    conn.stop();
  });
</script>

<main>
  {#if route === '#/add'}
    <AddDevice {conn} />
  {:else}
    <Home {conn} {status} />
  {/if}
</main>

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
  main {
    max-width: 1100px;
    margin: 0 auto;
  }
</style>
