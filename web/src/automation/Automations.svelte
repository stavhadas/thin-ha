<script lang="ts">
  // The Automations tab (automations mockup): chips switch between
  // automations, scenes and helpers.
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';
  import { href, type AutoView } from '../router';
  import AutomationList from './AutomationList.svelte';
  import HelperList from './HelperList.svelte';
  import SceneList from './SceneList.svelte';

  let { hub, view }: { hub: Hub; view: AutoView } = $props();

  // Edits made on another device send no event, so refresh on opening.
  $effect(() => {
    if (view === 'scenes') void hub.reloadScenes();
    else if (view === 'helpers') void hub.reloadHelpers();
    else void hub.reloadAutomations();
  });

  const VIEWS: { view: AutoView; label: string }[] = [
    { view: 'automations', label: t('auto.chip_automations') },
    { view: 'scenes', label: t('auto.chip_scenes') },
    { view: 'helpers', label: t('auto.chip_helpers') },
  ];
</script>

<header class="st-top">
  <h1 class="st-grow">{t('auto.title')}</h1>
  {#if !hub.admin}
    <!-- only admins edit -->
  {:else if view === 'automations'}
    <a class="st-btn primary" href={href({ name: 'automation', id: 'new' })}>{t('auto.new')}</a>
  {:else if view === 'scenes'}
    <a class="st-btn primary" href={href({ name: 'scene', id: 'new' })}>{t('scenes.new')}</a>
  {/if}
</header>
<div class="st-content">
  <nav class="au-chips" aria-label={t('auto.chips')}>
    {#each VIEWS as v (v.view)}
      <a
        class="au-chip"
        href={href({ name: 'automations', view: v.view })}
        aria-current={view === v.view ? 'page' : undefined}
      >
        {v.label}
      </a>
    {/each}
  </nav>
  {#if view === 'scenes'}
    <SceneList {hub} />
  {:else if view === 'helpers'}
    <HelperList {hub} />
  {:else}
    <AutomationList {hub} />
  {/if}
</div>
