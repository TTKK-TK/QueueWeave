const el = (id) => document.getElementById(id);
const minute = 60000,
  fmt = (v, d = 2) => Number(v.toFixed(d)).toLocaleString('zh-CN', { maximumFractionDigits: d });
const coordinate = (ms) => String(Number((ms / minute).toFixed(9)));
const states = {
  served: '已办完',
  abandoned: '已放弃',
  in_service: '办理中',
  waiting: '仍在排队',
  not_arrived: '尚未到达',
};
const worker = new Worker(new URL('../web/worker.js', import.meta.url));
let seq = 0,
  version = 0,
  source = null,
  latest = null,
  challengeActive = false;
const pending = new Map();
worker.onmessage = ({ data }) => {
  const call = pending.get(data.id);
  if (!call) return;
  pending.delete(data.id);
  if (data.ok) call.resolve(data.value);
  else call.reject(Error(data.error));
};
worker.onerror = (e) => {
  for (const p of pending.values()) p.reject(Error(e.message));
  pending.clear();
  status('模型启动失败：' + e.message, true);
};
function invoke(value) {
  return new Promise((resolve, reject) => {
    const id = ++seq;
    pending.set(id, { resolve, reject });
    worker.postMessage({ id, operation: 'shifts', value });
  });
}
function status(text, error = false) {
  el('status').textContent = text;
  el('status').classList.toggle('error', error);
}
function tag(name, text) {
  const n = document.createElement(name);
  if (text !== undefined) n.textContent = text;
  return n;
}
function row(parent, vals) {
  const tr = tag('tr');
  for (const v of vals) tr.append(tag('td', v));
  parent.append(tr);
  return tr;
}
function dirty() {
  version++;
  el('run').disabled = !source;
  el('saveInput').disabled = el('saveResult').disabled = true;
  status('排班表已更改。下方仍显示上一次结果，点“运行两种排班”更新。');
}
function rosterRow(change, i) {
  const line = tag('div');
  line.className = 'shift';
  const offset = tag('input'),
    count = tag('input');
  offset.type = count.type = 'number';
  offset.step = 'any';
  offset.min = '0';
  offset.value = coordinate(change.at_ms);
  offset.readOnly = i === 0;
  count.step = '1';
  count.min = '0';
  count.max = String(source.scenario.servers);
  count.value = String(change.open);
  const a = tag('label', '从 '),
    b = tag('label', '开放 ');
  a.append(offset, ' 分');
  b.append(count, ' 台');
  const del = tag('button', '移除');
  del.type = 'button';
  del.disabled = i === 0;
  del.onclick = () => {
    const neighbor = line.nextElementSibling ?? line.previousElementSibling;
    line.remove();
    labelRows();
    dirty();
    (neighbor?.querySelector('button:not(:disabled)') ?? el('addShift')).focus();
  };
  line.append(a, b, del);
  return line;
}
function labelRows() {
  const lines = [...el('roster').children];
  for (const [i, line] of lines.entries()) {
    const [offset, count] = line.querySelectorAll('input');
    offset.setAttribute('aria-label', '第 ' + (i + 1) + ' 班开始分钟');
    count.setAttribute('aria-label', '第 ' + (i + 1) + ' 班开放柜台数');
    line.querySelector('button').setAttribute('aria-label', '移除第 ' + (i + 1) + ' 班');
  }
  el('addShift').disabled = lines.length >= 64;
}
function drawRows(rows) {
  el('roster').replaceChildren(...rows.map(rosterRow));
  labelRows();
}
function readRows() {
  const entries = [...el('roster').children].map((line) => {
    const [time, count] = line.querySelectorAll('input'),
      t = time.valueAsNumber * minute;
    if (
      !Number.isSafeInteger(Math.round(t)) ||
      Math.abs(t - Math.round(t)) > 0.0001 ||
      !Number.isInteger(count.valueAsNumber)
    )
      throw Error('班次时间须折算为整数毫秒，柜台数须为整数。');
    return { at_ms: Math.round(t), open: count.valueAsNumber };
  });
  for (const [i, r] of entries.entries()) {
    if (
      r.at_ms < 0 ||
      r.at_ms >= source.scenario.horizon_ms ||
      (i > 0 && r.at_ms <= entries[i - 1].at_ms)
    )
      throw Error('各班开始时间须严格递增，并早于观察终点。');
    if (r.open < 0 || r.open > source.scenario.servers) throw Error('开放柜台数不能超过安装数量。');
  }
  return entries;
}
function setSource(config, base) {
  source = config;
  el('source').textContent =
    (config.scenario.name || '自定义场景') +
    ' · ' +
    config.scenario.jobs.length +
    ' 张工单 · ' +
    fmt(config.scenario.horizon_ms / minute, 5) +
    ' 分钟 · 已安装 ' +
    config.scenario.servers +
    ' 个柜台';
  el('baseline').max = config.scenario.servers;
  el('baseline').value = base;
  el('policy').value = config.scenario.policy || 'fifo';
  drawRows(config.shifts);
}
function uiLimit(config) {
  if (
    !config?.scenario ||
    !Array.isArray(config.scenario.jobs) ||
    config.scenario.jobs.length > 1000 ||
    !Array.isArray(config.shifts) ||
    config.shifts.length < 1 ||
    config.shifts.length > 64
  )
    throw Error('网页接受 0–1000 张工单、1–64 个班次的场景。');
}
async function compare(config, base, token, replace, exercise = challengeActive) {
  uiLimit(config);
  if (!Number.isInteger(base) || base < 1 || base > config.scenario.servers)
    throw Error('固定对照柜台数须在已安装的柜台数范围内。');
  el('run').disabled = true;
  status('正在用同一批工单核算两张排班表…');
  const fixedInput = {
    scenario: { ...config.scenario, log_limit: 0 },
    shifts: [{ at_ms: 0, open: base }],
  };
  const [plan, fixed] = await Promise.all([invoke(config), invoke(fixedInput)]);
  if (token !== version) return;
  if (replace) {
    setSource(config, base);
    challengeActive = exercise;
  }
  latest = { config, baselineDesks: base, plan, fixed };
  el('run').disabled = false;
  el('saveInput').disabled = el('saveResult').disabled = false;
  el('clock').max = config.scenario.horizon_ms;
  el('clock').step = '1';
  if (replace)
    el('clock').value = String(
      Math.min(config.scenario.horizon_ms, Math.round(config.scenario.horizon_ms * 0.2)),
    );
  render();
  status('已核对 ' + plan.result.summary.total + ' 张工单、' + plan.periods.length + ' 个班次。');
}
function failure(e, token) {
  if (token === version) {
    el('run').disabled = !source;
    status('无法计算：' + e.message, true);
  }
}
async function load(make, exercise = false) {
  const token = ++version;
  try {
    const config = await make();
    if (token !== version) return;
    uiLimit(config);
    await compare(config, Math.min(2, config.scenario.servers), token, true, exercise);
  } catch (e) {
    failure(e, token);
  }
}
function demo() {
  return load(async () => {
    const response = await fetch('../examples/shifts.json');
    if (!response.ok) throw Error('示例文件读取失败');
    return response.json();
  }, true);
}
function numberOrDash(value) {
  return value === null ? '—' : fmt(value / minute, 3) + ' 分';
}
function render() {
  const { plan, fixed } = latest,
    comp = el('comparison');
  comp.replaceChildren();
  for (const [label, read] of [
    ['已开始工单的平均等待', (v) => numberOrDash(v.result.summary.mean_wait_ms)],
    ['95% 等待分位数', (v) => numberOrDash(v.result.summary.p95_wait_ms)],
    ['期内办完 / 放弃', (v) => v.result.summary.served + ' / ' + v.result.summary.abandoned],
    ['期末仍等 / 办理中', (v) => v.result.summary.waiting + ' / ' + v.result.summary.in_service],
    ['排定柜台时间', (v) => fmt(v.totals.scheduled_desk_ms / minute) + ' 台·分'],
    ['闭台后的收尾', (v) => fmt(v.totals.draining_desk_ms / minute) + ' 台·分'],
    [
      '总人手时间',
      (v) => fmt((v.totals.scheduled_desk_ms + v.totals.draining_desk_ms) / minute) + ' 台·分',
    ],
    [
      '忙碌率',
      (v) => (v.staffed_utilization === null ? '—' : fmt(100 * v.staffed_utilization, 1) + '%'),
    ],
  ])
    row(comp, [label, read(fixed), read(plan)]);
  el('challenge').hidden = !challengeActive;
  if (challengeActive) {
    const people = (plan.totals.scheduled_desk_ms + plan.totals.draining_desk_ms) / minute,
      overtime = plan.totals.draining_desk_ms / minute,
      served = plan.result.summary.served;
    const passed = served === 13 && people <= 160 && overtime <= 5;
    el('score').textContent =
      (passed ? '挑战达成' : '当前结果') +
      ' · 办完 ' +
      served +
      '/13 · 总人手 ' +
      fmt(people) +
      ' · 收尾 ' +
      fmt(overtime) +
      ' 台·分';
  }
  const periods = el('periods');
  periods.replaceChildren();
  for (const p of plan.periods) {
    const tr = row(periods, [
      '',
      String(p.open),
      fmt(p.scheduled_desk_ms / minute),
      fmt(p.draining_desk_ms / minute),
      fmt(p.busy_desk_ms / minute),
      fmt(p.queue_area_ms / minute),
    ]);
    const b = tag('button', fmt(p.start_ms / minute, 4) + '–' + fmt(p.end_ms / minute, 4));
    b.onclick = () => {
      el('clock').value = p.start_ms;
      showTime();
    };
    b.title = '查看该班次开始时的柜台';
    tr.firstChild.append(b);
  }
  const tickets = el('tickets');
  tickets.replaceChildren();
  for (const [i, j] of plan.result.outcomes.entries())
    row(tickets, [
      j.id,
      fmt(j.arrival_ms / minute, 4),
      numberOrDash(fixed.result.outcomes[i].start_ms),
      numberOrDash(j.start_ms),
      j.server ?? '—',
      states[j.status],
    ]);
  drawTimeline();
  showTime();
}
const NS = 'http://www.w3.org/2000/svg';
function shape(tagName, attrs, text) {
  const n = document.createElementNS(NS, tagName);
  for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v);
  if (text !== undefined) n.textContent = text;
  el('timeline').append(n);
  return n;
}
function drawTimeline() {
  const { result, periods } = latest.plan,
    h = result.horizon_ms,
    svg = el('timeline');
  svg.replaceChildren();
  const height = 24 * result.servers + 31;
  svg.setAttribute('viewBox', '0 0 800 ' + height);
  const x = (t) => 49 + (741 * t) / h;
  function band(from, to, desk, color, pad) {
    if (to > from)
      shape('rect', {
        x: x(from),
        y: 9 + (desk - 1) * 24 + pad,
        width: x(to) - x(from),
        height: 17 - pad * 2,
        fill: color,
      });
  }
  for (let k = 1; k <= result.servers; k++)
    shape('text', { x: 8, y: 22 + (k - 1) * 24, fill: '#324955', 'font-size': 12 }, String(k) + ' 台');
  for (const p of periods) for (let k = 1; k <= p.open; k++) band(p.start_ms, p.end_ms, k, '#dbe6df', 0);
  for (const j of result.outcomes)
    if (j.start_ms !== null) {
      const end = j.end_ms ?? h;
      for (const p of periods) {
        const a = Math.max(j.start_ms, p.start_ms),
          b = Math.min(end, p.end_ms);
        if (b > a) band(a, b, j.server, j.server > p.open ? '#c27434' : '#285f79', 3);
      }
    }
  for (let n = 0; n <= 4; n++) {
    const t = (n * h) / 4;
    shape(
      'text',
      {
        x: x(t),
        y: height - 3,
        'text-anchor': n === 4 ? 'end' : n === 0 ? 'start' : 'middle',
        'font-size': 11,
        fill: '#587078',
      },
      fmt(t / minute, 3) + ' 分',
    );
  }
  shape('line', {
    id: 'cursor',
    x1: 49,
    x2: 49,
    y1: 3,
    y2: height - 18,
    stroke: '#172e38',
    'stroke-width': 2,
  });
}
function showTime() {
  if (!latest) return;
  const { result, periods } = latest.plan,
    t = Number(el('clock').value),
    h = result.horizon_ms;
  const p = periods.find((row) => row.start_ms <= t && t < row.end_ms) ?? periods.at(-1),
    busy = new Map();
  let waiting = 0,
    served = 0,
    abandoned = 0;
  for (const j of result.outcomes) {
    if (j.arrival_ms > t || j.arrival_ms >= h) continue;
    if (j.end_ms !== null && j.end_ms <= t) {
      if (j.status === 'abandoned') abandoned++;
      else served++;
      continue;
    }
    if (j.start_ms !== null && j.start_ms <= t) busy.set(j.server, j.id);
    else waiting++;
  }
  const x = 49 + (741 * t) / h;
  el('cursor').setAttribute('x1', x);
  el('cursor').setAttribute('x2', x);
  el('at').textContent = fmt(t / minute, 4) + ' 分钟';
  el('clock').setAttribute('aria-valuetext', el('at').textContent);
  el('snapshot').textContent =
    '开放 ' +
    p.open +
    ' 台 · 等候 ' +
    waiting +
    ' 人 · 办理中 ' +
    busy.size +
    ' 人 · 办完 ' +
    served +
    ' 人 · 放弃 ' +
    abandoned +
    ' 人';
  const stations = el('stations');
  stations.replaceChildren();
  for (let k = 1; k <= result.servers; k++) {
    const id = busy.get(k),
      draining = id !== undefined && k > p.open,
      item = tag(
        'li',
        k +
          ' 号台 · ' +
          (id !== undefined ? (draining ? '收尾 ' : '办理 ') + id : k <= p.open ? '空闲' : '已闭台'),
      );
    if (draining) item.className = 'draining';
    stations.append(item);
  }
}
function download(name, value) {
  const url = URL.createObjectURL(
    new Blob([JSON.stringify(value, null, 2) + '\n'], { type: 'application/json' }),
  );
  const a = tag('a');
  a.href = url;
  a.download = name;
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 60000);
}
el('setup').oninput = dirty;
el('setup').onsubmit = async (e) => {
  e.preventDefault();
  const token = ++version;
  try {
    const config = { scenario: { ...source.scenario, policy: el('policy').value }, shifts: readRows() };
    await compare(config, el('baseline').valueAsNumber, token, false);
  } catch (err) {
    failure(err, token);
  }
};
el('addShift').onclick = () => {
  try {
    const rows = readRows(),
      last = rows.at(-1),
      at = Math.floor((last.at_ms + source.scenario.horizon_ms) / 2);
    if (at <= last.at_ms) throw Error('最后一班与观察终点间没有可用的整数毫秒。');
    drawRows([...rows, { at_ms: at, open: last.open }]);
    dirty();
    el('roster').lastElementChild.querySelector('input').focus();
  } catch (e) {
    status(e.message, true);
  }
};
el('restore').onclick = demo;
el('clock').oninput = showTime;
el('open').onclick = () => el('file').click();
el('file').onchange = (e) => {
  const f = e.target.files[0];
  e.target.value = '';
  if (f)
    load(async () => {
      if (f.size > 1024 * 1024) throw Error('网页接受不超过 1 MiB 的 JSON。');
      return JSON.parse(await f.text());
    });
};
el('saveInput').onclick = () => download('queueweave-shifts.json', latest.config);
el('saveResult').onclick = () => download('queueweave-shift-comparison.json', latest);
el('run').disabled = true;
el('addShift').disabled = true;
demo();
