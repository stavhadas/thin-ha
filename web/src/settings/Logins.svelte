<script lang="ts">
  // Where the user is logged in (FR-62), and logging another device out.
  import { onMount } from 'svelte';
  import { listSessions, revokeSession, type Session } from '../api/client';
  import { when } from '../home/text';
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';
  import { deviceText } from './access';

  let { hub }: { hub: Hub } = $props();

  let sessions = $state<Session[]>([]);

  async function load() {
    sessions = (await hub.run(() => listSessions())) ?? sessions;
  }
  onMount(() => void load());

  async function end(s: Session) {
    await hub.run(() => revokeSession(s.id));
    await load();
  }
</script>

<h2>{t('access.logins')}</h2>
<ul class="st-list">
  {#each sessions as s (s.id)}
    <li class="st-row">
      <span class="st-grow">
        {deviceText(s.user_agent)}<br />
        <span class="st-muted">
          {s.current
            ? t('access.this_device')
            : t('access.last_seen', { time: when(s.last_seen_at) })}{s.ip
            ? ` · ${s.ip}`
            : ''}{s.origin === 'remote' ? ` · ${t('access.remote')}` : ''}
        </span>
      </span>
      {#if !s.current}
        <button
          type="button"
          class="st-btn"
          aria-label={t('access.end_named', { name: deviceText(s.user_agent) })}
          onclick={() => void end(s)}
        >
          {t('access.logout')}
        </button>
      {/if}
    </li>
  {/each}
</ul>
