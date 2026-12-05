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
