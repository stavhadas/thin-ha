<script lang="ts">
  // Name, username and password of a new user: the first admin, and people
  // added later.
  import type { Snippet } from 'svelte';
  import { ApiError, codeOf, type NewUser } from '../api/client';
  import { errorText, t } from '../i18n';
  import { MIN_PASSWORD, suggestUsername } from './access';

  let {
    submit,
    save,
    children,
  }: { submit: string; save: (u: NewUser) => Promise<void>; children?: Snippet } = $props();

  let name = $state('');
  let typed = $state<string | null>(null); // null: follows the name
  let password = $state('');
  let busy = $state(false);
  let problem = $state('');

  const username = $derived(typed ?? suggestUsername(name));

  async function send(ev: SubmitEvent) {
    ev.preventDefault();
    busy = true;
    problem = '';
    try {
      await save({ username: username.trim().toLowerCase(), display_name: name.trim(), password });
    } catch (err) {
      problem =
        err instanceof ApiError && err.field === '/username' && err.code === 'validation_failed'
          ? t('access.username_rule')
          : errorText(codeOf(err));
    } finally {
      busy = false;
    }
  }
</script>

<form onsubmit={send}>
  <label class="gate-field">
    <span>{t('access.name')}</span>
    <input class="st-input" autocomplete="name" maxlength="100" required bind:value={name} />
  </label>
  <label class="gate-field">
    <span>{t('access.username')}</span>
    <input
      class="st-input"
      autocomplete="username"
      autocapitalize="none"
      spellcheck="false"
      maxlength="64"
      required
      bind:value={() => username, (v) => (typed = v)}
    />
  </label>
  <label class="gate-field">
    <span>{t('access.new_password', { n: MIN_PASSWORD })}</span>
    <input
      class="st-input"
      type="password"
      autocomplete="new-password"
      minlength={MIN_PASSWORD}
      maxlength="256"
      required
      bind:value={password}
    />
  </label>
  {@render children?.()}
  {#if problem}<p class="gate-error" role="alert">{problem}</p>{/if}
  <button type="submit" class="st-btn primary block" disabled={busy}>{submit}</button>
</form>
