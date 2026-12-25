// Who is using the app: decides between the first-run wizard, the login
// page and the app itself (FR-62, FR-70).
import { ApiError, type Onboarding, type User } from './api/client';

export type Phase = 'loading' | 'offline' | 'onboarding' | 'login' | 'ready';

export interface SessionDeps {
  getMe(): Promise<User>;
  getOnboarding(): Promise<Onboarding>;
  logout(): Promise<void>;
}

export class Session {
  phase = $state<Phase>('loading');
  user = $state<User | null>(null);
  progress = $state<Onboarding | null>(null);
  /** Connected through remote access: the hub hides the setup there (FR-67). */
  away = $state(false);
  private loading: Promise<void> | null = null;

  constructor(private readonly deps: SessionDeps) {}

  /** Asks the hub who is logged in and how far the setup is. */
  load(): Promise<void> {
    this.loading ??= this.read().finally(() => (this.loading = null));
    return this.loading;
  }

  private async read(): Promise<void> {
    let user: User | null = null;
    try {
      user = await this.deps.getMe();
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        this.phase = 'offline';
        return;
      }
    }
    try {
      this.progress = await this.deps.getOnboarding();
      this.away = false;
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 404)) {
        this.phase = 'offline';
        return;
      }
      // remote access can't be on before the setup is done
      this.progress = { admin_created: true, location_set: true, completed: true };
      this.away = true;
    }
    this.user = user;
    if (!this.progress.admin_created) this.phase = 'onboarding';
    else if (!user) this.phase = 'login';
    // Only an admin can finish the setup; others can use the hub meanwhile.
    else if (user.role === 'admin' && !this.progress.completed) this.phase = 'onboarding';
    else this.phase = 'ready';
  }

  /** The hub said that nobody is logged in any more. */
  ended(): void {
    if (this.phase === 'ready' || this.phase === 'onboarding') void this.load();
  }

  /** An admin changed this user's role. */
  role(role: string): void {
    if (this.user && this.user.role !== role) this.user = { ...this.user, role } as User;
  }

  async logout(): Promise<void> {
    await this.deps.logout();
    await this.load();
  }
}
