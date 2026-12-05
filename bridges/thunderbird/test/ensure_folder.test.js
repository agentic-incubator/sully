import assert from "node:assert/strict";
import { test } from "node:test";

import { setup } from "./helpers.js";

test("a folder that is already there is returned and nothing is created", async () => {
  const { mock, ok } = setup();
  const result = await ok("ensure_folder", { account: "account1", path: "2026/11" });
  assert.deepEqual(result, { folder: { path: "2026/11", name: "11", special: [] }, created: false });
  assert.equal(mock.callsTo("folders.create"), 0);
});

test("the Inbox can be asked for (an undo does) without creating or changing it", async () => {
  const { mock, ok } = setup();
  const result = await ok("ensure_folder", { account: "account1", path: "INBOX" });
  assert.deepEqual(result.folder, { path: "INBOX", name: "Inbox", special: ["inbox"] });
  assert.equal(result.created, false);
  assert.equal(mock.callsTo("folders.create"), 0);
});

test("a missing month is created inside the year that is already there", async () => {
  const { mock, ok } = setup();
  const result = await ok("ensure_folder", { account: "account1", path: "2026/12" });
  assert.deepEqual(result, { folder: { path: "2026/12", name: "12", special: [] }, created: true });
  assert.equal(mock.callsTo("folders.create"), 1);
  assert.ok(mock.folderPaths("account1").includes("2026/12"));
});

test("a missing year and month are created one level at a time", async () => {
  const { mock, ok } = setup();
  const before = mock.folderPaths("account2");
  const result = await ok("ensure_folder", { account: "account2", path: "2027/01" });
  assert.equal(result.folder.path, "2027/01");
  assert.equal(result.created, true);
  assert.equal(mock.callsTo("folders.create"), 2);
  assert.deepEqual(mock.folderPaths("account2"), [...before, "2027", "2027/01"].sort());
});

test("asking twice creates once", async () => {
  const { mock, ok } = setup();
  await ok("ensure_folder", { account: "account1", path: "2027/02" });
  const again = await ok("ensure_folder", { account: "account1", path: "2027/02" });
  assert.equal(again.created, false);
  assert.equal(mock.callsTo("folders.create"), 2);
});

test("when Thunderbird says the folder already exists, the add-on looks it up instead of failing", async () => {
  const { mock, ok } = setup();
  mock.state.createRace = true;
  const result = await ok("ensure_folder", { account: "account1", path: "2026/12" });
  assert.equal(result.folder.path, "2026/12");
  assert.equal(result.created, false);
  assert.equal(mock.callsTo("folders.create"), 1);
});

test("a folder is found by its name even when Thunderbird's path for it is not what was asked", async () => {
  const { mock, ok } = setup();
  // Thunderbird shows the folder as "2027" but keeps it under another path.
  mock.state.folders.push({ accountId: "account3", path: "Y2027", name: "2027", special: [] });
  const result = await ok("ensure_folder", { account: "account3", path: "2027/03" });
  assert.equal(result.folder.path, "Y2027/03");
  assert.equal(mock.callsTo("folders.create"), 1);
});

test("only month folders are ever created", async (t) => {
  for (const path of ["Receipts/New", "Trash", "Archives", "Projects/Old", "INBOX/Family"]) {
    await t.test(path, async () => {
      const { mock, code } = setup();
      assert.equal(await code("ensure_folder", { account: "account2", path }), "not_found");
      assert.equal(mock.callsTo("folders.create"), 0);
    });
  }
});

test("no folder is created inside Trash, Junk, Sent, Drafts or the Archives", async (t) => {
  const inside = [
    ["account1", "[Gmail]/Trash/2026/12"],
    ["account1", "[Gmail]/Spam/2026/12"],
    ["account1", "[Gmail]/Sent Mail/2026/12"],
    ["account1", "[Gmail]/Drafts/2026/12"],
    ["account1", "[Gmail]/All Mail/2026/12"],
    ["account2", "Deleted Items/2026/12"],
    ["account2", "Archive/2026/12"],
    ["account2", "Outbox/2026/12"],
    ["account3", "Templates/2026/12"],
  ];
  for (const [account, path] of inside) {
    await t.test(path, async () => {
      const { mock, code } = setup();
      assert.equal(await code("ensure_folder", { account, path }), "refused");
      assert.equal(mock.callsTo("folders.create"), 0);
    });
  }
});

test("a month folder may be created under the Inbox, for servers that keep every folder there", async () => {
  const { mock, ok } = setup();
  const result = await ok("ensure_folder", { account: "account3", path: "INBOX/2026/12" });
  assert.equal(result.folder.path, "INBOX/2026/12");
  assert.equal(mock.callsTo("folders.create"), 2);
});

test("when Thunderbird cannot create the folder the reply says so", async () => {
  const { mock, ask } = setup();
  mock.state.folders.find((f) => f.accountId === "account3" && f.isRoot).noChildren = true;
  const reply = await ask("ensure_folder", { account: "account3", path: "2026/12" });
  assert.equal(reply.ok, false);
  assert.equal(reply.error.code, "failed");
  assert.match(reply.error.message, /could not create the folder 2026/);
});

test("an account Thunderbird does not have is not found", async () => {
  const { code } = setup();
  assert.equal(await code("ensure_folder", { account: "account99", path: "2026/12" }), "not_found");
});

test("creating folders is the only change ensure_folder ever asks for", async () => {
  const { mock, ok } = setup();
  await ok("ensure_folder", { account: "account2", path: "2028/05" });
  const changing = mock.state.calls.filter((c) => !["accounts.get", "folders.query", "folders.getSubFolders", "runtime.connectNative"].includes(c) && !c.endsWith(".addListener"));
  assert.deepEqual([...new Set(changing)], ["folders.create"]);
});
