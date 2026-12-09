import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';
import { pairingURL } from './servers';

// pairing-demo: an empty network; a wall switch joins 10 s after
// permit-join opens and is set up 2 s later. The simulator joins it only
// once per run, so this runs in one project.
test.use({ baseURL: pairingURL });

test('Add device finds the switch and it appears on Home', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone-chromium', 'the simulator joins the device once per run');
  test.setTimeout(60_000);

  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'No devices yet' })).toBeVisible();
  await page.getByRole('link', { name: 'Add your first device' }).click();

  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Add device');
  await expect(page.getByText('Listening for new devices…')).toBeVisible();
  await expect(page.getByRole('timer')).toHaveText(/^[12]:\d\d$/);
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([]);

  await expect(page.getByText('Ready')).toBeVisible({ timeout: 30_000 });
  await page.getByRole('button', { name: 'Stop' }).click();

  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Home');
  await expect(page.getByRole('button', { name: /On|Off/ })).toHaveCount(1);
});
