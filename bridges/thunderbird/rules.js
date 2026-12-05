// sully companion: the rules. Nothing in this file talks to Thunderbird.
//
// The same rules are written a second time in Go (internal/bridge/thunderbird), and both copies are
// run against the same table of cases in testdata/thunderbird/guard_cases.json, so they cannot
// drift apart unnoticed.

// The protocol version. sully and the add-on must agree on it.
export const PROTOCOL = 1;

// The name of the native-messaging host. It must equal "name" in the host's manifest file.
export const HOST = "sully";

// Every request sully may make. Anything else is refused.
export const OPS = ["ping", "accounts", "folders", "list", "get", "body", "ensure_folder", "move"];

// Every error code a reply may carry.
export const CODES = ["bad_request", "unknown_op", "refused", "not_found", "body_not_local", "too_large", "failed"];

// Sizes. Thunderbird accepts at most 1 MB per message from the host; sully keeps to 1 MB both ways.
export const FRAME_LIMIT = 1000000;
export const REPLY_BUDGET = 700000;
export const BODY_BUDGET = 300000;
export const MAX_MOVE = 500;
export const MAX_LIMIT = 1000;
export const DEFAULT_LIMIT = 200;
export const MAX_PATH = 512;
export const MAX_LEVELS = 6;
export const MAX_ID = 1000;
export const DEFAULT_WAIT = 8000;
export const MAX_WAIT = 60000;

// Folder kinds, as Thunderbird names them in "specialUse".
const NEVER_INTO = ["trash", "junk", "drafts", "templates", "outbox", "archives"];
const NEVER_UNDER_RESTORE = ["trash", "junk", "drafts", "templates", "outbox"];
const NEVER_UNDER_FILING = ["trash", "junk", "drafts", "templates", "outbox", "archives", "sent"];
const RESTORE_INTO = ["inbox", "sent"];
const NOT_LISTED = ["trash", "junk", "drafts", "templates", "outbox"];

// The headers sully reads for new mail, beyond what Thunderbird's message list gives.
export const EXTRA_HEADERS = [
  "list-id",
  "list-unsubscribe",
  "list-unsubscribe-post",
  "in-reply-to",
  "references",
  "precedence",
  "auto-submitted",
  "reply-to",
  "sender",
];

const YEAR = new RegExp("(19[7-9][0-9]|2[01][0-9][0-9])");

// fail builds an error that carries one of the CODES.
export function fail(code, message) {
  const e = new Error(message);
  e.code = code;
  return e;
}

// toError turns anything thrown into the error part of a reply. Thunderbird's own messages can
// name a folder, never the text of a mail.
export function toError(e) {
  const code = e && typeof e.code === "string" && CODES.includes(e.code) ? e.code : "failed";
  const message = e && typeof e.message === "string" ? e.message : String(e);
  return { code, message: clip(message, 300) };
}

export function clip(value, max) {
  const s = typeof value === "string" ? value : "";
  return s.length > max ? s.slice(0, max) : s;
}

export function hasAny(list, wanted) {
  return (list || []).some((x) => wanted.includes(x));
}

// cleanPath turns Thunderbird's "/INBOX" into sully's "INBOX".
export function cleanPath(path) {
  const s = typeof path === "string" ? path : "";
  return s.startsWith("/") ? s.slice(1) : s;
}

// levelsOf splits "2026/12" into its levels, or returns null when the path is not a usable name.
export function levelsOf(path) {
  if (typeof path !== "string" || path === "" || path.length > MAX_PATH) {
    return null;
  }
  const levels = path.split("/");
  if (levels.length > MAX_LEVELS) {
    return null;
  }
  for (const level of levels) {
    if (level.trim() === "" || level === "." || level === "..") {
      return null;
    }
  }
  return levels;
}

// isMonthPath says whether a folder path looks like one sully files into: it has a four-digit
// year in it ("2026/12", "2026/12 Dec", "Filed/2026-12"). Every value file.folders may have in
// sully's settings produces such a path.
export function isMonthPath(path) {
  return levelsOf(path) !== null && YEAR.test(path);
}

// destinationProblem says why mail may not be moved into a folder, or "" when it may.
//
//   dest.path     the folder's path without the leading slash
//   dest.special  its special uses (inbox, sent, trash, ...)
//   dest.above    the special uses of every folder it sits inside
//   dest.root     true for the account itself
//   dest.virtual  true for saved searches, unified and tag folders
//
// Filing (restore false) only goes into month folders. Undo (restore true) may also put mail back
// into the Inbox, Sent or an ordinary folder. Neither may ever reach Trash, Junk, Drafts,
// Templates, the Outbox or the Archives.
export function destinationProblem(dest, restore) {
  const special = dest.special || [];
  const above = dest.above || [];
  if (dest.root === true || levelsOf(dest.path) === null) {
    return "sully does not move mail into the account itself, only into a folder.";
  }
  if (dest.virtual === true) {
    return "sully does not move mail into saved searches or unified folders.";
  }
  if (hasAny(special, NEVER_INTO)) {
    return "sully never moves mail into Trash, Junk, Drafts, Templates, the Outbox or the Archives.";
  }
  if (hasAny(above, restore ? NEVER_UNDER_RESTORE : NEVER_UNDER_FILING)) {
    return "sully never moves mail into a folder inside Trash, Junk, Drafts, Templates, the Outbox, the Archives or Sent.";
  }
  if (restore) {
    if (!special.every((s) => RESTORE_INTO.includes(s))) {
      return "sully only puts mail back into the Inbox, Sent or an ordinary folder.";
    }
    return "";
  }
  if (special.length > 0) {
    return "sully files mail into month folders only. Putting mail back into the Inbox or Sent is an undo and must be asked for as one.";
  }
  if (!isMonthPath(dest.path)) {
    return "sully files mail into month folders only, such as 2026/12.";
  }
  return "";
}

// creationProblem says why a folder may not be created, or "" when it may. sully only creates
// month folders, and never inside a special folder other than the Inbox.
export function creationProblem(path, above) {
  if (!isMonthPath(path)) {
    return "sully only creates month folders, such as 2026/12.";
  }
  if (hasAny(above, NEVER_UNDER_FILING)) {
    return "sully never creates folders inside Trash, Junk, Drafts, Templates, the Outbox, the Archives or Sent.";
  }
  return "";
}

// listable says whether sully reads the messages of a folder with these special uses.
export function listable(special) {
  return !hasAny(special, NOT_LISTED);
}

// priority orders the folders one message can be in at once (Gmail shows a message in the Inbox,
// in every label and in All Mail). The lowest number is the folder sully reports: Inbox, Sent, a
// month folder, any other folder, All Mail or Archives.
export function priority(special, path) {
  const s = special || [];
  if (s.includes("inbox")) {
    return 0;
  }
  if (s.includes("sent")) {
    return 1;
  }
  if (s.includes("archives")) {
    return 4;
  }
  if (s.length === 0 && isMonthPath(path)) {
    return 2;
  }
  return 3;
}

// compareItems orders messages oldest first, then by Message-ID so the order never changes.
export function compareItems(a, b) {
  if (a.date !== b.date) {
    return a.date < b.date ? -1 : 1;
  }
  if (a.id === b.id) {
    return 0;
  }
  return a.id < b.id ? -1 : 1;
}

// isAfter says whether a message comes after a position in that order.
export function isAfter(item, pos) {
  if (!pos) {
    return true;
  }
  return compareItems(item, pos) > 0;
}

export function toMillis(date) {
  const t = new Date(date).getTime();
  return Number.isFinite(t) ? t : 0;
}

function people(list) {
  return (Array.isArray(list) ? list : []).slice(0, 200).map((x) => clip(x, 500));
}

// slim keeps only what sully needs from Thunderbird's description of a message. It carries no body
// text, and none of Thunderbird's own ids: those change when Thunderbird restarts.
export function slim(header, path) {
  return {
    id: header.headerMessageId,
    date: toMillis(header.date),
    author: clip(header.author, 500),
    to: people(header.recipients),
    cc: people(header.ccList),
    bcc: people(header.bccList),
    subject: clip(header.subject, 1000),
    read: header.read === true,
    flagged: header.flagged === true,
    size: typeof header.size === "number" ? header.size : 0,
    path,
  };
}

// pickHeaders keeps the EXTRA_HEADERS from a dictionary of header lines, with lowercase names.
export function pickHeaders(dict) {
  const lower = new Map(Object.entries(dict || {}).map(([name, values]) => [String(name).toLowerCase(), values]));
  const pairs = [];
  for (const name of EXTRA_HEADERS) {
    const values = lower.get(name);
    if (Array.isArray(values) && values.length > 0) {
      pairs.push([name, values.slice(0, 20).map((v) => clip(String(v), 4000))]);
    }
  }
  return Object.fromEntries(pairs);
}

// bytesOf is the size of a value once written as JSON in UTF-8.
export function bytesOf(value) {
  return new TextEncoder().encode(JSON.stringify(value)).length;
}

// cutToBudget shortens a text until it fits in a reply. It reports whether it had to.
export function cutToBudget(text, budget) {
  let s = typeof text === "string" ? text : "";
  let cut = false;
  while (bytesOf(s) > budget) {
    s = s.slice(0, s.length >> 1);
    cut = true;
  }
  return { text: s, cut };
}
