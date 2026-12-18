<script lang="ts">
  // Settings › Users & access (ux settings mockup; FR-61–FR-63): for admins
  // the people and the API tokens, for everyone their own password and
  // logins.
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';
  import { href } from '../router';
  import Logins from './Logins.svelte';
  import PasswordForm from './PasswordForm.svelte';
  import People from './People.svelte';
  import Tokens from './Tokens.svelte';

  let { hub }: { hub: Hub } = $props();

  let changing = $state(false);
  let changed = $state(false);
</script>

<header class="st-top">
  <a
    class="st-back"
    href={href({ name: 'settings', page: 'index' })}
    aria-label={t('settings.back')}
  >
    ‹
  </a>
  <h1>{t(hub.admin ? 'settings.access' : 'settings.account')}</h1>
</header>
<div class="st-content">
  {#if hub.admin}<People {hub} />{/if}

  {#if hub.me}
    <h2>{t('access.my_password')}</h2>
    {#if changing}
      <PasswordForm
        user={hub.me}
        own
        done={(ok: boolean) => {
          changing = false;
          changed = ok;
        }}
      />
    {:else}
      <button
        type="button"
        class="st-btn block"
        onclick={() => {
          changing = true;
          changed = false;
        }}
      >
        {t('access.change_password')}
      </button>
      {#if changed}<p role="status">{t('access.password_changed')}</p>{/if}
    {/if}
  {/if}

  {#key changed}<Logins {hub} />{/key}
  {#if hub.admin}<Tokens {hub} />{/if}
</div>
