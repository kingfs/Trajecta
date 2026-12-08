/*
 * The system dashboard's truth rules.
 *
 * The bug this guards against: the old health strip filled a missing reading in
 * with 0, so a failing read produced "正常" while the strip's own header said
 * 数据部分获取失败. These assertions pin that an unknown reading can never be
 * part of an 正常 verdict, and that each card reports the state its payload
 * actually supports.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  databaseCardState,
  deriveSystemHealth,
  foldDisks,
  hostCardState,
  hostHealth,
  hostReadings,
  proxyCardState,
  queueCardState,
  serverCardState,
  slowCardState,
  thresholdSeverity,
  tlsCardState,
  tlsDaysLeft,
  toolsCardState,
  worstSeverity,
} from "../src/routes/system/health.js";

// A host response that can honestly be read: two history points (so the CPU
// delta has an interval), a memory total and one local filesystem.
function hostPayload(overrides = {}) {
  return {
    generated_at: "2026-12-08T03:00:00Z",
    unsupported: false,
    reason: "",
    host: { hostname: "box", uptime_seconds: 3600, kernel: "6.6.0" },
    cpu: { cores: 8, usage_percent: 24, user_percent: 18, system_percent: 6, iowait_percent: 0, idle_percent: 76 },
    memory: { total_bytes: 16 * 1024 ** 3, used_bytes: 8 * 1024 ** 3, used_percent: 50, cached_bytes: 2 * 1024 ** 3 },
    disk: [{ mount: "/", device: "/dev/sda1", total_bytes: 100 * 1024 ** 3, used_bytes: 40 * 1024 ** 3, used_percent: 40 }],
    network: { interfaces: [], rx_bytes_per_sec: 0, tx_bytes_per_sec: 0 },
    process: { pid: 1, rss_bytes: 1024, cpu_percent: 1 },
    warnings: [],
    history: [
      { at: "2026-12-08T02:59:55Z", cpu_percent: 20, memory_percent: 49 },
      { at: "2026-12-08T03:00:00Z", cpu_percent: 24, memory_percent: 50 },
    ],
    ...overrides,
  };
}

function readOf(data, extra = {}) {
  return { loading: false, data, error: "", ...extra };
}

const runtimePayload = { goroutines: 12, uptime_seconds: 60, heap: {}, gc: {}, db_pool: {} };
const queuePayload = { queue: { fresh_queued: 0, backfill_queued: 0, failed: 0, running: 0 }, runtime_attached: true, backfill: {} };

describe("thresholdSeverity", () => {
  it("uses the warning/danger boundaries rather than a single cutoff", () => {
    assert.equal(thresholdSeverity(10, 65, 85), "ok");
    assert.equal(thresholdSeverity(65, 65, 85), "warn");
    assert.equal(thresholdSeverity(84.9, 65, 85), "warn");
    assert.equal(thresholdSeverity(85, 65, 85), "bad");
  });

  it("treats a missing value as unknown, never as a healthy 0", () => {
    assert.equal(thresholdSeverity(undefined, 65, 85), "unknown");
    assert.equal(thresholdSeverity(null, 65, 85), "unknown");
    assert.equal(thresholdSeverity("", 65, 85), "unknown");
  });
});

describe("worstSeverity", () => {
  it("ranks unknown above ok so 正常 requires every reading", () => {
    assert.equal(worstSeverity(["ok", "unknown"]), "unknown");
    assert.equal(worstSeverity(["ok", "ok"]), "ok");
  });

  it("keeps a known warning above an unknown reading", () => {
    assert.equal(worstSeverity(["unknown", "warn"]), "warn");
    assert.equal(worstSeverity(["unknown", "bad"]), "bad");
  });
});

describe("deriveSystemHealth", () => {
  it("cannot report 正常 when the host read failed", () => {
    // The exact old lie: failed read + payload-shaped zeros + a reachable
    // runtime and queue. The verdict must not be ok.
    const health = deriveSystemHealth({
      host: { loading: false, data: null, error: "host metrics unavailable" },
      runtime: readOf(runtimePayload),
      queue: readOf(queuePayload),
    });
    assert.notEqual(health.severity, "ok");
    assert.equal(health.severity, "partial");
    assert.equal(health.partial, true);
    assert.deepEqual(health.unknown, ["cpu", "memory", "disk"]);
  });

  it("does not read an unreadable metric as 0%", () => {
    const payload = hostPayload({
      warnings: ["proc/stat: no such file", "meminfo: no such file"],
      disk: [],
    });
    const host = hostHealth(readOf(payload));
    assert.equal(host.cpu, "unknown");
    assert.equal(host.memory, "unknown");
    assert.equal(host.disk, "unknown");
  });

  it("says 部分未知 when only one contribution is failing", () => {
    const health = deriveSystemHealth({
      host: readOf(hostPayload()),
      runtime: readOf(runtimePayload),
      queue: { loading: false, data: null, error: "queue unavailable" },
    });
    assert.equal(health.severity, "partial");
    assert.deepEqual(health.unknown, ["queue"]);
  });

  it("reports 正常 only when every contributing reading is known", () => {
    const health = deriveSystemHealth({
      host: readOf(hostPayload()),
      runtime: readOf(runtimePayload),
      queue: readOf(queuePayload),
    });
    assert.equal(health.severity, "ok");
    assert.equal(health.partial, false);
  });

  it("lets a known warning win over an unknown reading", () => {
    const health = deriveSystemHealth({
      host: readOf(hostPayload()),
      runtime: { loading: false, data: null, error: "runtime unavailable" },
      queue: readOf({ ...queuePayload, queue: { ...queuePayload.queue, fresh_queued: 3 } }),
    });
    assert.equal(health.severity, "warn");
    assert.equal(health.partial, true);
  });

  it("marks a backlog warning from the queue depth", () => {
    const health = deriveSystemHealth({
      host: readOf(hostPayload()),
      runtime: readOf(runtimePayload),
      queue: readOf({ ...queuePayload, queue: { ...queuePayload.queue, failed: 2 } }),
    });
    assert.equal(health.severity, "warn");
  });

  it("does not claim 正常 while a read is still loading", () => {
    const health = deriveSystemHealth({
      host: { loading: true, data: null, error: "" },
      runtime: { loading: true, data: null, error: "" },
      queue: { loading: true, data: null, error: "" },
    });
    assert.equal(health.severity, "partial");
  });
});

describe("hostHealth", () => {
  it("keeps the CPU percentage unknown until a delta baseline exists", () => {
    const payload = hostPayload({ history: [{ at: "2026-12-08T03:00:00Z", cpu_percent: 0, memory_percent: 50 }] });
    const health = hostHealth(readOf(payload));
    // The first sample after start is a zero with no interval behind it; the
    // old strip painted that as "CPU 0%".
    assert.equal(health.cpu, "unknown");
    assert.equal(health.memory, "ok");
  });

  it("does not trust an older history ring when the CPU buckets are all unmeasured zeros", () => {
    // Reopening the page after a gap longer than the sampler's baseline age
    // drops the previous sample but keeps the ring: two points are not proof
    // that this reading had an interval, and an unmeasured CPU is exactly the
    // zero buckets with a >1-point history.
    const payload = hostPayload({
      cpu: { cores: 8, usage_percent: 0, user_percent: 0, system_percent: 0, iowait_percent: 0, idle_percent: 0 },
      history: [
        { at: "2026-12-08T02:59:55Z", cpu_percent: 20, memory_percent: 49 },
        { at: "2026-12-08T03:00:00Z", cpu_percent: 0, memory_percent: 50 },
      ],
    });
    assert.equal(hostHealth(readOf(payload)).cpu, "unknown");
  });

  it("counts a genuinely idle machine as measured", () => {
    // Idle is a non-zero bucket, so "idle machine" and "not measured" do not
    // collapse into the same state.
    const payload = hostPayload({
      cpu: { cores: 8, usage_percent: 0, user_percent: 0, system_percent: 0, iowait_percent: 0, idle_percent: 100 },
      history: [
        { at: "2026-12-08T02:59:55Z", cpu_percent: 0, memory_percent: 50 },
        { at: "2026-12-08T03:00:00Z", cpu_percent: 0, memory_percent: 50 },
      ],
    });
    assert.equal(hostHealth(readOf(payload)).cpu, "ok");
  });

  it("keeps a genuinely measured CPU reading", () => {
    assert.equal(hostHealth(readOf(hostPayload())).cpu, "ok");
    assert.equal(hostHealth(readOf(hostPayload({ cpu: { ...hostPayload().cpu, usage_percent: 90 } }))).cpu, "bad");
  });

  it("reports the unsupported platform as unknown with its reason", () => {
    const health = hostHealth(readOf({ unsupported: true, reason: "no /proc", warnings: [], disk: [], history: [] }));
    assert.equal(health.cpu, "unknown");
    assert.equal(health.memory, "unknown");
    assert.equal(health.disk, "unknown");
    assert.equal(health.reason, "no /proc");
  });

  it("treats the disk aggregate as unknown when no filesystem was measured", () => {
    assert.equal(hostHealth(readOf(hostPayload({ disk: [] }))).disk, "unknown");
  });
});

describe("hostReadings", () => {
  it("folds container overlay mounts so one filesystem is not counted twice", () => {
    const disks = foldDisks([
      { mount: "/", device: "overlay", total_bytes: 100, used_bytes: 40 },
      { mount: "/data", device: "overlay", total_bytes: 100, used_bytes: 40 },
      { mount: "/vol", device: "/dev/sdb1", total_bytes: 50, used_bytes: 10 },
    ]);
    assert.equal(disks.length, 2);
    const readings = hostReadings({ disk: [
      { mount: "/", device: "overlay", total_bytes: 100, used_bytes: 40 },
      { mount: "/data", device: "overlay", total_bytes: 100, used_bytes: 40 },
      { mount: "/vol", device: "/dev/sdb1", total_bytes: 50, used_bytes: 10 },
    ] });
    assert.equal(readings.diskTotalBytes, 150);
    assert.equal(readings.diskPercent, (50 / 150) * 100);
  });

  it("returns null rather than 0 for unmeasured percentages", () => {
    const readings = hostReadings({});
    assert.equal(readings.memoryPercent, null);
    assert.equal(readings.diskPercent, null);
    assert.deepEqual(readings.history, []);
  });

  it("keeps the history shape the sparklines draw", () => {
    const readings = hostReadings(hostPayload());
    assert.equal(readings.history.length, 2);
    assert.equal(readings.history[1].cpu, 24);
    assert.equal(readings.history[1].memory, 50);
  });
});

describe("card states", () => {
  it("host: partial when one metric is unknown but others were measured", () => {
    assert.equal(hostCardState(readOf(hostPayload({ disk: [] }))).state, "partial");
    assert.equal(hostCardState(readOf(hostPayload())).state, "ok");
    assert.equal(hostCardState({ loading: false, data: null, error: "down" }).state, "unknown");
  });

  it("server: running only with a runtime payload", () => {
    assert.equal(serverCardState(readOf(runtimePayload)).state, "running");
    assert.equal(serverCardState({ loading: false, data: null, error: "down" }).state, "unknown");
  });

  it("database: unsupported is not ok and not an error", () => {
    assert.equal(databaseCardState(readOf({ supported: false, unsupported: true, reason: "sqlite" })).state, "unsupported");
    assert.equal(databaseCardState(readOf({ supported: true, database: { cache_hit_ratio: 0.99 }, warnings: [] })).state, "ok");
    assert.equal(databaseCardState(readOf({ supported: true, database: { cache_hit_ratio: 0.99, deadlocks: 1 }, warnings: [] })).state, "warn");
    assert.equal(databaseCardState(readOf({ supported: true, database: { cache_hit_ratio: 0.5 }, warnings: [] })).state, "warn");
  });

  it("slow queries: an unarmed collector is a normal state", () => {
    assert.equal(slowCardState(readOf({ enabled: false })).state, "disabled");
    assert.equal(slowCardState(readOf({ enabled: true, items: [] })).state, "recording");
  });

  it("queue: detached and failing are distinct from attached", () => {
    assert.equal(queueCardState(readOf({ ...queuePayload, runtime_attached: false })).state, "detached");
    assert.equal(queueCardState(readOf({ ...queuePayload, queue: { ...queuePayload.queue, failed: 1 } })).state, "failing");
    assert.equal(queueCardState(readOf(queuePayload)).state, "attached");
  });

  it("TLS: source, expiry and a failed reload are separate states", () => {
    const now = Date.parse("2026-12-08T00:00:00Z");
    assert.equal(tlsCardState(readOf({ source: "missing" }), now).state, "absent");
    assert.equal(tlsCardState(readOf({ source: "default", info: {} }), now).state, "builtin");
    assert.equal(tlsCardState(readOf({ source: "imported", info: { not_after: "2027-12-08T00:00:00Z" } }), now).state, "imported");
    assert.equal(tlsCardState(readOf({ source: "imported", info: { not_after: "2026-12-20T00:00:00Z" } }), now).state, "expiring");
    assert.equal(tlsCardState(readOf({ source: "imported", info: { not_after: "2026-01-01T00:00:00Z" } }), now).state, "expired");
    assert.equal(tlsCardState(readOf({ source: "imported", last_reload_error: "caddy down" }), now).state, "reload_failed");
  });

  it("proxy: an unconfigured policy is a direct connection, not an unknown", () => {
    assert.equal(proxyCardState(readOf({ enabled: false })).state, "direct");
    assert.equal(proxyCardState(readOf({ enabled: true })).state, "enabled");
    assert.equal(proxyCardState({ loading: false, data: null, error: "down" }).state, "unknown");
  });

  it("tools: disabled, enabled and misconfigured are distinct", () => {
    assert.equal(toolsCardState(readOf({ enabled: false })).state, "disabled");
    assert.equal(toolsCardState(readOf({ enabled: true, warnings: [] })).state, "enabled");
    assert.equal(toolsCardState(readOf({ enabled: true, warnings: ["no command configured"] })).state, "degraded");
  });
});

describe("tlsDaysLeft", () => {
  it("floors the remaining whole days", () => {
    const now = Date.parse("2026-12-08T00:00:00Z");
    assert.equal(tlsDaysLeft({ not_after: "2026-12-10T00:00:00Z" }, now), 2);
    assert.equal(tlsDaysLeft({ not_after: "2026-12-08T12:00:00Z" }, now), 0);
    assert.equal(tlsDaysLeft({}, now), null);
    assert.equal(tlsDaysLeft({ not_after: "not-a-date" }, now), null);
  });
});
