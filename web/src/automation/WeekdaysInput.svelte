<script lang="ts">
  // Weekday toggles; none chosen means every day.
  import type { RuleNode } from '../api/client';
  import { t } from '../i18n';

  type Day = NonNullable<RuleNode['weekdays']>[number];
  const DAYS: Day[] = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];

  let { value = $bindable() }: { value: Day[] | undefined } = $props();

  function flip(d: Day) {
    const now = value ?? [];
    const flipped = now.includes(d) ? now.filter((x) => x !== d) : [...now, d];
    const next = DAYS.filter((x) => flipped.includes(x));
    value = next.length ? next : undefined;
  }
</script>

<span class="au-days" role="group" aria-label={t('auto.f.weekdays')}>
  {#each DAYS as d (d)}
    <button
      type="button"
      class="st-btn au-day"
      aria-pressed={value?.includes(d) ?? false}
      onclick={() => {
        flip(d);
      }}
    >
      {t(`auto.days.${d}` as const)}
    </button>
  {/each}
</span>
