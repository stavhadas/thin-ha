<script lang="ts">
  // The app once someone is logged in: navigation, the live connection and
  // the screens.
  import { onDestroy } from 'svelte';
  import {
    getRemote,
    getZigbee,
    listAreas,
    listAutomations,
    listDevices,
    listHelpers,
    listLinks,
    listNotifications,
    listScenes,
  } from './api/client';
  import { Connection, defaultUrl, type WsStatus } from './api/ws';
  import AddDevice from './add/AddDevice.svelte';
  import AutomationEditor from './automation/AutomationEditor.svelte';
  import Automations from './automation/Automations.svelte';
  import SceneEditor from './automation/SceneEditor.svelte';
  import TracePage from './automation/TracePage.svelte';
  import Inbox from './inbox/Inbox.svelte';
  import EntityPage from './entity/EntityPage.svelte';
  import Home from './home/Home.svelte';
  import { zigbeeBanner } from './home/text';
  import { Hub } from './hub.svelte';
  import { errorText, t } from './i18n';
  import { adminOnly, href, parse, tab } from './router';
  import type { Session } from './session.svelte';
  import Access from './settings/Access.svelte';
  import Activity from './settings/Activity.svelte';
  import DevicePage from './settings/DevicePage.svelte';
  import Devices from './settings/Devices.svelte';
  import HistorySettings from './settings/HistorySettings.svelte';
  import HttpsSettings from './settings/HttpsSettings.svelte';
  import PlaceSettings from './settings/PlaceSettings.svelte';
  import RemoteSettings from './settings/RemoteSettings.svelte';
  import Rooms from './settings/Rooms.svelte';
  import SensiboSettings from './settings/SensiboSettings.svelte';
  import SettingsIndex from './settings/SettingsIndex.svelte';
  import ZigbeeSettings from './settings/ZigbeeSettings.svelte';

  let { session }: { session: Session } = $props();

  let status: WsStatus = $state('connecting');
  const conn = new Connection({
    url: defaultUrl(),
    onStatus: (s) => (status = s),
    onUser: (u) => {
      session.role(u.role);
    },
    onEnded: () => {
      session.ended();
    },
  });
  const hub = new Hub({
    request: (m) => conn.request(m),
    subscribe: (m, r, e) => conn.subscribe(m, r, e),
    listAreas: () => listAreas(),
    listDevices: () => listDevices(),
    listLinks: () => listLinks(),
    listAutomations: () => listAutomations(),
    listScenes: () => listScenes(),
    listHelpers: () => listHelpers(),
    countUnread: async () => (await listNotifications({ unread: true, limit: 1 })).unread_count,
    getZigbee: () => getZigbee(),
    getRemote: () => getRemote(),
    setTimeout: (fn, ms) => setTimeout(fn, ms),
    clearTimeout: (h) => {
      clearTimeout(h as ReturnType<typeof setTimeout>);
    },
  });
  $effect.pre(() => {
    hub.me = session.user;
    hub.away = session.away;
  });
  conn.start();
  hub.start();

  // Hash routes keep every screen bookmarkable without server-side routing.
  let route = $state(parse(location.hash));
  const onHash = () => {
    route = parse(location.hash);
    scrollTo(0, 0);
  };
  addEventListener('hashchange', onHash);
  onDestroy(() => {
    removeEventListener('hashchange', onHash);
    hub.stop();
    conn.stop();
  });

  const current = $derived(tab(route));
  const banner = $derived(hub.zigbee ? zigbeeBanner(hub.zigbee.status, hub.zigbee.reason) : null);
</script>

<div class="shell">
  <nav class="tabs" aria-label={t('nav.label')}>
    <a href={href({ name: 'home' })} aria-current={current === 'home' ? 'page' : undefined}>
      <span class="ti" aria-hidden="true">🏠</span><span>{t('nav.home')}</span>
    </a>
    <a
      href={href({ name: 'automations', view: 'automations' })}
      aria-current={current === 'automations' ? 'page' : undefined}
    >
      <span class="ti" aria-hidden="true">⚡</span><span>{t('nav.automations')}</span>
    </a>
    <a href={href({ name: 'inbox' })} aria-current={current === 'inbox' ? 'page' : undefined}>
      <span class="ti" aria-hidden="true">
        ✉{#if hub.unread > 0}<span class="count">{hub.unread > 99 ? '99+' : hub.unread}</span>{/if}
      </span><span>{t('nav.inbox')}</span>
      {#if hub.unread > 0}<span class="st-sr">{t('nav.unread', { n: hub.unread })}</span>{/if}
    </a>
    <a
      href={href({ name: 'settings', page: 'index' })}
      aria-current={current === 'settings' ? 'page' : undefined}
    >
      <span class="ti" aria-hidden="true">⚙️</span><span>{t('nav.settings')}</span>
    </a>
  </nav>
  <main>
    {#if status === 'reconnecting'}
      <div class="banner" role="status">{t('app.reconnecting')}</div>
    {/if}
    {#if banner && route.name !== 'add'}
      <div class="banner err" role="status">{banner}</div>
    {/if}
    {#if adminOnly(route) && !hub.admin}
      <div class="denied">
        <p>{t('access.admin_only')}</p>
        <a class="st-btn" href={href({ name: 'home' })}>{t('entity.back')}</a>
      </div>
    {:else if route.name === 'add'}
      <AddDevice {conn} {hub} />
    {:else if route.name === 'entity'}
      {#key route.id}
        <EntityPage {hub} id={route.id} />
      {/key}
    {:else if route.name === 'device'}
      {#key route.id}
        <DevicePage {hub} id={route.id} />
      {/key}
    {:else if route.name === 'automations'}
      <Automations {hub} view={route.view} />
    {:else if route.name === 'automation'}
      {#key route.id}
        <AutomationEditor {hub} id={route.id} />
      {/key}
    {:else if route.name === 'trace'}
      {#key route.id}
        <TracePage {hub} id={route.id} />
      {/key}
    {:else if route.name === 'scene'}
      {#key route.id}
        <SceneEditor {hub} id={route.id} />
      {/key}
    {:else if route.name === 'inbox'}
      <Inbox {hub} />
    {:else if route.name === 'settings'}
      {#if route.page === 'devices'}
        <Devices {hub} />
      {:else if route.page === 'rooms'}
        <Rooms {hub} />
      {:else if route.page === 'history'}
        <HistorySettings {hub} />
      {:else if route.page === 'zigbee'}
        <ZigbeeSettings {hub} />
      {:else if route.page === 'sensibo'}
        <SensiboSettings {hub} />
      {:else if route.page === 'activity'}
        <Activity {hub} />
      {:else if route.page === 'place'}
        <PlaceSettings />
      {:else if route.page === 'access'}
        <Access {hub} />
      {:else if route.page === 'https'}
        <HttpsSettings {hub} />
      {:else if route.page === 'remote'}
        <RemoteSettings {hub} />
      {:else}
        <SettingsIndex {hub} onlogout={() => void hub.run(() => session.logout())} />
      {/if}
    {:else}
      <Home {hub} {status} />
    {/if}
  </main>
</div>
{#if hub.toast}
  <div class="toast" role="alert">{errorText(hub.toast)}</div>
{/if}

<style>
  main {
    max-width: 1100px;
    margin: 0 auto;
    padding-bottom: calc(var(--nav-h) + env(safe-area-inset-bottom, 0px));
  }
  .tabs {
    position: fixed;
    z-index: 10;
    left: 0;
    right: 0;
    bottom: 0;
    display: flex;
    height: var(--nav-h);
    padding-bottom: env(safe-area-inset-bottom, 0px);
    background: var(--tile);
    border-top: 1px solid var(--banner);
  }
  .tabs a {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 0.1rem;
    color: var(--muted);
    text-decoration: none;
    font-size: 0.8rem;
  }
  .tabs a[aria-current='page'] {
    color: var(--fg);
    font-weight: 600;
  }
  .tabs a:focus-visible {
    outline: 3px solid var(--focus);
    outline-offset: -3px;
  }
  .ti {
    position: relative;
    font-size: 1.3rem;
  }
  .count {
    position: absolute;
    top: -0.3rem;
    left: 1rem;
    min-width: 1.1rem;
    padding: 0 0.25rem;
    border-radius: 999px;
    background: #b91c1c;
    color: #fff;
    font-size: 0.7rem;
    font-weight: 700;
    line-height: 1.1rem;
    text-align: center;
  }
  @media (min-width: 900px) {
    .tabs {
      top: 0;
      right: auto;
      bottom: 0;
      flex-direction: column;
      justify-content: flex-start;
      width: 88px;
      height: auto;
      padding-top: 1rem;
      border-top: 0;
      border-right: 1px solid var(--banner);
    }
    .tabs a {
      flex: 0 0 72px;
    }
    main {
      padding-left: 88px;
      padding-bottom: 0;
    }
  }
  .denied {
    padding: 3rem 1rem;
    text-align: center;
  }
  .banner {
    margin: 0.5rem 1rem;
    padding: 0.6rem 0.8rem;
    border-radius: 8px;
    background: var(--banner);
    color: var(--fg);
  }
  .banner.err {
    background: var(--banner-err);
  }
  .toast {
    position: fixed;
    z-index: 20;
    left: 1rem;
    right: 1rem;
    bottom: calc(var(--nav-h) + 1rem);
    padding: 0.8rem 1rem;
    border-radius: 10px;
    background: var(--toast);
    color: var(--toast-fg);
  }
</style>
