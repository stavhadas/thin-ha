import AxeBuilder from '@axe-core/playwright';
import { type APIRequestContext } from '@playwright/test';
import { expect, test } from './test';
import { homeURL } from './servers';

// Linked devices (rule-format §11) on home-50. Tests run one at a time
// (workers: 1); each starts with no links and leaves none behind.
test.use({ baseURL: homeURL });

interface ApiEntity {
  id: string;
  name: string;
  state: unknown;
  attributes: Record<string, unknown>;
}

async function entities(request: APIRequestContext, domain: string): Promise<ApiEntity[]> {
  const res = await request.get(`/api/v1/entities?domain=${domain}`);
  return ((await res.json()) as { entities: ApiEntity[] }).entities;
}

async function clearLinks(request: APIRequestContext) {
  const res = await request.get('/api/v1/links');
  for (const l of ((await res.json()) as { links: { id: string }[] }).links) {
    await request.delete(`/api/v1/links/${l.id}`);
  }
}

async function stateOf(request: APIRequestContext, id: string): Promise<unknown> {
  const res = await request.get(`/api/v1/entities/${id}`);
  return ((await res.json()) as ApiEntity).state;
}

async function command(request: APIRequestContext, id: string, cmd: string) {
  expect(
    (await request.post(`/api/v1/entities/${id}/command`, { data: { command: cmd } })).ok(),
  ).toBe(true);
}

test.beforeEach(async ({ request }) => {
  await clearLinks(request);
});
test.afterEach(async ({ request }) => {
  await clearLinks(request);
});

test('link two switches on the entity page, then unlink', async ({ page, request }) => {
  const [, , a, b] = await entities(request, 'switch');
  if (!a || !b) throw new Error('home-50 needs four switches');
  // home-50 has look-alike plugs; unique names make the picker unambiguous.
  await request.patch(`/api/v1/entities/${a.id}`, { data: { name: 'Link A' } });
  await request.patch(`/api/v1/entities/${b.id}`, { data: { name: 'Link B' } });
  a.name = 'Link A';
  b.name = 'Link B';
  await command(request, a.id, 'turn_off');
  await command(request, b.id, 'turn_off');

  await page.goto(`/#/entity/${a.id}`);
  const section = page.getByRole('region', { name: 'Linked devices' });
  await expect(section.getByText(/Not linked/)).toBeVisible();
  await section.getByRole('button', { name: 'Link with…' }).click();
  await section.getByRole('button', { name: b.name, exact: true }).click();
  await expect(section.getByRole('link', { name: b.name })).toBeVisible();
  await expect(new AxeBuilder({ page }).analyze()).resolves.toHaveProperty('violations', []);

  // Turning one on turns the other on.
  await command(request, a.id, 'turn_on');
  await expect.poll(() => stateOf(request, b.id)).toBe('on');

  // Home marks linked tiles.
  await page.getByRole('link', { name: 'Home', exact: true }).click();
  await expect(page.getByRole('img', { name: 'Linked' }).first()).toBeVisible();

  await page.goto(`/#/entity/${a.id}`);
  await section.getByRole('button', { name: 'Unlink' }).click();
  await page.getByRole('alertdialog').getByRole('button', { name: 'Unlink' }).click();
  await expect(section.getByText(/Not linked/)).toBeVisible();
  await command(request, a.id, 'turn_off');
  await expect.poll(() => stateOf(request, a.id)).toBe('off');
  expect(await stateOf(request, b.id)).toBe('on'); // no longer follows
});

test('control a switch with a button press', async ({ page, request }) => {
  const [, , a] = await entities(request, 'switch');
  const [button] = await entities(request, 'event');
  if (!a || !button) throw new Error('home-50 needs a switch and a button');
  await request.patch(`/api/v1/entities/${button.id}`, { data: { name: 'Link button' } });
  button.name = 'Link button';

  await page.goto(`/#/entity/${a.id}`);
  const section = page.getByRole('region', { name: 'Linked devices' });
  await section.getByRole('button', { name: 'Control with a button…' }).click();
  await section.getByRole('button', { name: button.name, exact: true }).click();
  await section.getByRole('button', { name: 'Button 1 · Single press' }).click();
  await expect(section.getByText(`${button.name} · Button 1 · Single press`)).toBeVisible();

  // The button's page shows what it controls, and can remove it.
  await page.goto(`/#/entity/${button.id}`);
  const controls = page.getByRole('region', { name: 'What this button controls' });
  await expect(controls.getByText(`Button 1 · Single press → ${a.name}`)).toBeVisible();
  await controls.getByRole('button', { name: 'Remove Button 1 · Single press' }).click();
  await expect(controls.getByText(/doesn’t control anything/)).toBeVisible();
});
