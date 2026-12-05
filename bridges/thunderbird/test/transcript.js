// A recorded conversation between sully and the add-on, kept in
// testdata/thunderbird/transcript.json and played against the made-up mailbox.
//
// The same file is played in Go against sully's stand-in add-on
// (internal/bridge/thunderbird/thunderbirdtest), so the stand-in cannot drift away from what the
// real add-on answers.
//
// To add a step: add its name and request to the JSON file, then run
//   node bridges/thunderbird/test/transcript.js --record
// and read the answer it wrote before committing it.
import { writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { loadJSON } from "./mock.js";
import { setup } from "./helpers.js";

const FILE = "../../../testdata/thunderbird/transcript.json";

export function loadTranscript() {
  return loadJSON(FILE);
}

// tidy makes two answers comparable: wording is left out (the Go stand-in words things its own
// way) and listing tokens, which hold the time, are blanked.
export function tidy(value) {
  if (Array.isArray(value)) {
    return value.map(tidy);
  }
  if (value && typeof value === "object") {
    const out = {};
    for (const [key, inner] of Object.entries(value)) {
      if (key === "message" && typeof inner === "string") {
        continue;
      }
      out[key] = key === "snap" ? "*" : tidy(inner);
    }
    return out;
  }
  return value;
}

// play runs every step in order on one fresh add-on and returns the answers. "$after" and "$snap"
// in a request stand for where the previous listing stopped.
export async function play(steps) {
  const { ask } = setup();
  const replies = [];
  let next = null;
  for (const step of steps) {
    const args = { ...(step.request.args || {}) };
    if (args.after === "$after") {
      args.after = next ? { date: next.date, id: next.id } : null;
    }
    if (args.snap === "$snap") {
      args.snap = next ? next.snap : "";
    }
    const reply = await ask(step.request.op, args);
    if (reply.ok && reply.result && "next" in reply.result) {
      next = reply.result.next;
    }
    replies.push(tidy(reply.ok ? { ok: true, result: reply.result } : { ok: false, error: reply.error }));
  }
  return replies;
}

if (process.argv.includes("--record") && process.argv[1] === fileURLToPath(import.meta.url)) {
  const transcript = loadTranscript();
  const replies = await play(transcript.steps);
  transcript.steps = transcript.steps.map((step, i) => ({ name: step.name, request: step.request, reply: replies[i] }));
  writeFileSync(new URL(FILE, import.meta.url), JSON.stringify(transcript, null, 2) + "\n");
  console.log(`recorded ${replies.length} steps`);
}
