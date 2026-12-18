import assert from "node:assert/strict";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { describe, it } from "node:test";
import { fileURLToPath } from "node:url";

const SRC = fileURLToPath(new URL("../src/", import.meta.url));
const HAN = /[\u4e00-\u9fff]/;

function walk(dir) {
  const out = [];
  for (const name of readdirSync(dir)) {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) {
      if (name === "locales") continue;
      out.push(...walk(path));
    } else if (name.endsWith(".tsx")) {
      out.push(path);
    }
  }
  return out;
}

/** Strip block and line comments; strings are kept, because they are the point. */
function stripComments(source) {
  return source.replace(/\/\*[\s\S]*?\*\//g, "").replace(/^\s*\/\/.*$/gm, "");
}

describe("no hardcoded Chinese in components", () => {
  it("has no user-visible Han text outside the locale dictionaries", () => {
    const offenders = [];
    for (const file of walk(SRC)) {
      const code = stripComments(readFileSync(file, "utf8"));
      code.split("\n").forEach((line, index) => {
        if (HAN.test(line)) {
          offenders.push(`${file.replace(SRC, "src/")}:${index + 1}: ${line.trim().slice(0, 100)}`);
        }
      });
    }
    assert.deepEqual(offenders, [], `hardcoded Chinese found:\n${offenders.join("\n")}`);
  });
});
