// sully-script: body
//
// Reads the text of one message. Reads only. Used when the message's file on disk has no text yet.
// Input:  one JSON argument {accountId, mailbox, id, maxChars}. maxChars 0 means no limit.
// Output: {ok, data: {id, content, truncated}, error: {code, message}}
//
// UNVERIFIED: untested against Mail. Pattern from mail-mcp's get_message_content.js (MIT, Daniel
// Strobusch). Which folder a Gmail message must be looked up in is still to confirm on a real Mac.

function done(data) {
  return JSON.stringify({ ok: true, data: data, error: null });
}

function fail(code, message) {
  return JSON.stringify({ ok: false, data: null, error: { code: String(code), message: String(message) } });
}

function codeOf(e) {
  var n = null;
  try {
    n = e.errorNumber;
  } catch (ignored) {
    n = null;
  }
  if (n === null || n === undefined) {
    return 'SCRIPT_ERROR';
  }
  return String(n);
}

function textOf(e) {
  var t = '';
  try {
    t = String(e.message);
  } catch (ignored) {
    t = '';
  }
  return t;
}

// boxAt finds the folder at a path such as "2026/12". Gmail accounts list a nested folder by its
// full path, but Exchange accounts (seen on macOS 27) do not find it that way from the account: the
// parent folder lists it under its full path or its last level. If nothing is found, the account's
// own lookup comes back, so the caller's exists() check says the folder is missing.
function boxAt(acct, path) {
  var whole = acct.mailboxes.byName(path);
  if (whole.exists()) {
    return whole;
  }
  var parts = path.split('/');
  var cur = acct.mailboxes.byName(parts[0]);
  if (!cur.exists()) {
    return whole;
  }
  for (var i = 1; i < parts.length; i++) {
    var full = cur.mailboxes.byName(parts.slice(0, i + 1).join('/'));
    var leaf = cur.mailboxes.byName(parts[i]);
    if (full.exists()) {
      cur = full;
    } else if (leaf.exists()) {
      cur = leaf;
    } else {
      return whole;
    }
  }
  return cur;
}

function run(argv) {
  try {
    var req = JSON.parse(argv[0]);
    var id = Number(req.id);
    var max = Number(req.maxChars);
    if (!Number.isInteger(id)) {
      return fail('BAD_REQUEST', 'The message number is not a whole number.');
    }
    var Mail = Application('Mail');
    if (!Mail.running()) {
      return fail('MAIL_NOT_RUNNING', 'Mail is closed.');
    }
    var acct = Mail.accounts.byId(String(req.accountId));
    if (!acct.exists()) {
      return fail('ACCOUNT_MISSING', 'Mail has no account with that id.');
    }
    var box = boxAt(acct, String(req.mailbox));
    if (!box.exists()) {
      return fail('MAILBOX_MISSING', 'Mail has no folder with that name.');
    }
    var m = box.messages.byId(id);
    if (!m.exists()) {
      return fail('NOT_FOUND', 'The message is not in that folder.');
    }
    var text = String(m.content());
    var truncated = false;
    if (max > 0 && text.length > max) {
      text = text.slice(0, max);
      truncated = true;
    }
    return done({ id: id, content: text, truncated: truncated });
  } catch (e) {
    return fail(codeOf(e), textOf(e));
  }
}
