<script lang="ts">
  // Scenes (FR-40, scenes mockup): each with "Try it" to apply it now.
  import { applyScene, type Scene } from '../api/client';
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';
  import { href } from '../router';

  let { hub }: { hub: Hub } = $props();

  let result = $state<{ id: string; text: string } | null>(null);

  async function apply(s: Scene) {
    result = null;
    const failed = await hub.run(() => applyScene(s.id));
    if (failed === undefined) return;
    const names = failed.map((id) => hub.entity(id)?.name ?? id);
    result = {
      id: s.id,
      text: names.length
        ? t('scenes.applied_failed', { names: names.join(', ') })
        : t('scenes.applied'),
    };
  }
</script>

{#if hub.scenes.size === 0}
  <div class="au-empty">
    <div class="au-big" aria-hidden="true">🎬</div>
    <h2>{t('scenes.empty_title')}</h2>
    <p class="st-muted">{t('scenes.empty_body')}</p>
    {#if hub.admin}
      <a class="st-btn primary block" href={href({ name: 'scene', id: 'new' })}>
        {t('scenes.new')}
      </a>
    {/if}
  </div>
{:else}
  <ul class="st-list">
    {#each hub.sceneList() as s (s.id)}
      <li>
        <div class="st-row">
          <svelte:element
            this={hub.admin ? 'a' : 'span'}
            class="st-grow au-link"
            href={hub.admin ? href({ name: 'scene', id: s.id }) : undefined}
          >
            <b>{s.document.name}</b><br />
            <span class="st-muted">{t('scenes.count', { n: s.document.targets.length })}</span>
          </svelte:element>
          <button
            type="button"
            class="st-btn"
            aria-label={t('scenes.try_named', { name: s.document.name })}
            onclick={() => void apply(s)}
          >
            {t('scenes.try')}
          </button>
        </div>
        {#if result?.id === s.id}
          <p class="st-muted au-pad" role="status">{result.text}</p>
        {/if}
      </li>
    {/each}
  </ul>
{/if}
