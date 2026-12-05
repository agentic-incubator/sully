import assert from "node:assert/strict";
import { test } from "node:test";

import {
  CODES,
  EXTRA_HEADERS,
  FRAME_LIMIT,
  OPS,
  REPLY_BUDGET,
  bytesOf,
  cleanPath,
  compareItems,
  creationProblem,
  cutToBudget,
  destinationProblem,
  isMonthPath,
  listable,
  pickHeaders,
  priority,
  slim,
  toError,
} from "../rules.js";
import { loadJSON } from "./mock.js";

const cases = loadJSON("../../../testdata/thunderbird/guard_cases.json");

test("the list of requests is exactly the eight sully needs", () => {
  assert.deepEqual(OPS, ["ping", "accounts", "folders", "list", "get", "body", "ensure_folder", "move"]);
});

test("month folder names", async (t) => {
  for (const c of cases.month_paths) {
    await t.test(JSON.stringify(c.path), () => {
      assert.equal(isMonthPath(c.path), c.want);
    });
  }
});

test("where mail may be moved", async (t) => {
  for (const c of cases.destinations) {
    await t.test(c.name, () => {
      const problem = destinationProblem({ path: c.path, special: c.special, above: c.above, root: c.root, virtual: c.virtual }, c.restore);
      assert.equal(problem === "", c.allowed, problem);
    });
  }
});

test("which folders may be created", async (t) => {
  for (const c of cases.creations) {
    await t.test(c.name, () => {
      const problem = creationProblem(c.path, c.above);
      assert.equal(problem === "", c.allowed, problem);
    });
  }
});

test("which folder a message is reported in", async (t) => {
  for (const c of cases.priorities) {
    await t.test(c.path, () => {
      assert.equal(priority(c.special, c.path), c.want);
    });
  }
});

test("Trash, Junk, Drafts, Templates and the Outbox are never listed", () => {
  for (const kind of ["trash", "junk", "drafts", "templates", "outbox"]) {
    assert.equal(listable([kind]), false, kind);
  }
  for (const kind of [[], ["inbox"], ["sent"], ["archives"]]) {
    assert.equal(listable(kind), true, JSON.stringify(kind));
  }
});

test("messages are ordered oldest first, then by Message-ID", () => {
  const items = [
    { date: 20, id: "b" },
    { date: 10, id: "z" },
    { date: 20, id: "a" },
  ];
  assert.deepEqual(
    items.sort(compareItems).map((i) => i.id),
    ["z", "a", "b"],
  );
  assert.equal(compareItems({ date: 1, id: "a" }, { date: 1, id: "a" }), 0);
});

test("cleanPath drops Thunderbird's leading slash", () => {
  assert.equal(cleanPath("/INBOX"), "INBOX");
  assert.equal(cleanPath("/[Gmail]/Sent Mail"), "[Gmail]/Sent Mail");
  assert.equal(cleanPath("/"), "");
  assert.equal(cleanPath(undefined), "");
});

test("slim carries no body, no Thunderbird ids and bounded text", () => {
  const header = {
    id: 42,
    headerMessageId: "a@example.com",
    date: new Date("2026-12-01T00:00:00Z"),
    author: "A".repeat(2000),
    recipients: Array.from({ length: 500 }, (_, i) => `r${i}@example.com`),
    ccList: null,
    bccList: undefined,
    subject: "S".repeat(5000),
    read: true,
    flagged: false,
    size: 123,
    folder: { id: "account1://INBOX" },
    body: "must not travel",
  };
  const m = slim(header, "INBOX");
  assert.deepEqual(Object.keys(m).sort(), ["author", "bcc", "cc", "date", "flagged", "id", "path", "read", "size", "subject", "to"]);
  assert.equal(m.id, "a@example.com");
  assert.equal(m.date, Date.parse("2026-12-01T00:00:00Z"));
  assert.equal(m.author.length, 500);
  assert.equal(m.subject.length, 1000);
  assert.equal(m.to.length, 200);
  assert.deepEqual(m.cc, []);
  assert.equal(slim({ ...header, date: "not a date" }, "INBOX").date, 0);
});

test("pickHeaders keeps only the named headers, whatever their letter case", () => {
  const got = pickHeaders({
    "List-ID": ["<a.example.com>"],
    "list-unsubscribe": ["<https://example.com/u>"],
    Subject: ["never passed on"],
    Received: ["from somewhere"],
    "X-Secret": ["no"],
    References: [],
  });
  assert.deepEqual(got, { "list-id": ["<a.example.com>"], "list-unsubscribe": ["<https://example.com/u>"] });
  assert.deepEqual(pickHeaders(null), {});
  for (const name of Object.keys(pickHeaders(Object.fromEntries(EXTRA_HEADERS.map((h) => [h.toUpperCase(), ["x"]]))))) {
    assert.ok(EXTRA_HEADERS.includes(name));
  }
});

test("cutToBudget shortens text until it fits", () => {
  assert.deepEqual(cutToBudget("short", 100), { text: "short", cut: false });
  const long = cutToBudget("x".repeat(5000), 1000);
  assert.equal(long.cut, true);
  assert.ok(bytesOf(long.text) <= 1000);
  assert.ok(long.text.length > 0);
  const wide = cutToBudget("é".repeat(5000), 1000);
  assert.ok(bytesOf(wide.text) <= 1000);
  assert.deepEqual(cutToBudget(undefined, 10), { text: "", cut: false });
});

test("a reply always leaves room under the frame limit", () => {
  assert.ok(REPLY_BUDGET < FRAME_LIMIT);
  assert.ok(FRAME_LIMIT <= 1024 * 1024);
});

test("toError never lets an unknown code through", () => {
  assert.deepEqual(toError(new Error("boom")), { code: "failed", message: "boom" });
  const coded = new Error("no");
  coded.code = "refused";
  assert.equal(toError(coded).code, "refused");
  coded.code = "made_up";
  assert.equal(toError(coded).code, "failed");
  coded.code = 18;
  assert.equal(toError(coded).code, "failed");
  assert.equal(toError("text").message, "text");
  assert.equal(toError(new Error("m".repeat(1000))).message.length, 300);
  assert.ok(CODES.includes("failed"));
});
