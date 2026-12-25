import AxeBuilder from '@axe-core/playwright';
import type { Page } from '@playwright/test';
import { admin } from './servers';
import { expect, onboard, test } from './test';

// Remote access (FR-73) against the simulated Tailscale, which signs in and
// allows the public link by itself after a few seconds.
test.use({ storageState: { cookies: [], origins: [] } });

async function axe(page: Page) {
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([]);
}

test('remote access: turn it on, sign in, open it on a phone, turn it off', async ({
  page,
  fresh,
  playwright,
}) => {
  const ctx = await playwright.request.newContext({
    baseURL: fresh.url,
    extraHTTPHeaders: { Origin: fresh.url },
  });
  await onboard(ctx);
  await ctx.dispose();
  await page.goto(`${fresh.url}/#/settings`);
  await page.getByLabel('Username').fill(admin.username);
  await page.getByLabel('Password').fill(admin.password);
  await page.getByRole('button', { name: 'Log in' }).click();
  await page.getByRole('link', { name: /Remote access/ }).click();
  await expect(page.getByRole('radio', { name: 'Off' })).toBeChecked();
  await axe(page);

  await page.getByRole('radio', { name: 'Public link' }).check();
  await expect(page.getByRole('link', { name: 'Sign in to Tailscale' })).toHaveAttribute(
    'href',
    /^https:\/\/login\.tailscale\.com\//,
  );
  await expect(page.getByRole('link', { name: 'Open Tailscale', exact: true })).toBeVisible();
  await expect(page.getByText('The hub is reachable from anywhere.')).toBeVisible({
    timeout: 15_000,
  });
  const address = 'https://home.example.ts.net';
  await expect(page.getByRole('link', { name: address })).toBeVisible();
  await expect(page.getByRole('img', { name: 'QR code of the address' })).toHaveAttribute(
    'data-url',
    address,
  );
  await axe(page);

  await page.getByRole('radio', { name: 'Private' }).check();
  await expect(page.getByText('Your Tailscale devices can reach the hub.')).toBeVisible({
    timeout: 15_000,
  });
  const admins = page.getByRole('switch', { name: 'Admins can change the hub remotely' });
  await admins.uncheck();
  await page.reload();
  await expect(admins).not.toBeChecked();

  await page.getByRole('button', { name: 'Sign the hub out of Tailscale' }).click();
  await axe(page);
  await page.getByRole('button', { name: 'Sign out', exact: true }).click();
  await expect(page.getByRole('radio', { name: 'Off' })).toBeChecked();
  await expect(page.getByRole('button', { name: 'Sign the hub out of Tailscale' })).toHaveCount(0, {
    timeout: 15_000,
  });
});
