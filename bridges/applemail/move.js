// sully-script: move
//
// Moves messages from one folder of an account into another. This is one of the only two changes
// sully ever asks Mail to make (the other is creating a folder).
// Input:  one JSON argument {accountId, source, destination, ids: [numbers], timeout}. timeout is in seconds.
// Output: {ok, data: {results: [{id, ok, code, message}]}, error: {code, message}}
//         One result per id, in the order given.
//
// Each message is looked up by its number inside the source folder. The script never lists a folder
// and never filters one: on a large mailbox that is slow enough to make Mail stop answering.
//
// UNVERIFIED: untested against Mail. Lookup by number follows casoon/macfly mail_mutate.js
// (Apache-2.0) and beeltec/mailmcp (MIT); the "set the message's mailbox" second try follows
// danielhopkins/apple-tools (MIT), which found the move verb refuses drafts. Still to confirm on a
// real Mac: that the number is the index ROWID, which folder a Gmail message must be looked up in,
// and what a move does to Gmail labels.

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

function moveOne(Mail, src, dst, id) {
  if (!Number.isInteger(id)) {
    return { id: id, ok: false, code: 'BAD_REQUEST', message: 'The message number is not a whole number.' };
  }
  var m = src.messages.byId(id);
  var there = false;
  try {
    there = m.exists();
  } catch (e) {
    return { id: id, ok: false, code: codeOf(e), message: textOf(e) };
  }
  if (!there) {
    return { id: id, ok: false, code: 'NOT_FOUND', message: 'The message is not in that folder.' };
  }
  try {
    Mail.move(m, { to: dst });
    return { id: id, ok: true, code: '', message: '' };
  } catch (first) {
    var code = codeOf(first);
    if (code === '-1712' || code === '-1743' || code === '-1744' || code === '-600') {
      return { id: id, ok: false, code: code, message: textOf(first) };
    }
    try {
      m.mailbox = dst;
      return { id: id, ok: true, code: '', message: '' };
    } catch (second) {
      return { id: id, ok: false, code: code, message: textOf(first) };
    }
  }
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
    var started = Date.now();
    var budget = Number(req.timeout) * 1000;
    var Mail = Application('Mail');
    if (!Mail.running()) {
      return fail('MAIL_NOT_RUNNING', 'Mail is closed.');
    }
    var acct = Mail.accounts.byId(String(req.accountId));
    if (!acct.exists()) {
      return fail('ACCOUNT_MISSING', 'Mail has no account with that id.');
    }
    var src = boxAt(acct, String(req.source));
    if (!src.exists()) {
      return fail('MAILBOX_MISSING', 'Mail has no folder at the place the messages should come from.');
    }
    var dst = boxAt(acct, String(req.destination));
    if (!dst.exists()) {
      return fail('MAILBOX_MISSING', 'Mail has no folder at the place the messages should go to.');
    }
    var results = [];
    var stopped = false;
    for (var i = 0; i < req.ids.length; i++) {
      var id = Number(req.ids[i]);
      if (stopped || Date.now() - started > budget) {
        stopped = true;
        results = results.concat([{ id: id, ok: false, code: 'TIMEOUT', message: 'Not tried: Mail took too long.' }]);
        continue;
      }
      var one = moveOne(Mail, src, dst, id);
      if (one.code === '-1712') {
        stopped = true;
      }
      results = results.concat([one]);
    }
    return done({ results: results });
  } catch (e) {
    return fail(codeOf(e), textOf(e));
  }
}
