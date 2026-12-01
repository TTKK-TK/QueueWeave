import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { spawn, spawnSync } from 'node:child_process';
import { once } from 'node:events';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('../', import.meta.url));
const { chromium } = createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE || 'playwright');
let scratch, server, browser;
async function base() {
  if (process.env.QUEUEWEAVE_TEST_URL) return process.env.QUEUEWEAVE_TEST_URL;
  scratch = await mkdtemp(join(tmpdir(), 'queueweave-test-'));
  const exe = join(scratch, process.platform === 'win32' ? 'server.exe' : 'server');
  const build = spawnSync(process.env.GO_BIN || 'go', ['build', '-o', exe, './cmd/serve'], {
    cwd: root,
    encoding: 'utf8',
    windowsHide: true,
  });
  if (build.error || build.status !== 0) throw Error(build.error?.message || build.stderr);
  server = spawn(exe, ['-port', '0'], {
    cwd: root,
    stdio: ['ignore', 'pipe', 'pipe'],
    windowsHide: true,
  });
  const [message] = await once(server.stdout, 'data', { signal: AbortSignal.timeout(15000) });
  return String(message).match(/http:\/\/127\.0\.0\.1:\d+/)[0];
}
async function download(page, button) {
  const pending = page.waitForEvent('download');
  await button.click();
  const file = await pending;
  return readFile(await file.path(), 'utf8');
}
try {
  const url = await base();
  browser = await chromium.launch({
    headless: true,
    executablePath: process.env.BROWSER_BIN || undefined,
  });
  const page = await browser.newPage({ viewport: { width: 1200, height: 850 } });
  const errors = [],
    remote = [];
  page.on('pageerror', (e) => errors.push(e.message));
  page.on('request', (req) => {
    if (req.method() !== 'GET' || (!req.url().startsWith(url) && !req.url().startsWith('blob:')))
      remote.push(req.method() + ' ' + req.url());
  });
  await page.goto(url);
  await page.waitForSelector('#resultRows tr');
  assert.match(await page.locator('#status').innerText(), /125 张工单/);
  await page.locator('#repeat').click();
  await page.waitForSelector('#intervals strong');
  assert.match(await page.locator('#intervals').innerText(), /30 个有效配对/);
  await page.locator('#plan').click();
  await page.waitForSelector('#planTable tbody tr');
  assert.equal(await page.locator('#planTable tbody tr').count(), 18);
  assert.match(await page.locator('#planStatus').innerText(), /最少 4 个柜台/);
  console.log('PASS actual WebAssembly sample, paired replications and capacity grid');
  await page.locator('#serversA').fill('1');
  assert.equal(await page.locator('#repeat').isDisabled(), true);
  await page.locator('#run').click();
  await page.waitForFunction(() => document.querySelector('#repeat').disabled === false);
  const fixture = Buffer.from('id,arrival_ms,service_ms\nfirst,0,1000\nsecond,0,1000\n');
  await page
    .locator('#input')
    .setInputFiles({ name: 'two-tickets.csv', mimeType: 'text/csv', buffer: fixture });
  await page.waitForFunction(() =>
    document.querySelector('#sourceState').textContent.includes('two-tickets')
  );
  assert.match(await page.locator('#resultRows tr').first().innerText(), /0.5 秒/);
  assert.equal(await page.locator('#repeat').isDisabled(), true);
  const saved = JSON.parse(await download(page, page.locator('#save')));
  assert.equal(saved.jobs.length, 2);
  const csv = await download(page, page.locator('#csv'));
  assert.match(csv, /second/);
  assert.match(csv, /1000/);
  await page
    .locator('#input')
    .setInputFiles({ name: 'bad.json', mimeType: 'application/json', buffer: Buffer.from('bad') });
  await page.waitForFunction(() => document.querySelector('#status').textContent.includes('导入失败'));
  assert.match(await page.locator('#sourceState').innerText(), /two-tickets/);
  console.log('PASS independent two-ticket calculations, JSON/CSV export and recoverable import errors');
  await page.locator('#sample').click();
  await page.waitForFunction(() => !document.querySelector('#repeat').disabled);
  await page.locator('#time').focus();
  await page.keyboard.press('Home');
  assert.equal(await page.locator('#clock').innerText(), '00:00');
  await page.locator('#play').click();
  await page.waitForFunction(() => Number(document.querySelector('#time').value) > 0);
  await page.locator('#play').click();
  await page.locator('#rate').fill('0');
  await page.locator('#run').click();
  await page.waitForFunction(() => document.querySelector('#status').textContent.includes(' 0 张'));
  assert.match(await page.locator('#resultRows tr').first().innerText(), /—/);
  for (const viewport of [
    { width: 320, height: 568 },
    { width: 740, height: 360 },
  ]) {
    await page.setViewportSize(viewport);
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1));
  }
  assert.deepEqual(errors, []);
  assert.deepEqual(remote, []);
  console.log('PASS playback, empty inputs, phone layouts and local-only requests');
} finally {
  await browser?.close();
  if (server && server.exitCode === null) {
    const wait = once(server, 'exit');
    server.kill();
    await wait;
  }
  if (scratch) await rm(scratch, { recursive: true, force: true });
}
