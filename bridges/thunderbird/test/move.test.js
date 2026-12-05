import assert from "node:assert/strict";
import { test } from "node:test";

import { setup } from "./helpers.js";

const G1 = "g1.invoice@mail.acme.example";
const G2 = "g2.newsletter@news.northwind.example";
const G9 = "g9.notlocal@mail.contoso.example";

function outcomes(result) {
  return result.results.map((r) => [r.id, r.ok ? "ok" : r.code]);
}

test("mail is moved into a month folder and each message is confirmed", async () => {
  const { mock, ok } = setup();
  const result = await ok("move", { account: "account1", from: "INBOX", to: "2026/11", ids: [G1, G2] });
  assert.deepEqual(result, { results: [{ id: G1, ok: true }, { id: G2, ok: true }] });
  assert.deepEqual(mock.where("account1", G1), ["2026/11", "[Gmail]/All Mail"]);
  assert.deepEqual(mock.where("account1", G2), ["2026/11", "[Gmail]/All Mail"]);
  assert.equal(mock.callsTo("messages.move"), 1);
});

test("the guard rails: mail is never moved anywhere but a month folder", async (t) => {
  const refused = [
    ["Trash", "account1", "[Gmail]/Trash"],
    ["Junk", "account1", "[Gmail]/Spam"],
    ["Drafts", "account1", "[Gmail]/Drafts"],
    ["All Mail", "account1", "[Gmail]/All Mail"],
    ["Sent", "account1", "[Gmail]/Sent Mail"],
    ["an ordinary folder", "account1", "Receipts"],
    ["a year folder inside Trash", "account1", "[Gmail]/Trash/2026"],
    ["Outlook's Deleted Items", "account2", "Deleted Items"],
    ["Outlook's Junk", "account2", "Junk Email"],
    ["Outlook's Archive", "account2", "Archive"],
    ["the Outbox", "account2", "Outbox"],
    ["Templates", "account3", "Templates"],
  ];
  for (const [name, account, to] of refused) {
    await t.test(name, async () => {
      const { mock, code } = setup();
      const from = account === "account2" ? "Inbox" : "INBOX";
      assert.equal(await code("move", { account, from, to, ids: ["anything@example.com"] }), "refused");
      assert.equal(mock.callsTo("messages.move"), 0);
    });
  }
});

test("the account itself and saved searches are not folders mail can go to", async () => {
  const { mock, code } = setup();
  assert.equal(await code("move", { account: "account3", from: "INBOX", to: "Saved Search", ids: ["x1.hello@fabrikam.example"], restore: true }), "not_found");
  assert.equal(await code("move", { account: "account3", from: "INBOX", to: "", ids: ["x1.hello@fabrikam.example"] }), "bad_request");
  assert.equal(await code("move", { account: "account3", from: "INBOX", to: "/", ids: ["x1.hello@fabrikam.example"] }), "bad_request");
  assert.equal(mock.callsTo("messages.move"), 0);
});

test("the Inbox is only a destination for an undo", async () => {
  const { mock, ok, code } = setup();
  const G5 = "g5.filed@mail.contoso.example";
  assert.equal(await code("move", { account: "account1", from: "2026/11", to: "INBOX", ids: [G5] }), "refused");
  assert.equal(mock.callsTo("messages.move"), 0);
  const result = await ok("move", { account: "account1", from: "2026/11", to: "INBOX", ids: [G5], restore: true });
  assert.deepEqual(outcomes(result), [[G5, "ok"]]);
  assert.deepEqual(mock.where("account1", G5), ["INBOX", "[Gmail]/All Mail"]);
});

test("an undo still cannot reach Trash, Junk, Drafts, Templates, the Outbox or the Archives", async (t) => {
  const refused = [
    ["account1", "[Gmail]/Trash"],
    ["account1", "[Gmail]/Spam"],
    ["account1", "[Gmail]/Drafts"],
    ["account1", "[Gmail]/All Mail"],
    ["account1", "[Gmail]/Trash/2026"],
    ["account2", "Deleted Items"],
    ["account2", "Outbox"],
    ["account3", "Templates"],
  ];
  for (const [account, to] of refused) {
    await t.test(to, async () => {
      const { mock, code } = setup();
      assert.equal(await code("move", { account, from: account === "account2" ? "Inbox" : "INBOX", to, ids: ["anything@example.com"], restore: true }), "refused");
      assert.equal(mock.callsTo("messages.move"), 0);
    });
  }
});

test("restore must be exactly true", async () => {
  const { code } = setup();
  for (const restore of ["true", 1, {}, "yes"]) {
    assert.equal(await code("move", { account: "account1", from: "2026/11", to: "INBOX", ids: ["g5.filed@mail.contoso.example"], restore }), "refused");
  }
});

test("a move is confirmed by looking in both folders when Thunderbird sends no event", async () => {
  const { mock, ok } = setup();
  mock.state.silentMoves = true;
  const result = await ok("move", { account: "account1", from: "INBOX", to: "2026/11", ids: [G1] });
  assert.deepEqual(outcomes(result), [[G1, "ok"]]);
  assert.deepEqual(mock.state.sleeps || [], [], "nothing to wait for when the first look already shows it");
});

test("the add-on waits for a message that takes a moment to show up", async () => {
  const { mock, ok } = setup();
  mock.state.silentMoves = true;
  mock.state.arrivalDelay = 1000;
  const result = await ok("move", { account: "account1", from: "INBOX", to: "2026/11", ids: [G1] });
  assert.deepEqual(outcomes(result), [[G1, "ok"]]);
  assert.ok((mock.state.sleeps || []).length >= 2, "it must have looked again after waiting");
});

test("a message that left its folder but never showed up is reported as unconfirmed", async () => {
  const { mock, ok } = setup();
  mock.state.silentMoves = true;
  mock.state.arrivalDelay = 10 * 60 * 1000;
  const result = await ok("move", { account: "account1", from: "INBOX", to: "2026/11", ids: [G1], wait_ms: 2000 });
  assert.deepEqual(outcomes(result), [[G1, "unconfirmed"]]);
  const waited = (mock.state.sleeps || []).reduce((a, b) => a + b, 0);
  assert.ok(waited >= 2000 && waited < 3000, `waited ${waited} ms`);
});

test("copied, not moved: a message still in its old folder is an error", async () => {
  const { mock, ok } = setup();
  // Gmail keeps sent mail in Sent whatever happens; the stand-in copies instead of moving.
  const G4 = "g4.reply@example.com";
  const result = await ok("move", { account: "account1", from: "[Gmail]/Sent Mail", to: "2026/11", ids: [G4], wait_ms: 1200 });
  assert.deepEqual(outcomes(result), [[G4, "copied_not_moved"]]);
  assert.match(result.results.at(0).message, /copied this message instead of moving it/);
  assert.deepEqual(mock.where("account1", G4), ["2026/11", "[Gmail]/All Mail", "[Gmail]/Sent Mail"]);
  const waited = (mock.state.sleeps || []).reduce((a, b) => a + b, 0);
  assert.ok(waited >= 1200, "it must wait for the whole confirmation time before giving up");
});

test("a move Thunderbird refused is reported for each message, with its reason", async () => {
  const { mock, ok } = setup();
  mock.state.moveThrows = "the folder is read-only";
  const result = await ok("move", { account: "account1", from: "INBOX", to: "2026/11", ids: [G1, G2], wait_ms: 0 });
  assert.deepEqual(outcomes(result), [
    [G1, "not_moved"],
    [G2, "not_moved"],
  ]);
  assert.match(result.results.at(0).message, /read-only/);
  assert.deepEqual(mock.where("account1", G1), ["INBOX", "[Gmail]/All Mail"]);
});

test("each message gets its own result, in the order asked", async () => {
  const { mock, ok } = setup();
  // G9 is already in 2026/11 and no longer in the Inbox; one id is unknown.
  mock.state.messages.find((m) => m.id === G9 && m.path === "INBOX").path = "2026/11";
  const result = await ok("move", { account: "account1", from: "INBOX", to: "2026/11", ids: ["nobody@example.com", G2, G9, G1] });
  assert.deepEqual(result.results.at(0).code, "not_found");
  assert.deepEqual(result.results.at(1), { id: G2, ok: true });
  assert.deepEqual(result.results.at(2), { id: G9, ok: true, note: "already_there" });
  assert.deepEqual(result.results.at(3), { id: G1, ok: true });
});

test("an id asked for twice is moved once", async () => {
  const { ok } = setup();
  const result = await ok("move", { account: "account1", from: "INBOX", to: "2026/11", ids: [G1, G1] });
  assert.deepEqual(outcomes(result), [[G1, "ok"]]);
});

test("two copies of one message in a folder are both moved", async () => {
  const { mock, ok } = setup();
  const twin = mock.state.messages.find((m) => m.id === G1 && m.path === "INBOX");
  mock.state.messages.push({ ...twin, live: mock.state.nextLive++ });
  const result = await ok("move", { account: "account1", from: "INBOX", to: "2026/11", ids: [G1] });
  assert.deepEqual(outcomes(result), [[G1, "ok"]]);
  assert.ok(!mock.where("account1", G1).includes("INBOX"));
});

test("moving within one folder moves nothing", async () => {
  const { mock, ok } = setup();
  const result = await ok("move", { account: "account1", from: "2026/11", to: "2026/11", ids: ["g5.filed@mail.contoso.example", "nobody@example.com"] });
  assert.deepEqual(outcomes(result), [
    ["g5.filed@mail.contoso.example", "ok"],
    ["nobody@example.com", "not_found"],
  ]);
  assert.equal(mock.callsTo("messages.move"), 0);
});

test("a folder that is not there is not found, and nothing moves", async () => {
  const { mock, code } = setup();
  assert.equal(await code("move", { account: "account1", from: "INBOX", to: "2026/12", ids: [G1] }), "not_found");
  assert.equal(await code("move", { account: "account1", from: "Nowhere", to: "2026/11", ids: [G1] }), "not_found");
  assert.equal(await code("move", { account: "account99", from: "INBOX", to: "2026/11", ids: [G1] }), "not_found");
  assert.equal(mock.callsTo("messages.move"), 0);
});

test("a move works in an Outlook account too", async () => {
  const { mock, ok } = setup();
  await ok("ensure_folder", { account: "account2", path: "2026/12" });
  const result = await ok("move", { account: "account2", from: "Inbox", to: "2026/12", ids: ["o1.meeting@contoso.example", "o2.report@contoso.example"] });
  assert.deepEqual(outcomes(result), [
    ["o1.meeting@contoso.example", "ok"],
    ["o2.report@contoso.example", "ok"],
  ]);
  assert.deepEqual(mock.where("account2", "o1.meeting@contoso.example"), ["2026/12"]);
});

test("the only functions that change anything are create-folder and move", async () => {
  const { mock, ok } = setup();
  await ok("ensure_folder", { account: "account1", path: "2026/12" });
  await ok("move", { account: "account1", from: "INBOX", to: "2026/12", ids: [G1] });
  await ok("move", { account: "account1", from: "2026/12", to: "INBOX", ids: [G1], restore: true });
  const reading = [
    "accounts.get",
    "accounts.list",
    "folders.query",
    "folders.getSubFolders",
    "folders.getParentFolders",
    "messages.query",
    "messages.continueList",
    "messages.get",
    "messages.getFull",
    "messages.getHeaders",
    "runtime.connectNative",
    "runtime.getManifest",
    "runtime.getBrowserInfo",
    "messages.onNewMailReceived.addListener",
    "messages.onMoved.addListener",
  ];
  const changing = [...new Set(mock.state.calls.filter((c) => !reading.includes(c)))].sort();
  assert.deepEqual(changing, ["folders.create", "messages.move"]);
});
