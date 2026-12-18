<script lang="ts">
  // Sets a password: your own (with the current one), or, as an admin,
  // someone else's.
  import { ApiError, codeOf, setPassword, type User } from '../api/client';
  import { errorText, t } from '../i18n';
  import { MIN_PASSWORD } from './access';

  let {
    user,
    own = false,
    done,
  }: { user: User; own?: boolean; done: (changed: boolean) => void } = $props();

  let current = $state('');
  let next = $state('');
  let busy = $state(false);
  let problem = $state('');

  async function save(ev: SubmitEvent) {
    ev.preventDefault();
    busy = true;
    problem = '';
    try {
      await setPassword(user.id, next, own ? current : undefined);
      done(true);
    } catch (err) {
      if (err instanceof ApiError && err.field === '/current_password')
        problem = t('access.wrong_password');
      else if (err instanceof ApiError && err.status === 429)
        problem = t('login.locked', { n: Math.max(1, Math.ceil(err.retryAfter / 60)) });
      else problem = errorText(codeOf(err));
    } finally {
      busy = false;
    }
  }
</script>

<form class="au-block" onsubmit={save}>
  <!-- tells password managers whose password this is -->
  <input type="text" autocomplete="username" value={user.username} readonly hidden />
  {#if own}
    <label class="gate-field">
      <span>{t('access.current_password')}</span>
      <input
        class="st-input"
        type="password"
        autocomplete="current-password"
        required
        bind:value={current}
      />
    </label>
  {/if}
  <label class="gate-field">
    <span>{t('access.new_password', { n: MIN_PASSWORD })}</span>
    <input
      class="st-input"
      type="password"
      autocomplete="new-password"
      minlength={MIN_PASSWORD}
      maxlength="256"
      required
      bind:value={next}
    />
  </label>
  <p class="st-muted">{t(own ? 'access.password_hint_own' : 'access.password_hint')}</p>
  {#if problem}<p class="gate-error" role="alert">{problem}</p>{/if}
  <div class="st-field">
    <button type="submit" class="st-btn primary" disabled={busy}>{t('common.save')}</button>
    <button
      type="button"
      class="st-btn"
      onclick={() => {
        done(false);
      }}
    >
      {t('common.cancel')}
    </button>
  </div>
</form>
