// Typed calls to the core. Shapes come only from the generated schema (FE-4).
import type { components } from './schema';

type Schema = components['schemas'];
export type Health = Schema['Health'];
export type Area = Schema['Area'];
export type ZigbeeStatus = Schema['ZigbeeStatus'];
export type AdapterInfo = Schema['AdapterList']['adapters'][number];
export type Device = Schema['Device'];
export type ApiEntity = Schema['Entity'];
export type Settings = Schema['Settings'];
export type Remote = Schema['Remote'];
export type RemoteMode = Schema['RemoteMode'];
export type HistoryPage = Schema['HistoryPage'];
export type LogbookPage = Schema['LogbookPage'];
export type LogbookItem = LogbookPage['items'][number];
export type Link = Schema['LinkRecord'];
export type LinkDoc = Link['document'];

/**
 * One trigger, condition or action (rule-format §3–§5) in a shape forms can
 * bind to: the generated unions widen to unknown, so the fields are listed
 * here from their schema parts and `type` tells which apply.
 */
export interface RuleNode {
  type: string;
  entity?: string;
  attribute?: string;
  from?: Schema['state_match'];
  to?: Schema['state_match'];
  is?: Schema['state_match'];
  for?: string;
  event_type?: Schema['state_match'];
  at?: string;
  weekdays?: Schema['weekday'][];
  event?: 'sunrise' | 'sunset';
  offset?: string;
  above?: number;
  below?: number;
  after?: string;
  before?: string;
  after_offset?: string;
  before_offset?: string;
  conditions?: RuleNode[];
  command?: string;
  params?: Record<string, unknown>;
  continue_on_error?: boolean;
  scene?: string;
  duration?: string;
  until?: RuleNode;
  timeout?: string;
  on_timeout?: 'continue' | 'stop';
  title?: string;
  message?: string;
  then?: RuleNode[];
  else?: RuleNode[];
}
export type AutomationDoc = Omit<
  Schema['automation.v1'],
  '$defs' | 'triggers' | 'conditions' | 'actions'
> & { triggers: RuleNode[]; conditions?: RuleNode[]; actions: RuleNode[] };
export type Automation = Omit<Schema['AutomationRecord'], 'document'> & { document: AutomationDoc };
export type ValidationResult = Omit<Schema['ValidationResult'], 'normalized'>;
export type Trace = Omit<Schema['Trace'], 'trigger'> & { trigger: Record<string, unknown> };
export type SceneTarget = Omit<Schema['target'], 'params'> & { params?: Record<string, unknown> };
export type SceneDoc = Omit<Schema['scene.v1'], '$defs' | 'targets'> & { targets: SceneTarget[] };
export type Scene = Omit<Schema['SceneRecord'], 'document'> & { document: SceneDoc };
export type HelperDoc = Schema['$defs-toggle'] | Schema['$defs-timer'];
export type Helper = Omit<Schema['HelperRecord'], 'document'> & { document: HelperDoc };
export type HelperPatch = Schema['HelperPatch'];
export type User = Schema['User'];
export type Role = User['role'];
export type Session = Schema['Session'];
export type Token = Schema['Token'];
export type TokenCreated = Schema['TokenCreated'];
export type TlsInfo = Schema['TlsInfo'];
export type Onboarding = Schema['Onboarding'];
export type Notification = Schema['Notification'];
export type NotificationPage = Schema['NotificationPage'];

/** A non-2xx answer. code is the problem's code (contracts.md §2.5), or ''. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code = '',
    /** Seconds to wait before trying again (rate_limited). */
    readonly retryAfter = 0,
    /** The first field the hub refused, as a JSON pointer, and why. */
    readonly field = '',
    readonly reason = '',
  ) {
    super(`HTTP ${String(status)}${code ? ` ${code}` : ''}`);
    this.name = 'ApiError';
  }
}

interface Req {
  method?: string;
  form?: FormData;
  body?: unknown;
  ifMatch?: string;
}

/** A JSON answer and its ETag. */
export interface Tagged<T> {
  value: T;
  etag: string;
}

let unauthenticated: () => void = () => undefined;

/** Sets what happens when the hub says that nobody is logged in (any more). */
export function onUnauthenticated(fn: () => void): void {
  unauthenticated = fn;
}

async function call<T>(path: string, fetchFn: typeof fetch, req: Req = {}): Promise<Tagged<T>> {
  const headers: Record<string, string> = { Accept: 'application/json' };
  if (req.body !== undefined) headers['Content-Type'] = 'application/json';
  if (req.ifMatch) headers['If-Match'] = req.ifMatch;
  const res = await fetchFn(path, {
    method: req.method ?? 'GET',
    headers,
    body: req.form ?? (req.body === undefined ? undefined : JSON.stringify(req.body)),
  });
  if (!res.ok) {
    let problem: { code?: string; errors?: { path?: string; code?: string }[] } = {};
    try {
      problem = (await res.json()) as typeof problem;
    } catch {
      // not a problem document
    }
    // a refused login is an answer, not the end of a session
    if (res.status === 401 && path !== LOGIN) unauthenticated();
    const [first] = problem.errors ?? [];
    throw new ApiError(
      res.status,
      problem.code,
      Number(res.headers.get('Retry-After') ?? 0) || 0,
      first?.path,
      first?.code,
    );
  }
  const etag = res.headers.get('ETag') ?? '';
  if (res.status === 204) return { value: undefined as T, etag };
  return { value: (await res.json()) as T, etag };
}

async function getJSON<T>(path: string, fetchFn: typeof fetch): Promise<T> {
  return (await call<T>(path, fetchFn)).value;
}

const enc = encodeURIComponent;
const LOGIN = '/api/v1/auth/login';

/** login: sets the session cookie. Wrong credentials reject with 401, too many tries with 429. */
export async function login(
  username: string,
  password: string,
  fetchFn: typeof fetch = fetch,
): Promise<User> {
  const body = { username, password };
  return (await call<{ user: User }>(LOGIN, fetchFn, { method: 'POST', body })).value.user;
}

/** logout. */
export async function logout(fetchFn: typeof fetch = fetch): Promise<void> {
  await call('/api/v1/auth/logout', fetchFn, { method: 'POST' });
}

/** getMe: the logged-in user. */
export async function getMe(fetchFn: typeof fetch = fetch): Promise<User> {
  return (await getJSON<{ user: User }>('/api/v1/auth/me', fetchFn)).user;
}

/** listSessions: the caller's own. */
export async function listSessions(fetchFn: typeof fetch = fetch): Promise<Session[]> {
  return (await getJSON<{ sessions: Session[] }>('/api/v1/auth/sessions', fetchFn)).sessions;
}

/** revokeSession. */
export async function revokeSession(id: string, fetchFn: typeof fetch = fetch): Promise<void> {
  await call(`/api/v1/auth/sessions/${enc(id)}`, fetchFn, { method: 'DELETE' });
}

/** listTokens. */
export async function listTokens(fetchFn: typeof fetch = fetch): Promise<Token[]> {
  return (await getJSON<{ tokens: Token[] }>('/api/v1/tokens', fetchFn)).tokens;
}

/** createToken: the only answer that has the secret. */
export async function createToken(
  name: string,
  remoteAllowed = false,
  fetchFn: typeof fetch = fetch,
): Promise<TokenCreated> {
  const body = { name, remote_allowed: remoteAllowed };
  return (await call<TokenCreated>('/api/v1/tokens', fetchFn, { method: 'POST', body })).value;
}

/** revokeToken. */
export async function revokeToken(id: string, fetchFn: typeof fetch = fetch): Promise<void> {
  await call(`/api/v1/tokens/${enc(id)}`, fetchFn, { method: 'DELETE' });
}

/** listUsers. */
export async function listUsers(fetchFn: typeof fetch = fetch): Promise<User[]> {
  return (await getJSON<{ users: User[] }>('/api/v1/users', fetchFn)).users;
}

export interface NewUser {
  username: string;
  display_name: string;
  password: string;
  role?: Role;
}

/** createUser. */
export async function createUser(user: NewUser, fetchFn: typeof fetch = fetch): Promise<User> {
  return (await call<User>('/api/v1/users', fetchFn, { method: 'POST', body: user })).value;
}

/** updateUser. */
export async function updateUser(
  id: string,
  patch: { display_name?: string; role?: Role },
  fetchFn: typeof fetch = fetch,
): Promise<User> {
  return (await call<User>(`/api/v1/users/${enc(id)}`, fetchFn, { method: 'PATCH', body: patch }))
    .value;
}

/** deleteUser. */
export async function deleteUser(id: string, fetchFn: typeof fetch = fetch): Promise<void> {
  await call(`/api/v1/users/${enc(id)}`, fetchFn, { method: 'DELETE' });
}

/** setPassword: your own needs the current one; an admin sets another user's without it. */
export async function setPassword(
  id: string,
  next: string,
  current?: string,
  fetchFn: typeof fetch = fetch,
): Promise<void> {
  await call(`/api/v1/users/${enc(id)}/password`, fetchFn, {
    method: 'POST',
    body: { new_password: next, ...(current === undefined ? {} : { current_password: current }) },
  });
}

/** getOnboarding: which first-run steps are done. */
export function getOnboarding(fetchFn: typeof fetch = fetch): Promise<Onboarding> {
  return getJSON('/api/v1/onboarding', fetchFn);
}

/** onboardingCreateAdmin: creates the first admin and logs them in. */
export async function createFirstAdmin(
  user: NewUser,
  fetchFn: typeof fetch = fetch,
): Promise<User> {
  return (
    await call<{ user: User }>('/api/v1/onboarding/admin', fetchFn, { method: 'POST', body: user })
  ).value.user;
}

/** onboardingComplete. */
export async function completeOnboarding(fetchFn: typeof fetch = fetch): Promise<void> {
  await call('/api/v1/onboarding/complete', fetchFn, { method: 'POST' });
}

/** Where phones download the hub's CA certificate (getTlsCa). */
export const CA_URL = '/api/v1/system/tls/ca.pem';

/** getTls: the HTTPS certificate in use. 404 when the hub runs without HTTPS. */
export function getTls(fetchFn: typeof fetch = fetch): Promise<TlsInfo> {
  return getJSON('/api/v1/system/tls', fetchFn);
}

/** uploadTls: a PEM certificate and its key. */
export async function uploadTls(
  certificate: Blob,
  key: Blob,
  fetchFn: typeof fetch = fetch,
): Promise<TlsInfo> {
  const form = new FormData();
  form.set('certificate', certificate);
  form.set('private_key', key);
  return (await call<TlsInfo>('/api/v1/system/tls', fetchFn, { method: 'PUT', form })).value;
}

/** resetTls: back to the hub's own certificate. */
export async function resetTls(fetchFn: typeof fetch = fetch): Promise<TlsInfo> {
  return (await call<TlsInfo>('/api/v1/system/tls', fetchFn, { method: 'DELETE' })).value;
}

/** getRemote: remote access and how it is doing. */
export function getRemote(fetchFn: typeof fetch = fetch): Promise<Remote> {
  return getJSON('/api/v1/remote', fetchFn);
}

/** updateRemote: who can reach the hub from outside. */
export async function setRemoteMode(
  mode: RemoteMode,
  fetchFn: typeof fetch = fetch,
): Promise<Remote> {
  return (await call<Remote>('/api/v1/remote', fetchFn, { method: 'PATCH', body: { mode } })).value;
}

/** logoutRemote: remote access off, and the hub forgets its Tailscale sign-in. */
export async function logoutRemote(fetchFn: typeof fetch = fetch): Promise<Remote> {
  return (await call<Remote>('/api/v1/remote/logout', fetchFn, { method: 'POST' })).value;
}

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

/** listAdapters. */
export async function listAdapters(fetchFn: typeof fetch = fetch): Promise<AdapterInfo[]> {
  return (await getJSON<{ adapters: AdapterInfo[] }>('/api/v1/adapters', fetchFn)).adapters;
}

/** setAdapterCredential: checked with the adapter's service, then stored. */
export async function setAdapterCredential(
  adapter: string,
  secret: string,
  fetchFn: typeof fetch = fetch,
): Promise<void> {
  await call(`/api/v1/adapters/${enc(adapter)}/credential`, fetchFn, {
    method: 'PUT',
    body: { secret },
  });
}

/** removeAdapterCredential. */
export async function removeAdapterCredential(
  adapter: string,
  fetchFn: typeof fetch = fetch,
): Promise<void> {
  await call(`/api/v1/adapters/${enc(adapter)}/credential`, fetchFn, { method: 'DELETE' });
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

/** listAutomations. */
export async function listAutomations(fetchFn: typeof fetch = fetch): Promise<Automation[]> {
  return (await getJSON<{ automations: Automation[] }>('/api/v1/automations', fetchFn)).automations;
}

/** getAutomation, with its ETag. */
export function getAutomation(
  id: string,
  fetchFn: typeof fetch = fetch,
): Promise<Tagged<Automation>> {
  return call<Automation>(`/api/v1/automations/${enc(id)}`, fetchFn);
}

/** validateAutomation: always resolves; check valid. */
export async function validateAutomation(
  doc: unknown,
  fetchFn: typeof fetch = fetch,
): Promise<ValidationResult> {
  return (
    await call<ValidationResult>('/api/v1/automations/validate', fetchFn, {
      method: 'POST',
      body: doc,
    })
  ).value;
}

/** createAutomation. */
export function createAutomation(
  doc: AutomationDoc,
  fetchFn: typeof fetch = fetch,
): Promise<Tagged<Automation>> {
  return call<Automation>('/api/v1/automations', fetchFn, { method: 'POST', body: doc });
}

/** replaceAutomation; a stale ifMatch rejects with code conflict. */
export function replaceAutomation(
  id: string,
  doc: AutomationDoc,
  ifMatch: string,
  fetchFn: typeof fetch = fetch,
): Promise<Tagged<Automation>> {
  return call<Automation>(`/api/v1/automations/${enc(id)}`, fetchFn, {
    method: 'PUT',
    body: doc,
    ifMatch,
  });
}

/** setAutomationEnabled. */
export function setAutomationEnabled(
  id: string,
  enabled: boolean,
  ifMatch = '',
  fetchFn: typeof fetch = fetch,
): Promise<Tagged<Automation>> {
  return call<Automation>(`/api/v1/automations/${enc(id)}`, fetchFn, {
    method: 'PATCH',
    body: { enabled },
    ifMatch,
  });
}

/** deleteAutomation. */
export async function deleteAutomation(id: string, fetchFn: typeof fetch = fetch): Promise<void> {
  await call(`/api/v1/automations/${enc(id)}`, fetchFn, { method: 'DELETE' });
}

/** runAutomation: resolves the run ID. */
export async function runAutomation(
  id: string,
  checkConditions = false,
  fetchFn: typeof fetch = fetch,
): Promise<string> {
  const res = await call<{ run_id: string }>(`/api/v1/automations/${enc(id)}/run`, fetchFn, {
    method: 'POST',
    body: { check_conditions: checkConditions },
  });
  return res.value.run_id;
}

/** getAutomationTrace. */
export function getAutomationTrace(id: string, fetchFn: typeof fetch = fetch): Promise<Trace> {
  return getJSON(`/api/v1/automations/${enc(id)}/trace`, fetchFn);
}

/** listScenes. */
export async function listScenes(fetchFn: typeof fetch = fetch): Promise<Scene[]> {
  return (await getJSON<{ scenes: Scene[] }>('/api/v1/scenes', fetchFn)).scenes;
}

/** getScene, with its ETag. */
export function getScene(id: string, fetchFn: typeof fetch = fetch): Promise<Tagged<Scene>> {
  return call<Scene>(`/api/v1/scenes/${enc(id)}`, fetchFn);
}

/** captureScene: a draft from the current states, and what was left out. */
export async function captureScene(
  name: string,
  entityIds: string[],
  fetchFn: typeof fetch = fetch,
): Promise<{ document: SceneDoc; skipped: { entity_id: string; reason: string }[] }> {
  return (
    await call<{ document: SceneDoc; skipped: { entity_id: string; reason: string }[] }>(
      '/api/v1/scenes/capture',
      fetchFn,
      { method: 'POST', body: { name, entity_ids: entityIds } },
    )
  ).value;
}

/** createScene. */
export async function createScene(doc: SceneDoc, fetchFn: typeof fetch = fetch): Promise<Scene> {
  return (await call<Scene>('/api/v1/scenes', fetchFn, { method: 'POST', body: doc })).value;
}

/** replaceScene; a stale ifMatch rejects with code conflict. */
export async function replaceScene(
  id: string,
  doc: SceneDoc,
  ifMatch = '',
  fetchFn: typeof fetch = fetch,
): Promise<Scene> {
  return (
    await call<Scene>(`/api/v1/scenes/${enc(id)}`, fetchFn, { method: 'PUT', body: doc, ifMatch })
  ).value;
}

/** deleteScene. */
export async function deleteScene(id: string, fetchFn: typeof fetch = fetch): Promise<void> {
  await call(`/api/v1/scenes/${enc(id)}`, fetchFn, { method: 'DELETE' });
}

/** applyScene: resolves the entities whose commands failed. */
export async function applyScene(id: string, fetchFn: typeof fetch = fetch): Promise<string[]> {
  const res = await call<{ failed: { entity_id: string }[] }>(
    `/api/v1/scenes/${enc(id)}/apply`,
    fetchFn,
    { method: 'POST' },
  );
  return res.value.failed.map((f) => f.entity_id);
}

/** listHelpers. */
export async function listHelpers(fetchFn: typeof fetch = fetch): Promise<Helper[]> {
  return (await getJSON<{ helpers: Helper[] }>('/api/v1/helpers', fetchFn)).helpers;
}

/** createHelper. */
export async function createHelper(doc: HelperDoc, fetchFn: typeof fetch = fetch): Promise<Helper> {
  return (await call<Helper>('/api/v1/helpers', fetchFn, { method: 'POST', body: doc })).value;
}

/** updateHelper. */
export async function updateHelper(
  entityId: string,
  patch: HelperPatch,
  fetchFn: typeof fetch = fetch,
): Promise<Helper> {
  return (
    await call<Helper>(`/api/v1/helpers/${enc(entityId)}`, fetchFn, {
      method: 'PATCH',
      body: patch,
    })
  ).value;
}

/** deleteHelper. */
export async function deleteHelper(entityId: string, fetchFn: typeof fetch = fetch): Promise<void> {
  await call(`/api/v1/helpers/${enc(entityId)}`, fetchFn, { method: 'DELETE' });
}

/** listNotifications, newest first. */
export function listNotifications(
  opts: { unread?: boolean; limit?: number; cursor?: string } = {},
  fetchFn: typeof fetch = fetch,
): Promise<NotificationPage> {
  const q = new URLSearchParams();
  if (opts.unread) q.set('unread', 'true');
  if (opts.limit) q.set('limit', String(opts.limit));
  if (opts.cursor) q.set('cursor', opts.cursor);
  const qs = q.toString();
  return getJSON(`/api/v1/notifications${qs ? `?${qs}` : ''}`, fetchFn);
}

/** updateNotification: marks it read or unread. */
export async function setNotificationRead(
  id: string,
  read: boolean,
  fetchFn: typeof fetch = fetch,
): Promise<Notification> {
  return (
    await call<Notification>(`/api/v1/notifications/${enc(id)}`, fetchFn, {
      method: 'PATCH',
      body: { read },
    })
  ).value;
}

/** markAllNotificationsRead. */
export async function markAllNotificationsRead(fetchFn: typeof fetch = fetch): Promise<void> {
  await call('/api/v1/notifications/read_all', fetchFn, { method: 'POST' });
}

/** deleteNotification. */
export async function deleteNotification(id: string, fetchFn: typeof fetch = fetch): Promise<void> {
  await call(`/api/v1/notifications/${enc(id)}`, fetchFn, { method: 'DELETE' });
}

/** The error code of a failed call, for errorText. */
export function codeOf(err: unknown): string {
  if (err instanceof ApiError) return err.code || (err.status === 412 ? 'conflict' : 'internal');
  return (err as { code?: string } | null)?.code ?? 'internal';
}
