<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { getDevice, getZigbee } from '../api/client';
  import type { Connection } from '../api/ws';
  import type { Hub } from '../hub.svelte';
  import { errorText, t, type Key } from '../i18n';
  import { zigbeeBanner } from '../home/text';
  import { href } from '../router';
  import { AddModel, clock, type FoundStatus } from './model.svelte';
  import NameDevice from './NameDevice.svelte';

  let { conn, hub }: { conn: Connection; hub: Hub } = $props();

  /** Devices named in this visit. */
  let saved = $state<string[]>([]);

  function done(id: string, next: 'another' | 'done') {
    saved = [...saved, id];
    if (next === 'done') {
      void model.stop().then(() => (location.hash = href({ name: 'home' })));
    } else if (model.phase !== 'listening' && model.phase !== 'starting') {
      void model.start();
    }
  }

  let error = $state<string | null>(null);
  let zigbee = $state<{ status: string; reason?: string | null } | null>(null);
  let now = $state(Date.now());

  const model = new AddModel({
    permitJoin: (seconds) => conn.request({ type: 'permit_join', seconds }),
    deviceName: async (id) => (await getDevice(id)).name,
    onError: (code) => (error = errorText(code)),
    now: () => Date.now(),
  });
  const banner = $derived(zigbee ? zigbeeBanner(zigbee.status, zigbee.reason) : null);
  const remaining = $derived(model.remaining(now));
  const found = $derived([...model.found.values()]);
  /** The device whose Name & room step is open. */
  const naming = $derived(
    found.find(
      (d) => (d.status === 'ready' || d.status === 'unsupported') && !saved.includes(d.id),
    ),
  );

  const STATUS: Record<FoundStatus, Key> = {
    setting_up: 'add.setting_up',
    ready: 'add.ready',
    unsupported: 'add.unsupported',
    failed: 'add.failed',
  };

  let ticker: ReturnType<typeof setInterval> | undefined;
  let stopSub: (() => void) | undefined;
  onMount(() => {
    ticker = setInterval(() => (now = Date.now()), 1000);
    stopSub = conn.subscribe(
      { type: 'subscribe_events', topics: ['zigbee'] },
      () => {
        getZigbee().then(
          (z) => (zigbee = { status: z.adapter_status, reason: z.reason }),
          () => undefined,
        );
        if (model.phase === 'idle') void model.start();
      },
      (ev) => {
        if (ev.type === 'adapter_status') {
          zigbee = { status: ev.status as string, reason: ev.reason as string | undefined };
        }
        model.event(ev);
      },
    );
  });
  onDestroy(() => {
    clearInterval(ticker);
    stopSub?.();
  });

  function again() {
    error = null;
    void model.start();
  }
</script>

<header class="top">
  <a class="back" href={href({ name: 'home' })} aria-label={t('add.back')}>‹</a>
  <h1>{t('add.title')}</h1>
</header>
<div class="content">
  {#if banner}
    <div class="banner err" role="status">{banner}</div>
  {/if}
  {#if error}
    <div class="banner err" role="alert">{error}</div>
  {/if}

  {#if model.phase === 'listening' || model.phase === 'starting'}
    <div class="center">
      <div class="big" role="timer" aria-label={t('add.time_left')}>{clock(remaining)}</div>
      <p class="muted">{t('add.listening')}</p>
    </div>
  {/if}

  {#if naming}
    {#key naming.id}
      <NameDevice
        {hub}
        id={naming.id}
        unsupported={naming.status === 'unsupported'}
        ondone={(next: 'another' | 'done') => {
          done(naming.id, next);
        }}
      />
    {/key}
  {/if}

  {#if found.length > 0}
    <h2>{t('add.found')}</h2>
    <ul class="list">
      {#each found as d (d.id)}
        <li>
          <span class="grow">
            <b>{d.name ?? t('add.new_device')}</b><br />
            <span class="muted">{t(STATUS[d.status])}</span>
          </span>
        </li>
      {/each}
    </ul>
  {/if}

  {#if model.phase === 'listening' || model.phase === 'starting'}
    {#if found.length === 0}
      <div class="card">
        <b>{t('add.howto_title')}</b>
        <ul>
          <li>{t('add.howto_bulb')}</li>
          <li>{t('add.howto_sensor')}</li>
          <li>{t('add.howto_switch')}</li>
          <li>{t('add.howto_yeelight')}</li>
          <li>{t('add.howto_sensibo')}</li>
        </ul>
        <span class="muted">{t('add.howto_near')}</span>
      </div>
    {/if}
    <button
      type="button"
      class="btn block"
      onclick={() => {
        void model.stop().then(() => (location.hash = href({ name: 'home' })));
      }}
    >
      {t('add.stop')}
    </button>
  {:else if model.nothingFound}
    <div class="center">
      <div class="big" aria-hidden="true">🤔</div>
      <h2>{t('add.nothing_title')}</h2>
    </div>
    <ul>
      <li>{t('add.nothing_mode')}</li>
      <li>{t('add.nothing_closer')}</li>
      <li>{t('add.nothing_reset')}</li>
    </ul>
    <button type="button" class="btn primary block" onclick={again}>{t('add.try_again')}</button>
  {:else if model.phase === 'closed'}
    <button type="button" class="btn primary block" onclick={again}>{t('add.another')}</button>
    <a class="btn block" href={href({ name: 'home' })}>{t('add.done')}</a>
  {:else}
    <button type="button" class="btn primary block" onclick={again}>{t('add.try_again')}</button>
  {/if}
</div>

<style>
  .top {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    padding: 1rem 1rem 0.5rem;
  }
  h1 {
    font-size: 1.5rem;
    margin: 0;
  }
  h2 {
    font-size: 1.1rem;
  }
  .back {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 44px;
    min-height: 44px;
    font-size: 1.8rem;
    color: var(--fg);
    text-decoration: none;
  }
  .content {
    padding: 0 1rem 2rem;
  }
  .center {
    text-align: center;
  }
  .big {
    font-size: 3rem;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }
  .muted {
    color: var(--muted);
  }
  .banner {
    margin: 0 0 0.75rem;
    padding: 0.6rem 0.8rem;
    border-radius: 8px;
    background: var(--banner-err);
  }
  .card {
    padding: 0.9rem;
    border-radius: 12px;
    background: var(--tile);
    margin-bottom: 1rem;
  }
  .list {
    list-style: none;
    padding: 0;
  }
  .list li {
    padding: 0.75rem;
    border-radius: 12px;
    background: var(--tile);
    margin-bottom: 0.5rem;
  }
  .btn {
    display: block;
    box-sizing: border-box;
    width: 100%;
    min-height: 44px;
    margin-top: 0.75rem;
    padding: 0.7rem 1rem;
    border: 1px solid var(--muted);
    border-radius: 10px;
    background: var(--tile);
    color: var(--fg);
    font: inherit;
    text-align: center;
    text-decoration: none;
    cursor: pointer;
  }
  .btn.primary {
    background: var(--focus);
    border-color: var(--focus);
    color: var(--bg);
  }
</style>
