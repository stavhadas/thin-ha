import { describe, expect, it } from 'vitest';
import { AddModel, PAIR_SECONDS, clock, type Deps } from './model.svelte';

function setup(over: Partial<Deps> = {}) {
  const calls: number[] = [];
  const errors: string[] = [];
  let now = 1_000_000;
  const model = new AddModel({
    permitJoin: (s) => {
      calls.push(s);
      return Promise.resolve({ until: s ? new Date(now + s * 1000).toISOString() : null });
    },
    deviceName: (id) => Promise.resolve(`Switch ${id}`),
    onError: (c) => errors.push(c),
    now: () => now,
    ...over,
  });
  return { model, calls, errors, setNow: (n: number) => (now = n), now: () => now };
}

const flush = () => new Promise((r) => setTimeout(r, 0));

describe('AddModel', () => {
  it('opens permit-join and counts down', async () => {
    const { model, calls, now } = setup();
    expect(model.remaining(now())).toBe(0);
    const started = model.start();
    void model.start(); // ignored while starting
    await started;
    expect(calls).toEqual([PAIR_SECONDS]);
    expect(model.phase).toBe('listening');
    expect(model.remaining(now())).toBe(120);
    expect(model.remaining(now() + 60_500)).toBe(60);
    expect(model.remaining(now() + 200_000)).toBe(0);
    model.event({ type: 'permit_join', open: true, until: new Date(now() + 30_000).toISOString() });
    expect(model.remaining(now())).toBe(30);
  });

  it('shows joined devices through setup', async () => {
    const { model } = setup();
    await model.start();
    model.event({ type: 'device_joined', device_id: 'a' });
    expect(model.found.get('a')).toEqual({ id: 'a', status: 'setting_up', name: undefined });
    model.event({ type: 'device_interviewed', device_id: 'a', result: 'started' });
    model.event({
      type: 'device_interviewed',
      device_id: 'a',
      result: 'successful',
      supported: true,
    });
    await flush();
    expect(model.found.get('a')).toEqual({ id: 'a', status: 'ready', name: 'Switch a' });
    model.event({
      type: 'device_interviewed',
      device_id: 'b',
      result: 'successful',
      supported: false,
    });
    model.event({ type: 'device_interviewed', device_id: 'c', result: 'failed' });
    model.event({ type: 'adapter_status', status: 'ready' });
    await flush();
    expect(model.found.get('b')?.status).toBe('unsupported');
    expect(model.found.get('c')?.status).toBe('failed');

    model.event({ type: 'permit_join', open: false, until: null });
    expect(model.phase).toBe('closed');
    expect(model.nothingFound).toBe(false);
  });

  it('says nothing was found when listening ends empty, and can try again', async () => {
    const { model, calls } = setup();
    await model.start();
    model.event({ type: 'permit_join', open: false });
    expect(model.nothingFound).toBe(true);
    model.event({ type: 'permit_join', open: false }); // already closed
    await model.start();
    expect(calls).toEqual([120, 120]);
    expect(model.phase).toBe('listening');
  });

  it('stops on request', async () => {
    const { model, calls } = setup();
    await model.stop(); // not listening: nothing to do
    await model.start();
    await model.stop();
    expect(calls).toEqual([120, 0]);
    expect(model.phase).toBe('closed');
  });

  it('reports errors and survives a missing name or until', async () => {
    const failing = setup({
      permitJoin: () => Promise.reject(Object.assign(new Error(), { code: 'adapter_unavailable' })),
    });
    await failing.model.start();
    expect(failing.model.phase).toBe('idle');
    expect(failing.errors).toEqual(['adapter_unavailable']);
    const odd = setup({ permitJoin: () => Promise.reject(new Error()) });
    await odd.model.start();
    expect(odd.errors).toEqual(['internal']);

    const { model, now } = setup({
      permitJoin: () => Promise.resolve({}),
      deviceName: () => Promise.reject(new Error('404')),
    });
    await model.start();
    expect(model.remaining(now())).toBe(120);
    model.event({ type: 'device_interviewed', device_id: 'x', result: 'successful' });
    await flush();
    expect(model.found.get('x')).toEqual({ id: 'x', status: 'ready', name: undefined });
  });

  it('formats the countdown', () => {
    expect(clock(120)).toBe('2:00');
    expect(clock(67)).toBe('1:07');
    expect(clock(0)).toBe('0:00');
  });
});
