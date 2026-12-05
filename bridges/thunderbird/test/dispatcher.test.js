import assert from "node:assert/strict";
import { test } from "node:test";

import { OPS } from "../rules.js";
import { loadManifest } from "./mock.js";
import { CHANGING, setup } from "./helpers.js";

test("requests that are not on the list are refused before Thunderbird is touched", async (t) => {
  const refused = [
    "delete",
    "archive",
    "send",
    "compose",
    "update",
    "copy",
    "rename_folder",
    "delete_folder",
    "mark_read",
    "tags",
    "import",
    "eval",
    "PING",
    "ping ",
    "move\u0000",
    "__proto__",
    "constructor",
    "toString",
    "",
  ];
  for (const op of refused) {
    await t.test(JSON.stringify(op), async () => {
      const { mock, ask } = setup();
      const before = mock.state.calls.length;
      const reply = await ask(op, { account: "account1", from: "INBOX", to: "[Gmail]/Trash", ids: ["g1.invoice@mail.acme.example"] });
      assert.equal(reply.ok, false);
      assert.equal(reply.error.code, "unknown_op");
      assert.equal(mock.state.calls.length, before, "no Thunderbird function may run for a refused request");
    });
  }
});

test("the operation must be a plain string", async () => {
  const { ask } = setup();
  for (const op of [null, undefined, 7, ["ping"], { toString: () => "ping" }]) {
    const reply = await ask(op, {});
    assert.equal(reply.error.code, "unknown_op");
  }
});

test("every listed request is known to the dispatcher", async () => {
  const { ask } = setup();
  for (const op of OPS) {
    const reply = await ask(op, {});
    assert.notEqual(reply.ok ? "" : reply.error.code, "unknown_op", op);
  }
});

test("a frame without a numeric id gets no answer", async () => {
  const { mock, bridge } = setup();
  for (const frame of [null, undefined, "ping", 7, {}, { op: "ping" }, { id: "1", op: "ping" }]) {
    assert.equal(await bridge.handle(frame), null);
  }
  assert.deepEqual(mock.state.sent, []);
});

test("a reply repeats the request's id and goes out through the port", async () => {
  const { mock, bridge } = setup();
  const reply = await bridge.handle({ id: 41, op: "ping" });
  assert.equal(reply.id, 41);
  assert.deepEqual(mock.state.sent, [reply]);
});

test("ping reports the add-on and Thunderbird versions", async () => {
  const { ok } = setup();
  assert.deepEqual(await ok("ping"), { protocol: 1, addon: loadManifest().version, app: "Thunderbird", app_version: "161.0" });
});

test("accounts lists every account with its addresses and top folders", async () => {
  const { ok } = setup();
  const { accounts } = await ok("accounts");
  assert.deepEqual(
    accounts.map((a) => [a.id, a.type, a.emails]),
    [
      ["account1", "imap", ["dana.reyes@example.com"]],
      ["account2", "ews", ["dana@contoso.example", "dana.reyes@contoso.example"]],
      ["account3", "imap", ["dana@fabrikam.example"]],
      ["account4", "local", []],
    ],
  );
  assert.deepEqual(accounts.at(0).top, ["INBOX", "[Gmail]", "Receipts", "2026"]);
});

test("folders lists real folders only: no account root, no saved searches", async () => {
  const { ok } = setup();
  const gmail = await ok("folders", { account: "account1" });
  assert.deepEqual(gmail.folders.at(0), { path: "INBOX", name: "Inbox", special: ["inbox"] });
  assert.ok(gmail.folders.every((f) => f.path !== "" && !f.path.startsWith("/")));
  assert.equal(gmail.folders.length, 11);
  const other = await ok("folders", { account: "account3" });
  assert.deepEqual(
    other.folders.map((f) => f.path),
    ["INBOX", "Sent", "Trash", "Templates"],
  );
});

test("requests with missing or wrong arguments are refused as bad requests", async (t) => {
  const bad = [
    ["folders", {}],
    ["folders", { account: 7 }],
    ["list", { account: "" }],
    ["list", { account: "account1", path: "a//b" }],
    ["get", { account: "account1", path: "INBOX" }],
    ["get", { account: "account1", path: "", id: "x" }],
    ["body", { account: "account1", path: "INBOX", id: "" }],
    ["ensure_folder", { account: "account1" }],
    ["ensure_folder", { account: "account1", path: "2026/../12" }],
    ["move", { account: "account1", from: "INBOX", to: "2026/11" }],
    ["move", { account: "account1", from: "INBOX", to: "2026/11", ids: [] }],
    ["move", { account: "account1", from: "INBOX", to: "2026/11", ids: [7] }],
    ["move", { account: "account1", from: "INBOX", to: "2026/11", ids: "g1" }],
    ["move", { account: "account1", from: "", to: "2026/11", ids: ["a"] }],
    ["move", { account: "account1", from: "INBOX", to: "2026/11", ids: Array.from({ length: 501 }, (_, i) => `m${i}@example.com`) }],
  ];
  for (const [op, args] of bad) {
    await t.test(`${op} ${JSON.stringify(args).slice(0, 80)}`, async () => {
      const { mock, code } = setup();
      assert.equal(await code(op, args), "bad_request");
      for (const name of CHANGING) {
        assert.equal(mock.callsTo(name), 0);
      }
    });
  }
});

test("an account or folder Thunderbird does not have is reported as not found", async () => {
  const { code } = setup();
  assert.equal(await code("folders", { account: "account99" }), "not_found");
  assert.equal(await code("list", { account: "account99" }), "not_found");
  assert.equal(await code("list", { account: "account1", path: "Nowhere" }), "not_found");
  assert.equal(await code("get", { account: "account1", path: "Nowhere", id: "x@example.com" }), "not_found");
  assert.equal(await code("get", { account: "account1", path: "INBOX", id: "nobody@example.com" }), "not_found");
});

test("reading never calls a function that changes anything", async () => {
  const { mock, ok } = setup();
  await ok("ping");
  await ok("accounts");
  await ok("folders", { account: "account1" });
  await ok("list", { account: "account1" });
  await ok("get", { account: "account1", path: "INBOX", id: "g1.invoice@mail.acme.example", headers: true });
  await ok("body", { account: "account1", path: "INBOX", id: "g1.invoice@mail.acme.example" });
  for (const name of CHANGING) {
    assert.equal(mock.callsTo(name), 0, name);
  }
});
