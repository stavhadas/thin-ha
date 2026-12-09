// Typed calls to the core. Shapes come only from the generated schema (FE-4).
import type { components } from './schema';

type Schema = components['schemas'];
export type Health = Schema['Health'];
export type Area = Schema['Area'];
export type ZigbeeStatus = Schema['ZigbeeStatus'];

export class ApiError extends Error {
  constructor(readonly status: number) {
    super(`HTTP ${String(status)}`);
    this.name = 'ApiError';
  }
}

async function getJSON<T>(path: string, fetchFn: typeof fetch): Promise<T> {
  const res = await fetchFn(path, { headers: { Accept: 'application/json' } });
  if (!res.ok) throw new ApiError(res.status);
  return (await res.json()) as T;
}

/** GET /health. */
export function getHealth(fetchFn: typeof fetch = fetch): Promise<Health> {
  return getJSON('/health', fetchFn);
}

/** listAreas. */
export async function listAreas(fetchFn: typeof fetch = fetch): Promise<Area[]> {
  return (await getJSON<{ areas: Area[] }>('/api/v1/areas', fetchFn)).areas;
}

/** getZigbee. */
export function getZigbee(fetchFn: typeof fetch = fetch): Promise<ZigbeeStatus> {
  return getJSON('/api/v1/zigbee', fetchFn);
}

export type Device = Schema['Device'];

/** getDevice. */
export function getDevice(id: string, fetchFn: typeof fetch = fetch): Promise<Device> {
  return getJSON(`/api/v1/devices/${encodeURIComponent(id)}`, fetchFn);
}
