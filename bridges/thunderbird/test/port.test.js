import assert from "node:assert/strict";
import { test } from "node:test";

import { flush } from "./mock.js";
import { setup } from "./helpers.js";

test("starting listens for new mail and moves, then opens the connection to sully", () => {
  const { mock, bridge } = setup({ started: false });
  assert.equal(mock.state.connects, 0);
  bridge.start();
  assert.deepEqual(mock.state.calls, ["messages.onNewMailReceived.addListener", "messages.onMoved.addListener", "runtime.connectNative"]);
  assert.equal(mock.state.ports.at(0).name, "sully");
  assert.equal(bridge.connected(), true);
});

test("starting twice does not listen or connect twice", () => {
  const { mock, bridge } = setup();
  bridge.start();
  bridge.connect();
  assert.equal(mock.state.connects, 1);
  assert.equal(mock.state.listeners.newMail.length, 1);
  assert.equal(mock.state.listeners.moved.length, 1);
});

test("a request that arrives on the port is answered on the port", async () => {
  const { mock } = setup();
  mock.host.send({ id: 7, op: "ping" });
  await flush();
  assert.equal(mock.state.sent.length, 1);
  assert.equal(mock.state.sent.at(0).id, 7);
  assert.equal(mock.state.sent.at(0).ok, true);
  mock.host.send({ id: 8, op: "delete_everything" });
  await flush();
  assert.deepEqual(mock.state.sent.at(1).error.code, "unknown_op");
});

test("when the helper goes away the add-on connects again, waiting longer each time", async () => {
  const { mock, bridge } = setup();
  for (let round = 0; round < 7; round++) {
    mock.host.drop("the helper exited");
    assert.equal(bridge.connected(), false);
    await flush();
    assert.equal(bridge.connected(), true, `round ${round}`);
  }
  assert.equal(mock.state.connects, 8);
  assert.deepEqual(mock.state.sleeps, [1000, 2000, 5000, 15000, 30000, 30000, 30000]);
});

test("after a connection that lasted, the waiting starts short again", async () => {
  const { mock } = setup();
  mock.host.drop("exited");
  await flush();
  mock.host.drop("exited");
  await flush();
  assert.deepEqual(mock.state.sleeps, [1000, 2000]);
  mock.state.clock += 60000; // the third connection stays up for a minute
  mock.host.drop("exited");
  await flush();
  assert.deepEqual(mock.state.sleeps, [1000, 2000, 1000]);
});

test("a helper that is not installed is retried, not hammered", async () => {
  const { mock, bridge } = setup({ started: false });
  mock.state.connectRefused = "No such native application sully";
  bridge.start();
  await flush();
  // Each refusal schedules exactly one new try, after a wait.
  assert.ok(mock.state.connects >= 2);
  assert.ok(mock.state.connects <= mock.state.sleeps.length + 1, `${mock.state.connects} tries, ${mock.state.sleeps.length} waits`);
  assert.deepEqual(mock.state.sleeps.slice(0, 5), [1000, 2000, 5000, 15000, 30000]);
  mock.state.connectRefused = "";
  await flush();
  assert.equal(bridge.connected(), true);
  assert.ok(mock.state.log.some((line) => line.includes("No such native application")));
});

test("connectNative throwing does not stop the add-on", async () => {
  const { mock, bridge } = setup({ started: false });
  mock.state.connectThrows = true;
  bridge.start();
  assert.equal(bridge.connected(), false);
  mock.state.connectThrows = false;
  await flush();
  assert.equal(bridge.connected(), true);
  assert.equal(mock.state.connects, 2);
});

test("an old port closing late does not drop the new connection", async () => {
  const { mock, bridge } = setup();
  const old = mock.state.ports.at(0);
  mock.host.drop("exited");
  await flush();
  assert.equal(mock.state.ports.length, 2);
  for (const fn of old.onDisconnectListeners) {
    fn({});
  }
  await flush();
  assert.equal(bridge.connected(), true);
  assert.equal(mock.state.connects, 2);
});

test("new mail is announced to sully without any of its content", async () => {
  const { mock } = setup();
  mock.deliver("account1", "INBOX", {
    id: "fresh@mail.example.org",
    date: "2026-12-05T10:00:00Z",
    author: "Lee Chen <lee@fabrikam.example>",
    to: ["dana.reyes@example.com"],
    subject: "A subject that must not be in the event",
    plain: "Text that must not be in the event",
  });
  assert.deepEqual(mock.state.sent, [{ event: "new_mail", data: { account: "account1", path: "INBOX", count: 1 } }]);
});

test("new mail reopens a connection that was lost", async () => {
  const { mock, bridge } = setup();
  mock.host.drop("exited");
  assert.equal(bridge.connected(), false);
  mock.deliver("account2", "Inbox", { id: "wake@contoso.example", date: "2026-12-05T11:00:00Z", author: "Priya Nair <priya@contoso.example>", to: [], subject: "Wake up" });
  assert.equal(bridge.connected(), true);
  assert.deepEqual(mock.state.sent.at(-1), { event: "new_mail", data: { account: "account2", path: "Inbox", count: 1 } });
});

test("a move the person makes in Thunderbird is announced with the folder it went to", async () => {
  const { mock } = setup();
  const live = mock.state.messages.find((m) => m.account === "account1" && m.path === "INBOX" && m.id === "g1.invoice@mail.acme.example").live;
  const [dest] = await mock.api.folders.query({ accountId: "account1", path: "/2026/11" });
  await mock.api.messages.move([live], dest.id); // the person, not the add-on, moves it
  const events = mock.state.sent.filter((f) => f.event === "moved");
  assert.deepEqual(events, [{ event: "moved", data: { account: "account1", to: "2026/11", count: 1 } }]);
});

test("a reply that cannot be posted is dropped without an error", async () => {
  const { mock, bridge } = setup();
  mock.state.ports.at(0).closed = true; // closed, but Thunderbird has not told the add-on yet
  const reply = await bridge.handle({ id: 1, op: "ping" });
  assert.equal(reply.ok, true);
  assert.deepEqual(mock.state.sent, []);
  assert.ok(mock.state.log.some((line) => line.includes("could not answer sully")));
});
