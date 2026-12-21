const { test, expect } = require('@playwright/test');
const { execFileSync, spawn } = require('node:child_process');
const { once } = require('node:events');
const fs = require('node:fs');
const net = require('node:net');
const os = require('node:os');
const path = require('node:path');

const binary = path.resolve(__dirname, '../../bin/tk');
let directory;
let origin;
let server;

test.beforeAll(async () => {
  const listener = net.createServer().listen(0, '127.0.0.1');
  await once(listener, 'listening');
  const { port } = listener.address();
  await new Promise(resolve => listener.close(resolve));
  origin = `http://127.0.0.1:${port}`;
  directory = fs.mkdtempSync(path.join(os.tmpdir(), 'ticket-browser-'));
  server = spawn(binary, [
    'server', '--db', path.join(directory, 'test.db'),
    '--addr', `127.0.0.1:${port}`, '--url', origin,
  ], { stdio: 'inherit' });
  await expect.poll(async () => {
    try {
      return (await fetch(origin + '/healthz')).status;
    } catch {
      return 0;
    }
  }).toBe(200);
});

test.afterAll(async () => {
  if (server && server.exitCode === null && server.signalCode === null) {
    const exited = once(server, 'exit');
    server.kill('SIGTERM');
    await exited;
  }
  if (directory) fs.rmSync(directory, { recursive: true, force: true });
});

test('the CLI and browser use the same projects and issues', async ({ page }) => {
  await page.goto(origin);
  await expect(page.getByLabel('Username')).toBeFocused();
  await page.getByLabel('Password', { exact: true }).fill('password');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await page.getByLabel('Current password').fill('password');
  const password = 'fixture administrator passphrase';
  await page.getByLabel('New password (at least 15 characters)').fill(password);
  await page.getByLabel('Confirm new password').fill(password);
  await page.getByRole('button', { name: 'Set password', exact: true }).click();
  await page.getByLabel('Password', { exact: true }).fill(password);
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  const avatar = page.getByLabel('Account menu for admin');
  const dialog = page.getByRole('dialog');
  await expect(page.getByText('Live', { exact: true })).toHaveCount(0);
  await avatar.click();
  await page.getByRole('button', { name: 'Profile', exact: true }).click();
  await expect(dialog.getByRole('heading', { name: 'Profile' })).toBeVisible();
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();
  await avatar.click();
  const settings = page.getByRole('button', { name: 'Settings', exact: true });
  await expect(settings).toBeVisible();
  await settings.press('Escape');
  await expect(settings).toBeHidden();
  await expect(avatar).toBeFocused();
  await avatar.click();
  await settings.click();
  await expect(page.getByRole('heading', { name: 'Settings', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Issues', exact: true }).click();
  await page.getByRole('button', { name: 'API tokens', exact: true }).click();
  await page.getByLabel('Token name').fill('Browser test');
  await page.getByRole('button', { name: 'Create token', exact: true }).click();
  const token = await dialog.getByLabel('Token', { exact: true }).inputValue();
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();

  const tk = (args, extraEnv = {}) => execFileSync(binary, args, {
    env: { ...process.env, TICKET_URL: origin, TICKET_TOKEN: token, TICKET_PROJECT: '', ...extraEnv },
    encoding: 'utf8',
  });
  expect(tk(['version']).trim()).toMatch(/^\d+\.\d+\.\d+$/);
  expect(JSON.parse(tk(['health'])).status).toBe('ok');
  expect(JSON.parse(tk(['status'], { TICKET_TOKEN: '' })).authenticated).toBe(false);
  tk(['login']);
  expect(JSON.parse(tk(['whoami'])).accountId).toBe('local-admin');
  expect(JSON.parse(tk(['status'])).authenticated).toBe(true);
  expect(JSON.parse(tk(['user', 'ls']))[0].accountId).toBe('local-admin');
  tk(['project', 'new', 'ALPHA', 'Alpha project']);
  tk(['project', 'new', 'BETA', 'Beta project']);
  expect(tk(['project', 'ls'])).toMatch(/ALPHA\s+Alpha project/);
  expect(JSON.parse(tk(['project', 'get', 'ALPHA'])).key).toBe('ALPHA');
  expect(JSON.parse(tk(['boards'])).values).toHaveLength(4);
  expect(JSON.parse(tk(['dashboards'])).values).toEqual([]);
  tk(['new', 'ALPHA', 'Review the release']);
  tk(['new', 'BETA', 'Check the board']);
  expect(tk(['ls', '-project', 'ALPHA'])).toMatch(/ALPHA-1\s+To Do\s+Review the release/);
  expect(JSON.parse(tk(['search', 'project = ALPHA'])).issues[0].key).toBe('ALPHA-1');
  expect(tk(['count', '-project', 'ALPHA']).trim()).toBe('1');
  tk(['assign', 'ALPHA-1', 'local-admin']);
  expect(JSON.parse(tk(['get', 'ALPHA-1'])).fields.assignee.accountId).toBe('local-admin');
  tk(['unassign', 'ALPHA-1']);
  tk(['update', 'ALPHA-1', '-description', 'Verified through the CLI']);
  expect(JSON.parse(tk(['get', 'ALPHA-1'])).fields.assignee).toBeNull();
  expect(JSON.parse(tk(['history', 'ALPHA-1'])).total).toBeGreaterThan(0);
  tk(['comment', 'BETA-1', 'Latest project before the live refresh']);
  await page.getByRole('button', { name: 'Home', exact: true }).click();
  const projects = page.getByRole('list', { name: 'Projects' }).getByRole('listitem');
  await expect(projects.first()).toContainText('Beta project');

  tk(['comment', 'ALPHA-1', 'Reviewed in the CLI']);
  await expect(projects.first()).toContainText('Alpha project', { timeout: 12000 });
  await projects.first().getByRole('button', { name: 'ALPHA-1 · Review the release' }).click();
  await expect(dialog.getByText('Reviewed in the CLI')).toBeVisible();

  await dialog.getByRole('button', { name: 'Close', exact: true }).click();
  await page.getByRole('button', { name: 'Burndown', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Project burndown' })).toBeVisible();
  await page.getByLabel('Range').selectOption('3h');
  await expect(page.getByLabel('Range')).toBeEnabled();
  await expect(page.locator('.burndown-row button')).toHaveCount(12);
  await page.getByRole('button', { name: 'Hide chart', exact: true }).click();
  await expect(page.locator('#overview-chart')).toBeHidden();
  await page.getByRole('button', { name: 'Show chart', exact: true }).click();
  await expect(page.locator('#overview-chart')).toBeVisible();

  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole('button', { name: 'Quick add', exact: true }).click();
  await dialog.getByLabel('Summary').fill('Captured on a phone');
  await dialog.getByLabel('Project').selectOption('ALPHA');
  await dialog.getByRole('button', { name: 'Create issue', exact: true }).click();
  await expect(projects.first()).toContainText('Captured on a phone');
  expect(JSON.parse(tk(['get', 'ALPHA-2'])).fields.summary).toBe('Captured on a phone');

  tk(['report', 'ALPHA-2', '-status', 'blocked', '-progress', '25', '-blocker', 'Waiting for a review']);
  const readme = path.join(directory, 'README.md');
  fs.writeFileSync(readme, '# Alpha handoff\n\nBring the release notes.');
  tk(['doc', 'ALPHA', readme]);
  await expect(projects.first()).toContainText('1 blocked', { timeout: 12000 });
  await projects.first().getByRole('button', { name: 'README', exact: true }).click();
  await expect(dialog.getByRole('heading', { name: 'Alpha handoff' })).toBeVisible();
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();

  await projects.first().getByRole('button', { name: /ALPHA-2/ }).click();
  await expect(dialog.getByText('Waiting for a review', { exact: true })).toBeVisible();
  await dialog.getByRole('button', { name: 'Archive from activity' }).click();
  await expect(projects.first()).not.toContainText('1 blocked');
  expect(JSON.parse(tk(['get', 'ALPHA-2'])).fields.activityArchived).toBe(true);
  expect(await page.locator('body').evaluate(body => body.scrollWidth)).toBe(390);
  await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(0);
  expect((await page.locator('header.top').boundingBox()).y).toBe(0);

  tk(['transition', 'ALPHA-1', '2']);
  expect(tk(['ls', '-project', 'ALPHA'])).toContain('In Progress');
  tk(['close', 'ALPHA-1']);
  expect(tk(['ls', '-project', 'ALPHA'])).not.toContain('ALPHA-1');
  expect(tk(['ls', '-project', 'ALPHA', '-a'])).toMatch(/ALPHA-1\s+Done\s+Review the release/);
  tk(['reopen', 'ALPHA-1']);
  expect(tk(['ls', '-project', 'ALPHA'])).toContain('ALPHA-1');
  expect(JSON.parse(tk(['request', 'GET', '/rest/api/3/myself'])).accountId).toBe('local-admin');
  tk(['delete', 'BETA-1']);
  expect(tk(['count', '-project', 'BETA']).trim()).toBe('0');
  const first = JSON.parse(tk(['task', '-project', 'ALPHA', '-id', 'browser-report', '-title', 'Browser report'])).values[0];
  const second = JSON.parse(tk(['task', '-project', 'ALPHA', '-id', 'browser-report', '-status', 'blocked', '-progress', '50'])).values[0];
  expect(second.key).toBe(first.key);
  expect(JSON.parse(tk(['task', 'get', '-project', 'ALPHA', '-id', 'browser-report'])).fields.workReport.progress).toBe(50);
  tk(['logout'], { TICKET_TOKEN: '' });
  await avatar.click();
  await page.getByRole('button', { name: 'Sign out', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Sign in to Ticket', exact: true })).toBeVisible();
});
