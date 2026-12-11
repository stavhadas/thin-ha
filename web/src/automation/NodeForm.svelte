<script lang="ts">
  // The small form of one row (ux.md §3.1): pickers for entities, states,
  // durations and times; never free-form JSON. Nested lists (if, and/or/not)
  // render NodeList again.
  import type { RuleNode } from '../api/client';
  import { lightCaps } from '../entity/controls';
  import { pressWord } from '../entity/links';
  import type { Entity } from '../home/model.svelte';
  import { valueWord } from '../home/text';
  import { t, type Key } from '../i18n';
  import DurationInput from './DurationInput.svelte';
  import { getEditor } from './editor.svelte';
  import EntitySelect from './EntitySelect.svelte';
  import { blank, commandsFor, CONTROLLABLE, statesFor, type Block } from './model';
  import NodeForm from './NodeForm.svelte';
  import NodeList from './NodeList.svelte';
  import OffsetInput from './OffsetInput.svelte';
  import WeekdaysInput from './WeekdaysInput.svelte';

  let { block, node, path, depth }: { block: Block; node: RuleNode; path: string; depth: number } =
    $props();

  const ctx = getEditor();
  const hub = ctx.hub;
  const uid = $derived(`f${path.replaceAll('/', '-')}`);
  const ent = $derived(node.entity ? hub.entity(node.entity) : undefined);
  const domain = $derived(node.entity?.split('.')[0] ?? '');
  const states = $derived(statesFor(domain));
  const one = (v: RuleNode['to']) => (typeof v === 'string' ? v : '');

  // nested lists exist before their NodeList renders them; the row's node
  // object stays the same for the form's life
  // svelte-ignore state_referenced_locally
  if (node.type === 'if') {
    node.conditions ??= [];
    node.then ??= [];
    node.else ??= [];
  } else if (['and', 'or', 'not'].includes(node.type)) {
    node.conditions ??= [];
  }

  const notEvent = (e: Entity) => e.domain !== 'event';
  const isEvent = (e: Entity) => e.domain === 'event';
  const numeric = (e: Entity) => typeof e.state === 'number';
  const controllable = (e: Entity) => CONTROLLABLE.includes(e.domain);

  const eventTypes = $derived.by(() => {
    const v = ent?.attributes.event_types;
    return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [];
  });
  const dimmable = $derived(domain === 'light' && ent !== undefined && lightCaps(ent).brightness);

  function param(k: string): unknown {
    return node.params?.[k];
  }
  function setParam(k: string, v: unknown) {
    const p = Object.fromEntries(Object.entries(node.params ?? {}).filter(([key]) => key !== k));
    if (v !== '' && v !== null && v !== undefined) p[k] = v;
    node.params = Object.keys(p).length ? p : undefined;
  }
  const numParam = (k: string) => {
    const v = param(k);
    return typeof v === 'number' ? v : null;
  };

  function entityChanged(id: string) {
    const d = id.split('.')[0] ?? '';
    if (node.type === 'command' && block === 'action') {
      const cmds = commandsFor(d);
      if (!cmds.includes(node.command ?? '')) node.command = cmds[0];
      node.params = undefined;
    }
    if (node.type === 'event') node.event_type = undefined;
    const ok = statesFor(d);
    if (typeof node.to === 'string' && !ok.includes(node.to)) node.to = ok[0];
    if (typeof node.from === 'string' && !ok.includes(node.from)) node.from = undefined;
    if (typeof node.is === 'string' && !ok.includes(node.is)) node.is = ok[0];
  }
</script>

{#snippet entityField(allow: (e: Entity) => boolean)}
  <label class="au-field">
    <span>{t('auto.f.device')}</span>
    <EntitySelect
      {hub}
      id={`${uid}-entity`}
      bind:value={node.entity}
      {allow}
      onchange={entityChanged}
    />
  </label>
{/snippet}

{#snippet stateSelect(label: string, key: 'to' | 'from' | 'is', anyLabel: string | null)}
  <label class="au-field">
    <span>{label}</span>
    <select
      class="st-select"
      value={one(node[key])}
      onchange={(ev) => {
        node[key] = ev.currentTarget.value || undefined;
      }}
    >
      {#if anyLabel}<option value="">{anyLabel}</option>{/if}
      {#each states as s (s)}
        <option value={s}>{valueWord(ent, s)}</option>
      {/each}
      {#if key !== 'to' || block !== 'trigger'}
        <option value="unavailable">{valueWord(ent, 'unavailable')}</option>
      {/if}
    </select>
  </label>
{/snippet}

{#snippet forField()}
  <label class="au-field">
    <span>{t('auto.f.for')}</span>
    <DurationInput id={`${uid}-for`} label={t('auto.f.for')} bind:value={node.for} />
  </label>
{/snippet}

{#snippet rangeFields()}
  <label class="au-field">
    <span>{t('auto.f.above')}</span>
    <input class="st-input au-num" type="number" step="any" bind:value={node.above} />
  </label>
  <label class="au-field">
    <span>{t('auto.f.below')}</span>
    <input class="st-input au-num" type="number" step="any" bind:value={node.below} />
  </label>
{/snippet}

{#snippet continueField()}
  <label class="au-check">
    <input type="checkbox" bind:checked={node.continue_on_error} />
    <span>{t('auto.f.continue_on_error')}</span>
  </label>
{/snippet}

{#snippet sunSide(key: 'after' | 'before', offsetKey: 'after_offset' | 'before_offset')}
  <label class="au-field">
    <span>{key === 'after' ? t('auto.f.after') : t('auto.f.before')}</span>
    <select
      class="st-select"
      value={node[key] ?? ''}
      onchange={(ev) => {
        node[key] = ev.currentTarget.value || undefined;
        if (!node[key]) node[offsetKey] = undefined;
      }}
    >
      <option value="">{t('auto.f.none')}</option>
      <option value="sunrise">{t('auto.s.sunrise')}</option>
      <option value="sunset">{t('auto.s.sunset')}</option>
    </select>
  </label>
  {#if node[key]}
    <label class="au-field">
      <span>{t('auto.f.offset')}</span>
      <OffsetInput id={`${uid}-${key}`} bind:value={node[offsetKey]} />
    </label>
  {/if}
{/snippet}

{#if block === 'trigger'}
  {#if node.type === 'state'}
    {@render entityField(notEvent)}
    {#if states.length > 0}
      {@render stateSelect(t('auto.f.from'), 'from', t('auto.f.anything'))}
      {@render stateSelect(t('auto.f.to'), 'to', t('auto.f.anything'))}
    {/if}
    {@render forField()}
  {:else if node.type === 'event'}
    {@render entityField(isEvent)}
    <label class="au-field">
      <span>{t('auto.f.press')}</span>
      <select
        class="st-select"
        value={one(node.event_type)}
        onchange={(ev) => {
          node.event_type = ev.currentTarget.value || undefined;
        }}
      >
        <option value="">{t('auto.f.any_press')}</option>
        {#each eventTypes as e (e)}
          <option value={e}>{pressWord(e)}</option>
        {/each}
      </select>
    </label>
  {:else if node.type === 'time'}
    <label class="au-field">
      <span>{t('auto.f.at')}</span>
      <input class="st-input" type="time" bind:value={node.at} />
    </label>
    <div class="au-field">
      <span>{t('auto.f.weekdays')}</span>
      <WeekdaysInput bind:value={node.weekdays} />
    </div>
  {:else if node.type === 'sun'}
    <label class="au-field">
      <span>{t('auto.f.sun')}</span>
      <select class="st-select" bind:value={node.event}>
        <option value="sunrise">{t('auto.s.sunrise')}</option>
        <option value="sunset">{t('auto.s.sunset')}</option>
      </select>
    </label>
    <label class="au-field">
      <span>{t('auto.f.offset')}</span>
      <OffsetInput id={`${uid}-offset`} bind:value={node.offset} />
    </label>
  {:else if node.type === 'numeric'}
    {@render entityField(numeric)}
    {@render rangeFields()}
    {@render forField()}
  {/if}
{:else if block === 'condition'}
  {#if node.type === 'state'}
    {@render entityField(notEvent)}
    {#if states.length > 0}
      {@render stateSelect(t('auto.f.is'), 'is', null)}
    {/if}
    {@render forField()}
  {:else if node.type === 'numeric'}
    {@render entityField(numeric)}
    {@render rangeFields()}
  {:else if node.type === 'time'}
    <label class="au-field">
      <span>{t('auto.f.after')}</span>
      <input class="st-input" type="time" bind:value={node.after} />
    </label>
    <label class="au-field">
      <span>{t('auto.f.before')}</span>
      <input class="st-input" type="time" bind:value={node.before} />
    </label>
    <div class="au-field">
      <span>{t('auto.f.weekdays')}</span>
      <WeekdaysInput bind:value={node.weekdays} />
    </div>
  {:else if node.type === 'sun'}
    {@render sunSide('after', 'after_offset')}
    {@render sunSide('before', 'before_offset')}
  {:else if node.conditions}
    <NodeList
      block="condition"
      list={node.conditions}
      path={`${path}/conditions`}
      depth={depth + 1}
    />
  {/if}
{:else if node.type === 'command'}
  {@render entityField(controllable)}
  {#if node.entity}
    <label class="au-field">
      <span>{t('auto.f.do')}</span>
      <select
        class="st-select"
        value={node.command}
        onchange={(ev) => {
          node.command = ev.currentTarget.value;
          node.params = undefined;
        }}
      >
        {#each commandsFor(domain) as c (c)}
          <option value={c}>{t(`auto.cmd.${c}` as Key)}</option>
        {/each}
      </select>
    </label>
    {#if node.command === 'turn_on' && dimmable}
      <label class="au-field">
        <span>{t('auto.f.brightness')}</span>
        <input
          class="st-input au-num"
          type="number"
          min="1"
          max="100"
          bind:value={
            () => numParam('brightness_pct'),
            (v) => {
              setParam('brightness_pct', v);
            }
          }
        />
      </label>
    {:else if node.command === 'set_position'}
      <label class="au-field">
        <span>{t('auto.f.position')}</span>
        <input
          class="st-input au-num"
          type="number"
          min="0"
          max="100"
          bind:value={
            () => numParam('position'),
            (v) => {
              setParam('position', v);
            }
          }
        />
      </label>
    {:else if node.command === 'set_temperature'}
      <label class="au-field">
        <span>{t('auto.f.temperature')}</span>
        <input
          class="st-input au-num"
          type="number"
          step="0.5"
          bind:value={
            () => numParam('temperature'),
            (v) => {
              setParam('temperature', v);
            }
          }
        />
      </label>
    {:else if node.command === 'set_mode'}
      <label class="au-field">
        <span>{t('auto.f.mode')}</span>
        <select
          class="st-select"
          value={param('mode') ?? ''}
          onchange={(ev) => {
            setParam('mode', ev.currentTarget.value);
          }}
        >
          <option value="" disabled>{t('auto.f.choose')}</option>
          {#each statesFor('climate') as m (m)}
            <option value={m}>{valueWord(undefined, m)}</option>
          {/each}
        </select>
      </label>
    {:else if node.command === 'start'}
      <label class="au-field">
        <span>{t('auto.f.duration_optional')}</span>
        <DurationInput
          id={`${uid}-dur`}
          label={t('auto.f.duration')}
          bind:value={
            () =>
              typeof param('duration') === 'string' ? (param('duration') as string) : undefined,
            (v) => {
              setParam('duration', v);
            }
          }
        />
      </label>
    {/if}
  {/if}
  {@render continueField()}
{:else if node.type === 'scene'}
  <label class="au-field">
    <span>{t('auto.f.scene')}</span>
    <select class="st-select" bind:value={node.scene}>
      <option value="" disabled>{t('auto.f.choose')}</option>
      {#each hub.sceneList() as s (s.id)}
        <option value={s.id}>{s.document.name}</option>
      {/each}
    </select>
  </label>
  {#if hub.scenes.size === 0}
    <p class="st-muted">{t('auto.f.no_scenes')}</p>
  {/if}
  {@render continueField()}
{:else if node.type === 'delay'}
  <label class="au-field">
    <span>{t('auto.f.duration')}</span>
    <DurationInput id={`${uid}-dur`} label={t('auto.f.duration')} bind:value={node.duration} />
  </label>
{:else if node.type === 'wait'}
  <label class="au-field">
    <span>{t('auto.f.until_kind')}</span>
    <select
      class="st-select"
      value={node.until?.type ?? 'state'}
      onchange={(ev) => {
        node.until = blank('condition', ev.currentTarget.value);
      }}
    >
      <option value="state">{t('auto.kind.c_state')}</option>
      <option value="numeric">{t('auto.kind.c_numeric')}</option>
      <option value="time">{t('auto.kind.c_time')}</option>
      <option value="sun">{t('auto.kind.c_sun')}</option>
    </select>
  </label>
  {#if node.until}
    <div class="au-nested">
      <NodeForm block="condition" node={node.until} path={`${path}/until`} {depth} />
    </div>
  {/if}
  <label class="au-field">
    <span>{t('auto.f.timeout')}</span>
    <DurationInput id={`${uid}-timeout`} label={t('auto.f.timeout')} bind:value={node.timeout} />
  </label>
  <label class="au-field">
    <span>{t('auto.f.on_timeout')}</span>
    <select class="st-select" bind:value={node.on_timeout}>
      <option value="stop">{t('auto.f.stop')}</option>
      <option value="continue">{t('auto.f.continue')}</option>
    </select>
  </label>
{:else if node.type === 'notify'}
  <label class="au-field">
    <span>{t('auto.f.title')}</span>
    <input class="st-input st-grow" maxlength="100" bind:value={node.title} />
  </label>
  <label class="au-field">
    <span>{t('auto.f.message')}</span>
    <textarea class="st-input st-grow au-text" maxlength="1000" bind:value={node.message}
    ></textarea>
  </label>
  <p class="st-muted">{t('auto.f.placeholders')}</p>
  {@render continueField()}
{:else if node.type === 'if' && node.conditions && node.then && node.else}
  <h3 class="au-sub">{t('auto.only_if')}</h3>
  <NodeList
    block="condition"
    list={node.conditions}
    path={`${path}/conditions`}
    depth={depth + 1}
  />
  <h3 class="au-sub">{t('auto.then')}</h3>
  <NodeList block="action" list={node.then} path={`${path}/then`} depth={depth + 1} />
  <h3 class="au-sub">{t('auto.otherwise')}</h3>
  <NodeList block="action" list={node.else} path={`${path}/else`} depth={depth + 1} />
{/if}
