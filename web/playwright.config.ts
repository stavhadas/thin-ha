import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { defineConfig, devices } from '@playwright/test';
import { bin, homePort, homeURL, pairingPort, pairingURL, port } from './e2e/servers';

// The e2e suite runs against the real core binary with the UI embedded:
// `make web build` first.
// A fresh data directory per run, so every run starts from an empty database.
const data = mkdtempSync(join(tmpdir(), 'thin-ha-e2e-'));

const phone = { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true };
const desktop = { viewport: { width: 1280, height: 800 } };

export default defineConfig({
  testDir: 'e2e',
  // Creates an admin on each shared core and keeps the login (e2e/test.ts).
  globalSetup: './e2e/setup.ts',
  forbidOnly: !!process.env.CI,
  retries: 0,
  // Tests change the one simulated core's state, so they run one at a time.
  workers: 1,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: { baseURL: `http://127.0.0.1:${String(port)}`, trace: 'retain-on-failure' },
  projects: [
    { name: 'phone-chromium', use: { ...devices['Desktop Chrome'], ...phone } },
    { name: 'phone-webkit', use: { ...devices['Desktop Safari'], ...phone } },
    { name: 'desktop-chromium', use: { ...devices['Desktop Chrome'], ...desktop } },
    { name: 'desktop-webkit', use: { ...devices['Desktop Safari'], ...desktop } },
  ],
  webServer: [
    {
      command: `${bin} serve --http 127.0.0.1:${String(port)} --mqtt 127.0.0.1:0 --data ${data} --sim ../sim/scenarios/one-light.json`,
      url: `http://127.0.0.1:${String(port)}/health`,
      reuseExistingServer: false,
      timeout: 10_000,
    },
    {
      command: `${bin} serve --http 127.0.0.1:${String(pairingPort)} --mqtt 127.0.0.1:0 --data ${mkdtempSync(join(tmpdir(), 'thin-ha-e2e-'))} --sim ../sim/scenarios/pairing-demo.json`,
      url: `${pairingURL}/health`,
      reuseExistingServer: false,
      timeout: 10_000,
    },
    {
      command: `${bin} serve --http 127.0.0.1:${String(homePort)} --mqtt 127.0.0.1:0 --data ${mkdtempSync(join(tmpdir(), 'thin-ha-e2e-'))} --sim ../sim/scenarios/home-50.json`,
      url: `${homeURL}/health`,
      reuseExistingServer: false,
      timeout: 10_000,
    },
  ],
});
