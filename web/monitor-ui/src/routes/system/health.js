/*
 * The truthful answer "is this machine all right?".
 *
 * Every `GET /api/system/host` answer is well formed: a counter the server
 * cannot read comes back as a zero plus one line in `warnings`, and an
 * unsupported platform comes back with `unsupported: true`. That is deliberate -
 * the page must render - but it means a zero is not necessarily a measurement.
 * The old strip added those zeros up and could report 正常 while its own header
 * said 数据部分获取失败.
 *
 * So each contributing reading here has three outcomes, not one:
 *
 *   ok / warn / bad  a real measurement, judged against its threshold
 *   unknown           the read failed, the counter does not exist on this
 *                     platform, or there is not enough history to compute it
 *
 * The overall verdict ranks `unknown` above `ok`, which is the whole point:
 * 正常 requires every contributing reading to be a real one. A partially
 * failing read therefore lands on 部分未知, and a known warning still outranks
 * an unknown reading because it is actionable now.
 *
 * This module is pure (no React, no fetch) because the rules are what the unit
 * tests pin; the page renders whatever it returns.
 */

// Rank order of the verdicts. `unknown` sits between ok and warn: a failed read
// must make the verdict worse than 正常, while a known warning is still the more
// urgent fact to show.
export const SEVERITY_RANK = { ok: 0, unknown: 1, warn: 2, bad: 3 };

export function worstSeverity(severities) {
  let worst = "ok";
  for (const severity of severities) {
    if (severity !== "unknown" && !Object.prototype.hasOwnProperty.call(SEVERITY_RANK, severity)) {
      continue;
    }
    if (SEVERITY_RANK[severity] > SEVERITY_RANK[worst]) {
      worst = severity;
    }
  }
  return worst;
}

// A percentage against the same thresholds the page has always used. A missing
// or non-numeric value is unknown, never 0%.
export function thresholdSeverity(value, warning, danger) {
  if (value === null || value === undefined || value === "") {
    return "unknown";
  }
  const number = Number(value);
  if (!Number.isFinite(number)) {
    return "unknown";
  }
  if (number >= danger) {
    return "bad";
  }
  if (number >= warning) {
    return "warn";
  }
  return "ok";
}

function finiteNumber(value) {
  if (value === null || value === undefined || value === "") {
    return null;
  }
  const number = Number(value);
  return Number.isFinite(number) ? number : null;
}

/*
 * Fold disk entries that describe the same device down to one row.
 *
 * A container host lists one overlay device per image layer and one bind mount
 * per volume, all backed by the same filesystem. Adding every row would count
 * the same capacity several times and make the aggregate a nonsense number, so
 * the aggregate is computed from the folded list. The panel keeps the mounts so
 * the detail view can still name them.
 */
export function foldDisks(list) {
  const byDevice = new Map();
  for (const item of list || []) {
    const key = item.device || `${item.filesystem}:${item.total_bytes}:${item.used_bytes}`;
    const existing = byDevice.get(key);
    if (!existing) {
      byDevice.set(key, { ...item, mounts: [item.mount] });
      continue;
    }
    existing.mounts.push(item.mount);
  }
  return [...byDevice.values()].map((entry) => {
    const mounts = entry.mounts.slice().sort((a, b) => a.length - b.length || a.localeCompare(b));
    return { ...entry, mount: mounts[0], extraMounts: mounts.length - 1 };
  });
}

/*
 * The numbers the dashboard renders, derived once.
 *
 * `null` means "not measured", which is different from 0 and is what keeps a
 * failed read from being painted as an idle machine. The history points keep
 * their raw values so a caller can draw the trend only when it has a shape.
 */
export function hostReadings(data) {
  const disks = foldDisks(data?.disk);
  const diskTotalBytes = disks.reduce((sum, item) => sum + Number(item.total_bytes || 0), 0);
  const diskUsedBytes = disks.reduce((sum, item) => sum + Number(item.used_bytes || 0), 0);
  const history = (Array.isArray(data?.history) ? data.history : []).map((point) => ({
    at: point.at,
    cpu: finiteNumber(point.cpu_percent),
    memory: finiteNumber(point.memory_percent),
    rx: finiteNumber(point.rx_bytes_per_sec),
    tx: finiteNumber(point.tx_bytes_per_sec),
  }));
  const usage = finiteNumber(data?.cpu?.usage_percent);
  const user = finiteNumber(data?.cpu?.user_percent) || 0;
  const system = finiteNumber(data?.cpu?.system_percent) || 0;

  return {
    // `usage_percent` is the busy share the endpoint computes from `idle`; the
    // breakdown is only the fallback for a payload that predates it.
    cpuPercent: usage === null ? user + system : usage,
    memoryPercent: finiteNumber(data?.memory?.used_percent),
    memoryUsedBytes: finiteNumber(data?.memory?.used_bytes),
    memoryTotalBytes: finiteNumber(data?.memory?.total_bytes),
    diskPercent: diskTotalBytes > 0 ? (diskUsedBytes / diskTotalBytes) * 100 : null,
    diskTotalBytes,
    diskUsedBytes,
    disks,
    history,
  };
}

// Warning prefixes the Linux host collector emits (hostmetrics_linux.go). A
// warning only makes *its* metric unknown: a missing network counter says
// nothing about the CPU reading beside it.
const CPU_WARNING_PREFIX = "proc/stat:";
const MEMORY_WARNING_PREFIX = "meminfo:";

/*
 * Host readings, each with a threshold verdict or `unknown`.
 *
 * CPU is delta-derived: the first sample after start has no interval to divide
 * by and reports 0 without saying so. Treating that as a measurement is the
 * same class of lie as treating an unreadable counter as 0, so the percentage is
 * unknown until the sampler has a second point. The page polls while it is open,
 * which is also what gives the trend something to draw.
 */
export function hostHealth(read) {
  const data = read?.data;
  const readings = hostReadings(data);
  const unavailable = new Set();
  let reason = "";
  let pending = false;

  if (read?.error) {
    reason = read.error;
    unavailable.add("cpu");
    unavailable.add("memory");
    unavailable.add("disk");
  } else if (!data) {
    pending = true;
    unavailable.add("cpu");
    unavailable.add("memory");
    unavailable.add("disk");
  } else if (data.unsupported) {
    reason = data.reason || "";
    unavailable.add("cpu");
    unavailable.add("memory");
    unavailable.add("disk");
  } else {
    for (const warning of Array.isArray(data.warnings) ? data.warnings : []) {
      if (String(warning).startsWith(CPU_WARNING_PREFIX)) {
        unavailable.add("cpu");
      }
      if (String(warning).startsWith(MEMORY_WARNING_PREFIX)) {
        unavailable.add("memory");
      }
    }
    if (readings.memoryPercent === null) {
      unavailable.add("memory");
    }
    if (readings.diskPercent === null) {
      unavailable.add("disk");
    }
    // A delta-derived CPU percentage is unknown when it was never measured, and
    // the payload has two signals for that: the ring has only the current
    // sample, or every bucket is exactly 0 (the collector writes zeros when it
    // has no baseline - including after a gap longer than its max baseline age,
    // which is why the history length alone is not enough). A genuinely idle
    // machine still has a non-zero idle bucket, and a fully busy one a non-zero
    // usage bucket, so neither is caught here.
    if (readings.history.length < 2 || allZero([data.cpu?.usage_percent, data.cpu?.user_percent, data.cpu?.system_percent, data.cpu?.iowait_percent, data.cpu?.idle_percent])) {
      unavailable.add("cpu");
    }
  }

  const verdict = (key, warning, danger) =>
    unavailable.has(key) ? "unknown" : thresholdSeverity(readings[`${key}Percent`], warning, danger);

  return {
    pending,
    reason,
    readings,
    unavailable: [...unavailable],
    cpu: verdict("cpu", 65, 85),
    memory: verdict("memory", 70, 85),
    disk: verdict("disk", 75, 90),
  };
}

function allZero(values) {
  return values.every((value) => Number(value || 0) === 0);
}

/*
 * The overall verdict over everything the strip contributes.
 *
 * `process` is the Go runtime snapshot and `queue` the parse-queue policy read:
 * both have their own failure modes, and a failed read of either is unknown -
 * not a zero, and not a reason to leave the verdict 正常.
 */
export function deriveSystemHealth({ host, runtime, queue } = {}) {
  const hostState = hostHealth(host);
  const process = readSeverity(runtime, () => "ok");
  const queueSeverity = readSeverity(queue, (data) => {
    const depth = data?.queue || {};
    if (Number(depth.failed || 0) > 0) {
      return "warn";
    }
    if (Number(depth.fresh_queued || 0) > 0) {
      return "warn";
    }
    return "ok";
  });

  const metrics = [
    { key: "cpu", severity: hostState.cpu },
    { key: "memory", severity: hostState.memory },
    { key: "disk", severity: hostState.disk },
    { key: "process", severity: process },
    { key: "queue", severity: queueSeverity },
  ];
  const unknown = metrics.filter((metric) => metric.severity === "unknown").map((metric) => metric.key);
  const worst = worstSeverity(metrics.map((metric) => metric.severity));

  return {
    // `partial` is the label for "some reading is unknown"; a known warning or
    // failure still wins the headline because it is the actionable one.
    severity: worst === "unknown" ? "partial" : worst,
    metrics,
    unknown,
    partial: unknown.length > 0,
    readings: hostState.readings,
  };
}

// A read contributes `unknown` (never `ok`) until it has data.
function readSeverity(read, verdictOfData) {
  if (read?.error) {
    return "unknown";
  }
  if (!read?.data) {
    return "unknown";
  }
  return verdictOfData(read.data);
}

/* ------------------------------------------------------------------ cards */

// State values are the vocabulary the page renders; `SystemPage` owns their
// label/tone mapping so the words stay in the locale file.
export function hostCardState(read) {
  const health = hostHealth(read);
  if (read?.error) {
    return { state: "unknown", detail: read.error };
  }
  if (!read?.data) {
    return { state: "unknown" };
  }
  if (read.data.unsupported) {
    return { state: "unknown", detail: read.data.reason || "" };
  }
  const severities = [health.cpu, health.memory, health.disk];
  const worst = worstSeverity(severities);
  if (worst === "unknown" && severities.some((severity) => severity !== "unknown")) {
    return { state: "partial" };
  }
  return { state: worst };
}

export function serverCardState(read) {
  if (read?.error) {
    return { state: "unknown", detail: read.error };
  }
  if (!read?.data) {
    return { state: "unknown" };
  }
  return { state: "running" };
}

export function databaseCardState(read) {
  if (read?.error) {
    return { state: "unknown", detail: read.error };
  }
  const data = read?.data;
  if (!data) {
    return { state: "unknown" };
  }
  if (data.unsupported || !data.supported) {
    // Not a fault: this deployment does not use PostgreSQL. It is still not a
    // measurement, so the card says so instead of painting the zeros green.
    return { state: "unsupported", detail: data.reason || data.driver || "" };
  }
  const warnings = Array.isArray(data.warnings) ? data.warnings : [];
  const cacheHit = Number(data.database?.cache_hit_ratio);
  const deadlocks = Number(data.database?.deadlocks || 0);
  const coldCache = Number.isFinite(cacheHit) && cacheHit > 0 && cacheHit < 0.9;
  if (warnings.length > 0 || deadlocks > 0 || coldCache) {
    return { state: "warn", detail: warnings[0] || "" };
  }
  return { state: "ok" };
}

export function slowCardState(read) {
  if (read?.error) {
    return { state: "unknown", detail: read.error };
  }
  const data = read?.data;
  if (!data) {
    return { state: "unknown" };
  }
  // An unarmed collector is a normal state, not a failure: recording nothing is
  // the documented behaviour of a zero threshold.
  return data.enabled ? { state: "recording" } : { state: "disabled" };
}

export function queueCardState(read) {
  if (read?.error) {
    return { state: "unknown", detail: read.error };
  }
  const data = read?.data;
  if (!data) {
    return { state: "unknown" };
  }
  if (!data.runtime_attached) {
    return { state: "detached" };
  }
  if (Number(data.queue?.failed || 0) > 0) {
    return { state: "failing" };
  }
  return { state: "attached" };
}

// Whole days until `not_after`; null when the certificate carries no usable
// expiry. Floored so "expires in 12 hours" is not reported as a full day left.
export function tlsDaysLeft(info, now = Date.now()) {
  const expires = info?.not_after ? Date.parse(info.not_after) : Number.NaN;
  if (!Number.isFinite(expires)) {
    return null;
  }
  return Math.floor((expires - now) / 86_400_000);
}

export function tlsCardState(read, now = Date.now()) {
  if (read?.error) {
    return { state: "unknown", detail: read.error };
  }
  const data = read?.data;
  if (!data) {
    return { state: "unknown" };
  }
  if (data.last_reload_error) {
    return { state: "reload_failed", detail: data.last_reload_error };
  }
  const source = data.source || "missing";
  if (source === "missing") {
    return { state: "absent" };
  }
  if (source === "default") {
    return { state: "builtin" };
  }
  const days = tlsDaysLeft(data.info, now);
  if (days !== null && days < 0) {
    return { state: "expired" };
  }
  if (days !== null && days < 30) {
    return { state: "expiring", detail: String(days) };
  }
  return { state: "imported" };
}

export function proxyCardState(read) {
  if (read?.error) {
    return { state: "unknown", detail: read.error };
  }
  const data = read?.data;
  if (!data) {
    return { state: "unknown" };
  }
  return { state: data.enabled ? "enabled" : "direct" };
}

export function toolsCardState(read) {
  if (read?.error) {
    return { state: "unknown", detail: read.error };
  }
  const data = read?.data;
  if (!data) {
    return { state: "unknown" };
  }
  if (!data.enabled) {
    return { state: "disabled" };
  }
  const warnings = Array.isArray(data.warnings) ? data.warnings : [];
  if (warnings.length > 0) {
    return { state: "degraded", detail: warnings[0] };
  }
  return { state: "enabled" };
}
