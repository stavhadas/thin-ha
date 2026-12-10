<script lang="ts">
  // The history graph (FR-51). uPlot is loaded on first use as its own chunk,
  // so it doesn't count against the initial bundle (FE-7).
  import { onDestroy } from 'svelte';
  import { getHistory } from '../api/client';
  import { t } from '../i18n';
  import { columns, isBinary, RANGES, type Range } from './history';

  let { entityId, unit }: { entityId: string; unit?: string } = $props();

  let range: Range = $state('24h');
  let status = $state<'loading' | 'empty' | 'error' | 'ok'>('loading');
  let box: HTMLDivElement | undefined = $state();
  let plot: { destroy(): void; setSize(s: { width: number; height: number }): void } | null = null;
  let seq = 0;

  const LABELS: Record<Range, 'history.range_6h' | 'history.range_24h' | 'history.range_7d'> = {
    '6h': 'history.range_6h',
    '24h': 'history.range_24h',
    '7d': 'history.range_7d',
  };

  async function load(r: Range, id: string) {
    const mine = ++seq;
    status = 'loading';
    const now = new Date();
    const from = new Date(now.getTime() - RANGES[r] * 3600_000);
    try {
      const [res, mod] = await Promise.all([
        getHistory([id], from),
        import('uplot'),
        import('uplot/dist/uPlot.min.css'),
      ]);
      if (mine !== seq || !box) return;
      const points = res.find((e) => e.entity_id === id)?.points ?? [];
      const [xs, ys] = columns(points, from, now);
      plot?.destroy();
      plot = null;
      if (xs.length === 0) {
        status = 'empty';
        return;
      }
      status = 'ok';
      const css = getComputedStyle(box);
      const fg = css.getPropertyValue('--muted').trim() || '#888';
      const line = css.getPropertyValue('--focus').trim() || '#2563eb';
      const binary = isBinary(points);
      const uPlot = mod.default;
      plot = new uPlot(
        {
          width: box.clientWidth || 320,
          height: 180,
          legend: { show: false },
          cursor: { y: false },
          scales: binary ? { y: { range: [-0.1, 1.1] } } : {},
          axes: [
            { stroke: fg, grid: { show: false } },
            {
              stroke: fg,
              size: 50,
              ...(binary
                ? {
                    splits: () => [0, 1],
                    values: (_: unknown, s: number[]) =>
                      s.map((v) => (v === 1 ? t('state.on') : t('state.off'))),
                  }
                : {
                    values: (_: unknown, s: number[]) =>
                      s.map((v) => `${String(v)}${unit ? ` ${unit}` : ''}`),
                  }),
            },
          ],
          series: [
            {},
            {
              stroke: line,
              width: 2,
              fill: binary ? `${line}33` : undefined,
              paths: binary ? uPlot.paths.stepped?.({ align: 1 }) : undefined,
              spanGaps: false,
            },
          ],
        },
        [xs, ys],
        box,
      );
    } catch {
      if (mine === seq) status = 'error';
    }
  }

  $effect(() => {
    void load(range, entityId);
  });

  const onResize = () => {
    if (plot && box) plot.setSize({ width: box.clientWidth, height: 180 });
  };
  addEventListener('resize', onResize);
  onDestroy(() => {
    removeEventListener('resize', onResize);
    seq++;
    plot?.destroy();
  });
</script>

<div class="ranges" role="group" aria-label={t('history.range')}>
  {#each Object.keys(RANGES) as Range[] as r (r)}
    <button
      type="button"
      class="chip"
      aria-pressed={range === r}
      onclick={() => {
        range = r;
      }}
    >
      {t(LABELS[r])}
    </button>
  {/each}
</div>
<div class="chart" bind:this={box} role="img" aria-label={t('history.graph')}></div>
{#if status === 'loading'}
  <p class="muted">{t('history.loading')}</p>
{:else if status === 'empty'}
  <p class="muted">{t('history.empty')}</p>
{:else if status === 'error'}
  <p class="muted">{t('history.error')}</p>
{/if}

<style>
  .ranges {
    display: flex;
    gap: 0.4rem;
    margin-bottom: 0.5rem;
  }
  .chip {
    min-height: 36px;
    padding: 0 0.8rem;
    border: 1px solid var(--muted);
    border-radius: 999px;
    background: transparent;
    color: var(--fg);
    font: inherit;
    cursor: pointer;
  }
  .chip[aria-pressed='true'] {
    background: var(--focus);
    border-color: var(--focus);
    color: var(--bg);
  }
  .chart {
    width: 100%;
    min-height: 0;
  }
  .muted {
    color: var(--muted);
  }
</style>
