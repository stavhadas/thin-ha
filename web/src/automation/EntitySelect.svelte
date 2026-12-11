<script lang="ts">
  // An entity picker grouped by room (ux.md §3.1). Lists only the entities
  // `allow` accepts; an entity the automation already names stays listed
  // even if it no longer exists, so a broken reference is visible.
  import { byRoom } from '../entity/links';
  import type { Entity } from '../home/model.svelte';
  import type { Hub } from '../hub.svelte';
  import { t } from '../i18n';

  let {
    hub,
    id,
    value = $bindable(),
    allow,
    onchange,
  }: {
    hub: Hub;
    id: string;
    value: string | undefined;
    allow: (e: Entity) => boolean;
    onchange?: (id: string) => void;
  } = $props();

  const groups = $derived(
    byRoom(
      hub.home.list().filter((e) => allow(e)),
      hub.areas,
      t('home.unassigned'),
    ),
  );
  const missing = $derived(!!value && !hub.entity(value));
</script>

<select
  {id}
  class="st-select st-grow"
  {value}
  onchange={(ev) => {
    value = ev.currentTarget.value;
    onchange?.(value);
  }}
>
  <option value="" disabled>{t('auto.f.choose')}</option>
  {#if missing}
    <option {value}>{t('auto.f.missing', { id: value ?? '' })}</option>
  {/if}
  {#each groups as g (g.room)}
    <optgroup label={g.room}>
      {#each g.items as e (e.id)}
        <option value={e.id}>{e.name}</option>
      {/each}
    </optgroup>
  {/each}
</select>
