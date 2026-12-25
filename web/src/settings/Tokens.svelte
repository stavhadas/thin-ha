<script lang="ts">
  // API tokens (FR-63). The secret is shown once, right after creating one.
  import { onMount } from 'svelte';
  import {
    createToken,
    listTokens,
    revokeToken,
    type Token,
    type TokenCreated,
  } from '../api/client';
  import { when } from '../home/text';
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';

  let { hub }: { hub: Hub } = $props();

  let tokens = $state<Token[]>([]);
  let name = $state('');
  let remote = $state(false);
  let created = $state<TokenCreated | null>(null);
  let copied = $state(false);
  let revoking = $state<string | null>(null);
  const canCopy = window.isSecureContext && 'clipboard' in navigator;

  async function load() {
    tokens = (await hub.run(() => listTokens())) ?? tokens;
  }
  onMount(() => void load());

  async function add(ev: SubmitEvent) {
    ev.preventDefault();
    const n = name.trim();
    if (!n) return;
    copied = false;
    created = (await hub.run(() => createToken(n, remote))) ?? null;
    if (created) {
      name = '';
      remote = false;
    }
    await load();
  }

  async function copy(secret: string) {
    try {
      await navigator.clipboard.writeText(secret);
      copied = true;
    } catch {
      // the secret is selectable on the page
    }
  }

  async function revoke(id: string) {
    revoking = null;
    if (created?.id === id) created = null;
    await hub.run(() => revokeToken(id));
    await load();
  }
</script>

<h2>{t('access.tokens')}</h2>
<p class="st-muted">{t('access.tokens_hint')}</p>
{#if created}
  {@const secret = created.secret}
  <div class="au-block" role="status">
    <p>{t('access.token_once', { name: created.name })}</p>
    <p><code class="secret">{secret}</code></p>
    {#if canCopy}
      <button type="button" class="st-btn" onclick={() => void copy(secret)}>
        {t(copied ? 'access.copied' : 'access.copy')}
      </button>
    {/if}
  </div>
{/if}
{#if tokens.length > 0}
  <ul class="st-list">
    {#each tokens as k (k.id)}
      <li>
        <div class="st-row">
          <span class="st-grow">
            {k.name}<br />
            <span class="st-muted">
              {k.last_used_at
                ? t('access.last_used', { time: when(k.last_used_at) })
                : t('access.never_used')}{k.remote_allowed ? ` · ${t('access.token_remote')}` : ''}
            </span>
          </span>
          <button
            type="button"
            class="st-btn"
            aria-label={t('access.revoke_named', { name: k.name })}
            onclick={() => (revoking = k.id)}
          >
            🗑
          </button>
        </div>
        {#if revoking === k.id}
          <div class="st-confirm" role="alertdialog" aria-labelledby="rev-token">
            <p id="rev-token">{t('access.revoke_confirm', { name: k.name })}</p>
            <button type="button" class="st-btn danger block" onclick={() => void revoke(k.id)}>
              {t('access.revoke')}
            </button>
            <button type="button" class="st-btn block" onclick={() => (revoking = null)}>
              {t('common.cancel')}
            </button>
          </div>
        {/if}
      </li>
    {/each}
  </ul>
{/if}
<form class="st-field" onsubmit={add}>
  <input
    class="st-input st-grow"
    maxlength="100"
    aria-label={t('access.token_name')}
    placeholder={t('access.token_name')}
    bind:value={name}
  />
  <button type="submit" class="st-btn primary" disabled={!name.trim()}>
    {t('access.token_create')}
  </button>
  <label class="au-check wide">
    <input type="checkbox" bind:checked={remote} />
    <span>{t('access.token_allow_remote')}</span>
  </label>
</form>

<style>
  .wide {
    flex-basis: 100%;
  }
  .secret {
    overflow-wrap: anywhere;
    user-select: all;
  }
</style>
