// Smoke test of the dashboard (ADR 0023): runs the dev server (web/devserver,
// in-memory data, token "demo") and checks the page in a real Chromium.
// Usage: pnpm run smoke   (needs Go, and: pnpm exec playwright install chromium)
// SMOKE_SCREENSHOTS=<dir> also saves screenshots there.
import { spawn } from 'node:child_process';
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { chromium } from 'playwright';

const PORT = 18481;
const URL = `http://localhost:${PORT}/v1/tenants/demo/dashboard/`;
const shots = process.env.SMOKE_SCREENSHOTS;
const failures = [];

function check(condition, message) {
  console.log(`${condition ? '✓' : '✗'} ${message}`);
  if (!condition) failures.push(message);
}

async function waitForServer() {
  for (let i = 0; i < 120; i++) {
    try {
      if ((await fetch(URL)).ok) return;
    } catch {
      // not listening yet
    }
    await new Promise((resolve) => setTimeout(resolve, 500));
  }
  throw new Error('dev server not ready within 60s');
}

async function shot(page, name) {
  if (!shots) return;
  mkdirSync(shots, { recursive: true });
  await page.screenshot({ path: join(shots, `${name}.png`), fullPage: true });
}

const server = spawn(
  'go',
  ['run', './web/devserver', '-addr', `127.0.0.1:${PORT}`, '-every', '500ms'],
  {
    stdio: ['ignore', 'inherit', 'inherit'],
    detached: true
  }
);
const browser = await chromium.launch();
try {
  await waitForServer();
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  context.setDefaultTimeout(5000);
  const page = await context.newPage();
  page.on('pageerror', (error) => failures.push(`page error: ${error.message}`));
  page.on('console', (msg) => {
    // The 401 of the first summary read is expected: it shows the sign-in form.
    if (msg.type() === 'error' && !msg.text().includes('401'))
      failures.push(`console: ${msg.text()}`);
  });

  await page.goto(URL);
  await page.getByRole('heading', { name: 'Sign in' }).waitFor();
  check(
    await page.getByLabel('Token').evaluate((el) => el === document.activeElement),
    'sign-in: the token field has focus'
  );
  await shot(page, 'sign-in');

  await page.getByLabel('Token').fill('wrong');
  await page.getByRole('button', { name: 'Sign in' }).click();
  await page.getByRole('alert').filter({ hasText: 'not valid' }).waitFor();
  check(true, 'sign-in: an invalid token is refused with a message');

  await page.getByLabel('Token').fill('demo');
  await page.keyboard.press('Enter');
  await page.getByRole('heading', { name: 'Commits', exact: true }).waitFor();
  const cookies = await context.cookies();
  check(
    cookies.length === 1 &&
      cookies[0].httpOnly &&
      cookies[0].secure &&
      cookies[0].sameSite === 'Strict',
    'sign-in: an HttpOnly, Secure, SameSite=Strict cookie holds the session'
  );
  check(
    (await page.locator('[data-ref="tenant"]').textContent()) === 'demo',
    'summary: tenant shown'
  );
  const total7 = Number(
    (await page.locator('[data-ref="total"]').textContent()).replace(/\D/g, '')
  );
  check(total7 > 0, `summary: ${total7} commits in 7 days`);
  check((await page.locator('[data-ref="rules"] tr').count()) === 3, 'summary: findings by rule');
  check(
    (await page.locator('[data-ref="repos"] tr').count()) === 5,
    'summary: repositories, personal and local as groups'
  );
  check((await page.locator('.feed > li').count()) === 50, 'feed: the latest 50 commits');

  await page.locator('.live[data-state="live"]').waitFor();
  check(true, 'feed: the stream is live');
  await page.locator('.feed > li.new').first().waitFor();
  check(true, 'feed: a live commit arrives');
  await shot(page, 'dashboard');

  await page.getByLabel('Period').selectOption('30');
  await page.waitForURL(/days=30/);
  await page.waitForFunction(
    (before) =>
      Number(document.querySelector('[data-ref="total"]').textContent.replace(/\D/g, '')) > before,
    total7
  );
  check(true, 'filters: 30 days reads a longer period and is kept in the URL');

  await page.getByLabel('Source').selectOption('scriptrunner-commit-check');
  await page.waitForURL(/source=scriptrunner-commit-check/);
  await page.waitForFunction(() =>
    [...document.querySelectorAll('.feed .source')].every((el) =>
      el.textContent.startsWith('scriptrunner-commit-check')
    )
  );
  check(true, 'filters: one source only');

  await page.emulateMedia({ colorScheme: 'dark', reducedMotion: 'reduce' });
  await shot(page, 'dashboard-dark');
  await page.setViewportSize({ width: 390, height: 844 });
  const overflow = await page.evaluate(() =>
    [...document.querySelectorAll('body *')]
      .filter((el) => el.getBoundingClientRect().right > window.innerWidth + 1)
      .slice(0, 3)
      .map(
        (el) => `${el.tagName.toLowerCase()}.${el.className} ${el.textContent.trim().slice(0, 40)}`
      )
  );
  check(
    overflow.length === 0,
    `layout: no horizontal scroll on a phone${overflow.length ? ` (${overflow.join('; ')})` : ''}`
  );
  await shot(page, 'dashboard-phone');

  await page.getByRole('button', { name: 'Sign out' }).click();
  await page.getByRole('heading', { name: 'Sign in' }).waitFor();
  await page.reload();
  await page.getByRole('heading', { name: 'Sign in' }).waitFor();
  check((await context.cookies()).length === 0, 'sign-out: the session cookie is gone');
} catch (err) {
  failures.push(err.message);
} finally {
  await browser.close();
  process.kill(-server.pid);
}

if (failures.length) {
  console.error(`\n${failures.length} failure(s):\n- ${failures.join('\n- ')}`);
  process.exit(1);
}
console.log('\nall dashboard checks passed');
