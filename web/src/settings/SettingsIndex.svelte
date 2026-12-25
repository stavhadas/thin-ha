<script lang="ts">
  import type { Hub } from '../hub.svelte';
  import { t, type Key } from '../i18n';
  import { adminOnly, href, type SettingsPage } from '../router';

  let { hub, onlogout }: { hub: Hub; onlogout: () => void } = $props();

  const PAGES: { page: SettingsPage; icon: string; title: Key; hint: Key }[] = [
    { page: 'devices', icon: '📟', title: 'settings.devices', hint: 'settings.devices_hint' },
    { page: 'rooms', icon: '🚪', title: 'settings.rooms', hint: 'settings.rooms_hint' },
    { page: 'activity', icon: '📜', title: 'settings.activity', hint: 'settings.activity_hint' },
    { page: 'access', icon: '👥', title: 'settings.access', hint: 'settings.access_hint' },
    { page: 'place', icon: '📍', title: 'settings.place', hint: 'settings.place_hint' },
    { page: 'history', icon: '📈', title: 'settings.history', hint: 'settings.history_hint' },
    { page: 'zigbee', icon: '📡', title: 'settings.zigbee', hint: 'settings.zigbee_hint' },
    { page: 'sensibo', icon: '❄️', title: 'settings.sensibo', hint: 'settings.sensibo_hint' },
    { page: 'https', icon: '🔐', title: 'settings.https', hint: 'settings.https_hint' },
    { page: 'remote', icon: '🌍', title: 'settings.remote', hint: 'settings.remote_hint' },
  ];
  const pages = $derived(
    hub.admin
      ? PAGES
      : PAGES.filter((p) => !adminOnly({ name: 'settings', page: p.page })).map(
          (p): (typeof PAGES)[number] =>
            p.page === 'access'
              ? { ...p, title: 'settings.account', hint: 'settings.account_hint' }
              : p,
        ),
  );
</script>

<header class="st-top"><h1>{t('settings.title')}</h1></header>
<div class="st-content">
  <ul class="st-list">
    {#each pages as p (p.page)}
      <li>
        <a class="st-row" href={href({ name: 'settings', page: p.page })}>
          <span aria-hidden="true">{p.icon}</span>
          <span class="st-grow">{t(p.title)}<br /><span class="st-muted">{t(p.hint)}</span></span>
          <span aria-hidden="true">›</span>
        </a>
      </li>
    {/each}
  </ul>
  <button type="button" class="st-btn block" onclick={onlogout}>
    {t('settings.logout', { name: hub.me?.display_name ?? '' })}
  </button>
</div>
