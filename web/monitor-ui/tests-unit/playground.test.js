import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import { apiPaths } from "../src/lib/api.ts";
import { NAV_GROUPS } from "../src/lib/nav.ts";
import {
  createPlaygroundSSEAccumulator,
  extractPlaygroundText,
  finishPlaygroundSSE,
  PLAYGROUND_PROTOCOLS,
  parsePlaygroundMaxTokens,
  parsePlaygroundSSEBlock,
  pushPlaygroundSSEChunk,
} from "../src/lib/playground.ts";
import enPlayground from "../src/locales/en/playground.ts";
import zhPlayground from "../src/locales/zh-CN/playground.ts";

const page = readFileSync(new URL("../src/routes/PlaygroundPage.tsx", import.meta.url), "utf8");
const app = readFileSync(new URL("../src/App.tsx", import.meta.url), "utf8");

describe("playground response helpers", () => {
  it("declares the three protocol families", () => {
    assert.deepEqual([...PLAYGROUND_PROTOCOLS], ["chat_completions", "responses", "anthropic_messages"]);
  });

  it("extracts chat completion text, refusal and legacy text", () => {
    assert.equal(
      extractPlaygroundText({ choices: [{ message: { role: "assistant", content: "hello" } }] }, "chat_completions"),
      "hello",
    );
    assert.equal(
      extractPlaygroundText(
        { choices: [{ message: { content: [{ type: "text", text: "part one " }, { type: "text", text: "part two" }] } }] },
        "chat_completions",
      ),
      "part one part two",
    );
    assert.equal(
      extractPlaygroundText({ choices: [{ message: { content: null, refusal: "cannot help" } }] }, "chat_completions"),
      "cannot help",
    );
    assert.equal(extractPlaygroundText({ choices: [{ text: "legacy completion" }] }, "chat_completions"), "legacy completion");
    assert.equal(extractPlaygroundText({ choices: [] }, "chat_completions"), "");
    assert.equal(extractPlaygroundText(null, "chat_completions"), "");
  });

  it("extracts Anthropic Messages text blocks", () => {
    assert.equal(
      extractPlaygroundText(
        { content: [{ type: "text", text: "alpha" }, { type: "tool_use", id: "tool-1" }, { type: "text", text: "beta" }] },
        "anthropic_messages",
      ),
      "alphabeta",
    );
    assert.equal(extractPlaygroundText({ content: "plain string" }, "anthropic_messages"), "plain string");
    assert.equal(extractPlaygroundText({ completion: "legacy completion" }, "anthropic_messages"), "legacy completion");
    assert.equal(extractPlaygroundText({ content: [] }, "anthropic_messages"), "");
  });

  it("extracts Responses output_text and output item parts", () => {
    assert.equal(extractPlaygroundText({ output_text: "quick answer" }, "responses"), "quick answer");
    assert.equal(
      extractPlaygroundText(
        {
          output: [
            { type: "reasoning", summary: [] },
            { type: "message", content: [{ type: "output_text", text: "from " }, { type: "output_text", text: "items" }] },
          ],
        },
        "responses",
      ),
      "from items",
    );
    assert.equal(extractPlaygroundText({ output: [] }, "responses"), "");
  });

  it("keeps Responses reasoning items out of the visible output", () => {
    assert.equal(
      extractPlaygroundText(
        {
          output: [
            {
              type: "reasoning",
              content: [{ type: "reasoning_text", text: "internal chain of thought" }],
            },
            { type: "message", content: [{ type: "output_text", text: "visible answer" }] },
          ],
        },
        "responses",
      ),
      "visible answer",
    );
    assert.equal(
      extractPlaygroundText(
        { output: [{ type: "reasoning", content: [{ type: "reasoning_text", text: "internal only" }] }] },
        "responses",
      ),
      "",
    );
  });

  it("returns a raw string response unchanged", () => {
    assert.equal(extractPlaygroundText("raw text", "responses"), "raw text");
  });
});

describe("playground SSE block parser", () => {
  it("extracts chat delta content and ignores empty blocks", () => {
    const block = 'data: {"choices":[{"delta":{"content":"Hel"}}]}';
    assert.deepEqual(parsePlaygroundSSEBlock(block, "chat_completions"), { text: "Hel", done: false });
    assert.deepEqual(parsePlaygroundSSEBlock("", "chat_completions"), { text: "", done: false });
    assert.deepEqual(parsePlaygroundSSEBlock("event: ping", "chat_completions"), { text: "", done: false });
  });

  it("tolerates CRLF line endings and multi-line data", () => {
    const block = 'event: chunk\r\ndata: {"choices":[{"delta":{"content":"lo"}}]}\r\n';
    assert.deepEqual(parsePlaygroundSSEBlock(block, "chat_completions"), { text: "lo", done: false });
  });

  it("recognizes the DONE sentinel and malformed JSON without throwing", () => {
    assert.deepEqual(parsePlaygroundSSEBlock("data: [DONE]", "chat_completions"), { text: "", done: true });
    assert.deepEqual(parsePlaygroundSSEBlock("data: {not json", "chat_completions"), { text: "", done: false });
    assert.deepEqual(parsePlaygroundSSEBlock("data: 42", "chat_completions"), { text: "", done: false });
  });

  it("parses the trailing playground.meta event into metadata", () => {
    const block = [
      "event: playground.meta",
      'data: {"trace_id":"trace-9","selected_upstream_id":"up-1","duration_ms":420,"ttft_ms":120,"usage":{"input_tokens":12,"output_tokens":8,"total_tokens":20},"secret_masking":{"triggered":true,"count":3,"rules":[{"rule":"openai_api_key","count":2}]}}',
    ].join("\n");
    const parsed = parsePlaygroundSSEBlock(block, "chat_completions");
    assert.equal(parsed.text, "");
    assert.equal(parsed.done, true);
    assert.equal(parsed.metadata?.trace_id, "trace-9");
    assert.equal(parsed.metadata?.selected_upstream_id, "up-1");
    assert.equal(parsed.metadata?.duration_ms, 420);
    assert.equal(parsed.metadata?.ttft_ms, 120);
    assert.deepEqual(parsed.metadata?.usage, { input_tokens: 12, output_tokens: 8, total_tokens: 20 });
    assert.equal(parsed.metadata?.secret_masking?.count, 3);
    assert.equal(parsed.metadata?.secret_masking?.rules[0]?.rule, "openai_api_key");
  });

  it("drops a malformed playground.meta payload without throwing", () => {
    assert.deepEqual(parsePlaygroundSSEBlock("event: playground.meta\ndata: {oops", "chat_completions"), {
      text: "",
      done: false,
    });
  });

  it("extracts Anthropic streaming deltas and block starts", () => {
    assert.deepEqual(
      parsePlaygroundSSEBlock('data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"Hi"}}', "anthropic_messages"),
      { text: "Hi", done: false },
    );
    assert.deepEqual(
      parsePlaygroundSSEBlock('data: {"type":"content_block_start","content_block":{"type":"text","text":"Start"}}', "anthropic_messages"),
      { text: "Start", done: false },
    );
    assert.deepEqual(
      parsePlaygroundSSEBlock('data: {"type":"message_start","message":{}}', "anthropic_messages"),
      { text: "", done: false },
    );
  });

  it("extracts Responses streaming deltas and skips reasoning deltas", () => {
    assert.deepEqual(
      parsePlaygroundSSEBlock('data: {"type":"response.output_text.delta","delta":"world"}', "responses"),
      { text: "world", done: false },
    );
    assert.deepEqual(
      parsePlaygroundSSEBlock('data: {"type":"response.reasoning_summary_text.delta","delta":"thinking"}', "responses"),
      { text: "", done: false },
    );
    assert.deepEqual(
      parsePlaygroundSSEBlock('data: {"type":"response.completed","response":{}}', "responses"),
      { text: "", done: false },
    );
  });

  it("surfaces in-stream error events for every protocol family", () => {
    assert.deepEqual(parsePlaygroundSSEBlock('data: {"error":{"message":"upstream boom"}}', "chat_completions"), {
      text: "",
      done: false,
      error: "upstream boom",
    });
    assert.deepEqual(
      parsePlaygroundSSEBlock(
        'event: error\ndata: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}',
        "anthropic_messages",
      ),
      { text: "", done: true, error: "Overloaded" },
    );
    assert.deepEqual(
      parsePlaygroundSSEBlock(
        'event: response.failed\ndata: {"type":"response.failed","response":{"status":"failed","error":{"code":"server_error","message":"model failed"}}}',
        "responses",
      ),
      { text: "", done: true, error: "model failed" },
    );
  });

  it("splits CRLF and LF SSE streams at every chunk boundary", () => {
    for (const newline of ["\n", "\r\n"]) {
      const stream = [
        "event: chunk",
        'data: {"choices":[{"delta":{"content":"Hel"}}]}',
        "",
        'data: {"choices":[{"delta":{"content":"lo"}}]}',
        "",
        "event: playground.meta",
        'data: {"trace_id":"trace-chunk","ok":true}',
        "",
      ].join(newline);
      const run = (chunks) => {
        const accumulator = createPlaygroundSSEAccumulator();
        const results = [];
        for (const chunk of chunks) {
          results.push(...pushPlaygroundSSEChunk(accumulator, chunk, "chat_completions"));
        }
        results.push(...finishPlaygroundSSE(accumulator, "chat_completions"));
        return results;
      };
      for (let split = 0; split <= stream.length; split++) {
        const results = run([stream.slice(0, split), stream.slice(split)]);
        assert.equal(
          results.map((result) => result.text).join(""),
          "Hello",
          `text lost at split ${split} with newline ${JSON.stringify(newline)}`,
        );
        assert.equal(
          results.find((result) => result.metadata)?.metadata?.trace_id,
          "trace-chunk",
          `metadata lost at split ${split} with newline ${JSON.stringify(newline)}`,
        );
      }
      const byteByByte = run([...stream]);
      assert.equal(byteByByte.map((result) => result.text).join(""), "Hello");
      assert.equal(byteByByte.find((result) => result.metadata)?.metadata?.trace_id, "trace-chunk");
    }
  });

  it("parses an unterminated final block at end of stream", () => {
    const accumulator = createPlaygroundSSEAccumulator();
    const pushed = pushPlaygroundSSEChunk(
      accumulator,
      'data: {"choices":[{"delta":{"content":"tail"}}]}',
      "chat_completions",
    );
    assert.deepEqual(pushed, []);
    assert.deepEqual(finishPlaygroundSSE(accumulator, "chat_completions"), [{ text: "tail", done: false }]);
  });
});

describe("playground form helpers", () => {
  it("normalizes optional max tokens into the API field", () => {
    assert.equal(parsePlaygroundMaxTokens(""), 0);
    assert.equal(parsePlaygroundMaxTokens("   "), 0);
    assert.equal(parsePlaygroundMaxTokens("512"), 512);
    assert.equal(parsePlaygroundMaxTokens(" 42 "), 42);
    assert.equal(parsePlaygroundMaxTokens("1.5"), 0);
    assert.equal(parsePlaygroundMaxTokens("abc"), 0);
    assert.equal(parsePlaygroundMaxTokens("Infinity"), 0);
  });
});

describe("Browser Playground UI contract", () => {
  it("registers the API path and the route", () => {
    assert.equal(apiPaths.playgroundRun, "/api/playground/run");
    assert.match(app, /const PlaygroundPage = lazy\(\(\) => import\("@\/routes\/PlaygroundPage"\)/);
    assert.match(app, /<Route path="\/playground" element=\{<PlaygroundPage \/>\} \/>/);
  });

  it("exposes the page in the overview rail group", () => {
    const overview = NAV_GROUPS.find((group) => group.id === "overview");
    const item = overview?.items.find((entry) => entry.to === "/playground");
    assert.ok(item, "/playground is reachable from the rail");
    assert.equal(item.labelKey, "nav.playground");
    assert.equal(item.icon, "play");
  });

  it("uses the shared single-select dropdowns and loads every enabled model", () => {
    assert.match(page, /import \{ Select, SelectContent, SelectItem, SelectTrigger, SelectValue \} from "@\/components\/ui\/select"/);
    assert.match(page, /apiPaths\.modelSquare, \{ scope: "enabled" \}/);
    assert.doesNotMatch(page, /<select\b/);
    assert.doesNotMatch(page, /<datalist\b/);
    // Both the protocol family and the model are single-select dropdowns.
    assert.equal(page.match(/<Select\b/g)?.length, 2);
  });

  it("posts the form payload and relays streamed responses", () => {
    assert.match(page, /fetch\(apiPaths\.playgroundRun, \{/);
    assert.match(page, /method: "POST"/);
    assert.match(page, /protocol,\s*model: trimmedModel,/);
    assert.match(page, /max_tokens: parsePlaygroundMaxTokens\(maxTokens\)/);
    assert.match(page, /pushPlaygroundSSEChunk\(accumulator, decoder\.decode/);
    assert.match(page, /finishPlaygroundSSE\(accumulator, protocol\)/);
    assert.match(page, /extractPlaygroundText\(payload\.response, protocol\)/);
    assert.match(page, /to=\{`\/traces\/\$\{encodeURIComponent\(traceId\)\}`\}/);
  });

  it("ships every playground copy key in both languages", () => {
    const keys = new Set([...page.matchAll(/["'](playground\.[A-Za-z.]+)["']/g)].map((match) => match[1]));
    assert.ok(keys.size >= 30, `expected the playground copy keys, found ${keys.size}`);
    for (const [language, table] of [
      ["en", enPlayground],
      ["zh-CN", zhPlayground],
    ]) {
      for (const key of keys) {
        assert.equal(typeof table[key], "string", `${language}/${key} is missing`);
        assert.notEqual(table[key].trim(), "", `${language}/${key} is empty`);
      }
    }
    assert.equal(enPlayground["playground.title"], "Browser Playground");
    assert.equal(zhPlayground["playground.title"], "在线调试台");
  });
});
