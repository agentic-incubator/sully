// sully-script: ensure_mailbox
//
// Makes sure a folder such as "2026/12" exists in one account, creating each missing level.
// This is one of the only two changes sully ever asks Mail to make (the other is moving a message).
// Input:  one JSON argument {accountId, path, timeout}. timeout is in seconds.
// Output: {ok, data: {accountId, path, created: [paths made now]}, error: {code, message}}
//
// Each missing level is created once, under the level above it: "2026" in the account, then "12"
// inside "2026". The name pushed is one level, never a path with "/" in it. An earlier version pushed
// the whole "2026/12" path at every level, and on an Exchange account Mail made both "2026/12" and a
// stray "2026/2026/12". After each step the script waits until Mail can see the new level by its
// full path, because the mail server creates the folder a moment later.
//
// UNVERIFIED: that pushing onto a folder's own mailboxes makes a child folder on every kind of
// account (Gmail, Exchange, iCloud). If Mail refuses that for a lower level, the script falls back
// once to the old way for that level (the full path, pushed onto the account), and the check after it
// still has to pass. Pattern from beeltec/mailmcp scripts/mail.js (MIT).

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

// findBox returns the folder at path, or null. Mail does not name a nested folder the same way on
// every account: on Gmail the account lists "2026/12" by its full path, but on an Exchange account
// (seen on macOS 27) the account's own list does not find it by that name, while the parent folder
// lists it under its full path. So look in the account, then in the parent by full path, then in
// the parent by the last level.
function findBox(acct, parent, path, leaf) {
  var tries = [acct.mailboxes.byName(path)];
  if (parent !== acct) {
    tries = tries.concat([parent.mailboxes.byName(path), parent.mailboxes.byName(leaf)]);
  }
  for (var j = 0; j < tries.length; j++) {
    if (tries[j].exists()) {
      return tries[j];
    }
  }
  return null;
}

function run(argv) {
  try {
    var req = JSON.parse(argv[0]);
    var started = Date.now();
    var budget = Number(req.timeout) * 1000;
    var parts = String(req.path).split('/');
    for (var k = 0; k < parts.length; k++) {
      if (parts[k].length === 0) {
        return fail('BAD_REQUEST', 'The folder path has an empty level.');
      }
    }
    var Mail = Application('Mail');
    if (!Mail.running()) {
      return fail('MAIL_NOT_RUNNING', 'Mail is closed.');
    }
    var acct = Mail.accounts.byId(String(req.accountId));
    if (!acct.exists()) {
      return fail('ACCOUNT_MISSING', 'Mail has no account with that id.');
    }
    var created = [];
    var parent = acct;
    for (var i = 0; i < parts.length; i++) {
      var path = parts.slice(0, i + 1).join('/');
      var box = findBox(acct, parent, path, parts[i]);
      if (box !== null) {
        parent = box;
        continue;
      }
      try {
        parent.mailboxes.push(Mail.Mailbox({ name: parts[i] }));
      } catch (refused) {
        // Fall back only when Mail refused the nested folder outright. After a timeout, a lost
        // connection or a refused permission, Mail may still be making it, and pushing the full
        // path as well would make the stray folder again. Nor when the folder is there by now.
        var why = codeOf(refused);
        var lost = why === '-1712' || why === '-1743' || why === '-1744' || why === '-600';
        if (i === 0 || lost) {
          return fail(why, textOf(refused));
        }
        if (findBox(acct, parent, path, parts[i]) === null) {
          acct.mailboxes.push(Mail.Mailbox({ name: path }));
        }
      }
      var seen = null;
      while (seen === null) {
        if (Date.now() - started > budget) {
          return fail('MAILBOX_NOT_CONFIRMED', 'Mail did not show the new folder in time: ' + path);
        }
        delay(0.25);
        seen = findBox(acct, parent, path, parts[i]);
      }
      created = created.concat([path]);
      parent = seen;
    }
    return done({ accountId: String(acct.id()), path: String(req.path), created: created });
  } catch (e) {
    return fail(codeOf(e), textOf(e));
  }
}
