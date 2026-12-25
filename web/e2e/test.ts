// The specs' test function: logged in as the admin of the core at baseURL,
// and, for specs that need a hub of their own, a fresh core per test.
import { spawn } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { createServer, type AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test as base, expect, type APIRequestContext } from '@playwright/test';
import { admin, bin } from './servers';

export { expect };

/** Where the login for a core is kept between the setup and the specs. */
export const stateFile = (url: string) =>
  join(tmpdir(), `thin-ha-e2e-login-${new URL(url).port}.json`);

/** Creates the admin and finishes the setup. ctx must send the Origin header. */
export async function onboard(ctx: APIRequestContext): Promise<void> {
  for (const [path, data] of [
    ['admin', admin],
    ['complete', undefined],
  ] as const) {
    const res = await ctx.post(`/api/v1/onboarding/${path}`, { data });
    if (!res.ok()) throw new Error(`onboarding ${path}: ${String(res.status())}`);
  }
}

export interface Core {
  url: string;
  https: string;
}

function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const s = createServer();
    s.on('error', reject);
    s.listen(0, '127.0.0.1', () => {
      const { port } = s.address() as AddressInfo;
      s.close(() => {
        resolve(port);
      });
    });
  });
}

async function withCore(https: boolean, use: (c: Core) => Promise<void>): Promise<void> {
  const [port, tls] = [await freePort(), await freePort()];
  const core = {
    url: `http://127.0.0.1:${String(port)}`,
    https: `https://127.0.0.1:${String(tls)}`,
  };
  const data = mkdtempSync(join(tmpdir(), 'thin-ha-e2e-'));
  const args = ['serve', '--http', `127.0.0.1:${String(port)}`, '--mqtt', '127.0.0.1:0'];
  args.push('--data', data, '--sim', '../sim/scenarios/one-light.json');
  args.push('--remote', '127.0.0.1:0');
  if (https) args.push('--https', `127.0.0.1:${String(tls)}`);
  const proc = spawn(bin, args, { stdio: 'ignore' });
  const exited = new Promise((resolve) => proc.once('exit', resolve));
  try {
    await expect
      .poll(
        () =>
          fetch(`${core.url}/health`).then(
            (r) => r.ok,
            () => false,
          ),
        { timeout: 10_000 },
      )
      .toBe(true);
    await use(core);
  } finally {
    proc.kill();
    await exited;
    rmSync(data, { recursive: true, force: true });
  }
}

export const test = base.extend<{ fresh: Core; secure: Core }>({
  storageState: async ({ baseURL }, use) => {
    await use(stateFile(baseURL ?? ''));
  },
  // The hub takes a change with a session only from its own pages, so API
  // calls in the specs say where they come from, as a browser does.
  request: async ({ playwright, baseURL, storageState }, use) => {
    const ctx = await playwright.request.newContext({
      baseURL,
      storageState,
      extraHTTPHeaders: { Origin: baseURL ?? '' },
    });
    await use(ctx);
    await ctx.dispose();
  },
  // eslint-disable-next-line no-empty-pattern -- Playwright needs the pattern
  fresh: async ({}, use) => {
    await withCore(false, use);
  },
  // eslint-disable-next-line no-empty-pattern -- Playwright needs the pattern
  secure: async ({}, use) => {
    await withCore(true, use);
  },
});
