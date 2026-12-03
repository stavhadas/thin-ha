import { describe, expect, it } from 'vitest';
import { ApiError, getHealth } from './client';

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
