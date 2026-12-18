// Shared set-up for the add-on's tests.
import { createBridge } from "../core.js";
import { createMock, loadMailbox } from "./mock.js";

// setup builds a stand-in Thunderbird and the add-on on top of it. started: false leaves the
// add-on unstarted.
export function setup(options = {}) {
  const mock = createMock(options.mailbox || loadMailbox(), options);
  const bridge = createBridge(mock.api, mock.env());
  if (options.started !== false) {
    bridge.start();
  }
  let nextId = 0;
  // ask sends one request and returns the reply frame.
  const ask = (op, args) => bridge.handle({ id: ++nextId, op, args });
  // ok sends one request and returns its result, failing the test when the add-on refuses.
  const ok = async (op, args) => {
    const reply = await ask(op, args);
    if (!reply.ok) {
      throw new Error(`${op} failed: ${reply.error.code}: ${reply.error.message}`);
    }
    return reply.result;
  };
  // code sends one request and returns the error code of the reply, or "" when it succeeded.
  const code = async (op, args) => {
    const reply = await ask(op, args);
    return reply.ok ? "" : reply.error.code;
  };
  return { mock, bridge, ask, ok, code };
}

// listAll reads a whole listing page by page and returns the Message-IDs in order.
export async function listAll(ok, args) {
  const ids = [];
  const pages = [];
  let after = null;
  let snap = "";
  for (let i = 0; i < 10000; i++) {
    const result = await ok("list", { ...args, after, snap });
    pages.push(result);
    ids.push(...result.messages.map((m) => m.id));
    if (!result.next) {
      return { ids, pages };
    }
    after = { date: result.next.date, id: result.next.id };
    snap = result.next.snap;
  }
  throw new Error("the listing never ended");
}

// Thunderbird functions that change something. Since 0.2.0 the add-on never calls any of them.
export const CHANGING = ["folders.create", "folders.rename", "folders.delete", "folders.move", "folders.copy", "messages.move", "messages.copy", "messages.archive", "messages.delete", "messages.update"];
