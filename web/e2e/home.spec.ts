import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';

// The one-light scenario: one dimmable light, off, in no area.
test('Home shows the light and a tap toggles it', async ({ page, request }) => {
  const res = await request.get('/api/v1/entities?domain=light');
  const { entities } = (await res.json()) as { entities: { id: string; name: string }[] };
  const light = entities[0];
  if (!light) throw new Error('no light in the scenario');

  await page.goto('/');
  await expect(page).toHaveTitle('thin-HA');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Home');
  await expect(page.getByRole('heading', { name: 'Unassigned' })).toBeVisible();

  const tile = page.getByRole('button', { name: new RegExp(light.name) });
  const before = await tile.getAttribute('aria-pressed');
  await tile.click();
  const after = before === 'true' ? 'false' : 'true';
  await expect(tile).toHaveAttribute('aria-pressed', after);
  await expect(tile).toContainText(after === 'true' ? /On/ : /Off/);
  await expect(page.getByRole('alert')).toHaveCount(0); // confirmed, not rolled back

  const axe = await new AxeBuilder({ page }).analyze();
  expect(axe.violations).toEqual([]);
});
