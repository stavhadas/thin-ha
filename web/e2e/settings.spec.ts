import AxeBuilder from '@axe-core/playwright';
import { type Page } from '@playwright/test';
import { expect, test } from './test';
import { homeURL } from './servers';

// Settings on home-50. Every project shares one core, so names carry the
// project name.
test.use({ baseURL: homeURL });

async function axe(page: Page) {
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([]);
}

test('rooms: add, rename, reorder and delete', async ({ page }, info) => {
  const room = `Den ${info.project.name}`;
  await page.goto('/');
  await page.getByRole('link', { name: 'Settings' }).click();
  await page.getByRole('link', { name: /Rooms/ }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Rooms');

  await page.getByLabel('New room name').fill(room);
  await page.getByRole('button', { name: 'Add room' }).click();
  await expect(page.getByRole('button', { name: `Rename ${room}` })).toBeVisible();
  await axe(page);

  await page.getByRole('button', { name: `Rename ${room}` }).click();
  await page.getByLabel('Room name', { exact: true }).fill(`${room} 2`);
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('button', { name: `Rename ${room} 2` })).toBeVisible();

  const up = page.getByRole('button', { name: `Move ${room} 2 up` });
  if (await up.isEnabled()) {
    await up.click();
    await expect(page.getByRole('button', { name: `Move ${room} 2 down` })).toBeEnabled();
  }

  await page.getByRole('button', { name: `Delete ${room} 2` }).click();
  await expect(page.getByRole('alertdialog')).toContainText('Its devices move to Unassigned');
  await page.getByRole('button', { name: 'Delete room' }).click();
  await expect(page.getByRole('button', { name: `Rename ${room} 2` })).toHaveCount(0);
});

test('a device: rename, move to a room, and it shows on Home', async ({ page }, info) => {
  const room = `Study ${info.project.name}`;
  const name = `Desk plug ${info.project.name}`;
  await page.goto('/#/settings/devices');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Devices');
  await expect(page.getByRole('heading', { name: /Devices: \d+/ })).toBeVisible();
  await axe(page);

  await page
    .getByRole('link', { name: /SIM-PLUG/ })
    .first()
    .click();
  await expect(page.getByRole('heading', { name: 'This device provides' })).toBeVisible();
  await page.getByLabel('Name').fill(name);
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(name);

  await page.getByRole('button', { name: '＋ New room' }).click();
  await page.getByLabel('New room name').fill(room);
  await page.getByRole('button', { name: 'Add room' }).click();
  await expect(page.getByRole('radio', { name: room })).toHaveAttribute('aria-checked', 'true');
  await axe(page);

  await page.getByRole('link', { name: 'Home', exact: true }).click();
  await expect(page.getByRole('heading', { name: room })).toBeVisible();

  // Removing asks first; cancel keeps it.
  await page.goto('/#/settings/devices');
  await page.getByRole('link', { name: new RegExp(name) }).click();
  await page.getByRole('button', { name: 'Remove device' }).click();
  await expect(page.getByRole('alertdialog')).toContainText(`Remove ${name}?`);
  await page.getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByRole('alertdialog')).toHaveCount(0);
});

test('history and Zigbee settings save', async ({ page }) => {
  await page.goto('/#/settings/history');
  await page.getByLabel('Keep history for').fill('10');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Saved.' })).toBeVisible();
  await axe(page);

  await page.goto('/#/settings/zigbee');
  await expect(page.getByLabel('Mains-powered devices')).toHaveValue(/\d+/);
  await page.getByLabel('Battery devices').fill('24');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Saved.' })).toBeVisible();
  await axe(page);
});

test('activity lists what happened and filters by device', async ({ page }) => {
  await page.goto('/#/settings/activity');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Activity');
  await expect(page.getByRole('listitem').first()).toBeVisible();
  await page.getByLabel('Time').selectOption({ label: 'Last hour' });
  await page.getByLabel('Device').selectOption({ index: 1 });
  await expect(page.getByText('Loading…')).toHaveCount(0);
  await axe(page);
});
