// Typed calls to the core. Shapes come only from the generated schema (FE-4).
import type { components } from './schema';

type Schema = components['schemas'];
export type Health = Schema['Health'];
export type Area = Schema['Area'];
export type ZigbeeStatus = Schema['ZigbeeStatus'];
export type Device = Schema['Device'];
export type ApiEntity = Schema['Entity'];
export type Settings = Schema['Settings'];
export type HistoryPage = Schema['HistoryPage'];
export type LogbookPage = Schema['LogbookPage'];
export type LogbookItem = LogbookPage['items'][number];
export type Link = Schema['LinkRecord'];
export type LinkDoc = Link['document'];

/** A non-2xx answer. code is the problem's code (contracts.md §2.5), or ''. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code = '',
  ) {
    super(`HTTP ${String(status)}${code ? ` ${code}` : ''}`);
    this.name = 'ApiError';
  }
}

interface Req {
  method?: string;
  body?: unknown;
  ifMatch?: string;
}

/** A JSON answer and its ETag. */
export interface Tagged<T> {
  value: T;
  etag: string;
}

async function call<T>(path: string, fetchFn: typeof fetch, req: Req = {}): Promise<Tagged<T>> {
  const headers: Record<string, string> = { Accept: 'application/json' };
  if (req.body !== undefined) headers['Content-Type'] = 'application/json';
  if (req.ifMatch) headers['If-Match'] = req.ifMatch;
  const res = await fetchFn(path, {
    method: req.method ?? 'GET',
    headers,
    body: req.body === undefined ? undefined : JSON.stringify(req.body),
  });
  if (!res.ok) {
    let code = '';
    try {
      code = ((await res.json()) as { code?: string }).code ?? '';
    } catch {
      // not a problem document
    }
    throw new ApiError(res.status, code);
  }
  const etag = res.headers.get('ETag') ?? '';
  if (res.status === 204) return { value: undefined as T, etag };
  return { value: (await res.json()) as T, etag };
}

async function getJSON<T>(path: string, fetchFn: typeof fetch): Promise<T> {
  return (await call<T>(path, fetchFn)).value;
}

const enc = encodeURIComponent;

/** GET /health. */
export function getHealth(fetchFn: typeof fetch = fetch): Promise<Health> {
  return getJSON('/health', fetchFn);
}

/** listAreas. */
export async function listAreas(fetchFn: typeof fetch = fetch): Promise<Area[]> {
  return (await getJSON<{ areas: Area[] }>('/api/v1/areas', fetchFn)).areas;
}

/** createArea. */
export async function createArea(name: string, fetchFn: typeof fetch = fetch): Promise<Area> {
  return (await call<Area>('/api/v1/areas', fetchFn, { method: 'POST', body: { name } })).value;
}

/** updateArea (rename). */
export async function renameArea(
  id: string,
  name: string,
  fetchFn: typeof fetch = fetch,
): Promise<Area> {
  return (
    await call<Area>(`/api/v1/areas/${enc(id)}`, fetchFn, { method: 'PATCH', body: { name } })
  ).value;
}

/** deleteArea. */
export async function deleteArea(id: string, fetchFn: typeof fetch = fetch): Promise<void> {
  await call(`/api/v1/areas/${enc(id)}`, fetchFn, { method: 'DELETE' });
}

/** setAreaOrder. */
export async function setAreaOrder(ids: string[], fetchFn: typeof fetch = fetch): Promise<void> {
  await call('/api/v1/areas/order', fetchFn, { method: 'PUT', body: { area_ids: ids } });
}

/** getZigbee. */
export function getZigbee(fetchFn: typeof fetch = fetch): Promise<ZigbeeStatus> {
  return getJSON('/api/v1/zigbee', fetchFn);
}

/** listDevices. */
export async function listDevices(fetchFn: typeof fetch = fetch): Promise<Device[]> {
  return (await getJSON<{ devices: Device[] }>('/api/v1/devices', fetchFn)).devices;
}

/** getDevice. */
export function getDevice(id: string, fetchFn: typeof fetch = fetch): Promise<Device> {
  return getJSON(`/api/v1/devices/${enc(id)}`, fetchFn);
}

/** updateDevice: rename or move to an area (null: unassigned). */
export async function updateDevice(
  id: string,
  patch: { name?: string; area_id?: string | null },
  fetchFn: typeof fetch = fetch,
): Promise<Device> {
  return (
    await call<Device>(`/api/v1/devices/${enc(id)}`, fetchFn, { method: 'PATCH', body: patch })
  ).value;
}

/** removeDevice. */
export async function removeDevice(
  id: string,
  force = false,
  fetchFn: typeof fetch = fetch,
): Promise<void> {
  await call(`/api/v1/devices/${enc(id)}${force ? '?force=true' : ''}`, fetchFn, {
    method: 'DELETE',
  });
}

/** listEntities (hidden ones included). */
export async function listEntities(
  deviceId: string,
  fetchFn: typeof fetch = fetch,
): Promise<ApiEntity[]> {
  return (
    await getJSON<{ entities: ApiEntity[] }>(
      `/api/v1/entities?device_id=${enc(deviceId)}&include_hidden=true`,
      fetchFn,
    )
  ).entities;
}

export interface EntityPatch {
  name?: string;
  area_id?: string | null;
  icon?: string | null;
  hidden?: boolean;
  favorite?: boolean;
}

/** updateEntity. */
export async function updateEntity(
  id: string,
  patch: EntityPatch,
  fetchFn: typeof fetch = fetch,
): Promise<ApiEntity> {
  return (
    await call<ApiEntity>(`/api/v1/entities/${enc(id)}`, fetchFn, { method: 'PATCH', body: patch })
  ).value;
}

/** getSettings, with its ETag. */
export function getSettings(fetchFn: typeof fetch = fetch): Promise<Tagged<Settings>> {
  return call('/api/v1/settings', fetchFn);
}

/** updateSettings: a JSON merge patch; ifMatch is the ETag the patch is based on. */
export function updateSettings(
  patch: Record<string, unknown>,
  ifMatch: string,
  fetchFn: typeof fetch = fetch,
): Promise<Tagged<Settings>> {
  return call('/api/v1/settings', fetchFn, { method: 'PATCH', body: patch, ifMatch });
}

/** getHistory of entities from a time on. */
export async function getHistory(
  entityIds: string[],
  from: Date,
  fetchFn: typeof fetch = fetch,
): Promise<HistoryPage['entities']> {
  const out = new Map<string, HistoryPage['entities'][number]>();
  let cursor: string | null = null;
  for (let page = 0; page < 20; page++) {
    const q = new URLSearchParams({
      entity_ids: entityIds.join(','),
      from: from.toISOString(),
      limit: '1000',
    });
    if (cursor) q.set('cursor', cursor);
    const res: HistoryPage = await getJSON(`/api/v1/history?${q.toString()}`, fetchFn);
    for (const e of res.entities) {
      const prev = out.get(e.entity_id);
      out.set(e.entity_id, prev ? { ...prev, points: [...prev.points, ...e.points] } : e);
    }
    cursor = res.next_cursor;
    if (!cursor) break;
  }
  return [...out.values()];
}

export interface LogbookFilter {
  entity_id?: string;
  device_id?: string;
  area_id?: string;
  from?: Date;
  limit?: number;
  cursor?: string;
}

/** getLogbook, newest first. */
export function getLogbook(
  f: LogbookFilter = {},
  fetchFn: typeof fetch = fetch,
): Promise<LogbookPage> {
  const q = new URLSearchParams();
  if (f.entity_id) q.set('entity_id', f.entity_id);
  if (f.device_id) q.set('device_id', f.device_id);
  if (f.area_id) q.set('area_id', f.area_id);
  if (f.from) q.set('from', f.from.toISOString());
  if (f.limit) q.set('limit', String(f.limit));
  if (f.cursor) q.set('cursor', f.cursor);
  const qs = q.toString();
  return getJSON(`/api/v1/logbook${qs ? `?${qs}` : ''}`, fetchFn);
}

/** listLinks. */
export async function listLinks(fetchFn: typeof fetch = fetch): Promise<Link[]> {
  return (await getJSON<{ links: Link[] }>('/api/v1/links', fetchFn)).links;
}

/** createLink. */
export async function createLink(doc: LinkDoc, fetchFn: typeof fetch = fetch): Promise<Link> {
  return (await call<Link>('/api/v1/links', fetchFn, { method: 'POST', body: doc })).value;
}

/** replaceLink: saves doc over link id (this also resumes a paused link). */
export async function replaceLink(
  id: string,
  doc: LinkDoc,
  fetchFn: typeof fetch = fetch,
): Promise<Link> {
  return (await call<Link>(`/api/v1/links/${enc(id)}`, fetchFn, { method: 'PUT', body: doc }))
    .value;
}

/** deleteLink. */
export async function deleteLink(id: string, fetchFn: typeof fetch = fetch): Promise<void> {
  await call(`/api/v1/links/${enc(id)}`, fetchFn, { method: 'DELETE' });
}

/** The error code of a failed call, for errorText. */
export function codeOf(err: unknown): string {
  if (err instanceof ApiError) return err.code || (err.status === 412 ? 'conflict' : 'internal');
  return (err as { code?: string } | null)?.code ?? 'internal';
}
