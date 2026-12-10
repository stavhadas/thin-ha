import { describe, expect, it } from 'vitest';
import {
  ApiError,
  codeOf,
  createArea,
  deleteArea,
  getDevice,
  getHealth,
  getHistory,
  getLogbook,
  getSettings,
  getZigbee,
  listAreas,
  listDevices,
  listEntities,
  removeDevice,
  renameArea,
  setAreaOrder,
  updateDevice,
  updateEntity,
  updateSettings,
} from './client';

function fakeFetch(status: number, body: unknown): typeof fetch {
  return (input) => {
    expect(input).toBe('/health');
    return Promise.resolve(new Response(JSON.stringify(body), { status }));
  };
}

describe('getHealth', () => {
  it('returns the parsed body', async () => {
    const h = await getHealth(
      fakeFetch(200, { status: 'ok', version: '0.0.0-dev+abc', uptime_s: 3 }),
    );
    expect(h).toEqual({ status: 'ok', version: '0.0.0-dev+abc', uptime_s: 3 });
  });

  it('throws ApiError on a non-2xx status', async () => {
    await expect(getHealth(fakeFetch(503, {}))).rejects.toEqual(new ApiError(503));
  });
});

interface Call {
  url: string;
  method: string;
  body?: unknown;
  ifMatch?: string;
}

function recorder(responses: Response[]) {
  const calls: Call[] = [];
  const fn: typeof fetch = (input, init) => {
    const headers = (init?.headers ?? {}) as Record<string, string>;
    calls.push({
      url: input as string,
      method: init?.method ?? 'GET',
      body: typeof init?.body === 'string' ? JSON.parse(init.body) : undefined,
      ifMatch: headers['If-Match'],
    });
    return Promise.resolve(responses.shift() ?? new Response(null, { status: 204 }));
  };
  return { calls, fn };
}

const json = (body: unknown, status = 200, headers: Record<string, string> = {}) =>
  new Response(JSON.stringify(body), { status, headers });

describe('client', () => {
  it('sends edits as JSON', async () => {
    const r = recorder([
      json({ id: 'a', name: 'A', order: 0 }),
      json({ id: 'a', name: 'B', order: 0 }),
    ]);
    expect((await createArea('A', r.fn)).id).toBe('a');
    await renameArea('a', 'B', r.fn);
    await deleteArea('a', r.fn);
    await setAreaOrder(['a', 'b'], r.fn);
    await removeDevice('0x1', true, r.fn);
    await removeDevice('0x1', false, r.fn);
    expect(r.calls).toEqual([
      { url: '/api/v1/areas', method: 'POST', body: { name: 'A' } },
      { url: '/api/v1/areas/a', method: 'PATCH', body: { name: 'B' } },
      { url: '/api/v1/areas/a', method: 'DELETE' },
      { url: '/api/v1/areas/order', method: 'PUT', body: { area_ids: ['a', 'b'] } },
      { url: '/api/v1/devices/0x1?force=true', method: 'DELETE' },
      { url: '/api/v1/devices/0x1', method: 'DELETE' },
    ]);
  });

  it('lists and patches devices and entities', async () => {
    const r = recorder([
      json({ devices: [{ id: '0x1' }] }),
      json({ id: '0x1' }),
      json({ entities: [{ id: 'switch.x' }] }),
      json({ id: 'switch.x' }),
      json({ areas: [] }),
    ]);
    expect(await listDevices(r.fn)).toEqual([{ id: '0x1' }]);
    await updateDevice('0x1', { area_id: null }, r.fn);
    expect(await listEntities('0x1', r.fn)).toEqual([{ id: 'switch.x' }]);
    await updateEntity('switch.x', { favorite: true }, r.fn);
    expect(await listAreas(r.fn)).toEqual([]);
    expect(r.calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      'GET /api/v1/devices',
      'PATCH /api/v1/devices/0x1',
      'GET /api/v1/entities?device_id=0x1&include_hidden=true',
      'PATCH /api/v1/entities/switch.x',
      'GET /api/v1/areas',
    ]);
  });

  it('sends settings patches with If-Match and returns the ETag', async () => {
    const r = recorder([
      json({ x: 1 }, 200, { ETag: '"1"' }),
      json({ x: 2 }, 200, { ETag: '"2"' }),
    ]);
    expect(await getSettings(r.fn)).toEqual({ value: { x: 1 }, etag: '"1"' });
    expect(await updateSettings({ x: 2 }, '"1"', r.fn)).toEqual({ value: { x: 2 }, etag: '"2"' });
    expect(r.calls[1]).toEqual({
      url: '/api/v1/settings',
      method: 'PATCH',
      body: { x: 2 },
      ifMatch: '"1"',
    });
  });

  it('pages through history and filters the logbook', async () => {
    const p = (t: string) => ({ t, state: 1 });
    const r = recorder([
      json({ entities: [{ entity_id: 'a', points: [p('1')] }], next_cursor: 'c1' }),
      json({
        entities: [
          { entity_id: 'a', points: [p('2')] },
          { entity_id: 'b', points: [] },
        ],
        next_cursor: null,
      }),
      json({ items: [], next_cursor: null }),
      json({ items: [], next_cursor: null }),
    ]);
    const from = new Date('2026-12-10T00:00:00.000Z');
    expect(await getHistory(['a', 'b'], from, r.fn)).toEqual([
      { entity_id: 'a', points: [p('1'), p('2')] },
      { entity_id: 'b', points: [] },
    ]);
    expect(r.calls[0]?.url).toBe(
      '/api/v1/history?entity_ids=a%2Cb&from=2026-12-10T00%3A00%3A00.000Z&limit=1000',
    );
    expect(r.calls[1]?.url).toContain('&cursor=c1');
    await getLogbook(
      { area_id: 'k', device_id: 'd', entity_id: 'e', from, limit: 5, cursor: 'z' },
      r.fn,
    );
    await getLogbook({}, r.fn);
    expect(r.calls[2]?.url).toBe(
      '/api/v1/logbook?entity_id=e&device_id=d&area_id=k&from=2026-12-10T00%3A00%3A00.000Z&limit=5&cursor=z',
    );
    expect(r.calls[3]?.url).toBe('/api/v1/logbook');
  });

  it('reads problem codes', async () => {
    const r = recorder([
      json({ code: 'device_not_responding' }, 409),
      new Response('oops', { status: 500 }),
    ]);
    await expect(removeDevice('0x1', false, r.fn)).rejects.toEqual(
      new ApiError(409, 'device_not_responding'),
    );
    await expect(getZigbee(r.fn)).rejects.toEqual(new ApiError(500));
    expect(codeOf(new ApiError(409, 'x'))).toBe('x');
    expect(codeOf(new ApiError(412))).toBe('conflict');
    expect(codeOf(new ApiError(500))).toBe('internal');
    expect(codeOf({ code: 'rate_limited' })).toBe('rate_limited');
    expect(codeOf(null)).toBe('internal');
  });

  it('gets one device', async () => {
    const r = recorder([json({ id: '0x a' })]);
    await getDevice('0x a', r.fn);
    expect(r.calls[0]?.url).toBe('/api/v1/devices/0x%20a');
  });
});
