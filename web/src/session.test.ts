import { describe, expect, it } from 'vitest';
import { ApiError, type Onboarding, type User } from './api/client';
import { Session } from './session.svelte';

const ana: User = {
  id: 'usr_1',
  username: 'ana',
  display_name: 'Ana',
  role: 'admin',
  created_at: '2027-01-01T00:00:00.000Z',
};
const done: Onboarding = {
  admin_created: true,
  location_set: true,
  completed: true,
  coordinator_detected: true,
};

function setup(user: User | Error, progress: Onboarding | Error = done) {
  const hub = { user, progress, calls: 0 };
  const settle = <T>(v: T | Error) => (v instanceof Error ? Promise.reject(v) : Promise.resolve(v));
  const session = new Session({
    getMe: () => {
      hub.calls++;
      return settle(hub.user);
    },
    getOnboarding: () => settle(hub.progress),
    logout: () => {
      hub.user = new ApiError(401, 'unauthenticated');
      return Promise.resolve();
    },
  });
  return { hub, session };
}

const nobody = new ApiError(401, 'unauthenticated');

describe('Session', () => {
  it.each([
    ['ready', ana, done],
    ['login', nobody, done],
    ['onboarding', nobody, { ...done, admin_created: false, completed: false }],
    ['onboarding', ana, { ...done, completed: false }],
    ['ready', { ...ana, role: 'user' }, { ...done, completed: false }],
    ['offline', new TypeError('fetch failed'), done],
    ['offline', new ApiError(500, 'internal'), done],
    ['offline', ana, new TypeError('fetch failed')],
    ['ready', ana, new ApiError(404, 'not_found')],
    ['login', nobody, new ApiError(404, 'not_found')],
  ] as const)('shows %s', async (phase, user, progress) => {
    const { session } = setup(user, progress);
    expect(session.phase).toBe('loading');
    await session.load();
    expect(session.phase).toBe(phase);
    expect(session.away).toBe(progress instanceof ApiError);
  });

  it('goes to the login page when the session ends, asking once', async () => {
    const { hub, session } = setup(ana);
    session.ended(); // nothing yet: still loading
    expect(hub.calls).toBe(0);
    await session.load();
    hub.user = nobody;
    session.ended();
    session.ended();
    await session.load();
    expect(session.phase).toBe('login');
    expect(session.user).toBeNull();
    expect(hub.calls).toBe(2);
    session.ended();
    expect(hub.calls).toBe(2);
  });

  it('follows a role change and logs out', async () => {
    const { session } = setup(ana);
    session.role('user');
    await session.load();
    session.role('user');
    expect(session.user?.role).toBe('user');
    await session.logout();
    expect(session.phase).toBe('login');
  });
});
