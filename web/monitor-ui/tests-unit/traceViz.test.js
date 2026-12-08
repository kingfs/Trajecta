/*
 * The two trace-evidence views are only worth building if they never add a fact
 * the cassette did not record. These tests pin exactly that: the waterfall draws
 * measured phases and degrades to the two facts an old cassette has, the ledger
 * states "sent as-is" only when the ledger itself is present, and the masked
 * original cannot reach the output.
 *
 * The components are `.jsx` and `tests-unit` runs plain `node --test` with no
 * JSX transform, so the pure logic they call lives in `src/lib/traceViz.js`.
 */
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import {
  buildEventTicks,
  buildMaskPairRows,
  buildTransformLedger,
  buildWaterfallModel,
  formatByteCount,
  formatByteDelta,
  formatPhaseMs,
  sharesOfTotal,
  shortDigest,
} from "../src/lib/traceViz.js";

/*
 * The contract §4.1 example: queue 3 ms, route 1 ms, upstream 208 ms, first
 * byte 212 ms, stream 1480 ms. The phases cover the whole 1692 ms window, which
 * is what the share rounding is asserted against.
 */
const FULL_HEADER = {
  time: "2026-12-08T12:00:00.100Z",
  duration_ms: 1692,
  ttft_ms: 212,
  phase_timings: {
    queue_ms: 3,
    route_ms: 1,
    upstream_ms: 208,
    first_byte_ms: 212,
    stream_ms: 1480,
  },
};

const FULL_TRANSFORM = {
  alias: { from: "gpt-5", to: "gpt-5-2026-01-01" },
  protocol: { from: "/v1/messages", to: "chat_completions" },
  mask: { count: 2, rules: ["openai.project_key", "dsn.password"] },
  stream_options_injected: true,
  client_bytes: 1024,
  wire_bytes: 1089,
  wire_sha256: "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
};

describe("waterfall: measured phases", () => {
  it("draws queue, route, upstream and stream with the measured durations", () => {
    const model = buildWaterfallModel(FULL_HEADER);
    assert.equal(model.state, "measured");
    assert.equal(model.totalMs, 1692);
    assert.equal(model.firstByteMs, 212);
    assert.deepEqual(
      model.segments.map((segment) => [segment.id, segment.durationMs]),
      [
        ["queue", 3],
        ["route", 1],
        ["upstream", 208],
        ["stream", 1480],
      ],
    );
    assert.equal(model.uncoveredMs, 0);
  });

  it("rounds shares so the drawn spans add up to 100% when they cover the window", () => {
    const model = buildWaterfallModel(FULL_HEADER);
    const total = model.segments.reduce((sum, segment) => sum + segment.share, 0);
    assert.equal(total, 100);
    assert.equal(model.segments.at(-1).share, 88);
  });

  it("drops a measured zero duration from the drawn spans (stream_ms 0 means not streamed)", () => {
    const model = buildWaterfallModel({
      ...FULL_HEADER,
      duration_ms: 212,
      phase_timings: { ...FULL_HEADER.phase_timings, stream_ms: 0 },
    });
    assert.equal(model.segments.some((segment) => segment.id === "stream"), false);
    assert.deepEqual(
      model.segments.map((segment) => segment.id),
      ["queue", "route", "upstream"],
    );
  });

  it("does not invent a phase when one is unrecorded, and reports the uncovered time", () => {
    // No limiter was configured on this deployment, so queue_ms is absent rather
    // than 0; the client-body read before dispatch is not a recorded phase
    // either, so a gap is expected and must be stated, not absorbed.
    const model = buildWaterfallModel({
      time: FULL_HEADER.time,
      duration_ms: 1700,
      ttft_ms: 212,
      phase_timings: {
        route_ms: 1,
        upstream_ms: 208,
        first_byte_ms: 212,
        stream_ms: 1480,
      },
    });
    assert.equal(model.state, "measured");
    assert.deepEqual(
      model.segments.map((segment) => segment.id),
      ["route", "upstream", "stream"],
    );
    assert.equal(model.coveredMs, 1689);
    assert.equal(model.uncoveredMs, 11);
  });
});

describe("waterfall: degradation", () => {
  it("draws the two measured facts of a ttft-only (legacy cassette) trace", () => {
    const model = buildWaterfallModel({ time: FULL_HEADER.time, duration_ms: 1500, ttft_ms: 350 });
    assert.equal(model.state, "legacy");
    assert.equal(model.firstByteMs, 350);
    assert.deepEqual(
      model.segments.map((segment) => [segment.id, segment.durationMs, segment.share]),
      [
        ["waitFirstByte", 350, 23],
        ["afterFirstByte", 1150, 77],
      ],
    );
    assert.equal(model.uncoveredMs, 0);
  });

  it("does not fabricate a breakdown when phase_timings is absent and ttft is not measured", () => {
    const model = buildWaterfallModel({ time: FULL_HEADER.time, duration_ms: 900, ttft_ms: -1 });
    assert.equal(model.state, "empty");
    assert.equal(model.totalMs, 900);
    assert.deepEqual(model.segments, []);
  });

  it("is empty with no header at all", () => {
    for (const header of [null, undefined, {}, { duration_ms: 0 }]) {
      const model = buildWaterfallModel(header);
      assert.equal(model.state, "empty");
      assert.equal(model.totalMs, null);
      assert.deepEqual(model.segments, []);
    }
  });

  it("renders the measured phases with no recorded events (minimal cassette)", () => {
    const model = buildWaterfallModel(FULL_HEADER);
    const ticks = buildEventTicks([], FULL_HEADER, model.totalMs);
    assert.equal(model.state, "measured");
    assert.deepEqual(ticks, { ticks: [], hidden: 0 });
  });
});

describe("waterfall: event milestones", () => {
  it("places an event only from its own timestamp, inside the recorded window", () => {
    const ticks = buildEventTicks(
      [
        { type: "routing.outcome", time: "2026-12-08T12:00:00.200Z" },
        // Before the recorded request time: no position on this axis.
        { type: "secret.masked", time: "2026-12-08T12:00:00.050Z" },
        // After the window closed: also no position.
        { type: "late", time: "2026-12-08T12:00:02.000Z" },
        // No timestamp at all: skipped rather than pinned at zero.
        { type: "no-time" },
        { type: "request", time: "2026-12-08T12:00:00.100Z" },
      ],
      FULL_HEADER,
      1692,
    );
    assert.equal(ticks.ticks.length, 1);
    assert.equal(ticks.ticks[0].offsetMs, 100);
    assert.deepEqual(ticks.ticks[0].types, ["routing.outcome"]);
  });

  it("merges events recorded in the same millisecond", () => {
    const ticks = buildEventTicks(
      [
        { type: "a", time: "2026-12-08T12:00:00.300Z" },
        { type: "b", time: "2026-12-08T12:00:00.300Z" },
      ],
      FULL_HEADER,
      1692,
    );
    assert.equal(ticks.ticks.length, 1);
    assert.deepEqual(ticks.ticks[0].types, ["a", "b"]);
  });

  it("returns nothing without a usable anchor", () => {
    assert.deepEqual(buildEventTicks([{ type: "a", time: "2026-12-08T12:00:01Z" }], {}, 1000), {
      ticks: [],
      hidden: 0,
    });
  });
});

describe("transform ledger", () => {
  it("lists alias, protocol, masking and injection in that order", () => {
    const ledger = buildTransformLedger({ transform: FULL_TRANSFORM });
    assert.equal(ledger.state, "recorded");
    assert.deepEqual(
      ledger.entries.map((entry) => entry.id),
      ["alias", "protocol", "mask", "streamOptions"],
    );
    assert.deepEqual(ledger.entries[2], {
      id: "mask",
      count: 2,
      rules: ["openai.project_key", "dsn.password"],
    });
    assert.deepEqual(ledger.bytes, { client: 1024, wire: 1089, delta: 65 });
    assert.equal(ledger.digest, FULL_TRANSFORM.wire_sha256);
  });

  it("says the request went out as-is when the ledger is recorded and empty", () => {
    const ledger = buildTransformLedger({ transform: { client_bytes: 1024, wire_bytes: 1024 } });
    assert.equal(ledger.state, "clean");
    assert.deepEqual(ledger.entries, []);
    assert.deepEqual(ledger.bytes, { client: 1024, wire: 1024, delta: 0 });
  });

  it("does not call an unnamed byte difference 'as-is'", () => {
    const ledger = buildTransformLedger({ transform: { client_bytes: 1024, wire_bytes: 1100 } });
    assert.equal(ledger.state, "partial");
    assert.deepEqual(ledger.entries, []);
    assert.equal(ledger.bytes.delta, 76);
  });

  it("reports an old cassette as unrecorded instead of claiming nothing changed", () => {
    for (const header of [null, {}, { duration_ms: 10 }]) {
      const ledger = buildTransformLedger(header);
      assert.equal(ledger.state, "unrecorded");
      assert.deepEqual(ledger.entries, []);
      assert.equal(ledger.bytes, null);
    }
  });

  it("ignores an alias entry that names the same model twice", () => {
    const ledger = buildTransformLedger({
      transform: { alias: { from: "gpt-5", to: "gpt-5" }, client_bytes: 1, wire_bytes: 1 },
    });
    assert.equal(ledger.state, "clean");
  });
});

describe("formatting", () => {
  it("writes the byte delta so a zero stays a measured value", () => {
    assert.deepEqual(formatByteDelta(1024, 1089, "B"), { delta: 65, text: "+65 B" });
    assert.deepEqual(formatByteDelta(1024, 1024, "B"), { delta: 0, text: "0 B" });
    assert.deepEqual(formatByteDelta(100, 88, "字节"), { delta: -12, text: "-12 字节" });
    assert.deepEqual(formatByteDelta(null, 88, "B"), { delta: null, text: "" });
  });

  it("groups byte counts", () => {
    assert.equal(formatByteCount(1089, "字节"), "1,089 字节");
    assert.equal(formatByteCount(0, "B"), "0 B");
    assert.equal(formatByteCount(undefined, "B"), "—");
  });

  it("scales a phase duration from milliseconds to seconds without losing the value", () => {
    assert.equal(formatPhaseMs(3), "3 ms");
    assert.equal(formatPhaseMs(999), "999 ms");
    assert.equal(formatPhaseMs(1000), "1 s");
    assert.equal(formatPhaseMs(1480), "1.48 s");
    assert.equal(formatPhaseMs(12000), "12 s");
    assert.equal(formatPhaseMs(100000), "100 s");
    assert.equal(formatPhaseMs(-1), "—");
  });

  it("keeps only the comparison part of a digest", () => {
    assert.equal(shortDigest(FULL_TRANSFORM.wire_sha256), "9f86d081884c…");
    assert.equal(shortDigest(""), "");
  });
});

describe("share rounding", () => {
  it("uses largest remainder so integer shares add up to the rounded covered total", () => {
    assert.deepEqual(sharesOfTotal([1, 2], 3), [33, 67]);
    assert.deepEqual(sharesOfTotal([3, 1, 208, 1480], 1692), [0, 0, 12, 88]);
    assert.equal(sharesOfTotal([3, 1, 208, 1480], 1692).reduce((sum, value) => sum + value, 0), 100);
  });

  it("breaks ties in list order", () => {
    assert.deepEqual(sharesOfTotal([1, 1, 1], 3), [34, 33, 33]);
  });

  it("does not scale a partial breakdown up to 100%", () => {
    assert.deepEqual(sharesOfTotal([1, 1], 5), [20, 20]);
  });

  it("returns zeros without a denominator", () => {
    assert.deepEqual(sharesOfTotal([1, 2], 0), [0, 0]);
    assert.deepEqual(sharesOfTotal([], 10), []);
  });
});

describe("masked pairs", () => {
  const payload = {
    items: [
      {
        rule: "openai.project_key",
        stand_in: "sk-proj-AAAA1111",
        value_length: 17,
        start: 40,
        end: 57,
        confidence: "high",
        original: "sk-proj-REALSECRET",
      },
      {
        rule: "openai.project_key",
        stand_in: "sk-proj-AAAA1111",
        value_length: 17,
        start: 120,
        end: 137,
        confidence: "high",
        original: "sk-proj-REALSECRET",
      },
      {
        rule: "dsn.password",
        stand_in: "hunter2-fake",
        value_length: 12,
        start: 300,
        end: 312,
        original: "hunter2-real",
      },
    ],
  };

  it("groups occurrences of the same replacement and keeps the offsets", () => {
    const rows = buildMaskPairRows(payload);
    assert.equal(rows.length, 2);
    assert.equal(rows[0].rule, "openai.project_key");
    assert.equal(rows[0].length, 17);
    assert.deepEqual(rows[0].offsets, [
      { start: 40, end: 57 },
      { start: 120, end: 137 },
    ]);
    assert.equal(rows[1].rule, "dsn.password");
  });

  it("never carries a masked original out of the helper", () => {
    const rows = buildMaskPairRows(payload);
    const serialized = JSON.stringify(rows);
    // "original" is not even a field name the view knows about.
    assert.equal(serialized.includes("original"), false);
    // And the matched values themselves are nowhere in the output.
    for (const secret of ["sk-proj-REALSECRET", "hunter2-real"]) {
      assert.equal(serialized.includes(secret), false);
    }
  });

  it("accepts a bare array, a null payload and a payload with no items", () => {
    assert.equal(buildMaskPairRows(payload.items).length, 2);
    assert.deepEqual(buildMaskPairRows(null), []);
    assert.deepEqual(buildMaskPairRows({}), []);
  });
});

/*
 * The lane removed the remaining legacy classes from its two files; the wave-2
 * CSS deletion is allowed to remove the rules only because nothing references
 * them any more. This keeps a future edit from quietly reintroducing the old
 * wrapper classes the kit replaced.
 */
describe("components stay on the kit", () => {
  const LEGACY = [
    "breakdown-card",
    "breakdown-title",
    "breakdown-list",
    "breakdown-row",
    "breakdown-label",
    "trace-subline",
    "code-block",
    "raw-grid",
    "protocol-column",
    "protocol-head",
    "panel-head",
    "detail-meta-pill",
    "stat-card",
    'className="mono"',
  ];

  for (const file of ["TraceWaterfall.jsx", "TraceTransformDiff.jsx"]) {
    it(`${file} contains no legacy class`, () => {
      const source = readFileSync(new URL(`../src/components/monitor/${file}`, import.meta.url), "utf8");
      for (const legacy of LEGACY) {
        assert.equal(source.includes(legacy), false, `${file} still references ${legacy}`);
      }
    });
  }
});
