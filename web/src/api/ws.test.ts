import { describe, expect, it } from 'vitest';
import { Connection, PING_MS, WsError, defaultUrl, type Socket, type WsEvent } from './ws';

class FakeSocket implements Socket {
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: unknown }) => void) | null = null;
  onclose: ((ev: { code: number }) => void) | null = null;
  sent: Record<string, unknown>[] = [];
  closed = false;
  send(data: string): void {
    this.sent.push(JSON.parse(data) as Record<string, unknown>);
  }
  close(): void {
    this.closed = true;
  }
  recv(msg: unknown): void {
    this.onmessage?.({ data: JSON.stringify(msg) });
  }
  last(): Record<string, unknown> {
    const m = this.sent.at(-1);
    if (!m) throw new Error('nothing sent');
    return m;
  }
}

class FakeTimers {
  now = 0;
  private next = 1;
  timers = new Map<number, { at: number; fn: () => void }>();
  setTimeout = (fn: () => void, ms: number): unknown => {
    const id = this.next++;
    this.timers.set(id, { at: this.now + ms, fn });
    return id;
  };
  clearTimeout = (h: unknown): void => {
    this.timers.delete(h as number);
  };
  advance(ms: number): void {
    const end = this.now + ms;
    for (;;) {
      const due = [...this.timers.entries()]
        .filter(([, t]) => t.at <= end)
        .sort((a, b) => a[1].at - b[1].at)[0];
      if (!due) break;
      this.timers.delete(due[0]);
      this.now = due[1].at;
      due[1].fn();
    }
    this.now = end;
  }
}

function setup() {
  const sockets: FakeSocket[] = [];
  const timers = new FakeTimers();
  const statuses: string[] = [];
  const users: string[] = [];
  const ended: number[] = [];
  const conn = new Connection({
    url: 'ws://hub/api/v1/ws',
    socket: () => {
      const s = new FakeSocket();
      sockets.push(s);
      return s;
    },
    timers,
    random: () => 0.5,
    onStatus: (s) => statuses.push(s),
    onUser: (u) => users.push(u.role),
    onEnded: () => ended.push(1),
  });
  const sock = () => {
    const s = sockets.at(-1);
    if (!s) throw new Error('no socket');
    return s;
  };
  return { conn, sockets, timers, statuses, users, ended, sock };
}

const flush = () => new Promise((r) => setTimeout(r, 0));

describe('Connection', () => {
  it('matches results to requests and rejects error results', async () => {
    const { conn, sock } = setup();
    conn.start();
    await expect(conn.request({ type: 'ping' })).rejects.toEqual(
      new WsError('disconnected', 'not connected'),
    );
    sock().recv({ type: 'hello', protocol: 1 });
    expect(conn.status).toBe('open');

    const ok = conn.request({ type: 'ping' });
    sock().recv({ type: 'result', id: sock().last().id, ok: true });
    await expect(ok).resolves.toEqual({});

    const bad = conn.request({ type: 'command', entity: 'switch.x', command: 'turn_on' });
    sock().recv({ type: 'result', id: 999, ok: true }); // unknown ids are ignored
    sock().recv({
      type: 'result',
      id: sock().last().id,
      ok: false,
      error: { code: 'entity_unavailable', message: 'gone' },
    });
    await expect(bad).rejects.toMatchObject({ code: 'entity_unavailable' });
    sock().onmessage?.({ data: 'not json' });
    sock().recv({ type: 'something_new' });
  });

  it('subscribes, delivers events in order and resubscribes on a gap or resync', async () => {
    const { conn, sock } = setup();
    const results: unknown[] = [];
    const events: WsEvent[] = [];
    conn.start();
    const stop = conn.subscribe(
      { type: 'subscribe_states' },
      (d) => results.push(d),
      (e) => events.push(e),
    );
    sock().recv({ type: 'hello' });
    const first = sock().last();
    expect(first.type).toBe('subscribe_states');
    sock().recv({ type: 'result', id: first.id, ok: true, data: { entities: [] } });
    await flush();
    expect(results).toHaveLength(1);

    sock().recv({ type: 'event', sub: first.id, seq: 1, event: { type: 'state_changed' } });
    sock().recv({ type: 'event', sub: 12345, seq: 1, event: { type: 'other' } });
    expect(events).toEqual([{ type: 'state_changed' }]);

    // A gap: unsubscribe the old one, subscribe again.
    sock().recv({ type: 'event', sub: first.id, seq: 3, event: { type: 'state_changed' } });
    const [unsub, again] = sock().sent.slice(-2);
    expect(unsub).toMatchObject({ type: 'unsubscribe', sub: first.id });
    expect(again?.type).toBe('subscribe_states');

    sock().recv({ type: 'resync_required', sub: again?.id, reason: 'slow_consumer' });
    const third = sock().last();
    expect(third.type).toBe('subscribe_states');
    sock().recv({ type: 'resync_required', sub: 777 });

    sock().recv({ type: 'result', id: third.id, ok: true, data: { entities: [1] } });
    await flush();
    expect(results).toHaveLength(2);

    stop();
    expect(sock().last()).toMatchObject({ type: 'unsubscribe', sub: third.id });
  });

  it('reconnects with backoff, rejects pending requests and resubscribes', async () => {
    const { conn, sockets, timers, statuses, sock } = setup();
    conn.start();
    conn.start(); // idempotent
    conn.subscribe(
      { type: 'subscribe_states' },
      () => undefined,
      () => undefined,
    );
    sock().recv({ type: 'hello' });
    const pending = conn.request({ type: 'ping' });
    sock().recv({ type: 'shutdown', reason: 'restart' });
    sock().onclose?.({ code: 1006 });
    await expect(pending).rejects.toMatchObject({ code: 'disconnected' });
    expect(conn.status).toBe('reconnecting');

    timers.advance(999);
    expect(sockets).toHaveLength(1);
    timers.advance(1);
    expect(sockets).toHaveLength(2);
    sock().onclose?.({ code: 1006 }); // second failure waits 2 s
    timers.advance(1999);
    expect(sockets).toHaveLength(2);
    timers.advance(1);
    expect(sockets).toHaveLength(3);

    sock().recv({ type: 'hello' });
    expect(sock().last().type).toBe('subscribe_states');
    expect(statuses).toEqual(['open', 'reconnecting', 'open']);

    // A stale socket's messages are ignored.
    sockets[0]?.recv({ type: 'hello' });
    sockets[0]?.onclose?.({ code: 1006 });
    expect(conn.status).toBe('open');
  });

  it('pings while open and stops cleanly', () => {
    const { conn, sock, timers, sockets } = setup();
    conn.start();
    sock().recv({ type: 'hello' });
    timers.advance(PING_MS);
    expect(sock().last().type).toBe('ping');
    conn.stop();
    expect(sock().closed).toBe(true);
    sock().onclose?.({ code: 1006 });
    timers.advance(60_000);
    expect(sockets).toHaveLength(1);
  });

  it('stays down when the session has ended', () => {
    for (const code of [4401, 4403]) {
      const { conn, sockets, timers, sock, ended } = setup();
      conn.start();
      sock().onclose?.({ code });
      expect(ended).toEqual([1]);
      timers.advance(60_000);
      expect(sockets).toHaveLength(1);
      conn.start(); // after logging in again
      expect(sockets).toHaveLength(2);
    }
  });

  it('tells who it acts for, again after a role change', () => {
    const { conn, timers, sock, users, ended } = setup();
    conn.start();
    sock().recv({ type: 'hello', user: { id: 'usr_1', role: 'user' } });
    sock().onclose?.({ code: 1012 });
    timers.advance(1500);
    sock().recv({ type: 'hello', user: { id: 'usr_1', role: 'admin' } });
    expect(users).toEqual(['user', 'admin']);
    expect(ended).toEqual([]);
    conn.stop();
  });

  it('builds the URL from the page location', () => {
    expect(defaultUrl({ protocol: 'https:', host: 'hub.local' } as Location)).toBe(
      'wss://hub.local/api/v1/ws',
    );
    expect(defaultUrl({ protocol: 'http:', host: 'hub:8080' } as Location)).toBe(
      'ws://hub:8080/api/v1/ws',
    );
  });
});
