<script lang="ts">
  // Login (ux login mockup; FR-62, FR-65). The address keeps its route, so a
  // bookmarked screen opens right after logging in.
  import { ApiError, login } from '../api/client';
  import { errorText, t } from '../i18n';
  import type { Session } from '../session.svelte';

  let { session }: { session: Session } = $props();

  let username = $state('');
  let password = $state('');
  let busy = $state(false);
  let problem = $state('');

  async function submit(ev: SubmitEvent) {
    ev.preventDefault();
    busy = true;
    problem = '';
    try {
      await login(username.trim(), password);
      await session.load();
    } catch (err) {
      const e = err instanceof ApiError ? err : null;
      password = '';
      if (e?.status === 401) problem = t('login.wrong');
      else if (e?.status === 429)
        problem = t('login.locked', { n: Math.max(1, Math.ceil(e.retryAfter / 60)) });
      else problem = errorText(e ? e.code : 'disconnected');
    } finally {
      busy = false;
    }
  }
</script>

<main class="gate">
  <div class="gate-head">
    <div class="gate-icon" aria-hidden="true">🏠</div>
    <h1>{t('app.name')}</h1>
    <p class="st-muted">{location.hostname}</p>
  </div>
  <form onsubmit={submit}>
    {#if problem}<p class="gate-error" role="alert">{problem}</p>{/if}
    <label class="gate-field">
      <span>{t('access.username')}</span>
      <input
        class="st-input"
        autocomplete="username"
        autocapitalize="none"
        spellcheck="false"
        required
        bind:value={username}
      />
    </label>
    <label class="gate-field">
      <span>{t('access.password')}</span>
      <input
        class="st-input"
        type="password"
        autocomplete="current-password"
        required
        bind:value={password}
      />
    </label>
    <button type="submit" class="st-btn primary block" disabled={busy}>{t('login.submit')}</button>
  </form>
  <p class="st-muted gate-foot">
    {t('login.forgot')}<br /><code>{t('login.forgot_command')}</code>
  </p>
</main>
