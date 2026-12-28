import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";

/*
 * tokens.css states the rule: "12px is the floor". A floor that is only
 * written in a comment is one a later change steps over without noticing, and
 * the sizes that drift below it are the ones a reader cannot scan: axis ticks,
 * badges, node types. This test reads the source text rather than the built
 * CSS, so a hand-written `text-[11px]` fails here instead of in someone's eyes.
 *
 * It matches declarations, not rendered text: a computed size is the sum of
 * tokens this file does not resolve, while the declarations below are the only
 * places a size below the scale can enter.
 */

const SRC = new URL("../src/", import.meta.url).pathname;
const FLOOR_PX = 12;
const REM_PX = 16;

/** Every source file whose text can declare a font size. */
function* sourceFiles(dir) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) {
      yield* sourceFiles(path);
    } else if (/\.(tsx?|css)$/.test(entry.name)) {
      yield path;
    }
  }
}

/*
 * One pattern per way a size is spelled, each capturing the number and its
 * unit. `fontSize: 11` is a number without a unit (recharts ticks), while
 * `fontSize: "1.35rem"` carries a unit the regex has to read rather than
 * assume, or a rem value would be judged as if it were pixels.
 */
const DECLARATIONS = [
  /text-\[(\d+(?:\.\d+)?)(px|rem)\]/g,
  /font-size:\s*(\d+(?:\.\d+)?)(px|rem)\b/g,
  /fontSize:\s*["']?(\d+(?:\.\d+)?)(px|rem)?["']?\s*[,}\n]/g,
];

function pixels(amount, unit) {
  return unit === "rem" ? Number(amount) * REM_PX : Number(amount);
}

test("no source file declares text below the 12px floor", () => {
  const offenders = [];
  for (const file of sourceFiles(SRC)) {
    const lines = readFileSync(file, "utf8").split("\n");
    lines.forEach((line, index) => {
      for (const pattern of DECLARATIONS) {
        for (const match of line.matchAll(pattern)) {
          const size = pixels(match[1], match[2]);
          if (size < FLOOR_PX) {
            offenders.push(`${file.replace(SRC, "src/")}:${index + 1}: ${match[0].trim()} (${size}px)`);
          }
        }
      }
    });
  }
  assert.deepEqual(offenders, [], `text below the ${FLOOR_PX}px floor:\n${offenders.join("\n")}`);
});
