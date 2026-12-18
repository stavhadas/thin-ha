// The WebSocket client (ws-protocol.md): requests matched to results by id,
// subscriptions that survive reconnects and resync_required, keep-alive
// pings, and reconnect with backoff (1 s doubling to 30 s, with jitter, §5).

export type WsStatus = 'connecting' | 'open' | 'reconnecting';

/** A server event (§4). Unknown types and fields are ignored by callers. */
export interface WsEvent {
  type: string;
  [field: string]: unknown;
}

/** The subset of WebSocket the client uses, so tests can fake it. */
export interface Socket {
  onopen: (() => void) | null;
  onmessage: ((ev: { data: unknown }) => void) | null;
  onclose: ((ev: { code: number }) => void) | null;
  send(data: string): void;
  close(code?: number): void;
}

export interface Timers {
  setTimeout(fn: () => void, ms: number): unknown;
  clearTimeout(handle: unknown): void;
}

export interface Options {
  url: string;
  socket?: (url: string) => Socket;
  timers?: Timers;
  random?: () => number;
  onStatus?: (status: WsStatus) => void;
  /** Who the connection acts for, after every (re)connect. */
  onUser?: (user: WsUser) => void;
  /** The session is gone (close 4401 or 4403, §6); the connection stays down. */
  onEnded?: () => void;
}

export interface WsUser {
  id: string;
  role: string;
}

const CLOSE_UNAUTHENTICATED = 4401;
const CLOSE_REVOKED = 4403;

/** An error result (§2.2), or `disconnected` when the connection dropped first. */
export class WsError extends Error {
  constructor(
    readonly code: string,
    message: string,
  ) {
    super(message);
    this.name = 'WsError';
  }
}

export const PING_MS = 25_000;
const MAX_BACKOFF_MS = 30_000;

interface Pending {
  resolve: (data: unknown) => void;
  reject: (err: WsError) => void;
}

interface Subscription {
  message: Record<string, unknown>;
  onResult: (data: unknown) => void;
  onEvent: (ev: WsEvent) => void;
  serverId: number | null; // the id of the subscribe message on this connection
  seq: number;
}

type Incoming =
  | { type: 'hello'; user?: WsUser }
  | {
      type: 'result';
      id: number;
      ok: boolean;
      data?: unknown;
      error?: { code: string; message: string };
    }
  | { type: 'event'; sub: number; seq: number; event: WsEvent }
  | { type: 'resync_required'; sub: number }
  | { type: 'shutdown' };

export function defaultUrl(loc: Location = location): string {
  return `${loc.protocol === 'https:' ? 'wss' : 'ws'}://${loc.host}/api/v1/ws`;
}

type Callbacks = 'onStatus' | 'onUser' | 'onEnded';

export class Connection {
  private readonly opts: Required<Omit<Options, Callbacks>> & Pick<Options, Callbacks>;
  private sock: Socket | null = null;
  private ready = false;
  private stopped = true;
  private nextId = 1;
  private attempt = 0;
  private retryTimer: unknown = null;
  private pingTimer: unknown = null;
  private readonly pending = new Map<number, Pending>();
  private readonly subs = new Set<Subscription>();
  status: WsStatus = 'connecting';

  constructor(opts: Options) {
    this.opts = {
      socket: (url) => new WebSocket(url) as unknown as Socket,
      timers: {
        setTimeout: (fn, ms) => setTimeout(fn, ms),
        clearTimeout: (h) => {
          clearTimeout(h as number);
        },
      },
      random: Math.random,
      ...opts,
    };
  }

  start(): void {
    if (!this.stopped) return;
    this.stopped = false;
    this.connect();
  }

  stop(): void {
    this.stopped = true;
    this.opts.timers.clearTimeout(this.retryTimer);
    this.opts.timers.clearTimeout(this.pingTimer);
    this.sock?.close(1000);
    this.dropped();
  }

  /** Sends a request and resolves with its result data (§2.2). */
  request(message: Record<string, unknown>): Promise<unknown> {
    if (!this.ready || !this.sock) {
      return Promise.reject(new WsError('disconnected', 'not connected'));
    }
    const id = this.nextId++;
    const sock = this.sock;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      sock.send(JSON.stringify({ ...message, id }));
    });
  }

  /**
   * Subscribes now and again after every reconnect or resync. onResult gets
   * each subscribe result (the snapshot); onEvent gets the events. Returns
   * the function that unsubscribes.
   */
  subscribe(
    message: Record<string, unknown>,
    onResult: (data: unknown) => void,
    onEvent: (ev: WsEvent) => void,
  ): () => void {
    const sub: Subscription = { message, onResult, onEvent, serverId: null, seq: 0 };
    this.subs.add(sub);
    if (this.ready) this.send(sub);
    return () => {
      this.subs.delete(sub);
      if (this.ready && sub.serverId !== null) {
        this.request({ type: 'unsubscribe', sub: sub.serverId }).catch(() => undefined);
      }
    };
  }

  private send(sub: Subscription): void {
    const id = this.nextId;
    sub.serverId = id;
    sub.seq = 0;
    this.request(sub.message).then(
      (data) => {
        if (this.subs.has(sub) && sub.serverId === id) sub.onResult(data);
      },
      () => undefined, // a dropped connection resubscribes on reconnect
    );
  }

  private setStatus(s: WsStatus): void {
    if (this.status === s) return;
    this.status = s;
    this.opts.onStatus?.(s);
  }

  private connect(): void {
    const sock = this.opts.socket(this.opts.url);
    this.sock = sock;
    sock.onmessage = (ev) => {
      if (this.sock === sock) this.receive(ev.data);
    };
    sock.onclose = (ev) => {
      if (this.sock !== sock) return;
      this.sock = null;
      this.dropped();
      if (this.stopped) return;
      if (ev.code === CLOSE_UNAUTHENTICATED || ev.code === CLOSE_REVOKED) {
        this.stopped = true;
        this.opts.onEnded?.();
        return;
      }
      this.retry();
    };
  }

  private retry(): void {
    this.setStatus('reconnecting');
    const base = Math.min(MAX_BACKOFF_MS, 1000 * 2 ** this.attempt);
    this.attempt++;
    const delay = base * (0.8 + 0.4 * this.opts.random());
    this.retryTimer = this.opts.timers.setTimeout(() => {
      this.connect();
    }, delay);
  }

  private dropped(): void {
    this.ready = false;
    this.opts.timers.clearTimeout(this.pingTimer);
    for (const p of this.pending.values()) p.reject(new WsError('disconnected', 'connection lost'));
    this.pending.clear();
    for (const s of this.subs) s.serverId = null;
  }

  private ping(): void {
    this.pingTimer = this.opts.timers.setTimeout(() => {
      this.request({ type: 'ping' }).catch(() => undefined);
      this.ping();
    }, PING_MS);
  }

  private receive(raw: unknown): void {
    let msg: Incoming;
    try {
      msg = JSON.parse(String(raw)) as Incoming;
    } catch {
      return;
    }
    switch (msg.type) {
      case 'hello':
        this.ready = true;
        this.attempt = 0;
        this.setStatus('open');
        if (msg.user) this.opts.onUser?.(msg.user);
        this.ping();
        for (const s of this.subs) this.send(s);
        return;
      case 'result': {
        const p = this.pending.get(msg.id);
        if (!p) return;
        this.pending.delete(msg.id);
        if (msg.ok) p.resolve(msg.data ?? {});
        else p.reject(new WsError(msg.error?.code ?? 'internal', msg.error?.message ?? ''));
        return;
      }
      case 'event': {
        const s = this.find(msg.sub);
        if (!s) return;
        if (msg.seq !== s.seq + 1) {
          // A gap: drop the old subscription and start again from a snapshot.
          this.request({ type: 'unsubscribe', sub: msg.sub }).catch(() => undefined);
          this.send(s);
          return;
        }
        s.seq = msg.seq;
        s.onEvent(msg.event);
        return;
      }
      case 'resync_required': {
        const s = this.find(msg.sub);
        if (s) this.send(s);
        return;
      }
      default:
        return; // shutdown and unknown types: the close that follows reconnects
    }
  }

  private find(serverId: number): Subscription | undefined {
    for (const s of this.subs) if (s.serverId === serverId) return s;
    return undefined;
  }
}
