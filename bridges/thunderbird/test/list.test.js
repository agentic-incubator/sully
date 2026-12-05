import assert from "node:assert/strict";
import { test } from "node:test";

import { FRAME_LIMIT, bytesOf } from "../rules.js";
import { loadMailbox } from "./mock.js";
import { listAll, setup } from "./helpers.js";

const GMAIL_ORDER = [
  ["g6.archived@lists.example.org", "[Gmail]/All Mail"],
  ["g5.filed@mail.contoso.example", "2026/11"],
  ["g3.receipt@shop.fabrikam.example", "Receipts"],
  ["g1.invoice@mail.acme.example", "INBOX"],
  ["g2.newsletter@news.northwind.example", "INBOX"],
  ["g9.notlocal@mail.contoso.example", "INBOX"],
  ["g4.reply@example.com", "[Gmail]/Sent Mail"],
];

test("a whole account is listed oldest first, each message once, in its best folder", async () => {
  const { ok } = setup();
  const result = await ok("list", { account: "account1" });
  assert.deepEqual(
    result.messages.map((m) => [m.id, m.path]),
    GMAIL_ORDER,
  );
  assert.equal(result.next, null);
});

test("Junk and Trash are not listed, and a message with no Message-ID is left out", async () => {
  const { ok } = setup();
  const gmail = await ok("list", { account: "account1" });
  assert.ok(!gmail.messages.some((m) => m.id.startsWith("g7.")));
  assert.ok(!gmail.messages.some((m) => m.id === ""));
  const outlook = await ok("list", { account: "account2" });
  assert.deepEqual(
    outlook.messages.map((m) => [m.id, m.path]),
    [
      ["o1.meeting@contoso.example", "Inbox"],
      ["o2.report@contoso.example", "Inbox"],
      ["o3.sent@contoso.example", "Sent Items"],
    ],
  );
});

test("one folder is listed as it is, even when a message is also somewhere better", async () => {
  const { ok } = setup();
  const all = await ok("list", { account: "account1", path: "[Gmail]/All Mail" });
  assert.equal(all.messages.length, 7);
  assert.ok(all.messages.every((m) => m.path === "[Gmail]/All Mail"));
  const inbox = await ok("list", { account: "account1", path: "INBOX" });
  assert.deepEqual(
    inbox.messages.map((m) => m.id),
    ["g1.invoice@mail.acme.example", "g2.newsletter@news.northwind.example", "g9.notlocal@mail.contoso.example"],
  );
});

test("a listing carries details only: no body and none of Thunderbird's ids", async () => {
  const { ok } = setup();
  const { messages } = await ok("list", { account: "account1", path: "INBOX" });
  assert.deepEqual(messages.at(0), {
    id: "g1.invoice@mail.acme.example",
    date: Date.parse("2026-11-28T08:15:00Z"),
    author: "Acme Billing <billing@acme.example>",
    to: ["Dana Reyes <dana.reyes@example.com>"],
    cc: [],
    bcc: [],
    subject: "Your November invoice from Acme",
    read: false,
    flagged: true,
    size: 18250,
    path: "INBOX",
  });
});

test("since leaves out older mail", async () => {
  const { ok } = setup();
  const result = await ok("list", { account: "account1", since: Date.parse("2026-12-01T07:00:00Z") });
  assert.deepEqual(
    result.messages.map((m) => m.id),
    ["g2.newsletter@news.northwind.example", "g9.notlocal@mail.contoso.example", "g4.reply@example.com"],
  );
});

test("pages follow one another without gaps or repeats", async (t) => {
  for (const limit of [1, 2, 3, 6, 7, 100]) {
    await t.test(`limit ${limit}`, async () => {
      const { ok, mock } = setup({ pageSize: 2 });
      const { ids, pages } = await listAll(ok, { account: "account1", limit });
      assert.deepEqual(
        ids,
        GMAIL_ORDER.map((x) => x.at(0)),
      );
      assert.ok(pages.every((p) => p.messages.length <= limit));
      assert.ok(mock.callsTo("messages.continueList") > 0, "Thunderbird's own pages must be read to the end");
    });
  }
});

test("a later page still works after the add-on forgot the listing", async () => {
  const first = setup();
  const page1 = await first.ok("list", { account: "account1", limit: 3 });
  assert.equal(page1.messages.length, 3);
  // A fresh add-on, as after Thunderbird restarted: the token means nothing to it.
  const second = setup();
  const page2 = await second.ok("list", { account: "account1", limit: 100, after: { date: page1.next.date, id: page1.next.id }, snap: page1.next.snap });
  assert.deepEqual(
    page2.messages.map((m) => m.id),
    GMAIL_ORDER.slice(3).map((x) => x.at(0)),
  );
  assert.equal(page2.next, null);
});

test("a listing is read from Thunderbird once and reused for its later pages", async () => {
  const { ok, mock } = setup();
  const page1 = await ok("list", { account: "account1", path: "INBOX", limit: 1 });
  const scans = mock.callsTo("messages.query");
  const page2 = await ok("list", { account: "account1", path: "INBOX", limit: 1, after: page1.next, snap: page1.next.snap });
  assert.equal(mock.callsTo("messages.query"), scans);
  assert.equal(page2.messages.at(0).id, "g2.newsletter@news.northwind.example");
});

test("a message that moved away since the listing was made is left out, not reported in the wrong place", async () => {
  const { ok, mock } = setup();
  const page1 = await ok("list", { account: "account1", path: "INBOX", limit: 1 });
  const gone = mock.state.messages.find((m) => m.path === "INBOX" && m.id === "g2.newsletter@news.northwind.example");
  gone.path = "Receipts";
  const page2 = await ok("list", { account: "account1", path: "INBOX", limit: 5, after: page1.next, snap: page1.next.snap });
  assert.deepEqual(
    page2.messages.map((m) => m.id),
    ["g9.notlocal@mail.contoso.example"],
  );
});

test("every reply stays under the 1 MB frame limit, however many messages there are", async () => {
  const mailbox = loadMailbox();
  const subject = "A long subject line about nothing in particular. ".repeat(20);
  for (let i = 0; i < 3000; i++) {
    mailbox.messages.push({
      account: "account3",
      paths: ["INBOX"],
      id: `bulk${String(i).padStart(5, "0")}@bulk.example.org`,
      date: new Date(Date.parse("2026-01-01T00:00:00Z") + i * 60000).toISOString(),
      author: "Bulk Sender <bulk@bulk.example.org>",
      to: Array.from({ length: 10 }, (_, n) => `Reader ${n} <reader${n}@example.org>`),
      cc: [],
      subject,
      read: false,
      flagged: false,
      size: 1000,
      headers: {},
      plain: "",
      html: "",
    });
  }
  const { ok } = setup({ mailbox, pageSize: 500 });
  const { ids, pages } = await listAll(ok, { account: "account3", path: "INBOX", limit: 1000 });
  assert.equal(ids.length, 3001);
  assert.equal(new Set(ids).size, 3001);
  assert.ok(pages.length > 3, "a full page of 1000 would be over the budget, so it must be split");
  for (const page of pages) {
    assert.ok(bytesOf({ id: 123456789, ok: true, result: page }) < FRAME_LIMIT);
    assert.ok(page.messages.length > 0);
  }
});

test("the page size is kept between 1 and 1000", async () => {
  const { ok } = setup();
  assert.equal((await ok("list", { account: "account1", limit: 0 })).messages.length, 1);
  assert.equal((await ok("list", { account: "account1", limit: -5 })).messages.length, 7);
  assert.equal((await ok("list", { account: "account1", limit: 99999 })).messages.length, 7);
});
