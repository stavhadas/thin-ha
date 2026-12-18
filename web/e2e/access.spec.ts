import AxeBuilder from '@axe-core/playwright';
import { type APIRequestContext, type Page, type PlaywrightWorkerArgs } from '@playwright/test';
import { admin } from './servers';
import { expect, onboard, test } from './test';

// Onboarding, login, users and HTTPS (FR-60–FR-65, FR-70). Every test has a
// hub of its own: they lock logins and change users.
test.use({ storageState: { cookies: [], origins: [] } });

async function axe(page: Page) {
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([]);
}

type Playwright = PlaywrightWorkerArgs['playwright'];

const api = (playwright: Playwright, url: string): Promise<APIRequestContext> =>
  playwright.request.newContext({
    baseURL: url,
    extraHTTPHeaders: { Origin: url },
    ignoreHTTPSErrors: true,
    userAgent: 'script', // not the browser's, so the list of logins tells them apart
  });

async function logIn(page: Page, username: string, password: string) {
  await page.getByLabel('Username').fill(username);
  await page.getByLabel('Password').fill(password);
  await page.getByRole('button', { name: 'Log in' }).click();
}

test('onboarding: from a new hub to Home', async ({ page, fresh }) => {
  await page.goto(fresh.url);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Welcome to thin-HA');
  await axe(page);
  await page.getByRole('button', { name: 'Set up a new home' }).click();

  await page.getByLabel('Name', { exact: true }).fill('Ana');
  await expect(page.getByLabel('Username')).toHaveValue('ana');
  await page.getByLabel(/^Password/).fill(admin.password);
  await axe(page);
  await page.getByRole('button', { name: 'Continue' }).click();

  // Reloading goes on where it was.
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Where is your home?');
  await page.reload();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Where is your home?');
  await page.getByLabel('Latitude').fill('52.5');
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect(page.getByRole('alert')).toContainText('both latitude and longitude');
  await page.getByLabel('Longitude').fill('13.4');
  await page.getByLabel('Time zone').selectOption('Europe/Berlin');
  await axe(page);
  await page.getByRole('button', { name: 'Continue' }).click();

  await expect(page.getByText('The Zigbee stick works.')).toBeVisible();
  await axe(page);
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText("You're all set");
  await axe(page);
  await page.getByRole('button', { name: 'Later' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Home');
  await page.reload();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Home');

  await page.goto(`${fresh.url}/#/settings/place`);
  await expect(page.getByLabel('Latitude')).toHaveValue('52.5');
  await expect(page.getByLabel('Time zone')).toHaveValue('Europe/Berlin');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText('Saved.')).toBeVisible();
  await axe(page);
});

test('login, logout and too many attempts', async ({ page, fresh, playwright }) => {
  const ctx = await api(playwright, fresh.url);
  await onboard(ctx);
  await page.goto(`${fresh.url}/#/settings/activity`);
  await expect(page.getByRole('button', { name: 'Log in' })).toBeVisible();
  await axe(page);
  await logIn(page, 'ana', 'not the password');
  await expect(page.getByRole('alert')).toHaveText('Wrong username or password.');
  await axe(page);
  await logIn(page, 'Ana', admin.password);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Activity'); // where it was going

  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  await axe(page);
  await page.getByRole('button', { name: 'Log out Ana' }).click();
  await expect(page.getByRole('button', { name: 'Log in' })).toBeVisible();

  for (let i = 0; i < 10; i++) {
    await ctx.post('/api/v1/auth/login', { data: { username: 'ana', password: 'guess' } });
  }
  await logIn(page, 'ana', admin.password);
  await expect(page.getByRole('alert')).toHaveText('Too many attempts. Try again in 15 min.');
  await ctx.dispose();
});

test('people: a user sees no admin controls, and roles apply at once', async ({
  page,
  browser,
  fresh,
  playwright,
}) => {
  const ctx = await api(playwright, fresh.url);
  await onboard(ctx);
  await page.goto(`${fresh.url}/#/settings/access`);
  await logIn(page, 'ana', admin.password);
  await page.getByRole('button', { name: '＋ Add person' }).click();
  await page.getByLabel('Name', { exact: true }).fill('Ben');
  await page.getByLabel(/^Password/).fill('ben has a password');
  await axe(page);
  await page.getByRole('button', { name: 'Add person', exact: true }).click();
  await expect(page.getByText('Ben can log in now.')).toBeVisible();

  const other = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  const ben = await other.newPage();
  await ben.goto(fresh.url);
  await logIn(ben, 'ben', 'ben has a password');
  await expect(ben.getByRole('button', { name: /light/i }).first()).toBeVisible();
  await expect(ben.getByRole('link', { name: /Add device/ })).toHaveCount(0);
  await ben.goto(`${fresh.url}/#/settings`);
  await expect(ben.getByRole('link', { name: /My account/ })).toBeVisible();
  await expect(ben.getByRole('link', { name: /Rooms/ })).toHaveCount(0);
  await ben.goto(`${fresh.url}/#/settings/access`);
  await expect(ben.getByRole('heading', { name: 'My password' })).toBeVisible();
  await expect(ben.getByRole('heading', { name: 'People' })).toHaveCount(0);
  await axe(ben);
  await ben.goto(`${fresh.url}/#/settings/rooms`);
  await expect(ben.getByText('Only an admin can open this page.')).toBeVisible();
  // The UI only hides things; the hub is what refuses.
  const refused = await ben.evaluate(() =>
    fetch('/api/v1/areas', { method: 'POST', body: '{"name":"x"}' }).then((r) => r.status),
  );
  expect(refused).toBe(403);

  await page.getByRole('button', { name: 'Edit Ben' }).click();
  await axe(page);
  await page.getByLabel('Role').selectOption('admin');
  await expect(ben.getByRole('heading', { level: 1 })).toHaveText('Rooms'); // without a reload

  await page.getByRole('button', { name: 'Delete user' }).click();
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete user' }).click();
  await expect(page.getByRole('button', { name: 'Edit Ben' })).toHaveCount(0);
  await expect(ben.getByRole('button', { name: 'Log in' })).toBeVisible();
  await other.close();
  await ctx.dispose();
});

test('password, logins and API tokens', async ({ page, fresh, playwright }) => {
  const ctx = await api(playwright, fresh.url); // also a login of Ana's
  await onboard(ctx);
  await page.goto(`${fresh.url}/#/settings/access`);
  await logIn(page, 'ana', admin.password);
  await expect(page.getByText('This device')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Log out Unknown device' })).toBeVisible();

  await page.getByRole('button', { name: 'Change password' }).click();
  await page.getByLabel('Current password').fill('wrong');
  await page.getByLabel(/^Password/).fill('a new password');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('alert')).toHaveText('The current password is wrong.');
  await axe(page);
  await page.getByLabel('Current password').fill(admin.password);
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText('Password changed.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Log out Unknown device' })).toHaveCount(0);
  expect((await ctx.get('/api/v1/auth/me')).status()).toBe(401);

  await page.getByLabel('New token name').fill('Script');
  await page.getByRole('button', { name: 'Create token' }).click();
  const secret = (await page.locator('code').textContent()) ?? '';
  expect(secret).toMatch(/^thha_/);
  await axe(page);
  const script = await playwright.request.newContext({
    extraHTTPHeaders: { Authorization: `Bearer ${secret}` },
  });
  expect((await script.get(`${fresh.url}/api/v1/users`)).status()).toBe(200);
  await page.reload();
  await expect(page.getByRole('button', { name: 'Revoke Script' })).toBeVisible();
  await expect(page.getByText(secret)).toHaveCount(0); // shown only once
  await page.getByRole('button', { name: 'Revoke Script' }).click();
  await page.getByRole('button', { name: 'Revoke token' }).click();
  await expect(page.getByRole('button', { name: 'Revoke Script' })).toHaveCount(0);
  expect((await script.get(`${fresh.url}/api/v1/users`)).status()).toBe(401);
  await script.dispose();
  await ctx.dispose();
});

test.describe('HTTPS', () => {
  test.use({ ignoreHTTPSErrors: true });

  test('the certificate page, and plain HTTP leads to HTTPS', async ({
    page,
    secure,
    playwright,
  }) => {
    const ctx = await api(playwright, secure.https);
    await onboard(ctx);
    await page.goto(`${secure.url}/#/settings/https`);
    expect(new URL(page.url()).protocol).toBe('https:');
    await logIn(page, 'ana', admin.password);
    await expect(page.getByText('Made by this hub')).toBeVisible();
    await expect(page.getByText(/thin-ha\.local/).first()).toBeVisible();
    await axe(page);
    const link = await page
      .getByRole('link', { name: 'Download certificate' })
      .getAttribute('href');
    expect(await (await ctx.get(link ?? '')).text()).toContain('BEGIN CERTIFICATE');

    const file = (name: string) => ({ name, mimeType: 'text/plain', buffer: Buffer.from('x') });
    await page.getByLabel('Certificate', { exact: true }).setInputFiles(file('a.pem'));
    await page.getByLabel('Private key').setInputFiles(file('b.pem'));
    await page.getByRole('button', { name: 'Upload' }).click();
    await expect(page.getByRole('alert')).toHaveText('This is not a PEM file.');

    await page.getByLabel('Allow plain HTTP').check();
    await expect
      .poll(async () => (await ctx.get(`${secure.url}/`, { maxRedirects: 0 })).status())
      .toBe(200);
    await ctx.dispose();
  });
});
