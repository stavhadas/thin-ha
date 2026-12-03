import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';

test('the app loads, shows the core version and has no axe violations', async ({ page }) => {
  await page.goto('/');
  await expect(page).toHaveTitle('thin-HA');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('thin-HA');
  await expect(page.getByText(/^Version \d+\.\d+\.\d+/)).toBeVisible();

  const axe = await new AxeBuilder({ page }).analyze();
  expect(axe.violations).toEqual([]);
});
