import AxeBuilder from '@axe-core/playwright';
import { type APIRequestContext } from '@playwright/test';
import { expect, test } from './test';
import { homeURL } from './servers';

// Lights a door controls (ux.md §3) on home-50. The rule itself is tested in
// internal/automation and internal/testkit; this is the form.
test.use({ baseURL: homeURL });

interface ApiEntity {
  id: string;
  name: string;
  attributes: Record<string, unknown>;
  device_class?: string | null;
}
interface Rule {
  id: string;
  document: { name: string; conditions: unknown[]; actions: { until?: { for?: string } }[] };
}

async function rules(request: APIRequestContext): Promise<Rule[]> {
  const res = await request.get('/api/v1/automations');
  return ((await res.json()) as { automations: Rule[] }).automations.filter((a) =>
    a.document.name.startsWith('E2E door'),
  );
}

async function clear(request: APIRequestContext) {
  for (const r of await rules(request)) await request.delete(`/api/v1/automations/${r.id}`);
}

async function named(request: APIRequestContext, domain: string, name: string, n: number) {
  const res = await request.get(`/api/v1/entities?domain=${domain}`);
  const list = ((await res.json()) as { entities: ApiEntity[] }).entities.filter(
    (e) => domain !== 'binary_sensor' || e.device_class === 'contact',
  );
  const e = list[n];
  if (!e) throw new Error(`home-50 needs more ${domain} entities`);
  await request.patch(`/api/v1/entities/${e.id}`, { data: { name } });
  return e.id;
}

test.beforeEach(async ({ request }) => {
  await clear(request);
});
test.afterEach(async ({ request }) => {
  await clear(request);
});

test('a door turns on a light: add, edit and remove', async ({ page, request }) => {
  const door = await named(request, 'binary_sensor', 'E2E door', 0);
  const light = await named(request, 'switch', 'E2E lamp', 3);

  await page.goto(`/#/entity/${light}`);
  const section = page.getByRole('region', { name: 'Turn on with a door' });
  await section.getByRole('button', { name: 'Choose a door…' }).click();
  await section.getByRole('button', { name: 'E2E door', exact: true }).click();
  const hold = section.getByRole('spinbutton', { name: 'Keep on after closing' });
  await expect(hold).toHaveValue('5');
  await expect(new AxeBuilder({ page }).analyze()).resolves.toHaveProperty('violations', []);
  await hold.fill('1000');
  await expect(section.getByRole('alert')).toHaveText('Choose at most 12 hours.');
  await expect(section.getByRole('button', { name: 'Save' })).toBeDisabled();
  await hold.fill('10');
  await section.getByRole('button', { name: 'Save' }).click();
  await expect(section.getByText('On while E2E door is open, then 10 min')).toBeVisible();
  // one door per light
  await expect(section.getByRole('button', { name: 'Choose a door…' })).toHaveCount(0);
  const [saved] = await rules(request);
  expect(saved?.document.name).toBe('E2E door → E2E lamp');
  expect(saved?.document.conditions).toHaveLength(1);

  // The door's page shows it too, and edits it.
  await page.goto(`/#/entity/${door}`);
  const controls = page.getByRole('region', { name: 'Lights this door controls' });
  await expect(controls.getByText('E2E lamp: on while open, then 10 min')).toBeVisible();
  await controls.getByRole('button', { name: 'Control a light…' }).click();
  await expect(controls.getByRole('button', { name: 'E2E lamp', exact: true })).toHaveCount(0);
  await controls.getByRole('button', { name: 'Cancel' }).click();
  await controls.getByRole('button', { name: 'Edit E2E lamp' }).click();
  await controls.getByRole('spinbutton', { name: 'Keep on after closing' }).fill('0');
  await controls.getByRole('button', { name: 'Save' }).click();
  await expect(controls.getByText('E2E lamp: on while open', { exact: true })).toBeVisible();
  expect((await rules(request))[0]?.document.actions[1]?.until?.for).toBeUndefined();
  await expect(new AxeBuilder({ page }).analyze()).resolves.toHaveProperty('violations', []);

  await controls.getByRole('button', { name: 'Remove E2E lamp' }).click();
  await page.getByRole('alertdialog').getByRole('button', { name: 'Remove' }).click();
  await expect(controls.getByText(/doesn’t control a light yet/)).toBeVisible();
  expect(await rules(request)).toEqual([]);
});

test('only when dark needs a location', async ({ page, request }) => {
  await named(request, 'binary_sensor', 'E2E door', 0);
  const light = await named(request, 'switch', 'E2E lamp', 3);
  const place = (latitude: number, longitude: number) =>
    request.patch('/api/v1/settings', { data: { location: { latitude, longitude } } });
  const before = (await (await request.get('/api/v1/settings')).json()) as {
    location: { latitude: number; longitude: number };
  };
  try {
    await place(0, 0);
    await page.goto(`/#/entity/${light}`);
    const section = page.getByRole('region', { name: 'Turn on with a door' });
    const open = async () => {
      await section.getByRole('button', { name: 'Choose a door…' }).click();
      await section.getByRole('button', { name: 'E2E door', exact: true }).click();
    };
    const dark = section.getByRole('checkbox', { name: 'Only when dark' });
    await open();
    await expect(dark).toBeDisabled();
    await expect(section.getByRole('link', { name: 'Location and time' })).toBeVisible();
    await section.getByRole('button', { name: 'Cancel' }).click();

    await place(52.52, 13.4);
    await open();
    await expect(dark).toBeEnabled();
    await dark.check();
    await section.getByRole('button', { name: 'Save' }).click();
    await expect(section.getByText('Only when dark')).toBeVisible();
    expect((await rules(request))[0]?.document.conditions).toHaveLength(2);
  } finally {
    await place(before.location.latitude, before.location.longitude);
  }
});
