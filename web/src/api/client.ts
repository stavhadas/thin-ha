// Typed calls to the core. Shapes come only from the generated schema (FE-4).
import type { components } from './schema';

export type Health = components['schemas']['Health'];

export class ApiError extends Error {
  constructor(readonly status: number) {
    super(`HTTP ${String(status)}`);
    this.name = 'ApiError';
  }
}

/** GET /health. */
export async function getHealth(fetchFn: typeof fetch = fetch): Promise<Health> {
  const res = await fetchFn('/health', { headers: { Accept: 'application/json' } });
  if (!res.ok) throw new ApiError(res.status);
  return (await res.json()) as Health;
}
