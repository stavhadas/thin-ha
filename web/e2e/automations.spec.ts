import AxeBuilder from '@axe-core/playwright';
import { type APIRequestContext, type Locator, type Page } from '@playwright/test';
import { expect, test } from './test';
import { homeURL } from './servers';

// Automations, scenes, helpers and the inbox on home-50 (G-17: every trigger,
// condition and action type is built in the editor). Tests run one at a time;
// each starts with none of them and leaves none behind.
test.use({ baseURL: homeURL });

interface ApiEntity {
  id: string;
  name: string;
  state: unknown;
  attributes: Record<string, unknown>;
}

interface Doc {
  triggers: { type: string }[];
  conditions?: { type: string }[];
  actions: { type: string }[];
}

async function entities(request: APIRequestContext, domain: string): Promise<ApiEntity[]> {
  const res = await request.get(`/api/v1/entities?domain=${domain}`);
  return ((await res.json()) as { entities: ApiEntity[] }).entities;
}

/** An entity of a domain, renamed so that the pickers are unambiguous. */
async function named(
  request: APIRequestContext,
  domain: string,
  name: string,
  index = 0,
  ok: (e: ApiEntity) => boolean = () => true,
): Promise<ApiEntity> {
  const e = (await entities(request, domain)).filter(ok)[index];
  if (!e) throw new Error(`home-50 has no ${domain} #${String(index)}`);
  await request.patch(`/api/v1/entities/${e.id}`, { data: { name } });
  return { ...e, name };
}

async function clear(request: APIRequestContext) {
  const remove = async (path: string, key: string, id: string) => {
    const res = await request.get(path);
    for (const item of ((await res.json()) as Record<string, Record<string, string>[]>)[key] ??
      []) {
      await request.delete(`${path.split('?')[0] ?? path}/${item[id] ?? ''}`);
    }
  };
  await remove('/api/v1/automations', 'automations', 'id');
  await remove('/api/v1/scenes', 'scenes', 'id');
  await remove('/api/v1/helpers', 'helpers', 'entity_id');
  await remove('/api/v1/notifications?limit=200', 'items', 'id');
}

async function stateOf(request: APIRequestContext, id: string): Promise<unknown> {
  const res = await request.get(`/api/v1/entities/${id}`);
  return ((await res.json()) as ApiEntity).state;
}

async function command(request: APIRequestContext, id: string, cmd: string) {
  const res = await request.post(`/api/v1/entities/${id}/command`, { data: { command: cmd } });
  expect(res.ok()).toBe(true);
}

async function saved(request: APIRequestContext): Promise<Doc> {
  const res = await request.get('/api/v1/automations');
  const list = ((await res.json()) as { automations: { document: Doc }[] }).automations;
  const first = list[0];
  if (!first) throw new Error('no automation was saved');
  return first.document;
}

async function axe(page: Page) {
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([]);
}

const block = (page: Page, name: 'When' | 'Only if' | 'Then') =>
  page.getByRole('region', { name: new RegExp(`^${name}`) });

/** Adds a row through the "＋" picker of a list and returns it. */
async function add(list: Locator, button: string, kind: string | RegExp): Promise<Locator> {
  await list.locator(':scope > button', { hasText: button }).click();
  await list.locator(':scope > .au-picker').getByRole('button', { name: kind }).click();
  return list.locator(':scope > ul.au-rows > li').last();
}

const addTrigger = (page: Page, kind: RegExp) => add(block(page, 'When'), 'Add trigger', kind);
const addCondition = (page: Page, kind: RegExp) =>
  add(block(page, 'Only if'), 'Add condition', kind);
const addAction = (page: Page, kind: RegExp) => add(block(page, 'Then'), 'Add action', kind);

const pick = (row: Locator, label: string, option: string) =>
  row.getByRole('combobox', { name: label, exact: true }).first().selectOption({ label: option });

test.beforeEach(async ({ request }) => {
  await clear(request);
});
test.afterEach(async ({ request }) => {
  await clear(request);
});

test('build an automation, fire it and read its last run', async ({ page, request }) => {
  const a = await named(request, 'switch', 'Auto source', 0);
  const b = await named(request, 'switch', 'Auto target', 1);
  await command(request, a.id, 'turn_off');
  await command(request, b.id, 'turn_off');

  await page.goto('/#/automations');
  await expect(page.getByRole('heading', { name: 'No automations yet' })).toBeVisible();
  await axe(page);
  await page.getByRole('link', { name: 'Create your first automation' }).click();

  await page.getByLabel('Name').fill('Follow the source');
  const save = page.getByRole('button', { name: 'Save' });
  await expect(save).toBeDisabled(); // nothing to do yet

  const trigger = await addTrigger(page, /A device changes/);
  await pick(trigger, 'Device', a.name);
  await expect(
    trigger.getByRole('button', { name: 'Auto source becomes on', exact: true }),
  ).toBeVisible();
  const action = await addAction(page, /Control a device/);
  await pick(action, 'Device', b.name);
  await expect(
    action.getByRole('button', { name: 'Turn on Auto target', exact: true }),
  ).toBeVisible();
  await axe(page);

  await save.click();
  await expect(page).toHaveURL(/#\/automation\/aut_/);
  await expect(page.getByText("It hasn't run yet.")).toBeVisible();

  await command(request, a.id, 'turn_on');
  await expect.poll(() => stateOf(request, b.id)).toBe('on');

  await page.getByRole('link', { name: /Last run/ }).click();
  await expect(page.getByText(/Completed/)).toBeVisible();
  await expect(page.getByText('Auto source becomes on')).toBeVisible();
  await expect(page.getByText('Turn on Auto target')).toBeVisible();
  await axe(page);

  // The list shows it and can turn it off; the entity page lists it (FR-24).
  await page.goto('/#/automations');
  await expect(page.getByText('Auto source becomes on → Turn on Auto target')).toBeVisible();
  await page.getByRole('switch', { name: 'Follow the source on' }).uncheck();
  await expect(page.getByText('Off', { exact: true })).toBeVisible();
  await page.emulateMedia({ colorScheme: 'dark' });
  await axe(page);
  await page.goto(`/#/entity/${a.id}`);
  await page.getByRole('link', { name: 'Follow the source' }).click();

  await page.getByRole('button', { name: 'Delete' }).click();
  await page.locator('.st-confirm').getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByRole('heading', { name: 'No automations yet' })).toBeVisible();
});

test('build every trigger, condition and action type', async ({ page, request }) => {
  const sw = await named(request, 'switch', 'Every switch', 0);
  const button = await named(request, 'event', 'Every button');
  const sensor = await named(
    request,
    'sensor',
    'Every sensor',
    0,
    (e) => typeof e.state === 'number',
  );
  await request.post('/api/v1/helpers', {
    data: { version: 1, type: 'toggle', name: 'Guest mode', slug: 'guest_mode', initial: 'off' },
  });
  await request.post('/api/v1/scenes', {
    data: { version: 1, name: 'Evening', targets: [{ entity: sw.id, command: 'turn_off' }] },
  });

  await page.goto('/#/automation/new');
  await page.getByLabel('Name').fill('Everything');

  // Triggers
  let row = await addTrigger(page, /A device changes/);
  await pick(row, 'Device', sw.name);
  await row.getByLabel('For at least', { exact: true }).fill('2');
  row = await addTrigger(page, /A button is pressed/);
  await pick(row, 'Device', button.name);
  row = await addTrigger(page, /At a time/);
  await row.getByLabel('At', { exact: true }).fill('06:45');
  await row.getByRole('button', { name: 'Mon', exact: true }).click();
  row = await addTrigger(page, /At sunrise or sunset/);
  await pick(row, 'Offset', 'Before');
  await row.getByRole('spinbutton', { name: 'Offset' }).fill('30');
  row = await addTrigger(page, /A value goes above or below/);
  await pick(row, 'Device', sensor.name);
  await row.getByLabel('Above', { exact: true }).fill('30');

  // Conditions
  row = await addCondition(page, /A device is in a state/);
  await pick(row, 'Device', sw.name);
  row = await addCondition(page, /A value is above or below/);
  await pick(row, 'Device', sensor.name);
  await row.getByLabel('Below', { exact: true }).fill('90');
  await addCondition(page, /Time of day/);
  await addCondition(page, /Daylight or dark/);
  for (const group of [/All of these/, /Any of these/, /None of these/]) {
    row = await addCondition(page, group);
    const inner = await add(row.locator('.au-form'), 'Add condition', /A device is in a state/);
    await pick(inner, 'Device', sw.name);
  }

  // Actions
  row = await addAction(page, /Control a device/);
  await pick(row, 'Device', sw.name);
  await pick(row, 'Do', 'Turn off');
  row = await addAction(page, /Set a helper/);
  await expect(row.getByRole('button', { name: 'Turn on Guest mode', exact: true })).toBeVisible();
  await addAction(page, /Apply a scene/);
  await addAction(page, /Wait a while/);
  row = await addAction(page, /Wait until/);
  await pick(row.locator('.au-nested'), 'Device', sw.name);
  row = await addAction(page, /Send a notification/);
  await row.getByLabel('Title', { exact: true }).fill('Done at {time}');
  row = await addAction(page, /If \/ otherwise/);
  const lists = row.locator(':scope > .au-form');
  // the three nested lists of an "if": its condition, Then and Otherwise
  await lists.getByRole('button', { name: '＋ Add condition' }).click();
  await lists.getByRole('button', { name: /A device is in a state/ }).click();
  await pick(lists.locator('ul.au-rows > li').last(), 'Device', sw.name);
  await lists.getByRole('button', { name: '＋ Add action' }).first().click();
  await lists.getByRole('button', { name: /Wait a while/ }).click();
  await lists.getByRole('button', { name: '＋ Add action' }).last().click();
  await lists.getByRole('button', { name: /Wait a while/ }).click();
  await axe(page);

  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page).toHaveURL(/#\/automation\/aut_/);

  const doc = await saved(request);
  expect(doc.triggers.map((x) => x.type)).toEqual(['state', 'event', 'time', 'sun', 'numeric']);
  expect(doc.conditions?.map((x) => x.type)).toEqual([
    'state',
    'numeric',
    'time',
    'sun',
    'and',
    'or',
    'not',
  ]);
  expect(doc.actions.map((x) => x.type)).toEqual([
    'command',
    'command',
    'scene',
    'delay',
    'wait',
    'notify',
    'if',
  ]);

  // Reopened, it reads back the same and is still valid.
  await page.reload();
  await expect(
    page.getByRole('button', { name: 'Every switch becomes on for 2 min', exact: true }),
  ).toBeVisible();
  await expect(page.getByRole('button', { name: 'Save' })).toBeEnabled();
});

test('capture a scene and try it', async ({ page, request }) => {
  const a = await named(request, 'switch', 'Scene one', 0);
  const b = await named(request, 'switch', 'Scene two', 1);
  await command(request, a.id, 'turn_on');
  await command(request, b.id, 'turn_off');

  await page.goto('/#/automations/scenes');
  await page.getByRole('link', { name: '＋ New scene' }).first().click();
  await page.getByLabel('Name').fill('Movie night');
  await page.getByRole('checkbox', { name: a.name }).check();
  await page.getByRole('checkbox', { name: b.name }).check();
  await page.getByRole('button', { name: 'Capture' }).click();
  await expect(page.getByText('Turn on Scene one')).toBeVisible();
  await expect(page.getByText('Turn off Scene two')).toBeVisible();
  await axe(page);
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page).toHaveURL(/#\/scene\/scn_/);

  await command(request, a.id, 'turn_off');
  await command(request, b.id, 'turn_on');
  await page.goto('/#/automations/scenes');
  await page.getByRole('button', { name: 'Try it: Movie night' }).click();
  await expect(page.getByText('Done.')).toBeVisible();
  await expect.poll(() => stateOf(request, a.id)).toBe('on');
  await expect.poll(() => stateOf(request, b.id)).toBe('off');
  await axe(page);
});

test('make a toggle and a timer, use them, delete one', async ({ page, request }) => {
  await page.goto('/#/automations/helpers');
  await page.getByRole('button', { name: '＋ Add helper' }).click();
  await page.getByLabel('Name').fill('Guest mode');
  await expect(page.getByText(/toggle\.guest_mode/)).toBeVisible();
  await page.getByRole('button', { name: 'Create' }).click();
  await page.getByRole('switch', { name: 'Guest mode' }).check();
  await expect.poll(() => stateOf(request, 'toggle.guest_mode')).toBe('on');

  await page.getByRole('button', { name: '＋ Add helper' }).click();
  await page.getByLabel('Kind').selectOption('timer');
  await page.getByLabel('Name').fill('Eggs');
  await page.getByRole('button', { name: 'Create' }).click();
  await page.getByRole('button', { name: 'Start' }).click();
  await expect(page.getByRole('button', { name: 'Pause' })).toBeVisible();
  await expect.poll(() => stateOf(request, 'timer.eggs')).toBe('active');
  await axe(page);

  await page.getByRole('button', { name: 'Delete Eggs' }).click();
  await page.getByRole('button', { name: 'Delete helper' }).click();
  await expect(page.getByText('Eggs')).toHaveCount(0);
});

test('a notification reaches the inbox and its badge', async ({ page, request }) => {
  await request.post('/api/v1/automations', {
    data: {
      version: 1,
      name: 'Tell me',
      enabled: true,
      mode: 'single',
      triggers: [{ type: 'time', at: '03:00' }],
      actions: [{ type: 'notify', title: 'From {automation.name}', message: 'Hello' }],
    },
  });

  await page.goto('/#/inbox');
  await expect(page.getByRole('heading', { name: 'Nothing here' })).toBeVisible();
  await page.goto('/#/automations');
  await page.getByRole('link', { name: /Tell me/ }).click();
  await page.getByRole('button', { name: '▶ Run now' }).click();

  const nav = page.getByRole('navigation', { name: 'Main' });
  await expect(nav.getByText('1 unread')).toBeAttached();
  await nav.getByRole('link', { name: /Inbox/ }).click();
  await expect(page.getByText('From Tell me')).toBeVisible();
  await axe(page);
  await page.getByRole('button', { name: 'Mark all read' }).click();
  await expect(nav.getByText('1 unread')).toHaveCount(0);
  await page.getByRole('button', { name: 'Delete: From Tell me' }).click();
  await expect(page.getByRole('heading', { name: 'Nothing here' })).toBeVisible();
});

test('never overwrites a change made somewhere else', async ({ page, request }) => {
  const doc = {
    version: 1,
    name: 'Shared',
    enabled: true,
    mode: 'single',
    triggers: [{ type: 'time', at: '03:00' }],
    actions: [{ type: 'delay', duration: '1s' }],
  };
  const res = await request.post('/api/v1/automations', { data: doc });
  const { id } = (await res.json()) as { id: string };

  await page.goto(`/#/automation/${id}`);
  await expect(page.getByLabel('Name')).toHaveValue('Shared');
  await request.put(`/api/v1/automations/${id}`, { data: { ...doc, name: 'Theirs' } });
  await page.getByLabel('Name').fill('Mine');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('alert').getByText(/Changed somewhere else/)).toBeVisible();
  await page.getByRole('button', { name: 'Reload' }).click();
  await expect(page.getByLabel('Name')).toHaveValue('Theirs');
});
