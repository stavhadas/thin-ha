<script lang="ts">
  // The inbox (FR-26, inbox mockup): notifications from automations and the
  // system, newest first. Opening the inbox doesn't mark them read.
  import {
    deleteNotification,
    listNotifications,
    markAllNotificationsRead,
    setNotificationRead,
    type Notification,
  } from '../api/client';
  import { when } from '../home/text';
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';
  import { href } from '../router';

  let { hub }: { hub: Hub } = $props();

  let items = $state<Notification[] | null>(null);
  let next = $state<string | null>(null);

  async function load() {
    const page = await hub.run(() => listNotifications({ limit: 50 }));
    if (!page) return;
    items = page.items;
    next = page.next_cursor;
  }

  async function more() {
    if (!next) return;
    const cursor = next;
    const page = await hub.run(() => listNotifications({ limit: 50, cursor }));
    if (!page) return;
    items = [...(items ?? []), ...page.items];
    next = page.next_cursor;
  }

  // reload on every notification event (and once at the start)
  $effect(() => {
    if (hub.notified >= 0) void load();
  });

  async function setRead(n: Notification, read: boolean) {
    const r = await hub.run(() => setNotificationRead(n.id, read));
    if (r && items) items = items.map((x) => (x.id === r.id ? r : x));
    void hub.reloadUnread();
  }

  async function remove(n: Notification) {
    const ok = await hub.run(async () => {
      await deleteNotification(n.id);
      return true;
    });
    if (ok && items) items = items.filter((x) => x.id !== n.id);
    void hub.reloadUnread();
  }

  async function readAll() {
    await hub.run(() => markAllNotificationsRead());
    if (items) items = items.map((x) => ({ ...x, read: true }));
    void hub.reloadUnread();
  }
</script>

<header class="st-top">
  <h1 class="st-grow">{t('inbox.title')}</h1>
  {#if hub.unread > 0}
    <button type="button" class="st-btn" onclick={() => void readAll()}>
      {t('inbox.read_all')}
    </button>
  {/if}
</header>
<div class="st-content">
  {#if items === null}
    <p class="st-muted">{t('inbox.loading')}</p>
  {:else if items.length === 0}
    <div class="au-empty">
      <div class="au-big" aria-hidden="true">✉</div>
      <h2>{t('inbox.empty_title')}</h2>
      <p class="st-muted">{t('inbox.empty_body')}</p>
    </div>
  {:else}
    <ul class="st-list">
      {#each items as n (n.id)}
        <li class="st-row" class:au-unread={!n.read}>
          <span class="st-grow">
            {#if !n.read}<span class="st-sr">{t('inbox.unread')}</span>{/if}
            <b>{n.title}</b>
            {#if n.message}<br /><span>{n.message}</span>{/if}
            <br /><span class="st-muted">
              {when(n.created_at)}{#if n.source?.kind === 'automation' && n.source.id}
                · <a href={href({ name: 'automation', id: n.source.id })}>
                  {hub.automations.get(n.source.id)?.document.name ?? t('inbox.automation')}
                </a>{/if}
            </span>
          </span>
          <button
            type="button"
            class="st-btn"
            aria-label={n.read
              ? t('inbox.mark_unread_named', { title: n.title })
              : t('inbox.mark_read_named', { title: n.title })}
            onclick={() => void setRead(n, !n.read)}
          >
            {n.read ? '○' : '✓'}
          </button>
          <button
            type="button"
            class="st-btn"
            aria-label={t('inbox.delete_named', { title: n.title })}
            onclick={() => void remove(n)}
          >
            🗑
          </button>
        </li>
      {/each}
    </ul>
    {#if next}
      <button type="button" class="st-btn block" onclick={() => void more()}>
        {t('inbox.more')}
      </button>
    {/if}
  {/if}
</div>
