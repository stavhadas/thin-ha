import AxeBuilder from '@axe-core/playwright';
import { type APIRequestContext, type Page } from '@playwright/test';
import { expect, test } from './test';
import { homeURL } from './servers';

// home-50: every device class (testing.md §5.2). Every project shares one
// core, so each test brings its entity to a known state first.
test.use({ baseURL: homeURL });

interface ApiEntity {
  id: string;
  name: string;
  domain: string;
  device_id: string | null;
  device_class?: string | null;
  state: unknown;
  attributes: Record<string, unknown>;
}

async function entities(request: APIRequestContext, domain: string): Promise<ApiEntity[]> {
  const res = await request.get(`/api/v1/entities?domain=${domain}&include_hidden=true`);
  return ((await res.json()) as { entities: ApiEntity[] }).entities;
}

async function first(
  request: APIRequestContext,
  domain: string,
  ok: (e: ApiEntity) => boolean = () => true,
): Promise<ApiEntity> {
  const e = (await entities(request, domain)).find(ok);
  if (!e) throw new Error(`no ${domain} in home-50`);
  return e;
}

async function command(request: APIRequestContext, id: string, cmd: string, params = {}) {
  const res = await request.post(`/api/v1/entities/${id}/command`, {
    data: { command: cmd, params },
  });
  expect(res.ok()).toBe(true);
}

const hero = (page: Page) => page.locator('[aria-live="polite"]').first();

async function axe(page: Page) {
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([]);
}

test('a colour light: on, brightness and colour', async ({ page, request }) => {
  const light = await first(
    request,
    'light',
    (e) => (e.attributes.supported_color_modes as string[] | undefined)?.includes('rgb') ?? false,
  );
  await command(request, light.id, 'turn_off');
  await page.goto(`/#/entity/${light.id}`);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(light.name);
  await expect(hero(page)).toHaveText('Off');

  await page.getByRole('button', { name: 'Turn on' }).click();
  await expect(hero(page)).toHaveText(/^On/);
  await page.getByRole('slider', { name: /Brightness/ }).fill('40');
  await expect(hero(page)).toHaveText('On · 40%');
  await page.getByRole('button', { name: 'Red' }).click();
  await expect(page.getByRole('alert')).toHaveCount(0);
  await axe(page);
});

test('a cover opens and closes', async ({ page, request }) => {
  const cover = await first(request, 'cover');
  await command(request, cover.id, 'open');
  await page.goto(`/#/entity/${cover.id}`);
  await expect(hero(page)).toHaveText('Open');
  await page.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(hero(page)).toHaveText('Closed');
  await page.getByRole('button', { name: 'Open', exact: true }).click();
  await expect(hero(page)).toHaveText('Open');
  await axe(page);
});

test('a thermostat target and mode', async ({ page, request }) => {
  const trv = await first(request, 'climate');
  await command(request, trv.id, 'set_mode', { mode: 'heat' });
  await command(request, trv.id, 'set_temperature', { temperature: 20 });
  await page.goto(`/#/entity/${trv.id}`);
  await expect(hero(page)).toHaveText('Heat · 20 °C');
  await page.getByRole('button', { name: 'Warmer' }).click();
  await expect(hero(page)).toHaveText(/^Heat · 20\.5 °C$/);
  // any temperature in one gesture, and quick presses add up
  await page.getByRole('slider', { name: 'Target' }).fill('25');
  await expect(hero(page)).toHaveText('Heat · 25 °C');
  for (let i = 0; i < 4; i++) await page.getByRole('button', { name: 'Warmer' }).click();
  await expect(hero(page)).toHaveText('Heat · 27 °C');
  const target = async () =>
    (await entities(request, 'climate')).find((e) => e.id === trv.id)?.attributes
      .target_temperature;
  await expect.poll(target).toBe(27);
  await axe(page);
  await page.getByRole('button', { name: 'Off', exact: true }).click();
  await expect(hero(page)).toHaveText('Off');
  await axe(page);
});

test('a thermostat on Home: highlighted while on, with − and +', async ({ page, request }) => {
  const trv = await first(request, 'climate');
  await command(request, trv.id, 'set_mode', { mode: 'heat' });
  await command(request, trv.id, 'set_temperature', { temperature: 20 });
  await page.goto('/');
  const tile = page.locator(`a.tile[href="#/entity/${trv.id}"]`);
  await expect(tile).toContainText('Heat · 20 °C');
  await expect(tile).toHaveClass(/\bon\b/);
  // by its tile: devices can share a name
  const warmer = page
    .locator('.cell', { has: tile })
    .getByRole('button', { name: `Warmer: ${trv.name}`, exact: true });
  await warmer.click();
  await warmer.click();
  await expect(tile).toContainText('Heat · 21 °C');
  await axe(page);
  await page.emulateMedia({ colorScheme: 'dark' });
  await axe(page);
  await command(request, trv.id, 'set_mode', { mode: 'off' });
  await expect(tile).not.toHaveClass(/\bon\b/);
  await expect(warmer).toHaveCount(0);
});

test('a lock asks before unlocking', async ({ page, request }) => {
  const lock = await first(request, 'lock');
  await command(request, lock.id, 'lock');
  await page.goto(`/#/entity/${lock.id}`);
  await expect(hero(page)).toHaveText('Locked');
  await page.getByRole('button', { name: 'Unlock' }).click();
  const dialog = page.getByRole('alertdialog');
  await expect(dialog).toContainText(`Unlock ${lock.name}?`);
  await axe(page);
  await dialog.getByRole('button', { name: 'Unlock' }).click();
  await expect(hero(page)).toHaveText('Unlocked');
  await page.getByRole('button', { name: 'Lock', exact: true }).click();
  await expect(hero(page)).toHaveText('Locked');
});

test('a sensor shows its value and history graph', async ({ page, request }) => {
  const temp = await first(request, 'sensor', (e) => e.device_class === 'temperature');
  await page.goto(`/#/entity/${temp.id}`);
  await expect(hero(page)).toHaveText(/°C$/);
  await expect(page.getByRole('img', { name: 'History graph' }).locator('canvas')).toBeVisible();
  await page.getByRole('button', { name: '6 h' }).click();
  await expect(page.getByRole('button', { name: '6 h' })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('heading', { name: 'Recent' })).toBeVisible();
  await axe(page);
});

test('Home links non-toggle tiles to their page', async ({ page, request }) => {
  const cover = await first(request, 'cover');
  await page.goto('/');
  await page
    .getByRole('link', { name: new RegExp(cover.name) })
    .first()
    .click();
  await expect(page).toHaveURL(new RegExp(`#/entity/${cover.id.replace(/\./g, '\\.')}$`));
  await page.goto('/');
  const sw = await first(request, 'switch');
  const more = page.locator(`a[href="#/entity/${sw.id}"]`).first();
  await expect(more).toHaveAttribute('aria-label', `Details: ${sw.name}`);
  await more.click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(sw.name);
});

test('rename and favorite an entity', async ({ page, request }, info) => {
  const sw = (await entities(request, 'switch'))[1];
  if (!sw) throw new Error('no second switch');
  const name = `Lamp ${info.project.name}`;
  await page.goto(`/#/entity/${sw.id}`);
  await page.getByRole('button', { name: 'Rename' }).click();
  await page.getByLabel('Name').fill(name);
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(name);

  const fav = page.getByRole('switch', { name: 'Show in Favorites' });
  if (!(await fav.isChecked())) await fav.click();
  await expect(fav).toBeChecked();
  await page.getByRole('link', { name: 'Home', exact: true }).click();
  const favs = page.getByRole('region', { name: 'Favorites' });
  await expect(favs.getByRole('button', { name: new RegExp(name) })).toBeVisible();
});

test('dark mode passes axe', async ({ page, request }) => {
  await page.emulateMedia({ colorScheme: 'dark' });
  const light = await first(request, 'light');
  for (const url of ['/', `/#/entity/${light.id}`, '/#/settings', '/#/settings/devices']) {
    await page.goto(url);
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
    await axe(page);
  }
});
