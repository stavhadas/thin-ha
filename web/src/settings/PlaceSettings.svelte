<script lang="ts">
  // Settings › Location and time (FR-72).
  import { t } from '../i18n';
  import { href } from '../router';
  import PlaceForm from './PlaceForm.svelte';

  let done = $state(false);
</script>

<header class="st-top">
  <a
    class="st-back"
    href={href({ name: 'settings', page: 'index' })}
    aria-label={t('settings.back')}
  >
    ‹
  </a>
  <h1>{t('settings.place')}</h1>
</header>
<div class="st-content">
  <p class="st-muted">{t('place.intro')}</p>
  <PlaceForm submit={t('common.save')} saved={() => (done = true)} />
  {#if done}<p role="status">{t('common.saved')}</p>{/if}
</div>
