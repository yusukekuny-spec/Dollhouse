// Run with node --test tools/chat-stream.test.mjs. No network or GPU required.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";

const source = readFileSync(new URL("../internal/saya/ui/saya.js", import.meta.url), "utf8");
const start = source.indexOf("async function say(text)");
const end = source.indexOf("\n// --- settings", start);

for (const ending of ["\n", "\r\n", ""]) {
  test("chat stream tail " + JSON.stringify(ending), async () => {
    assert.ok(start >= 0 && end > start);
    const talk = [];
    const chunks = ['data: {"choices":[{"delta":{"content":"one"}}]}\r', '\ndata:{"choices":[{"delta":{"content":"two"}}]}' + ending];
    if (ending) chunks.push("data: [DONE]" + ending);
    const body = new ReadableStream({
      start(controller) {
        for (const chunk of chunks) controller.enqueue(new TextEncoder().encode(chunk));
        controller.close();
      }
    });
    await runInNewContext(source.slice(start, end) + '\nsay("test")', {
      talk, AbortController, TextDecoderStream, head: {}, view: "talk", tab: "saya",
      fillTalk() {}, drawTalk() {}, $: () => ({value: "auto"}),
      fetch: async () => ({ok: true, body})
    });
    assert.equal(talk[1].text, "onetwo");
    assert.equal(talk[1].note, "");
  });
}
