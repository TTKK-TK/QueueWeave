/** QueueWeave time-indexed replay. Times are integer milliseconds in the simulation. */
export const queueColors = Object.freeze({ a: '#294d75', b: '#c46629' });
const indices = new WeakMap();
const clamp = (value, low, high) => Math.max(low, Math.min(high, value));
const integer = x => Number.isSafeInteger(x) && x >= 0;

function lastAt(items, time) {
  let lo = 0, hi = items.length;
  while (lo < hi) {
    const mid = Math.floor((lo + hi) / 2);
    if (items[mid].time <= time) lo = mid + 1;
    else hi = mid;
  }
  return lo - 1;
}

function appendState(array, entry) {
  if (array.length && array.at(-1).time === entry.time) array[array.length - 1] = entry;
  else array.push(entry);
}

const zero = () => ({ waiting: 0, busy: 0, served: 0, abandoned: 0 });

function fromLog(result, log, unknownFrom) {
  const points = [{ time: 0, ...zero() }];
  const stations = Array.from({ length: result.servers }, () => []);
  let served = 0, abandoned = 0, previous = -1;
  for (const event of log) {
    const time = event.time_ms;
    if (!integer(time) || time < previous || time >= result.horizon_ms) throw new TypeError('Invalid event timestamp in replay log.');
    if (unknownFrom !== null && time >= unknownFrom) break;
    if (!['arrival', 'start', 'complete', 'abandon'].includes(event.kind)) throw new TypeError('Unknown replay transition.');
    if (!integer(event.queue_length) || !integer(event.busy_servers) || event.busy_servers > result.servers) {
      throw new TypeError('Invalid event state in replay log.');
    }
    previous = time;
    if (event.kind === 'start' || event.kind === 'complete') {
      const index = event.server - 1;
      if (!Number.isInteger(index) || !stations[index] || typeof event.job_id !== 'string') throw new TypeError('Invalid station event.');
      appendState(stations[index], { time, jobId: event.kind === 'start' ? event.job_id : null });
    }
    if (event.kind === 'complete') served++;
    if (event.kind === 'abandon') abandoned++;
    // When several transitions share a timestamp the last log row is the
    // observable state for the interval starting at that millisecond.
    appendState(points, { time, waiting: event.queue_length, busy: event.busy_servers, served, abandoned });
  }
  return { points, stations };
}

function fromOutcomes(result) {
  const changes = new Map();
  const intervals = Array.from({ length: result.servers }, () => []);
  const h = result.horizon_ms;
  function at(time) {
    if (!integer(time) || time >= h) throw new TypeError('Outcome transition is outside the observed interval.');
    if (!changes.has(time)) changes.set(time, zero());
    return changes.get(time);
  }
  for (const job of result.outcomes) {
    if (typeof job.id !== 'string' || !integer(job.arrival_ms)) throw new TypeError('Invalid replay outcome.');
    if (job.status === 'not_arrived') {
      if (job.arrival_ms < h) throw new TypeError('An unarrived outcome precedes the horizon.');
      continue;
    }
    at(job.arrival_ms).waiting++;
    if (job.status === 'waiting') continue;
    if (job.status === 'abandoned') {
      if (!integer(job.end_ms) || job.end_ms < job.arrival_ms) throw new TypeError('Invalid abandonment time.');
      const end = at(job.end_ms);
      end.waiting--; end.abandoned++;
      continue;
    }
    if (job.status !== 'served' && job.status !== 'in_service') throw new TypeError('Unknown outcome status.');
    if (!integer(job.start_ms) || job.start_ms < job.arrival_ms || !Number.isInteger(job.server) || !intervals[job.server - 1]) {
      throw new TypeError('Invalid service interval.');
    }
    const start = at(job.start_ms);
    start.waiting--; start.busy++;
    let endTime = Infinity;
    if (job.status === 'served') {
      if (!integer(job.end_ms) || job.end_ms < job.start_ms) throw new TypeError('Invalid completion time.');
      const end = at(job.end_ms);
      end.busy--; end.served++;
      endTime = job.end_ms;
    }
    // A zero-service job completes at its start and occupies no open interval.
    if (job.start_ms < endTime) intervals[job.server - 1].push({ start: job.start_ms, end: endTime, id: job.id });
  }
  const state = zero(), points = [{ time: 0, ...state }];
  for (const time of [...changes.keys()].sort((a, b) => a - b)) {
    const diff = changes.get(time);
    state.waiting += diff.waiting; state.busy += diff.busy;
    state.served += diff.served; state.abandoned += diff.abandoned;
    appendState(points, { time, ...state });
  }
  const stations = intervals.map(work => {
    work.sort((a, b) => a.start - b.start);
    const timeline = [];
    let lastEnd = -1;
    for (const item of work) {
      if (item.start < lastEnd) throw new TypeError('Two jobs overlap on the same station.');
      appendState(timeline, { time: item.start, jobId: item.id });
      if (Number.isFinite(item.end)) appendState(timeline, { time: item.end, jobId: null });
      lastEnd = item.end;
    }
    return timeline;
  });
  return { points, stations };
}

function prepare(result) {
  if (result == null) return null;
  if (indices.has(result)) return indices.get(result);
  const h = result.horizon_ms;
  if (!integer(h) || h < 1 || !integer(result.servers) || result.servers < 1 || result.servers > 16) {
    throw new TypeError('Replay needs a positive horizon_ms and 1–16 servers.');
  }
  const log = result.log ?? [];
  if (!Array.isArray(log)) throw new TypeError('Replay log must be an array.');
  const count = result.event_count;
  const partial = !!result.log_truncated || (integer(count) && log.length < count);
  const completeLog = !partial && (log.length > 0 || count === 0 || result.summary?.total === 0);
  const total = result.summary?.total;
  const completeOutcomes = Array.isArray(result.outcomes) &&
    (integer(total) ? total === result.outcomes.length : result.outcomes.length > 0);
  let data, source, unknownFrom = null;
  if (completeLog) {
    data = fromLog(result, log, null); source = 'log';
  } else if (completeOutcomes) {
    data = fromOutcomes(result); source = 'outcomes';
  } else {
    // The cutoff may split a same-time group. Treat its *entire* timestamp
    // as unknown rather than drawing a transient intermediate queue length.
    unknownFrom = log.length ? log.at(-1).time_ms : 0;
    if (!integer(unknownFrom) || unknownFrom >= h) throw new TypeError('Invalid replay cutoff.');
    data = fromLog(result, log, unknownFrom); source = 'partial-log';
  }
  const queue = [], peaks = [];
  let peak = 0;
  for (const state of data.points) {
    if (unknownFrom !== null && state.time >= unknownFrom) break;
    peak = Math.max(peak, state.waiting);
    if (!queue.length || queue.at(-1).waiting !== state.waiting) { queue.push(state); peaks.push(peak); }
  }
  const index = { ...data, source, h, unknownFrom, queue, peaks, cache: null,
    logTruncated: !!result.log_truncated, stationsCount: result.servers, summary: result.summary };
  indices.set(result, index);
  return index;
}

function unknownStations(n) {
  return Array.from({ length: n }, (_, i) => ({ server: i + 1, jobId: null, known: false }));
}

/** State immediately after all transitions at timeMS, clamped to the horizon. */
export function snapshotAt(result, timeMS) {
  if (!Number.isFinite(timeMS)) throw new TypeError('Replay time must be a finite millisecond value.');
  const index = prepare(result);
  const time = index ? clamp(timeMS, 0, index.h) : Math.max(0, timeMS);
  const info = { timeMS: time, source: index?.source ?? 'none', logTruncated: index?.logTruncated ?? false,
    knownUntilMS: index ? (index.unknownFrom ?? index.h) : null };
  if (!index || (index.unknownFrom !== null && time >= index.unknownFrom)) {
    const stations = unknownStations(index?.stationsCount ?? 0);
    const s = index?.summary;
    if (index && time === index.h && s && [s.waiting, s.in_service, s.served, s.abandoned].every(integer)) {
      if (s.in_service === 0) for (const station of stations) station.known = true;
      return { ...info, known: true, source: 'summary', waiting: s.waiting, busy: s.in_service,
        served: s.served, abandoned: s.abandoned, stations };
    }
    return { ...info, known: false, waiting: null, busy: null, served: null, abandoned: null, stations };
  }
  const value = index.points[lastAt(index.points, time)];
  return { ...info, known: true, waiting: value.waiting, busy: value.busy,
    served: value.served, abandoned: value.abandoned,
    stations: index.stations.map((list, i) => ({
      server: i + 1, jobId: list[lastAt(list, time)]?.jobId ?? null, known: true,
    })) };
}

function paintSteps(index, horizon, pixels) {
  if (!index) return [];
  if (index.cache?.horizon === horizon && index.cache.pixels === pixels) return index.cache.steps;
  const raw = index.queue;
  let steps = raw;
  if (raw.length > 4 * pixels) {
    steps = [];
    // Preserve extrema and endpoints of each pixel bucket in temporal order.
    // This keeps a short spike visible while repeated cursor repaints stay cheap.
    for (let i = 0; i < raw.length && raw[i].time <= horizon;) {
      const bucket = Math.floor(raw[i].time / horizon * pixels);
      let end = i + 1, min = i, max = i;
      while (end < raw.length && raw[end].time <= horizon && Math.floor(raw[end].time / horizon * pixels) === bucket) {
        if (raw[end].waiting < raw[min].waiting) min = end;
        if (raw[end].waiting > raw[max].waiting) max = end;
        end++;
      }
      for (const n of [...new Set([i, min, max, end - 1])].sort((a, b) => a - b)) steps.push(raw[n]);
      i = end;
    }
  }
  index.cache = { horizon, pixels, steps };
  return steps;
}

function gridStep(extent, count, integerTicks = false) {
  const ideal = extent / Math.max(1, count);
  const unit = 10 ** Math.floor(Math.log10(ideal));
  const step = ([1, 2, 5, 10].find(n => n * unit >= ideal) ?? 10) * unit;
  return integerTicks ? Math.max(1, step) : step;
}

function axisTime(ms, horizon) {
  if (horizon >= 7_200_000) return Number((ms / 3_600_000).toFixed(2)) + ' h';
  if (horizon >= 120_000) return Number((ms / 60_000).toFixed(2)) + ' min';
  if (horizon >= 2000) return Number((ms / 1000).toFixed(2)) + ' s';
  return Number(ms.toFixed(2)) + ' ms';
}

/** Draw queue lengths A and B on one time axis; refresh when CSS size or cursor changes. */
export function renderQueuePlot(canvas, resultA, resultB, { timeMS = 0, horizonMS } = {}) {
  const a = prepare(resultA), b = prepare(resultB);
  const horizon = horizonMS ?? Math.max(a?.h ?? 0, b?.h ?? 0, 1);
  if (!Number.isFinite(horizon) || horizon <= 0 || !Number.isFinite(timeMS)) throw new TypeError('Invalid queue plot range.');
  const cursor = clamp(timeMS, 0, horizon);
  const context = canvas.getContext('2d');
  if (!context) throw new Error('Queue plot requires Canvas 2D.');
  const box = canvas.getBoundingClientRect();
  const w = Math.max(1, box.width), h = Math.max(1, box.height);
  const dpr = clamp(canvas.ownerDocument?.defaultView?.devicePixelRatio ?? 1, 1, 3);
  const bw = Math.max(1, Math.round(w * dpr)), bh = Math.max(1, Math.round(h * dpr));
  if (canvas.width !== bw) canvas.width = bw;
  if (canvas.height !== bh) canvas.height = bh;
  context.setTransform(bw / w, 0, 0, bh / h, 0, 0);
  context.fillStyle = '#f8f9f5'; context.fillRect(0, 0, w, h);
  const counts = [snapshotAt(resultA, cursor), snapshotAt(resultB, cursor)];
  const note = [];
  for (const [index, name] of [[a, 'A'], [b, 'B']]) {
    if (index?.unknownFrom != null) note.push(`${name} ${axisTime(index.unknownFrom, horizon)} 起记录不全`);
    else if (index?.logTruncated) note.push(`${name} 截断日志已按作业记录重建`);
  }
  const peakToEnd = index => index ? (index.peaks[lastAt(index.queue, horizon)] ?? 0) : 0;
  const meta = { timeMS: cursor, horizonMS: horizon, peakWaiting: Math.max(peakToEnd(a), peakToEnd(b)), notices: note };
  canvas.setAttribute?.('aria-label', `队长随时间变化，${axisTime(cursor, horizon)} 时 A 为 ${counts[0].waiting ?? '未知'}，B 为 ${counts[1].waiting ?? '未知'}。`);
  if (w < 100 || h < 100) return meta;
  const left = w < 360 ? 30 : 40, right = w - 13;
  const top = 30, bottom = h - (note.length ? 43 : 28), width = right - left;
  const max = Math.max(1, meta.peakWaiting);
  const yStep = gridStep(max, Math.min(5, Math.max(2, (bottom - top) / 33)), true);
  const ceiling = Math.ceil(max / yStep) * yStep;
  const x = t => left + t / horizon * width;
  const y = q => bottom - q / ceiling * (bottom - top);
  context.font = '11px system-ui,sans-serif'; context.textBaseline = 'middle';
  context.setLineDash([]); context.lineWidth = 1;
  context.textAlign = 'right';
  for (let q = 0; q <= ceiling; q += yStep) {
    context.strokeStyle = '#dce2dc';
    context.beginPath(); context.moveTo(left, y(q)); context.lineTo(right, y(q)); context.stroke();
    context.fillStyle = '#465c62'; context.fillText(String(q), left - 6, y(q));
  }
  context.textAlign = 'center';
  const preferred = gridStep(horizon, Math.max(2, width / 100));
  const regularTicks = [];
  for (let t = 0; t < horizon && regularTicks.length < 64; t += preferred) {
    if (t === 0 || right - x(t) > 58) regularTicks.push(t);
  }
  for (const t of [...regularTicks, horizon]) {
    context.fillStyle = '#465c62';
    context.textAlign = t === 0 ? 'left' : t === horizon ? 'right' : 'center';
    context.fillText(axisTime(t, horizon), x(t), bottom + 13);
  }
  function series(index, color, dash) {
    if (!index) return;
    const steps = paintSteps(index, horizon, Math.max(1, Math.ceil(width)));
    const stop = Math.min(horizon, index.unknownFrom ?? index.h);
    if (!steps.length || stop <= 0) return;
    context.beginPath();
    context.strokeStyle = color; context.lineWidth = 2; context.setLineDash(dash);
    let level = steps[0].waiting;
    context.moveTo(x(0), y(level));
    for (let i = 1; i < steps.length && steps[i].time <= stop; i++) {
      const after = steps[i];
      context.lineTo(x(after.time), y(level)); context.lineTo(x(after.time), y(after.waiting));
      level = after.waiting;
    }
    context.lineTo(x(stop), y(level)); context.stroke();
  }
  series(a, queueColors.a, []);
  series(b, queueColors.b, [6, 4]);
  context.setLineDash([2, 3]); context.lineWidth = 1; context.strokeStyle = '#41565b';
  context.beginPath(); context.moveTo(x(cursor), top); context.lineTo(x(cursor), bottom); context.stroke();
  context.setLineDash([]);
  context.textAlign = 'left'; context.fillStyle = '#33474d'; context.fillText('等待人数', left, 13);
  for (const [offset, label, color, dash] of [[104, 'A', queueColors.a, []], [46, 'B', queueColors.b, [5, 3]]]) {
    const at = Math.max(left + 58, right - offset);
    context.strokeStyle = color; context.lineWidth = 2; context.setLineDash(dash);
    context.beginPath(); context.moveTo(at, 13); context.lineTo(at + 18, 13); context.stroke();
    context.fillStyle = color; context.fillText(label, at + 22, 13);
  }
  context.setLineDash([]);
  if (note.length) {
    context.fillStyle = '#87512d'; context.font = '10px system-ui,sans-serif';
    context.fillText(note.join('；'), left, h - 8, Math.max(60, width));
  }
  return meta;
}
