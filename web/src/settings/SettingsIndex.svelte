<script lang="ts">
  import { t, type Key } from '../i18n';
  import { href, type SettingsPage } from '../router';

  const PAGES: { page: SettingsPage; icon: string; title: Key; hint: Key }[] = [
    { page: 'devices', icon: '📟', title: 'settings.devices', hint: 'settings.devices_hint' },
    { page: 'rooms', icon: '🚪', title: 'settings.rooms', hint: 'settings.rooms_hint' },
    { page: 'activity', icon: '📜', title: 'settings.activity', hint: 'settings.activity_hint' },
    { page: 'history', icon: '📈', title: 'settings.history', hint: 'settings.history_hint' },
    { page: 'zigbee', icon: '📡', title: 'settings.zigbee', hint: 'settings.zigbee_hint' },
    { page: 'sensibo', icon: '❄️', title: 'settings.sensibo', hint: 'settings.sensibo_hint' },
  ];
</script>

<header class="st-top"><h1>{t('settings.title')}</h1></header>
<div class="st-content">
  <ul class="st-list">
    {#each PAGES as p (p.page)}
      <li>
        <a class="st-row" href={href({ name: 'settings', page: p.page })}>
          <span aria-hidden="true">{p.icon}</span>
          <span class="st-grow">{t(p.title)}<br /><span class="st-muted">{t(p.hint)}</span></span>
          <span aria-hidden="true">›</span>
        </a>
      </li>
    {/each}
  </ul>
</div>
