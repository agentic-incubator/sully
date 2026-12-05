// A stand-in for Thunderbird's "messenger" object, for the add-on's tests.
//
// It holds the made-up mailbox from testdata/thunderbird/mailbox.json and offers exactly the
// functions the add-on is allowed to use. Touching anything else throws, so a test fails the moment
// the add-on reaches for a function it should not have.
import { readFileSync } from "node:fs";

const here = new URL(".", import.meta.url);

export function loadJSON(relative) {
  return JSON.parse(readFileSync(new URL(relative, here), "utf8"));
}

export function loadMailbox() {
  return loadJSON("../../../testdata/thunderbird/mailbox.json");
}

export function loadManifest() {
  return loadJSON("../manifest.json");
}

// strict wraps an object so that reading a property it does not have throws.
function strict(name, target, optional = []) {
  return new Proxy(target, {
    get(obj, prop) {
      if (typeof prop === "symbol" || prop === "then" || prop === "toJSON") {
        return obj[prop];
      }
      if (!(prop in obj)) {
        if (optional.includes(prop)) {
          return undefined;
        }
        throw new Error(`the add-on used ${name}.${String(prop)}, which the stand-in does not offer`);
      }
      return obj[prop];
    },
  });
}

// createMock builds a stand-in Thunderbird. options:
//   pageSize           messages per page of a listing (default: all in one page)
//   withoutGetHeaders  leave out messages.getHeaders, as on an older Thunderbird
export function createMock(mailbox = loadMailbox(), options = {}) {
  const state = {
    accounts: [],
    folders: [],
    messages: [],
    lists: new Map(),
    nextLive: 1,
    nextList: 1,
    calls: [],
    sent: [], // every frame the add-on posted to the host
    ports: [],
    connects: 0,
    connectThrows: false,
    connectRefused: "", // when set, a new port disconnects at once with this error
    pageSize: options.pageSize || 0,
    silentMoves: false, // do not fire onMoved
    moveThrows: "", // message.move rejects with this text (after doing nothing)
    arrivalDelay: 0, // a moved message shows up in its new folder this many ms later
    createRace: false, // folders.create makes the folder and then says it already exists
    pending: [],
    clock: 0,
    listeners: { newMail: [], moved: [] },
  };

  const folderId = (accountId, path) => `${accountId}:/${path === "" ? "/" : "/" + path}`;

  for (const account of mailbox.accounts) {
    state.accounts.push({ id: account.id, name: account.name, type: account.type, emails: account.emails });
    state.folders.push({ accountId: account.id, path: "", name: "Root", special: [], isRoot: true });
    for (const f of account.folders) {
      state.folders.push({
        accountId: account.id,
        path: f.path,
        name: f.name,
        special: f.special,
        keeps: f.keeps === true,
        virtual: f.virtual === true,
        noChildren: f.no_children === true,
      });
    }
  }
  for (const m of mailbox.messages) {
    for (const path of m.paths) {
      state.messages.push({ ...m, paths: undefined, path, live: state.nextLive++ });
    }
  }

  const record = (name) => state.calls.push(name);

  function toFolder(f) {
    return {
      id: folderId(f.accountId, f.path),
      name: f.name,
      path: f.path === "" ? "/" : "/" + f.path,
      accountId: f.accountId,
      specialUse: [...f.special],
      isRoot: f.isRoot === true,
      isFavorite: false,
      isVirtual: f.virtual === true,
      isUnified: false,
      isTag: false,
    };
  }

  function folderById(id) {
    const f = state.folders.find((x) => folderId(x.accountId, x.path) === id);
    if (!f) {
      throw new Error(`Folder not found: ${id}`);
    }
    return f;
  }

  function toAccount(a) {
    return {
      id: a.id,
      name: a.name,
      type: a.type,
      identities: a.emails.map((email, i) => ({ id: `${a.id}-id${i + 1}`, accountId: a.id, email, name: "Dana Reyes" })),
      rootFolder: toFolder(state.folders.find((f) => f.accountId === a.id && f.isRoot)),
    };
  }

  function toHeader(m) {
    const f = state.folders.find((x) => x.accountId === m.account && x.path === m.path);
    return {
      id: m.live,
      headerMessageId: m.id,
      date: new Date(m.date),
      author: m.author,
      recipients: [...m.to],
      ccList: [...(m.cc || [])],
      bccList: [],
      subject: m.subject,
      read: m.read,
      flagged: m.flagged,
      junk: false,
      junkScore: 0,
      new: false,
      size: m.size,
      tags: [],
      external: false,
      headersOnly: false,
      folder: toFolder(f),
    };
  }

  function byLive(live) {
    const m = state.messages.find((x) => x.live === live);
    if (!m) {
      throw new Error(`Message not found: ${live}`);
    }
    return m;
  }

  function page(headers, size) {
    if (!size || headers.length <= size) {
      return { id: null, messages: headers };
    }
    const id = `list-${state.nextList++}`;
    state.lists.set(id, { rest: headers.slice(size), size });
    return { id, messages: headers.slice(0, size) };
  }

  function parentsOf(f) {
    const out = [];
    let path = f.path;
    while (path !== "") {
      const cut = path.lastIndexOf("/");
      path = cut < 0 ? "" : path.slice(0, cut);
      const parent = state.folders.find((x) => x.accountId === f.accountId && x.path === path);
      if (parent) {
        out.push(parent);
      }
    }
    return out;
  }

  function settle() {
    const due = state.pending.filter((p) => p.at <= state.clock);
    state.pending = state.pending.filter((p) => p.at > state.clock);
    for (const p of due) {
      state.messages.push(p.message);
    }
  }

  const api = {
    runtime: strict("runtime", {
      connectNative(name) {
        record("runtime.connectNative");
        state.connects += 1;
        if (state.connectThrows) {
          throw new Error("No such native application " + name);
        }
        const port = {
          name,
          closed: false,
          onMessageListeners: [],
          onDisconnectListeners: [],
          onMessage: { addListener: (fn) => port.onMessageListeners.push(fn) },
          onDisconnect: { addListener: (fn) => port.onDisconnectListeners.push(fn) },
          postMessage(frame) {
            if (port.closed) {
              throw new Error("Attempt to postMessage on disconnected port");
            }
            state.sent.push(JSON.parse(JSON.stringify(frame)));
          },
          disconnect() {
            port.closed = true;
          },
        };
        state.ports.push(port);
        if (state.connectRefused !== "") {
          const error = state.connectRefused;
          queueMicrotask(() => host.drop(error, port));
        }
        return port;
      },
      getManifest() {
        record("runtime.getManifest");
        return loadManifest();
      },
      async getBrowserInfo() {
        record("runtime.getBrowserInfo");
        return { name: mailbox.app.name, vendor: "Mozilla", version: mailbox.app.version, buildID: "20261124000000" };
      },
    }),
    accounts: strict("accounts", {
      async list(includeSubFolders) {
        record("accounts.list");
        if (includeSubFolders !== false) {
          throw new Error("the add-on must not ask for whole folder trees with accounts.list");
        }
        return state.accounts.map(toAccount);
      },
      async get(accountId) {
        record("accounts.get");
        const a = state.accounts.find((x) => x.id === accountId);
        return a ? toAccount(a) : null;
      },
    }),
    folders: strict("folders", {
      async query(info) {
        record("folders.query");
        return state.folders
          .filter((f) => !info.accountId || f.accountId === info.accountId)
          .map(toFolder)
          .filter((f) => info.path === undefined || f.path === info.path);
      },
      async getSubFolders(id) {
        record("folders.getSubFolders");
        const parent = folderById(id);
        const prefix = parent.path === "" ? "" : parent.path + "/";
        return state.folders
          .filter((f) => f.accountId === parent.accountId && !f.isRoot && f.path.startsWith(prefix) && !f.path.slice(prefix.length).includes("/"))
          .map(toFolder);
      },
      async getParentFolders(id) {
        record("folders.getParentFolders");
        return parentsOf(folderById(id)).map(toFolder);
      },
      async create(id, childName) {
        record("folders.create");
        const parent = folderById(id);
        if (parent.virtual) {
          throw new Error("folders.create() failed, because virtual search folders cannot have subfolders");
        }
        if (parent.noChildren) {
          throw new Error("The destination used in folders.create() does not support to create subfolders.");
        }
        const path = parent.path === "" ? childName : parent.path + "/" + childName;
        const exists = state.folders.some((f) => f.accountId === parent.accountId && f.path === path);
        if (exists) {
          throw new Error(`folders.create() failed, because ${childName} already exists in /${parent.path}`);
        }
        const made = { accountId: parent.accountId, path, name: childName, special: [] };
        state.folders.push(made);
        if (state.createRace) {
          state.createRace = false;
          throw new Error(`folders.create() failed, because ${childName} already exists in /${parent.path}`);
        }
        return toFolder(made);
      },
    }),
    messages: strict("messages", {
      async query(info) {
        record("messages.query");
        settle();
        const f = folderById(info.folderId);
        const from = info.fromDate ? Math.floor(new Date(info.fromDate).getTime() / 1000) : null;
        const hits = state.messages
          .filter((m) => m.account === f.accountId && m.path === f.path)
          .filter((m) => from === null || Math.floor(new Date(m.date).getTime() / 1000) >= from)
          .filter((m) => !info.headerMessageId || m.id === info.headerMessageId)
          .map(toHeader);
        return page(hits, state.pageSize || 0);
      },
      async continueList(id) {
        record("messages.continueList");
        const kept = state.lists.get(id);
        if (!kept) {
          throw new Error(`Message list not found: ${id}`);
        }
        state.lists.delete(id);
        return page(kept.rest, kept.size);
      },
      async get(live) {
        record("messages.get");
        return toHeader(byLive(live));
      },
      async getFull(live) {
        record("messages.getFull");
        const m = byLive(live);
        if (m.offline === false) {
          throw new Error("Error reading message: the message is not available offline");
        }
        const headers = Object.fromEntries(Object.entries(m.headers || {}).map(([k, v]) => [k.toLowerCase(), v]));
        const text = [];
        if (m.plain) {
          text.push({ contentType: "text/plain", partName: "1.1.1", body: m.plain });
        }
        if (m.html) {
          text.push({ contentType: "text/html", partName: "1.1.2", body: m.html });
        }
        const parts = [{ contentType: "multipart/alternative", partName: "1.1", parts: text }];
        if (m.attachment) {
          parts.push({ contentType: "text/plain", partName: "1.2", name: m.attachment.name, body: m.attachment.body });
        }
        return { contentType: "message/rfc822", partName: "", headers, parts: [{ contentType: "multipart/mixed", partName: "1", parts }] };
      },
      async getHeaders(live) {
        record("messages.getHeaders");
        const m = byLive(live);
        if (m.offline === false) {
          throw new Error("Error reading message: the message is not available offline");
        }
        return JSON.parse(JSON.stringify(m.headers || {}));
      },
      async move(liveIds, destinationId) {
        record("messages.move");
        if (state.moveThrows !== "") {
          throw new Error("Error moving message: " + state.moveThrows);
        }
        const dest = folderById(destinationId);
        if (dest.virtual) {
          throw new Error("messages.move() failed, because the destination is a virtual folder");
        }
        const original = [];
        const arrived = [];
        for (const live of liveIds) {
          const m = byLive(live);
          const source = state.folders.find((f) => f.accountId === m.account && f.path === m.path);
          if (source === dest) {
            continue;
          }
          const before = toHeader(m);
          const copy = { ...m, path: dest.path, live: state.nextLive++ };
          const already = state.messages.some((x) => x.account === dest.accountId && x.path === dest.path && x.id === m.id);
          if (!already) {
            if (state.arrivalDelay > 0) {
              state.pending.push({ at: state.clock + state.arrivalDelay, message: copy });
            } else {
              state.messages.push(copy);
            }
          }
          if (source.keeps) {
            continue; // Thunderbird copies when it cannot take the original away
          }
          state.messages = state.messages.filter((x) => x !== m);
          original.push(before);
          arrived.push({ ...before, id: copy.live, folder: toFolder(dest) });
        }
        if (arrived.length > 0 && !state.silentMoves) {
          for (const fn of state.listeners.moved) {
            fn({ id: null, messages: original }, { id: null, messages: arrived });
          }
        }
      },
      onNewMailReceived: strict("messages.onNewMailReceived", {
        addListener(fn, monitorAllFolders) {
          record("messages.onNewMailReceived.addListener");
          if (monitorAllFolders !== false) {
            throw new Error("the add-on must not watch every folder for new mail");
          }
          state.listeners.newMail.push(fn);
        },
      }),
      onMoved: strict("messages.onMoved", {
        addListener(fn) {
          record("messages.onMoved.addListener");
          state.listeners.moved.push(fn);
        },
      }),
    }, ["getHeaders"]),
  };
  if (options.withoutGetHeaders) {
    delete api.messages.getHeaders;
  }

  const host = {
    // port returns the open port, or null.
    port() {
      const p = state.ports.at(-1);
      return p && !p.closed ? p : null;
    },
    // send delivers one frame from the host to the add-on.
    send(frame) {
      const p = host.port();
      if (!p) {
        throw new Error("no open port");
      }
      for (const fn of p.onMessageListeners) {
        fn(frame);
      }
    },
    // drop closes the port from the host's side, as when the helper exits or was never installed.
    drop(message, port = host.port()) {
      if (!port || port.closed) {
        return;
      }
      port.closed = true;
      for (const fn of port.onDisconnectListeners) {
        fn(message ? { error: { message } } : {});
      }
    },
  };

  const mock = {
    api: strict("messenger", api),
    state,
    host,
    // env is the clock, timer and log to hand to createBridge. Sleeping returns at once and moves
    // the made-up clock forward.
    env() {
      return {
        now: () => state.clock,
        sleep: async (ms) => {
          state.sleeps = (state.sleeps || []).concat([ms]);
          state.clock += ms;
          settle();
          await new Promise((done) => setImmediate(done)); // let other work run, as a real timer does
        },
        log: (text) => {
          state.log = (state.log || []).concat([text]);
        },
      };
    },
    // deliver puts a new message into a folder and tells the add-on, as Thunderbird does.
    deliver(account, path, message) {
      const m = { cc: [], headers: {}, plain: "", html: "", read: false, flagged: false, size: 1000, ...message, account, path, live: state.nextLive++ };
      state.messages.push(m);
      const header = toHeader(m);
      for (const fn of state.listeners.newMail) {
        fn(header.folder, { id: null, messages: [header] });
      }
      return m;
    },
    // where lists the folder paths a Message-ID is in, sorted.
    where(account, id) {
      return state.messages
        .filter((m) => m.account === account && m.id === id)
        .map((m) => m.path)
        .sort();
    },
    folderPaths(account) {
      return state.folders
        .filter((f) => f.accountId === account && !f.isRoot)
        .map((f) => f.path)
        .sort();
    },
    callsTo(name) {
      return state.calls.filter((c) => c === name).length;
    },
  };
  return mock;
}

// flush lets every promise that is ready run.
export async function flush() {
  for (let i = 0; i < 20; i++) {
    await new Promise((done) => setImmediate(done));
  }
}
