import assert from "node:assert/strict";
import { test } from "node:test";

import { BODY_BUDGET, FRAME_LIMIT, bytesOf } from "../rules.js";
import { loadMailbox } from "./mock.js";
import { setup } from "./helpers.js";

const G1 = "g1.invoice@mail.acme.example";
const G2 = "g2.newsletter@news.northwind.example";

test("a message is found by account, folder and Message-ID alone", async () => {
  const { ok } = setup();
  const { message } = await ok("get", { account: "account1", path: "INBOX", id: G1 });
  assert.equal(message.id, G1);
  assert.equal(message.path, "INBOX");
  assert.equal(message.subject, "Your November invoice from Acme");
});

test("the same Message-ID is looked up in the folder that was asked for", async () => {
  const { ok } = setup();
  const inbox = await ok("get", { account: "account1", path: "INBOX", id: G1 });
  const all = await ok("get", { account: "account1", path: "[Gmail]/All Mail", id: G1 });
  assert.equal(inbox.message.path, "INBOX");
  assert.equal(all.message.path, "[Gmail]/All Mail");
});

test("a remembered Thunderbird id is checked before it is trusted", async () => {
  const { mock, ok, code } = setup();
  await ok("list", { account: "account1", path: "INBOX" });
  const queries = mock.callsTo("messages.query");
  await ok("get", { account: "account1", path: "INBOX", id: G1 });
  assert.equal(mock.callsTo("messages.query"), queries, "a listed message is found again without searching");

  // Thunderbird restarts: every message gets a new id, and an old id now names another message.
  const inbox = mock.state.messages.filter((m) => m.path === "INBOX" && m.account === "account1");
  const g1 = inbox.find((m) => m.id === G1);
  const g2 = inbox.find((m) => m.id === G2);
  [g1.live, g2.live] = [g2.live, g1.live];
  const again = await ok("get", { account: "account1", path: "INBOX", id: G1 });
  assert.equal(again.message.id, G1);
  assert.equal(again.message.subject, "Your November invoice from Acme");
  assert.ok(mock.callsTo("messages.query") > queries, "a stale id must fall back to a search by Message-ID");

  // The message leaves the folder: the old id must not find it elsewhere.
  g1.path = "Receipts";
  assert.equal(await code("get", { account: "account1", path: "INBOX", id: G1 }), "not_found");
  assert.equal((await ok("get", { account: "account1", path: "Receipts", id: G1 })).message.path, "Receipts");
});

test("a message is found even when Thunderbird's first page of results is empty", async () => {
  const { mock, ok } = setup();
  // Thunderbird hands back what it has after a second, even if that is nothing yet.
  const query = mock.api.messages.query;
  mock.api.messages.query = async (info) => {
    const page = await query(info);
    mock.state.lists.set("list-slow", { rest: page.messages, size: 0 });
    return { id: "list-slow", messages: [] };
  };
  const { message } = await ok("get", { account: "account1", path: "INBOX", id: G1 });
  assert.equal(message.id, G1);
  assert.equal(mock.callsTo("messages.continueList"), 1);
});

test("extra headers are read only when asked, and only the ones sully needs", async () => {
  const { mock, ok } = setup();
  const plain = await ok("get", { account: "account1", path: "INBOX", id: G1 });
  assert.equal(plain.headers, undefined);
  assert.equal(mock.callsTo("messages.getHeaders"), 0);
  assert.equal(mock.callsTo("messages.getFull"), 0);

  const rich = await ok("get", { account: "account1", path: "INBOX", id: G1, headers: true });
  assert.deepEqual(rich.headers, {
    "list-id": ["Acme billing notices <billing.acme.example>"],
    "list-unsubscribe": ["<https://acme.example/unsubscribe?u=4711>, <mailto:leave@acme.example>"],
    "list-unsubscribe-post": ["List-Unsubscribe=One-Click"],
    precedence: ["bulk"],
  });
  assert.equal(mock.callsTo("messages.getHeaders"), 1);
  assert.equal(mock.callsTo("messages.getFull"), 0, "the body is not read for headers");

  const reply = await ok("get", { account: "account1", path: "[Gmail]/Sent Mail", id: "g4.reply@example.com", headers: true });
  assert.deepEqual(reply.headers["in-reply-to"], ["<g1.invoice@mail.acme.example>"]);
  assert.deepEqual(reply.headers.references, ["<g0.first@mail.acme.example> <g1.invoice@mail.acme.example>"]);
  assert.deepEqual(reply.headers["reply-to"], ["Dana Reyes <dana.reyes@example.com>"]);
});

test("headers must be asked for with exactly true", async () => {
  const { mock, ok } = setup();
  await ok("get", { account: "account1", path: "INBOX", id: G1, headers: "true" });
  assert.equal(mock.callsTo("messages.getHeaders"), 0);
});

test("on a Thunderbird without getHeaders the add-on reads the headers another way", async () => {
  const { mock, ok } = setup({ withoutGetHeaders: true });
  const rich = await ok("get", { account: "account1", path: "INBOX", id: G2, headers: true });
  assert.deepEqual(rich.headers, {
    "list-id": ["<weekly.news.northwind.example>"],
    "list-unsubscribe": ["<https://news.northwind.example/u/abc123>"],
    "auto-submitted": ["auto-generated"],
  });
  assert.equal(mock.callsTo("messages.getFull"), 1);
  assert.equal(JSON.stringify(rich).includes("Winter timetable"), false, "no body text may come back with the headers");
});

test("when the headers cannot be read the message's details still come back", async () => {
  const { ok } = setup();
  const result = await ok("get", { account: "account1", path: "INBOX", id: "g9.notlocal@mail.contoso.example", headers: true });
  assert.equal(result.message.subject, "Your itinerary");
  assert.equal(result.headers, undefined);
  assert.equal(result.headers_missing, true);
});

test("body returns the plain text and the HTML, and nothing from attachments", async () => {
  const { ok } = setup();
  const invoice = await ok("body", { account: "account1", path: "INBOX", id: G1 });
  assert.match(invoice.plain, /^Hello Dana,/);
  assert.match(invoice.html, /<b>2026-1107<\/b>/);
  assert.equal(invoice.truncated, false);

  const newsletter = await ok("body", { account: "account1", path: "INBOX", id: G2 });
  assert.equal(newsletter.plain, "");
  assert.match(newsletter.html, /Winter timetable/);

  const report = await ok("body", { account: "account2", path: "Inbox", id: "o2.report@contoso.example" });
  assert.equal(report.plain, "The weekly report is attached.");
  assert.equal(JSON.stringify(report).includes("ATTACHED TEXT"), false);
});

test("a body Thunderbird has not downloaded is reported as such", async () => {
  const { code } = setup();
  assert.equal(await code("body", { account: "account1", path: "INBOX", id: "g9.notlocal@mail.contoso.example" }), "body_not_local");
});

test("a huge body is cut so the reply still fits in one frame", async () => {
  const mailbox = loadMailbox();
  const big = mailbox.messages.find((m) => m.id === G1);
  big.plain = "All work and no play. éè ".repeat(200000);
  big.html = "<p>" + "x".repeat(3000000) + "</p>";
  const { ask } = setup({ mailbox });
  const reply = await ask("body", { account: "account1", path: "INBOX", id: G1 });
  assert.equal(reply.ok, true);
  assert.equal(reply.result.truncated, true);
  assert.ok(bytesOf(reply.result.plain) <= BODY_BUDGET);
  assert.ok(bytesOf(reply.result.html) <= BODY_BUDGET);
  assert.ok(bytesOf(reply) < FRAME_LIMIT);
  assert.ok(reply.result.plain.length > 1000);
});

test("a message with no readable part has an empty body, not an error", async () => {
  const { ok } = setup();
  const result = await ok("body", { account: "account1", path: "[Gmail]/All Mail", id: "g6.archived@lists.example.org" });
  assert.equal(result.plain, "Notes from the October meeting.");
  const mailbox = loadMailbox();
  mailbox.messages.find((m) => m.id === G1).plain = "";
  mailbox.messages.find((m) => m.id === G1).html = "";
  const empty = setup({ mailbox });
  assert.deepEqual(await empty.ok("body", { account: "account1", path: "INBOX", id: G1 }), { plain: "", html: "", truncated: false });
});
