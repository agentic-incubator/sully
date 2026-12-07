import assert from "node:assert/strict";
import { test } from "node:test";

import { loadTranscript, play } from "./transcript.js";

test("the add-on answers the recorded conversation exactly as recorded", async (t) => {
  const transcript = loadTranscript();
  assert.ok(transcript.steps.length >= 30);
  const replies = await play(transcript.steps);
  for (const [i, step] of transcript.steps.entries()) {
    await t.test(step.name, () => {
      assert.deepEqual(replies[i], step.reply);
    });
  }
});

test("step names are unique, so a failure names one step", () => {
  const names = loadTranscript().steps.map((s) => s.name);
  assert.equal(new Set(names).size, names.length);
});

// release-please bumps the version in manifest.json and in the recorded ping (steps[0], see
// release-please-config.json), so the two must agree and the ping must stay the first step.
test("the recorded ping names the add-on's own version", async () => {
  const { readFile } = await import("node:fs/promises");
  const manifest = JSON.parse(await readFile(new URL("../manifest.json", import.meta.url), "utf8"));
  const first = loadTranscript().steps[0];
  assert.equal(first.name, "ping");
  assert.equal(first.reply.result.addon, manifest.version);
});
