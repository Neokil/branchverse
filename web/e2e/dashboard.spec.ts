import { readFileSync } from 'node:fs';

import AxeBuilder from '@axe-core/playwright';
import { expect, test, type APIRequestContext, type Page } from '@playwright/test';

import { appPort, appUrl, githubUrl, paths } from './fixtures/environment';

const initialState = JSON.parse(readFileSync(paths.state, 'utf8')) as {
  pulls: { number: number; title: string; branch: string; sha: string }[];
};

async function setRepository(request: APIRequestContext, changes: object) {
  const response = await request.put(`${githubUrl}/_state`, {
    data: { ...initialState, ...changes },
  });
  expect(response.ok()).toBe(true);
}

function card(page: Page, name: string) {
  return page.getByRole('article', { name, exact: true });
}

function dockerCalls() {
  return readFileSync(paths.dockerCalls, 'utf8');
}

test.beforeEach(async ({ page, request }) => {
  await setRepository(request, {});
  await page.goto('/');
  await expect(card(page, 'feature-login')).toContainText('Running');
});

test('lists the persistent previews and every pull request', async ({ page }) => {
  await expect(page.getByRole('article')).toHaveCount(7);
  await expect(page.getByRole('article').getByRole('heading')).toHaveText([
    'latest',
    'edge',
    'retired',
    'staging',
    'noimage',
    'broken',
    'feature-login',
  ]);
  await expect(card(page, 'latest')).toContainText('v1.0.0');
  await expect(card(page, 'latest')).not.toContainText('built from');
  await expect(card(page, 'feature-login')).toContainText('built from 1111111, up to date');
  await expect(card(page, 'edge')).toContainText('built from 0000000, not the latest commit');
  await expect(card(page, 'edge')).toContainText('Running');
  await expect(card(page, 'staging')).toContainText('Persistent branch');
  await expect(card(page, 'staging')).toContainText('Running');
  await expect(card(page, 'retired')).toContainText('The branch "retired" does not exist.');
  await expect(card(page, 'noimage')).toContainText('Waiting for the image tagged "noimage"');
  await expect(card(page, 'broken')).toContainText('Failed');
  await expect(card(page, 'broken')).toContainText('unhealthy');
  await expect(
    card(page, 'feature-login').getByRole('link', { name: 'feature-login' }),
  ).toHaveAttribute('href', 'http://feature-login.localhost');
  await expect(card(page, 'noimage').getByRole('link', { name: 'noimage' })).toHaveCount(0);
});

test('shows logs and is operable with the keyboard', async ({ page }) => {
  const button = page.getByRole('button', { name: 'Logs of feature-login' });
  await button.focus();
  await page.keyboard.press('Enter');

  const dialog = page.getByRole('dialog', { name: 'Logs of feature-login' });
  await expect(dialog.getByLabel('Log output')).toContainText('bv-feature-login listening');
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  await expect(button).toBeFocused();
});

test('stops, starts and restarts a preview', async ({ page }) => {
  const feature = card(page, 'feature-login');
  const called = (command: string) =>
    new RegExp(`--project-name bv-feature-login .*${command}`).test(dockerCalls());

  await page.getByRole('button', { name: 'Stop feature-login' }).click();
  await expect(feature).toContainText('Stopped');
  expect(called('stop')).toBe(true);
  await expect(feature.getByRole('link', { name: 'feature-login' })).toHaveCount(0);
  const stopped = await page.goto(`http://feature-login.localhost:${appPort}/`);
  expect(stopped?.status()).toBe(503);
  await expect(page.getByRole('heading', { name: 'Preview stopped' })).toBeVisible();
  await page.goto('/');

  await page.getByRole('button', { name: 'Start feature-login' }).click();
  await expect(feature).toContainText('Running');

  expect(called('--force-recreate')).toBe(false);
  await page.getByRole('button', { name: 'Restart feature-login' }).click();
  await expect.poll(() => called('--force-recreate')).toBe(true);
  await expect(page.getByRole('button', { name: 'Restart feature-login' })).toBeEnabled();
  await expect(feature).toContainText('Running');
});

test('deletes one preview after confirmation and creates it again', async ({ page }) => {
  const button = page.getByRole('button', { name: 'Delete feature-login' });
  const removed = () => /--project-name bv-feature-login .*down --volumes/.test(dockerCalls());

  await button.click();
  await page.getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByRole('dialog')).toBeHidden();
  expect(removed()).toBe(false);

  await button.click();
  await page.getByRole('button', { name: 'Delete preview' }).click();
  await expect(page.getByRole('dialog')).toBeHidden();
  await expect.poll(removed).toBe(true);
  await expect(card(page, 'feature-login')).toContainText('Running');
  await expect(button).toBeEnabled();
  expect(dockerCalls()).not.toMatch(/--project-name bv-edge .*down/);
});

test('follows opened and closed pull requests', async ({ page, request }) => {
  await setRepository(request, {
    pulls: [{ number: 9, title: 'Brand new', branch: 'brand-new', sha: '9999999ffff' }],
  });

  await expect(card(page, 'brand-new')).toContainText('Running');
  await expect(card(page, 'feature-login')).toHaveCount(0);
  await expect(page.getByRole('article')).toHaveCount(5);
});

test('keeps previews while GitHub fails and recovers', async ({ page, request }) => {
  await setRepository(request, { failing: true });
  await expect(page.getByRole('alert')).toContainText('previews are not being updated');
  await expect(card(page, 'feature-login')).toContainText('Running');

  await setRepository(request, {});
  await expect(page.getByRole('alert')).toBeHidden();
});

test('reports an unreachable server and recovers', async ({ page }) => {
  await page.route('**/api/previews', (route) => route.abort());
  await expect(page.getByRole('alert')).toContainText('could not be reached');
  await expect(card(page, 'feature-login')).toBeVisible();

  await page.unroute('**/api/previews');
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('alert')).toBeHidden();
});

test('explains preview addresses that cannot be served', async ({ page }) => {
  const waiting = await page.goto(`http://noimage.localhost:${appPort}/`);
  expect(waiting?.status()).toBe(503);
  await expect(page.getByRole('heading', { name: 'Preview not ready' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Go to the overview' })).toBeVisible();
});

test('says nothing about unknown addresses', async ({ page }) => {
  const response = page.waitForResponse(`http://nothing.localhost:${appPort}/`);
  // A browser shows its own error page for an empty answer, which fails the navigation.
  await page.goto(`http://nothing.localhost:${appPort}/`).catch(() => null);
  const unknown = await response;
  expect(unknown.status()).toBe(404);
  expect(unknown.headers()['content-length']).toBe('0');
});

test('manages the API key with which a branch is refreshed', async ({ page, request }) => {
  const refresh = (key: string, branch: string) =>
    request.post(`${appUrl}/api/hooks/refresh`, {
      params: { branch },
      headers: { 'X-API-Key': key },
    });

  await page.getByRole('button', { name: 'API key' }).click();
  const dialog = page.getByRole('dialog', { name: 'API key' });
  await dialog.getByRole('button', { name: /Generate key|Replace key/ }).click();
  const key = await dialog.getByLabel('New API key').inputValue();

  const accepted = await refresh(key, 'feature/login');
  expect(accepted.status()).toBe(202);
  expect(await accepted.json()).toEqual({
    previews: [{ name: 'feature-login', url: 'http://feature-login.localhost' }],
  });
  expect((await refresh(key, 'nothing')).status()).toBe(404);
  expect((await refresh('bv_wrong', 'feature/login')).status()).toBe(401);

  // The key is only shown once.
  await dialog.getByRole('button', { name: 'Close' }).click();
  await page.getByRole('button', { name: 'API key' }).click();
  await expect(dialog).toContainText('A key was created');
  await expect(dialog.getByLabel('New API key')).toHaveCount(0);

  await dialog.getByRole('button', { name: 'Revoke key' }).click();
  await expect(dialog).toContainText('There is no key yet.');
  expect((await refresh(key, 'feature/login')).status()).toBe(401);
});

test('refuses an action sent by a preview', async ({ page }) => {
  // A page on a preview subdomain stands in for malicious preview code.
  await page.goto(`http://noimage.localhost:${appPort}/`);
  const sent = page.waitForResponse((response) => response.url().endsWith('/edge/delete'));
  await page.evaluate(async (port) => {
    await fetch(`http://localhost:${port}/api/previews/edge/delete`, {
      method: 'POST',
      mode: 'no-cors',
    });
  }, appPort);
  expect((await sent).status()).toBe(403);
});

for (const colorScheme of ['light', 'dark'] as const) {
  test(`has no accessibility violations in ${colorScheme} mode`, async ({ page }) => {
    await page.emulateMedia({ colorScheme });
    expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([]);

    await page.getByRole('button', { name: 'Logs of feature-login' }).click();
    await expect(page.getByLabel('Log output')).toBeVisible();
    expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([]);

    await page.getByRole('button', { name: 'Close' }).click();
    await page.getByRole('button', { name: 'API key' }).click();
    await page.getByRole('button', { name: /Generate key|Replace key/ }).click();
    await expect(page.getByLabel('New API key')).toBeVisible();
    expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([]);
  });
}

test('fits a narrow screen', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  const overflow = () =>
    page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  expect(await overflow()).toBeLessThanOrEqual(0);

  await page.getByRole('button', { name: 'Logs of feature-login' }).click();
  await expect(page.getByLabel('Log output')).toBeVisible();
  expect(await overflow()).toBeLessThanOrEqual(0);
  await expect(page.getByRole('button', { name: 'Close' })).toBeInViewport();

  await page.getByRole('button', { name: 'Close' }).click();
  await page.getByRole('button', { name: 'API key' }).click();
  await page.getByRole('button', { name: /Generate key|Replace key/ }).click();
  await expect(page.getByLabel('New API key')).toBeVisible();
  expect(await overflow()).toBeLessThanOrEqual(0);
});
