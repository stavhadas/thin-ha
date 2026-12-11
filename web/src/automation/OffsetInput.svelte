<script lang="ts">
  // A sun offset: "at", or a duration before or after (e.g. "-30m").
  import { t } from '../i18n';
  import DurationInput from './DurationInput.svelte';
  import { seconds } from './model';

  let { id, value = $bindable() }: { id: string; value: string | undefined } = $props();

  const secs = $derived(seconds(value) ?? 0);
  let dir = $state<'at' | 'before' | 'after'>('at');
  $effect(() => {
    if (secs < 0) dir = 'before';
    else if (secs > 0) dir = 'after';
  });
  const abs = $derived(value?.replace('-', ''));

  function setDir(d: 'at' | 'before' | 'after') {
    dir = d;
    if (d === 'at') value = undefined;
    else if (abs) value = d === 'before' ? `-${abs}` : abs;
  }
</script>

<span class="au-dur">
  <select
    {id}
    class="st-select"
    value={dir}
    onchange={(ev) => {
      setDir(ev.currentTarget.value as 'at' | 'before' | 'after');
    }}
  >
    <option value="at">{t('auto.f.sun_at')}</option>
    <option value="before">{t('auto.f.sun_before')}</option>
    <option value="after">{t('auto.f.sun_after')}</option>
  </select>
  {#if dir !== 'at'}
    <DurationInput
      id={`${id}-d`}
      label={t('auto.f.offset')}
      bind:value={
        () => abs,
        (v) => {
          value = v ? (dir === 'before' ? `-${v}` : v) : undefined;
        }
      }
    />
  {/if}
</span>
