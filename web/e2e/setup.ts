import { request } from '@playwright/test';
import { baseURL, homeURL, pairingURL } from './servers';
import { onboard, stateFile } from './test';

/** Onboards the shared cores, so the specs start logged in. */
export default async function setup(): Promise<void> {
  for (const url of [baseURL, pairingURL, homeURL]) {
    const ctx = await request.newContext({ baseURL: url, extraHTTPHeaders: { Origin: url } });
    await onboard(ctx);
    await ctx.storageState({ path: stateFile(url) });
    await ctx.dispose();
  }
}
