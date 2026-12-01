import { renderQueuePlot, snapshotAt } from './replay.mjs';
const el = (id) => document.getElementById(id);
const node = (tag, text) => {
  const e = document.createElement(tag);
  if (text !== undefined) e.textContent = text;
  return e;
};
const cn = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 2 });
const sec = (ms) => (ms === null || ms === undefined ? '—' : cn.format(ms / 1000) + ' 秒');
const pct = (value) => (value === null || value === undefined ? '—' : cn.format(value * 100) + '%');
const policyLabel = { fifo: '先到先服务', sjf: '短作业优先', priority: '优先级' };
const state = {
  defaults: null,
  preview: null,
  source: null,
  name: '',
  dirty: false,
  generation: 0,
  batchVersion: 0,
  timer: 0,
  workers: {},
  sequence: 0,
  tasks: new Map(),
};
function message(text, bad = false) {
  el('status').textContent = text;
  el('status').classList.toggle('error', bad);
}
function cancel(slot) {
  state.workers[slot]?.terminate();
  delete state.workers[slot];
  for (const [id, job] of state.tasks) {
    if (job.slot === slot) {
      job.reject(new DOMException('Replaced', 'AbortError'));
      state.tasks.delete(id);
    }
  }
}
function rpc(slot, operation, value) {
  if (!state.workers[slot]) {
    const worker = new Worker(new URL('./worker.js', import.meta.url));
    worker.onmessage = (e) => {
      const task = state.tasks.get(e.data.id);
      if (!task) return;
      state.tasks.delete(e.data.id);
      if (e.data.ok) task.resolve(e.data.value);
      else task.reject(Error(e.data.error));
    };
    worker.onerror = (e) => {
      for (const [id, task] of state.tasks) {
        if (task.slot === slot) {
          task.reject(Error(e.message || '仿真线程启动失败。'));
          state.tasks.delete(id);
        }
      }
      worker.terminate();
      if (state.workers[slot] === worker) delete state.workers[slot];
    };
    state.workers[slot] = worker;
  }
  const id = ++state.sequence;
  return new Promise((resolve, reject) => {
    state.tasks.set(id, { resolve, reject, slot });
    state.workers[slot].postMessage({ id, operation, value });
  });
}
function val(id) {
  const input = el(id);
  if (input.value === '' || !input.checkValidity())
    throw Error('请检查「' + input.parentElement.textContent.trim() + '」的范围。');
  return Number(input.value);
}
function config() {
  const c = structuredClone(state.defaults);
  c.servers_a = val('serversA');
  c.servers_b = val('serversB');
  c.policy_a = el('policyA').value;
  c.policy_b = el('policyB').value;
  c.seed = val('seed');
  c.replications = val('reps');
  c.workload.arrivals_per_hour = val('rate');
  c.workload.mean_service_ms = Math.round(val('service') * 1000);
  c.workload.rush_multiplier = val('rush');
  c.workload.horizon_ms = Math.round(val('horizon') * 60000);
  c.workload.mean_patience_ms = Math.round(val('patience') * 1000);
  return c;
}
function fields(c) {
  const pairs = {
    serversA: c.servers_a,
    serversB: c.servers_b,
    policyA: c.policy_a,
    policyB: c.policy_b,
    seed: c.seed,
    reps: c.replications,
    rate: c.workload.arrivals_per_hour,
    service: c.workload.mean_service_ms / 1000,
    rush: c.workload.rush_multiplier,
    horizon: c.workload.horizon_ms / 60000,
    patience: c.workload.mean_patience_ms / 1000,
  };
  for (const [id, value] of Object.entries(pairs)) el(id).value = value;
}
function metric(label, a, b) {
  const row = node('tr');
  row.append(node('th', label), node('td', a), node('td', b));
  return row;
}
function summary() {
  const a = state.preview.baseline.summary,
    b = state.preview.candidate.summary;
  const rows = [
    metric('平均等待（已开工）', sec(a.mean_wait_ms), sec(b.mean_wait_ms)),
    metric('P95 等待（已开工）', sec(a.p95_wait_ms), sec(b.p95_wait_ms)),
    metric('完成 / 开工', a.served + ' / ' + a.started, b.served + ' / ' + b.started),
    metric('放弃', a.abandoned, b.abandoned),
    metric('期末等候 / 在服务', a.waiting + ' / ' + a.in_service, b.waiting + ' / ' + b.in_service),
    metric('柜台利用率', pct(a.utilization), pct(b.utilization)),
    metric('时间平均队长', cn.format(a.mean_queue), cn.format(b.mean_queue)),
  ];
  el('resultRows').replaceChildren(...rows);
}
function clock(time) {
  const all = Math.floor(time / 1000);
  return String(Math.floor(all / 60)).padStart(2, '0') + ':' + String(all % 60).padStart(2, '0');
}
function frame() {
  const p = state.preview;
  if (!p) return;
  const horizon = p.scenario.horizon_ms,
    time = Math.round((Number(el('time').value) / 1000) * horizon);
  el('clock').textContent = clock(time);
  el('time').setAttribute('aria-valuetext', clock(time));
  const chart = renderQueuePlot(el('plot'), p.baseline, p.candidate, {
    timeMS: time,
    horizonMS: horizon,
  });
  for (const [key, result] of [
    ['A', p.baseline],
    ['B', p.candidate],
  ]) {
    const snap = snapshotAt(result, time);
    el('snap' + key).textContent = snap.known
      ? '等候 ' + snap.waiting + ' 人 · 服务中 ' + snap.busy + ' 人'
      : '该时刻状态未知';
    el('stations' + key).replaceChildren(
      ...snap.stations.map((s) => {
        const span = node('span', s.server + ' 号 · ' + (!s.known ? '未知' : s.jobId || '空闲'));
        if (s.jobId) span.className = 'busy';
        return span;
      })
    );
  }
  if (chart.notices?.length) el('plot').title = chart.notices.join(' / ');
}
function stop() {
  if (state.timer) cancelAnimationFrame(state.timer);
  state.timer = 0;
  el('play').textContent = '▶ 播放';
  el('play').setAttribute('aria-pressed', 'false');
}
el('play').onclick = () => {
  if (state.timer) {
    stop();
    return;
  }
  if (!state.preview) return;
  if (Number(el('time').value) >= 1000) el('time').value = '0';
  const start = performance.now(),
    initial = Number(el('time').value);
  let last = 0;
  el('play').textContent = 'Ⅱ 暂停';
  el('play').setAttribute('aria-pressed', 'true');
  function animate(now) {
    const x = Math.min(1000, initial + (now - start) / 25);
    if (now - last >= 65 || x === 1000) {
      el('time').value = Math.round(x);
      frame();
      last = now;
    }
    if (x < 1000) state.timer = requestAnimationFrame(animate);
    else stop();
  }
  state.timer = requestAnimationFrame(animate);
};
el('time').oninput = () => {
  stop();
  frame();
};
new ResizeObserver(() => {
  if (state.preview) frame();
}).observe(el('plot'));
function buttons(busy = false) {
  el('run').disabled = !state.defaults || busy;
  for (const id of ['csv', 'save', 'play', 'time']) el(id).disabled = !state.preview || busy;
  for (const id of ['repeat', 'plan'])
    el(id).disabled = !state.preview || !!state.source || state.dirty || busy;
  for (const id of ['rate', 'service', 'rush', 'seed', 'horizon', 'patience'])
    el(id).disabled = !!state.source;
}
function clearExperiments() {
  state.batchVersion++;
  cancel('experiment');
  el('intervals').replaceChildren();
  el('planTable').hidden = true;
  el('planStatus').textContent = '';
}
async function preview(source = state.source, name = state.name) {
  const next = ++state.generation;
  stop();
  clearExperiments();
  try {
    const cfg = config();
    buttons(true);
    message('正在用同一批工单计算 A 和 B…');
    const result = await rpc('preview', 'preview', { experiment: cfg, scenario: source });
    if (next !== state.generation) return;
    state.source = source;
    state.name = name;
    state.preview = result;
    state.dirty = false;
    el('sourceState').textContent = source ? '导入：' + name : '合成客流 · 固定种子';
    summary();
    frame();
    message(
      '已对照 ' +
        result.scenario.jobs.length +
        ' 张工单，观察 ' +
        cn.format(result.scenario.horizon_ms / 60000) +
        ' 分钟。'
    );
    if (source) el('intervals').textContent = '当前为固定工单回放。恢复合成样例后可运行独立重复实验。';
  } catch (error) {
    if (next === state.generation && error.name !== 'AbortError')
      message('计算失败：' + error.message, true);
  } finally {
    if (next === state.generation) buttons();
  }
}
el('run').onclick = () => preview();
for (const input of document.querySelectorAll('.config input,.config select')) {
  input.addEventListener('input', () => {
    if (!state.preview) return;
    state.dirty = true;
    clearExperiments();
    buttons();
    message('设置已更改。图表仍显示上次结果，点击“重算两种方案”以更新。');
  });
}
el('sample').onclick = () => {
  if (!state.defaults) return;
  fileVersion++;
  fields(state.defaults);
  el('time').value = '500';
  preview(null, '');
};
el('help').onclick = () => el('info').showModal();
el('open').onclick = () => el('input').click();
let fileVersion = 0;
el('input').onchange = async (e) => {
  const file = e.target.files[0];
  e.target.value = '';
  if (!file || !state.defaults) return;
  const current = ++fileVersion;
  try {
    if (file.size > 8 * 1024 * 1024) throw Error('导入文件超过 8 MiB。');
    const text = await file.text();
    if (current !== fileVersion) return;
    const source = /\.csv$/i.test(file.name)
      ? await rpc('preview', 'jobs-csv', { csv: text, horizon_ms: config().workload.horizon_ms })
      : JSON.parse(text);
    if (current !== fileVersion) return;
    if (!source || !Array.isArray(source.jobs)) throw Error('缺少 jobs 工单列表。');
    await preview(source, file.name);
  } catch (error) {
    if (current === fileVersion) message('导入失败：' + error.message, true);
  }
};
function download(name, body, type) {
  const url = URL.createObjectURL(new Blob([body], { type }));
  const a = node('a');
  a.download = name;
  a.href = url;
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 60000);
}
el('save').onclick = () => {
  if (state.preview)
    download(
      'queueweave-scenario.json',
      JSON.stringify(state.preview.scenario, null, 2),
      'application/json'
    );
};
el('csv').onclick = async () => {
  const key = el('csvSide').value;
  try {
    if (state.preview)
      download(
        'queueweave-' + key + '.csv',
        await rpc('preview', 'outcomes-csv', state.preview[key]),
        'text/csv;charset=utf-8'
      );
  } catch (error) {
    message('导出失败：' + error.message, true);
  }
};
function effect(label, item, format) {
  const line = node('p');
  line.append(node('strong', label + ' '), document.createTextNode(format(item.mean_difference)));
  if (item.ci95)
    line.append(node('small', ' · 95% 区间 ' + format(item.ci95.low) + ' 至 ' + format(item.ci95.high)));
  line.append(node('small', ' · ' + item.valid_pairs + ' 个有效配对'));
  return line;
}
async function runBatch(mode) {
  if (state.source || !state.defaults) return;
  const generation = ++state.batchVersion;
  cancel('experiment');
  el('repeat').disabled = true;
  el('plan').disabled = true;
  try {
    const cfg = config();
    if (mode === 'experiment') {
      el('intervals').textContent = '正在运行独立配对…';
      const result = await rpc('experiment', 'experiment', cfg);
      if (generation !== state.batchVersion) return;
      el('intervals').replaceChildren(
        effect('等待变化 B − A', result.wait_ms, sec),
        effect('放弃率变化', result.abandonment_rate, (v) =>
          v === null ? '—' : cn.format(v * 100) + ' 个百分点'
        )
      );
    } else {
      el('planStatus').textContent = '正在搜索 18 种配置…';
      el('planTable').hidden = true;
      const request = {
        workload: cfg.workload,
        seed: cfg.seed,
        replications: cfg.replications,
        servers: [1, 2, 3, 4, 5, 6],
        policies: ['fifo', 'sjf', 'priority'],
        workers: 1,
        wait_threshold_ms: Math.round(val('targetWait') * 1000),
        min_on_time_fraction: val('targetOn') / 100,
        max_abandonment_fraction: val('targetAb') / 100,
      };
      const result = await rpc('experiment', 'plan', request);
      if (generation !== state.batchVersion) return;
      el('planStatus').textContent =
        result.min_servers === null
          ? '在所测的 18 种配置中，无配置达到两个目标。'
          : '所测配置中，最少 ' +
            result.min_servers +
            ' 个柜台达到目标：' +
            result.frontier.map((x) => policyLabel[x.policy]).join('、') +
            '。';
      const rows = result.rows.map((r) => {
        const tr = node('tr');
        tr.append(
          node('th', r.servers + ' / ' + policyLabel[r.policy]),
          node('td', pct(r.on_time_fraction)),
          node('td', pct(r.abandonment_fraction)),
          node('td', r.meets_targets ? '达到' : '—')
        );
        return tr;
      });
      el('planTable')
        .querySelector('tbody')
        .replaceChildren(...rows);
      el('planTable').hidden = false;
    }
  } catch (error) {
    if (generation === state.batchVersion && error.name !== 'AbortError') {
      el(mode === 'experiment' ? 'intervals' : 'planStatus').textContent = '计算失败：' + error.message;
    }
  } finally {
    if (generation === state.batchVersion) buttons();
  }
}
el('repeat').onclick = () => runBatch('experiment');
el('plan').onclick = () => runBatch('plan');
buttons();
try {
  state.defaults = await rpc('preview', 'defaults', {});
  fields(state.defaults);
  await preview(null, '');
} catch (error) {
  message('无法启动仿真：' + error.message, true);
}
