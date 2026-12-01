import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { mkdir, mkdtemp, readFile, rm } from 'node:fs/promises';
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
async function optionalAxe(page, state) {
  if (!process.env.AXE_CORE_PATH) return;
  await page.addScriptTag({path: process.env.AXE_CORE_PATH});
  const findings = await page.evaluate(async () => {
    const tags = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22a', 'wcag22aa'];
    const results = await window.axe.run(document, {runOnly: {type: 'tag', values: tags}});
    return results.violations.map(rule => [rule.id, rule.nodes.map(node => node.target)]);
  });
  assert.deepEqual(findings, [], state + ' contains automatic WCAG findings');
}

async function shifts(page) {
  await page.setViewportSize({ width: 1260, height: 900 });
  await page.getByRole('link', { name: '柜台交班' }).click();
  await page.waitForFunction(() =>
    document.querySelector('#status')?.textContent.includes('已核对 13 张工单')
  );
  assert.equal(await page.locator('#periods tr').count(), 4);
  await optionalAxe(page, 'shift roster');
  assert.match(await page.locator('#stations .draining').innerText(), /A02/);
  const initial = JSON.parse(await download(page, page.locator('#saveResult')));
  assert.deepEqual(initial.plan.totals, {
    scheduled_desk_ms: 6840000,
    draining_desk_ms: 1020000,
    busy_desk_ms: 7860000,
    queue_area_ms: 7320000,
  });
  assert.equal(initial.fixed.totals.draining_desk_ms, 0);
  assert.equal(initial.fixed.result.summary.served, 8);
  if (process.env.QUEUEWEAVE_SHIFT_SCREENSHOT_DIR) {
    await mkdir(process.env.QUEUEWEAVE_SHIFT_SCREENSHOT_DIR, { recursive: true });
    await page.evaluate(() => scrollTo(0, 0));
    await page.mouse.move(0, 0);
    await page.screenshot({
      path: join(process.env.QUEUEWEAVE_SHIFT_SCREENSHOT_DIR, 'shifts.png'),
      animations: 'disabled',
    });
  }
  await page.locator('#clock').press('End');
  assert.match(await page.locator('#snapshot').innerText(), /办完 11 人/);
  await page.locator('#periods tr').nth(1).getByRole('button').click();
  assert.equal(await page.locator('#clock').inputValue(), '600000');
  const secondStart = page.getByRole('spinbutton', { name: '第 2 班开始分钟' });
  await secondStart.fill('0');
  await page.locator('#run').click();
  await page.waitForFunction(() => document.querySelector('#status').textContent.includes('严格递增'));
  assert.equal(await page.locator('#saveInput').isDisabled(), true);
  assert.equal(await page.locator('#tickets tr').count(), 13);
  await secondStart.fill('10');
  await page.getByRole('spinbutton', { name: '第 2 班开放柜台数' }).fill('2');
  await page.locator('#addShift').click();
  assert.equal(await page.evaluate(() => document.activeElement.getAttribute('aria-label')), '第 5 班开始分钟');
  assert.equal(await page.locator('.shift').count(), 5);
  await page.getByRole('button', { name: '移除第 5 班' }).click();
  assert.equal(await page.evaluate(() => document.activeElement.getAttribute('aria-label')), '移除第 4 班');
  await page.locator('#run').click();
  await page.waitForFunction(() => !document.querySelector('#saveInput').disabled);
  const edited = JSON.parse(await download(page, page.locator('#saveInput')));
  assert.equal(edited.shifts[1].open, 2);
  assert.equal(edited.scenario.jobs.length, 13);
  for (const i of [1, 2, 3])
    await page.getByRole('spinbutton', { name: '第 ' + i + ' 班开放柜台数' }).fill('3');
  await page.locator('#run').click();
  await page.waitForFunction(() => document.querySelector('#score').textContent.includes('挑战达成'));
  assert.match(await page.locator('#score').innerText(), /总人手 155/);
  const input = {
    scenario: {
      name: 'shift'.repeat(40),
      servers: 1,
      horizon_ms: 30,
      policy: 'fifo',
      jobs: [{ id: 'hold', arrival_ms: 0, service_ms: 5 }],
    },
    shifts: [{ at_ms: 0, open: 0 }],
  };
  await page
    .locator('#file')
    .setInputFiles({
      name: 'closed.json',
      mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify(input)),
    });
  await page.waitForFunction(() =>
    document.querySelector('#status').textContent.includes('已核对 1 张工单')
  );
  const closed = JSON.parse(await download(page, page.locator('#saveResult')));
  assert.equal(closed.plan.staffed_utilization, null);
  assert.equal(closed.plan.totals.queue_area_ms, 30);
  assert.equal(await page.locator('#challenge').isVisible(), false);
  assert.match(await page.locator('#comparison tr').last().innerText(), /—/);
  await page
    .locator('#file')
    .setInputFiles({ name: 'invalid.json', mimeType: 'application/json', buffer: Buffer.from('{') });
  await page.waitForFunction(() => document.querySelector('#status').textContent.includes('无法计算'));
  assert.equal(await page.locator('#tickets tr').count(), 1);
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    assert.equal(
      await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1),
      true
    );
  }
  await page.locator('#restore').click();
  await page.waitForFunction(() =>
    document.querySelector('#status').textContent.includes('已核对 13 张工单')
  );
  console.log(
    'PASS shift roster edits, nonpreemptive drain, matched fixed baseline, snapshot boundaries, exports, imports and mobile width'
  );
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
  await optionalAxe(page, 'queue comparison and capacity search');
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
  await shifts(page);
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
