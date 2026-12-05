// sully companion: everything the add-on can do.
//
// It keeps one connection open to the sully program on this computer and answers its requests.
// A request names one of eight operations (see OPS in rules.js); anything else is refused.
//
//   reading   ping, accounts, folders, list, get, body
//   changing  ensure_folder (create a month folder), move (move mail into a folder)
//
// There is no code here to send, write, delete, archive, tag, flag or mark mail, to rename, move or
// delete folders, or to reach the network. The Go test in this folder reads this file and fails if
// any of that appears, or if it uses a Thunderbird function that is not on a short list.
//
// To keep that check simple and complete this file holds to plain JavaScript: Thunderbird is only
// ever reached through "api.<area>.<function>(...)" written out in full, and there is no indexing
// with square brackets, no regular expression or template text, and no division sign.
//
// UNVERIFIED: none of this has run inside a real Thunderbird yet. It is written from Thunderbird's
// published API pages and tested against a stand-in (test/mock.js).
import {
  BODY_BUDGET,
  DEFAULT_LIMIT,
  DEFAULT_WAIT,
  FRAME_LIMIT,
  HOST,
  MAX_ID,
  MAX_LIMIT,
  MAX_MOVE,
  MAX_WAIT,
  OPS,
  PROTOCOL,
  REPLY_BUDGET,
  bytesOf,
  cleanPath,
  clip,
  compareItems,
  creationProblem,
  cutToBudget,
  destinationProblem,
  fail,
  isAfter,
  isMonthPath,
  levelsOf,
  listable,
  pickHeaders,
  priority,
  slim,
  toError,
  toMillis,
} from "./rules.js";

const RETRY_DELAYS = [1000, 2000, 5000, 15000, 30000];
const STABLE_AFTER = 5000;
const CONFIRM_STEP = 400;
const MAX_SNAPSHOTS = 3;
const MAX_REMEMBERED = 20000;
const MAX_MOVED = 5000;
const SCAN_PAGE = 500;
const NEWLINE = String.fromCharCode(10);

// defaultEnv is the clock, the timer and the log the add-on uses inside Thunderbird. Tests pass
// their own, so nothing has to wait for real time.
export function defaultEnv() {
  return {
    now: () => Date.now(),
    sleep: (ms) => new Promise((done) => setTimeout(done, ms)),
    log: (text) => console.warn("sully: " + text),
  };
}

// createBridge builds the add-on around Thunderbird's API object.
export function createBridge(api, env) {
  let port = null;
  let connectedAt = 0;
  let attempts = 0;
  let retrying = false;
  let started = false;
  let counter = 0;
  let snapshots = new Map(); // list token -> { key, items }: one sorted listing, kept between pages
  let live = new Map(); // account, path and Message-ID -> Thunderbird's id for this session
  let moved = new Map(); // account, path and Message-ID -> when Thunderbird said it arrived there

  // ---- the connection to sully ----

  function connect() {
    if (port !== null) {
      return;
    }
    let opened = null;
    try {
      opened = api.runtime.connectNative(HOST);
    } catch (e) {
      env.log("could not start the sully helper: " + toError(e).message);
      retryLater();
      return;
    }
    port = opened;
    connectedAt = env.now();
    opened.onMessage.addListener((frame) => {
      handle(frame);
    });
    opened.onDisconnect.addListener((gone) => {
      const reason = gone && gone.error && gone.error.message ? gone.error.message : "it was closed";
      env.log("the sully helper went away: " + reason);
      if (port !== opened) {
        return;
      }
      if (env.now() - connectedAt >= STABLE_AFTER) {
        attempts = 0;
      }
      port = null;
      retryLater();
    });
  }

  // retryLater tries again after a growing pause. Thunderbird may stop this script while it waits;
  // new mail wakes it again, and start() connects on every wake.
  function retryLater() {
    if (retrying) {
      return;
    }
    retrying = true;
    const delay = RETRY_DELAYS.at(Math.min(attempts, RETRY_DELAYS.length - 1));
    attempts += 1;
    env.sleep(delay).then(() => {
      retrying = false;
      connect();
    });
  }

  function post(frame) {
    if (port === null) {
      return false;
    }
    try {
      port.postMessage(frame);
      return true;
    } catch (e) {
      env.log("could not answer sully: " + toError(e).message);
      return false;
    }
  }

  // handle answers one request. It never throws: every failure becomes an error reply.
  async function handle(frame) {
    if (!frame || typeof frame !== "object" || typeof frame.id !== "number") {
      return null;
    }
    let reply = null;
    try {
      const result = await run(frame.op, frame.args);
      reply = { id: frame.id, ok: true, result };
      if (bytesOf(reply) > FRAME_LIMIT) {
        reply = { id: frame.id, ok: false, error: { code: "too_large", message: "The answer was too big to send in one piece." } };
      }
    } catch (e) {
      reply = { id: frame.id, ok: false, error: toError(e) };
    }
    post(reply);
    return reply;
  }

  // run is the whole list of things sully can ask for.
  async function run(op, given) {
    if (typeof op !== "string" || !OPS.includes(op)) {
      throw fail("unknown_op", "The sully add-on does not know this request, so it refused it.");
    }
    const args = given && typeof given === "object" ? given : {};
    if (op === "ping") {
      return ping();
    }
    if (op === "accounts") {
      return accounts();
    }
    if (op === "folders") {
      return folders(args);
    }
    if (op === "list") {
      return list(args);
    }
    if (op === "get") {
      return get(args);
    }
    if (op === "body") {
      return body(args);
    }
    if (op === "ensure_folder") {
      return ensureFolder(args);
    }
    if (op === "move") {
      return move(args);
    }
    throw fail("unknown_op", "The sully add-on does not know this request, so it refused it.");
  }

  // ---- checking what sully sent ----

  function needText(value, name, max) {
    if (typeof value !== "string" || value === "" || value.length > max) {
      throw fail("bad_request", "The request is missing " + name + ".");
    }
    return value;
  }

  function needPath(value, name) {
    if (levelsOf(value) === null) {
      throw fail("bad_request", "The request has no usable folder name in " + name + ".");
    }
    return value;
  }

  function wholeNumber(value, fallback) {
    return typeof value === "number" && Number.isFinite(value) && value >= 0 ? Math.floor(value) : fallback;
  }

  function needIds(value) {
    if (!Array.isArray(value) || value.length === 0 || value.length > MAX_MOVE) {
      throw fail("bad_request", "A move needs between 1 and " + String(MAX_MOVE) + " messages.");
    }
    for (const id of value) {
      needText(id, "a message id", MAX_ID);
    }
    return [...new Set(value)];
  }

  function keyOf(account, path, id) {
    return JSON.stringify([account, path, id]);
  }

  function remember(account, path, id, liveId) {
    live.set(keyOf(account, path, id), liveId);
    if (live.size > MAX_REMEMBERED) {
      live = new Map([...live].slice(-(MAX_REMEMBERED >> 1)));
    }
  }

  // ---- looking things up in Thunderbird ----

  async function requireAccount(accountId) {
    const account = await api.accounts.get(accountId, false);
    if (!account || !account.rootFolder) {
      throw fail("not_found", "That account is not in Thunderbird any more.");
    }
    return account;
  }

  function isReal(folder, accountId) {
    return (
      Boolean(folder) &&
      folder.isRoot !== true &&
      folder.isVirtual !== true &&
      folder.isUnified !== true &&
      folder.isTag !== true &&
      folder.accountId === accountId &&
      cleanPath(folder.path) !== ""
    );
  }

  function wireFolder(folder) {
    return { path: cleanPath(folder.path), name: clip(folder.name, 500), special: (folder.specialUse || []).slice() };
  }

  async function accountFolders(accountId) {
    const all = await api.folders.query({ accountId });
    return all.filter((f) => isReal(f, accountId));
  }

  async function findFolder(accountId, path) {
    const hits = await api.folders.query({ accountId, path: "/" + path });
    return hits.find((f) => isReal(f, accountId) && cleanPath(f.path) === path) || null;
  }

  async function childOf(accountId, parentId, name, path) {
    const children = await api.folders.getSubFolders(parentId, false);
    return children.find((f) => isReal(f, accountId) && (f.name === name || cleanPath(f.path) === path)) || null;
  }

  // scan shows every message of a folder (from a date on, when one is given) to visit.
  async function scan(folderId, since, visit) {
    const query = since > 0 ? { folderId, fromDate: new Date(since), messagesPerPage: SCAN_PAGE } : { folderId, messagesPerPage: SCAN_PAGE };
    let page = await api.messages.query(query);
    for (;;) {
      for (const header of page.messages || []) {
        visit(header);
      }
      if (!page.id) {
        return;
      }
      page = await api.messages.continueList(page.id);
    }
  }

  async function getLive(liveId) {
    try {
      return await api.messages.get(liveId);
    } catch (e) {
      return null;
    }
  }

  function isAt(header, account, path, id) {
    return (
      Boolean(header) &&
      header.headerMessageId === id &&
      Boolean(header.folder) &&
      header.folder.accountId === account &&
      cleanPath(header.folder.path) === path
    );
  }

  // resolve finds one message by its lasting name: account, folder path and Message-ID.
  // Thunderbird's own message ids only last until it restarts or the message moves, so they never
  // leave the add-on.
  async function resolve(account, path, id) {
    const known = live.get(keyOf(account, path, id));
    if (known !== undefined) {
      const header = await getLive(known);
      if (isAt(header, account, path, id)) {
        return header;
      }
    }
    const folder = await findFolder(account, path);
    if (!folder) {
      throw fail("not_found", "That folder is not in Thunderbird any more.");
    }
    let page = await api.messages.query({ folderId: folder.id, headerMessageId: id });
    for (;;) {
      const hit = (page.messages || []).find((h) => h.headerMessageId === id);
      if (hit) {
        remember(account, path, id, hit.id);
        return hit;
      }
      if (!page.id) {
        break;
      }
      page = await api.messages.continueList(page.id);
    }
    throw fail("not_found", "That message is not in this folder in Thunderbird any more.");
  }

  // locate finds, in one pass over a folder, Thunderbird's ids for the wanted Message-IDs.
  async function locate(folder, ids) {
    const wanted = new Set(ids);
    const found = new Map();
    await scan(folder.id, 0, (header) => {
      if (wanted.has(header.headerMessageId)) {
        found.set(header.headerMessageId, (found.get(header.headerMessageId) || []).concat([header.id]));
      }
    });
    return found;
  }

  async function present(folder, ids) {
    return new Set((await locate(folder, ids)).keys());
  }

  // ---- reading ----

  async function ping() {
    const manifest = api.runtime.getManifest();
    let app = { name: "", version: "" };
    try {
      app = await api.runtime.getBrowserInfo();
    } catch (e) {
      env.log("could not read the Thunderbird version");
    }
    return { protocol: PROTOCOL, addon: String(manifest.version), app: String(app.name || ""), app_version: String(app.version || "") };
  }

  async function accounts() {
    const found = await api.accounts.list(false);
    const out = [];
    for (const account of found) {
      let top = [];
      try {
        const children = await api.folders.getSubFolders(account.rootFolder.id, false);
        top = children.map((f) => cleanPath(f.path)).filter((p) => p !== "");
      } catch (e) {
        top = [];
      }
      out.push({
        id: account.id,
        name: clip(account.name, 500),
        type: String(account.type || ""),
        emails: (account.identities || []).map((i) => clip(i.email, 320)).filter((x) => x !== ""),
        top,
      });
    }
    return { accounts: out };
  }

  async function folders(args) {
    const account = needText(args.account, "account", 200);
    await requireAccount(account);
    return { folders: (await accountFolders(account)).map(wireFolder) };
  }

  // collect lists the messages of one folder, or of a whole account, oldest first.
  //
  // For a whole account each message is listed once, in the best folder it is in (see priority in
  // rules.js). That matters for Gmail, which shows one message in the Inbox, in every label and in
  // All Mail at the same time.
  async function collect(account, path, since) {
    await requireAccount(account);
    let wanted = [];
    if (path === "") {
      wanted = (await accountFolders(account)).filter((f) => listable(f.specialUse));
    } else {
      const folder = await findFolder(account, path);
      if (!folder) {
        throw fail("not_found", "That folder is not in Thunderbird any more.");
      }
      wanted = [folder];
    }
    const best = new Map();
    for (const folder of wanted) {
      const folderPath = cleanPath(folder.path);
      const rank = priority(folder.specialUse, folderPath);
      const visit = (header) => {
        const id = header.headerMessageId;
        if (typeof id !== "string" || id === "" || id.length > MAX_ID) {
          return;
        }
        const seen = best.get(id);
        if (!seen || rank < seen.rank) {
          best.set(id, { id, date: toMillis(header.date), live: header.id, path: folderPath, rank });
        }
      };
      if (path === "") {
        try {
          await scan(folder.id, since, visit);
        } catch (e) {
          env.log("skipped a folder that could not be read");
        }
      } else {
        await scan(folder.id, since, visit);
      }
    }
    return [...best.values()].sort(compareItems);
  }

  // list answers one page of a listing. The whole listing is sorted once and kept until its last
  // page is read; "next" carries where to go on, and still works if the listing was dropped.
  async function list(args) {
    const account = needText(args.account, "account", 200);
    const path = args.path === undefined || args.path === null || args.path === "" ? "" : needPath(args.path, "path");
    const since = wholeNumber(args.since, 0);
    const limit = Math.min(Math.max(wholeNumber(args.limit, DEFAULT_LIMIT), 1), MAX_LIMIT);
    const after = args.after && typeof args.after === "object" ? { date: wholeNumber(args.after.date, 0), id: String(args.after.id || "") } : null;
    const key = JSON.stringify([account, path, since]);
    let token = typeof args.snap === "string" ? args.snap : "";
    let snapshot = snapshots.get(token);
    if (!snapshot || snapshot.key !== key) {
      const items = await collect(account, path, since);
      counter += 1;
      token = String(env.now()) + "-" + String(counter);
      snapshot = { key, items };
      snapshots = new Map([...snapshots].slice(1 - MAX_SNAPSHOTS));
      snapshots.set(token, snapshot);
    }
    const rest = snapshot.items.filter((item) => isAfter(item, after));
    const messages = [];
    let size = 0;
    let used = 0;
    let last = after;
    for (const item of rest) {
      if (messages.length >= limit) {
        break;
      }
      const header = await getLive(item.live);
      if (isAt(header, account, item.path, item.id)) {
        const message = slim(header, item.path);
        const cost = bytesOf(message);
        if (messages.length > 0 && size + cost > REPLY_BUDGET) {
          break;
        }
        size += cost;
        messages.push(message);
        remember(account, item.path, item.id, item.live);
      }
      last = item;
      used += 1;
    }
    if (used >= rest.length) {
      snapshots = new Map([...snapshots].filter(([name]) => name !== token));
      return { messages, next: null };
    }
    return { messages, next: { date: last.date, id: last.id, snap: token } };
  }

  async function readHeaders(liveId) {
    if (typeof api.messages.getHeaders === "function") {
      return api.messages.getHeaders(liveId);
    }
    const full = await api.messages.getFull(liveId);
    return full && full.headers ? full.headers : {};
  }

  // get answers one message's details and, when asked, a few more of its header lines. The body is
  // not read.
  async function get(args) {
    const account = needText(args.account, "account", 200);
    const path = needPath(args.path, "path");
    const id = needText(args.id, "the message id", MAX_ID);
    const header = await resolve(account, path, id);
    if (args.headers !== true) {
      return { message: slim(header, path) };
    }
    try {
      return { message: slim(header, path), headers: pickHeaders(await readHeaders(header.id)) };
    } catch (e) {
      return { message: slim(header, path), headers_missing: true };
    }
  }

  function gather(part, plain, html, depth) {
    if (!part || depth > 20) {
      return;
    }
    const type = String(part.contentType || "").toLowerCase();
    const attached = typeof part.name === "string" && part.name !== "";
    if (typeof part.body === "string" && !attached) {
      if (type.startsWith("text/plain")) {
        plain.push(part.body);
      } else if (type.startsWith("text/html")) {
        html.push(part.body);
      }
    }
    for (const child of part.parts || []) {
      gather(child, plain, html, depth + 1);
    }
  }

  // body answers the readable text of one message. It is passed on and kept nowhere.
  async function body(args) {
    const account = needText(args.account, "account", 200);
    const path = needPath(args.path, "path");
    const id = needText(args.id, "the message id", MAX_ID);
    const header = await resolve(account, path, id);
    let full = null;
    try {
      full = await api.messages.getFull(header.id);
    } catch (e) {
      throw fail("body_not_local", "Thunderbird could not read this message. It may not be downloaded yet.");
    }
    const plain = [];
    const html = [];
    gather(full, plain, html, 0);
    const text = cutToBudget(plain.join(NEWLINE), BODY_BUDGET);
    const marked = cutToBudget(html.join(NEWLINE), BODY_BUDGET);
    return { plain: text.text, html: marked.text, truncated: text.cut || marked.cut };
  }

  // ---- the two changes ----

  // ensureFolder answers the folder at a path. A folder that is already there is simply returned.
  // A missing one is created, one level at a time, only when it is a month folder.
  async function ensureFolder(args) {
    const account = needText(args.account, "account", 200);
    const path = needPath(args.path, "path");
    const owner = await requireAccount(account);
    const existing = await findFolder(account, path);
    if (existing) {
      return { folder: wireFolder(existing), created: false };
    }
    if (!isMonthPath(path)) {
      throw fail("not_found", "This folder is not in Thunderbird, and sully only creates month folders such as 2026/12.");
    }
    let parent = owner.rootFolder;
    let above = [];
    let walked = "";
    let created = false;
    for (const name of levelsOf(path)) {
      walked = walked === "" ? name : walked + "/" + name;
      let child = await childOf(account, parent.id, name, walked);
      if (!child) {
        const problem = creationProblem(path, above);
        if (problem !== "") {
          throw fail("refused", problem);
        }
        try {
          child = await api.folders.create(parent.id, name);
          created = true;
        } catch (e) {
          // Thunderbird says "already exists" when something else made it a moment ago.
          child = await childOf(account, parent.id, name, walked);
          if (!child) {
            throw fail("failed", "Thunderbird could not create the folder " + walked + ": " + toError(e).message);
          }
        }
      }
      above = above.concat(child.specialUse || []);
      parent = child;
    }
    return { folder: wireFolder(parent), created };
  }

  // confirm waits until Thunderbird shows where the messages are after a move. A move answers
  // nothing, and Thunderbird copies instead of moving when it cannot remove the original, so sully
  // looks in both folders itself.
  async function confirm(account, source, dest, to, ids, since, wait) {
    const deadline = env.now() + wait;
    let inSource = new Set();
    let inDest = new Set();
    for (;;) {
      const open = ids.filter((id) => !(moved.get(keyOf(account, to, id)) >= since));
      if (open.length === 0) {
        break;
      }
      inSource = await present(source, open);
      inDest = await present(dest, open);
      if (open.every((id) => !inSource.has(id) && inDest.has(id))) {
        break;
      }
      if (env.now() >= deadline) {
        break;
      }
      await env.sleep(CONFIRM_STEP);
    }
    return { inSource, inDest };
  }

  // move moves messages from one folder into another and reports on each one.
  async function move(args) {
    const account = needText(args.account, "account", 200);
    const from = needPath(args.from, "from");
    const to = needPath(args.to, "to");
    const ids = needIds(args.ids);
    const restore = args.restore === true;
    const wait = Math.min(wholeNumber(args.wait_ms, DEFAULT_WAIT), MAX_WAIT);
    await requireAccount(account);
    const dest = await findFolder(account, to);
    if (!dest) {
      throw fail("not_found", "The folder to move into is not in Thunderbird.");
    }
    const parents = await api.folders.getParentFolders(dest.id, false);
    const above = parents.filter((f) => f.isRoot !== true).flatMap((f) => f.specialUse || []);
    const problem = destinationProblem({ path: to, special: dest.specialUse || [], above }, restore);
    if (problem !== "") {
      throw fail("refused", problem);
    }
    if (from === to) {
      const there = await present(dest, ids);
      return { results: ids.map((id) => (there.has(id) ? { id, ok: true, note: "already_there" } : missing(id))) };
    }
    const source = await findFolder(account, from);
    if (!source) {
      throw fail("not_found", "The folder the mail is in is not in Thunderbird any more.");
    }
    const found = await locate(source, ids);
    const asked = ids.filter((id) => found.has(id));
    const since = env.now();
    let trouble = "";
    if (asked.length > 0) {
      try {
        await api.messages.move([...found.values()].flat(), dest.id);
      } catch (e) {
        trouble = toError(e).message;
      }
    }
    const state = await confirm(account, source, dest, to, asked, since, wait);
    const others = ids.filter((id) => !found.has(id));
    const already = others.length > 0 ? await present(dest, others) : new Set();
    return {
      results: ids.map((id) => {
        if (!found.has(id)) {
          return already.has(id) ? { id, ok: true, note: "already_there" } : missing(id);
        }
        const told = moved.get(keyOf(account, to, id)) >= since;
        const stayed = state.inSource.has(id);
        const arrived = state.inDest.has(id);
        if (told || (!stayed && arrived)) {
          return { id, ok: true };
        }
        if (stayed && arrived) {
          return { id, ok: false, code: "copied_not_moved", message: "Thunderbird copied this message instead of moving it: it is in both folders." };
        }
        if (stayed) {
          return { id, ok: false, code: "not_moved", message: trouble === "" ? "Thunderbird did not move this message." : "Thunderbird did not move this message: " + trouble };
        }
        return { id, ok: false, code: "unconfirmed", message: "This message left its folder but has not shown up in the new one yet." };
      }),
    };
  }

  function missing(id) {
    return { id, ok: false, code: "not_found", message: "This message is not in that folder in Thunderbird any more." };
  }

  // ---- what Thunderbird tells the add-on ----

  function onNewMail(folder, arrived) {
    const account = folder && typeof folder.accountId === "string" ? folder.accountId : "";
    const path = cleanPath(folder && folder.path);
    const messages = arrived && Array.isArray(arrived.messages) ? arrived.messages : [];
    for (const header of messages) {
      if (typeof header.headerMessageId === "string" && header.headerMessageId !== "") {
        remember(account, path, header.headerMessageId, header.id);
      }
    }
    connect();
    post({ event: "new_mail", data: { account, path, count: messages.length } });
  }

  function onMoved(original, arrived) {
    const messages = arrived && Array.isArray(arrived.messages) ? arrived.messages : [];
    const at = env.now();
    let account = "";
    let path = "";
    for (const header of messages) {
      if (!header.folder || typeof header.headerMessageId !== "string" || header.headerMessageId === "") {
        continue;
      }
      account = header.folder.accountId;
      path = cleanPath(header.folder.path);
      moved.set(keyOf(account, path, header.headerMessageId), at);
      remember(account, path, header.headerMessageId, header.id);
    }
    if (moved.size > MAX_MOVED) {
      moved = new Map([...moved].slice(-(MAX_MOVED >> 1)));
    }
    connect();
    post({ event: "moved", data: { account, to: path, count: messages.length } });
  }

  // start listens for Thunderbird's two events and opens the connection. Thunderbird runs it
  // again every time it wakes this script.
  function start() {
    if (started) {
      return;
    }
    started = true;
    api.messages.onNewMailReceived.addListener((folder, arrived) => {
      onNewMail(folder, arrived);
    }, false);
    api.messages.onMoved.addListener((original, arrived) => {
      onMoved(original, arrived);
    });
    connect();
  }

  return { start, connect, handle, connected: () => port !== null };
}
