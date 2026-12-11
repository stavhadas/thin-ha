<script lang="ts">
  // A duration as number + unit (ux.md §3.1), e.g. 10 minutes → "10m".
  // Empty means no duration.
  import { t } from '../i18n';
  import { joinDuration, splitDuration, type Unit } from './model';

  let {
    id,
    value = $bindable(),
    label,
  }: { id: string; value: string | undefined; label: string } = $props();

  const parts = $derived(splitDuration(value));
  let unit = $state<Unit>(splitDuration(value)?.unit ?? 'm');
  $effect(() => {
    if (parts) unit = parts.unit;
  });

  function set(n: number | null) {
    const d = joinDuration(n, unit);
    value = d === '' ? undefined : d;
  }
</script>

<span class="au-dur">
  <input
    {id}
    class="st-input au-num"
    type="number"
    min="0"
    step="1"
    aria-label={label}
    value={parts?.n ?? ''}
    oninput={(ev) => {
      const v = ev.currentTarget.value;
      set(v === '' ? null : Number(v));
    }}
  />
  <select
    class="st-select"
    aria-label={t('auto.f.unit')}
    value={unit}
    onchange={(ev) => {
      unit = ev.currentTarget.value as Unit;
      set(parts?.n ?? null);
    }}
  >
    <option value="s">{t('auto.f.seconds')}</option>
    <option value="m">{t('auto.f.minutes')}</option>
    <option value="h">{t('auto.f.hours')}</option>
  </select>
</span>
