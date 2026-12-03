<script lang="ts">
  import { getHealth } from './api/client';
  import { t } from './i18n';

  const health = getHealth();
</script>

<main>
  <h1>{t('app.name')}</h1>
  {#await health}
    <p>{t('app.loading')}</p>
  {:then h}
    <p>{t('app.version', { version: h.version })}</p>
  {:catch}
    <p role="alert">{t('app.unreachable')}</p>
  {/await}
</main>

<style>
  :global(body) {
    margin: 0;
    font-family: system-ui, sans-serif;
    background: #111827;
    color: #f9fafb;
  }
  main {
    padding: 1rem;
  }
  h1 {
    font-size: 1.5rem;
    margin: 0 0 0.5rem;
  }
</style>
