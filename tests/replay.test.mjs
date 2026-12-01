import assert from 'node:assert/strict';
import { once } from 'node:events';
import { mkdir, readFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import test from 'node:test';
import { queueColors, renderQueuePlot, snapshotAt } from '../web/replay.mjs';

const event = (time_ms, kind, job_id, queue_length, busy_servers, server) =>
  ({ time_ms, kind, job_id, queue_length, busy_servers, ...(server ? { server } : {}) });
const outcome = (id, arrival_ms, status, start_ms = null, end_ms = null, server = null) =>
  ({ id, arrival_ms, status, start_ms, end_ms, server });

function fixture() {
  return {
    horizon_ms: 10, servers: 1, event_count: 8, log_truncated: false,
    summary: { total: 5, waiting: 1, in_service: 1, served: 1, abandoned: 1, not_arrived: 1,
      queue_area_ms: 14, busy_area_ms: 10 },
    outcomes: [
      outcome('a', 0, 'served', 0, 4, 1), outcome('b', 0, 'in_service', 4, null, 1),
      outcome('c', 1, 'abandoned', null, 3), outcome('w', 2, 'waiting'), outcome('future', 10, 'not_arrived'),
    ],
    log: [
      event(0, 'arrival', 'a', 1, 0), event(0, 'arrival', 'b', 2, 0), event(0, 'start', 'a', 1, 1, 1),
      event(1, 'arrival', 'c', 2, 1), event(2, 'arrival', 'w', 3, 1), event(3, 'abandon', 'c', 2, 1),
      event(4, 'complete', 'a', 2, 0, 1), event(4, 'start', 'b', 1, 1, 1),
    ],
  };
}

function values(s) { return [s.waiting, s.busy, s.served, s.abandoned, s.stations.map(t => t.jobId)]; }

test('same-millisecond transitions collapse to the final state; the horizon is a half-open cutoff', () => {
  const result = fixture();
  assert.deepEqual(values(snapshotAt(result, 0)), [1, 1, 0, 0, ['a']]);
  assert.deepEqual(values(snapshotAt(result, 2)), [3, 1, 0, 0, ['a']]);
  assert.deepEqual(values(snapshotAt(result, 3)), [2, 1, 0, 1, ['a']]);
  assert.deepEqual(values(snapshotAt(result, 4)), [1, 1, 1, 1, ['b']]);
  assert.deepEqual(values(snapshotAt(result, 10)), [1, 1, 1, 1, ['b']]);
  assert.equal(snapshotAt(result, 91).timeMS, 10);
  assert.equal(snapshotAt(result, -3).timeMS, 0);
  let queueArea = 0, busyArea = 0;
  for (let t = 0; t < 10; t++) {
    const snap = snapshotAt(result, t); queueArea += snap.waiting; busyArea += snap.busy;
  }
  assert.equal(queueArea, result.summary.queue_area_ms);
  assert.equal(busyArea, result.summary.busy_area_ms);
});

test('complete outcomes recreate the entire log when omitted or cut midway through a timestamp', () => {
  const result = fixture();
  for (const truncated of [true, false]) {
    const alternate = { ...result, log: truncated ? result.log.slice(0, -1) : [], log_truncated: truncated };
    for (const t of [0, 0.5, 1, 2, 3, 3.99, 4, 7, 10]) {
      const full = snapshotAt(result, t);
      const restored = snapshotAt(alternate, t);
      assert.equal(restored.source, 'outcomes');
      assert.equal(restored.logTruncated, truncated);
      assert.equal(restored.known, true);
      assert.deepEqual(values(restored), values(full));
    }
  }
});

test('a partial log alone exposes no state for its incomplete last group, even at that exact time', () => {
  const source = fixture();
  const partial = { ...source, outcomes: [], log: source.log.slice(0, -1), log_truncated: true };
  assert.equal(snapshotAt(partial, 3).known, true);
  for (const t of [4, 4.2, 9]) {
    const unknown = snapshotAt(partial, t);
    assert.equal(unknown.knownUntilMS, 4); assert.equal(unknown.known, false);
    assert.deepEqual(values(unknown), [null, null, null, null, [null]]);
    assert.equal(unknown.stations[0].known, false);
  }
  const final = snapshotAt(partial, 10);
  assert.equal(final.source, 'summary');
  assert.equal(final.busy, 1);
  assert.equal(final.stations[0].known, false);
  const noLog = { ...partial, log: [] };
  assert.equal(snapshotAt(noLog, 0).known, false);
  assert.equal(snapshotAt(null, 0).known, false);
});

test('zero-length services change completion counts, not interval occupancy; server IDs start at one', () => {
  const result = { horizon_ms: 5, servers: 2, event_count: 12, log: [], summary: { total: 4 }, outcomes: [
    outcome('late', 7, 'not_arrived'), outcome('instant', 2, 'served', 2, 2, 1),
    outcome('ending', 2, 'in_service', 3, null, 2), outcome('first', 0, 'served', 0, 3, 2),
  ] };
  assert.deepEqual(values(snapshotAt(result, 1)), [0, 1, 0, 0, [null, 'first']]);
  assert.deepEqual(values(snapshotAt(result, 2)), [1, 1, 1, 0, [null, 'first']]);
  assert.deepEqual(values(snapshotAt(result, 3)), [0, 1, 2, 0, [null, 'ending']]);
  const empty = { horizon_ms: 1, servers: 2, event_count: 0, log: [], outcomes: [] };
  assert.deepEqual(values(snapshotAt(empty, 1)), [0, 0, 0, 0, [null, null]]);
});

function recorder(w = 420, h = 210) {
  const strokes = [], text = [];
  const ctx = {
    dash: [], path: [], setTransform() {}, fillRect() {},
    setLineDash(dash) { this.dash = [...dash]; },
    beginPath() { this.path = []; }, moveTo(x, y) { this.path.push([x, y]); },
    lineTo(x, y) { this.path.push([x, y]); },
    stroke() { strokes.push({ color: this.strokeStyle, dash: this.dash, points: this.path }); },
    fillText(value) { text.push(value); },
  };
  const canvas = { ownerDocument: { defaultView: { devicePixelRatio: 2 } }, getContext: () => ctx,
    setAttribute(k, v) { this[k] = v; }, getBoundingClientRect: () => ({ width: w, height: h }) };
  return { canvas, strokes, text };
}

test('both queue series draw steps and the current-time line; an unknown suffix is not extrapolated', () => {
  const source = fixture();
  const truncated = { ...source, outcomes: null, log: source.log.slice(0, -1), log_truncated: true };
  const ui = recorder();
  const plotted = renderQueuePlot(ui.canvas, source, truncated, { timeMS: 5 });
  assert.equal(ui.canvas.width, 840); assert.equal(ui.canvas.height, 420);
  assert.equal(plotted.peakWaiting, 3); assert.equal(plotted.notices.length, 1);
  const a = ui.strokes.find(s => s.color === queueColors.a), b = ui.strokes.find(s => s.color === queueColors.b);
  assert.deepEqual(a.dash, []); assert.ok(b.dash.length);
  for (const path of [a.points, b.points]) {
    for (let i = 1; i < path.length; i++) {
      assert.ok(path[i][0] === path[i-1][0] || path[i][1] === path[i-1][1], 'Queue segments must be vertical or horizontal');
    }
  }
  assert.ok(b.points.at(-1)[0] < a.points.at(-1)[0]);
  assert.equal(b.points.at(-1)[0], 40 + (420-13-40)*0.4);
  assert.ok(ui.strokes.some(s => s.dash.join(',') === '2,3' && s.points[0][0] === s.points[1][0]));
  assert.ok(ui.canvas['aria-label'].includes('未知'));
  assert.equal(renderQueuePlot(ui.canvas, source, source, { horizonMS: 1, timeMS: 0 }).peakWaiting, 2);
});

test('dense queue changes retain the rare peak while limiting plotted vertices to display resolution', () => {
  const jobs = [];
  for (let i = 0; i < 8000; i++) jobs.push(outcome('pulse-' + i, 2*i, 'abandoned', null, 2*i+1));
  for (let j = 0; j < 12; j++) jobs.push(outcome('spike-' + j, 8000, 'abandoned', null, 8001));
  const result = { horizon_ms: 16_001, servers: 1, event_count: 2*jobs.length, log: [], outcomes: jobs,
    summary: { total: jobs.length, waiting: 0, in_service: 0, served: 0, abandoned: jobs.length } };
  const ui = recorder(320, 180);
  const meta = renderQueuePlot(ui.canvas, result, null, { timeMS: 8000 });
  assert.equal(meta.peakWaiting, 13);
  assert.equal(snapshotAt(result, 8000).waiting, 13);
  const path = ui.strokes.find(s => s.color === queueColors.a).points;
  assert.ok(path.length < 320*8+2);
  assert.equal(Math.min(...path.map(p => p[1])), 152 - 13/15*(152-30));
});

test('a single known flat series remains drawable, invalid input is rejected predictably', () => {
  const ui = recorder(220, 130);
  const idle = { horizon_ms: 600, servers: 1, event_count: 0, log: [] };
  const meta = renderQueuePlot(ui.canvas, idle, null, { timeMS: 300 });
  const line = ui.strokes.find(s => s.color === queueColors.a);
  assert.deepEqual(line.points, [[30, 102], [207, 102]]);
  assert.equal(meta.peakWaiting, 0);
  assert.throws(() => snapshotAt(idle, NaN), /finite/);
  assert.throws(() => renderQueuePlot(ui.canvas, idle, null, { horizonMS: -1 }), /range/);
  assert.throws(() => snapshotAt({ ...idle, servers: 17 }, 0), /servers/);
});

test('a Chromium canvas visibly draws both series and adapts its backing resolution', async t => {
  let chromium;
  try { ({ chromium } = createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE || 'playwright')); }
  catch { t.skip('Install optional Playwright to run the drawing check.'); return; }
  let browser;
  try { browser = await chromium.launch({ headless: true, executablePath: process.env.BROWSER_BIN || undefined }); }
  catch (error) {
    if (process.env.BROWSER_BIN || process.env.PLAYWRIGHT_MODULE) throw error;
    t.skip('Install Playwright Chromium or set BROWSER_BIN.'); return;
  }
  const module = await readFile(new URL('../web/replay.mjs', import.meta.url));
  const html = `<!doctype html><meta charset="utf-8"><style>body{margin:0}canvas{width:400px;height:200px}</style><canvas></canvas>
    <script type="module">import {renderQueuePlot} from '/replay.mjs';const a=${JSON.stringify(fixture())};
    const b={horizon_ms:10,servers:1,event_count:0,log:[]};window.draw=()=>renderQueuePlot(document.querySelector('canvas'),a,b,{timeMS:4});
    window.draw();window.ready=true;</script>`;
  const host = createServer((req, res) => {
    if (req.url === '/replay.mjs') { res.setHeader('Content-Type', 'text/javascript'); res.end(module); }
    else if (req.url === '/') { res.setHeader('Content-Type', 'text/html; charset=utf-8'); res.end(html); }
    else { res.statusCode = 404; res.end(); }
  });
  try {
    host.listen(0, '127.0.0.1'); await once(host, 'listening');
    const page = await browser.newPage({ deviceScaleFactor: 2, viewport: { width: 440, height: 235 } });
    await page.goto('http://127.0.0.1:' + host.address().port);
    await page.waitForFunction(() => window.ready);
    const colors = await page.locator('canvas').evaluate(c => {
      const pixels = c.getContext('2d').getImageData(0, 40, c.width, c.height-80).data;
      let a = 0, b = 0;
      for (let i = 0; i < pixels.length; i += 4) {
        if (pixels[i] === 41 && pixels[i+1] === 77 && pixels[i+2] === 117) a++;
        if (pixels[i] === 196 && pixels[i+1] === 102 && pixels[i+2] === 41) b++;
      }
      return [c.width, c.height, a, b];
    });
    assert.deepEqual(colors.slice(0, 2), [800, 400]);
    assert.ok(colors[2] > 100 && colors[3] > 100);
    await page.locator('canvas').evaluate(c => { c.style.width = '300px'; window.draw(); });
    assert.equal(await page.locator('canvas').evaluate(c => c.width), 600);
    if (process.env.QUEUEWEAVE_REPLAY_SCREENSHOT_DIR) {
      await mkdir(process.env.QUEUEWEAVE_REPLAY_SCREENSHOT_DIR, { recursive: true });
      await page.locator('canvas').screenshot({ path: join(process.env.QUEUEWEAVE_REPLAY_SCREENSHOT_DIR, 'queue-replay.png') });
    }
  } finally {
    await browser.close();
    if (host.listening) await new Promise(done => host.close(done));
  }
});
