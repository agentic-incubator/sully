// sully-script: ensure_mailbox
//
// Makes sure a folder such as "2026/12" exists in one account, creating each missing level.
// This is one of the only two changes sully ever asks Mail to make (the other is moving a message).
// Input:  one JSON argument {accountId, path, timeout}. timeout is in seconds.
// Output: {ok, data: {accountId, path, created: [paths made now]}, error: {code, message}}
//
// UNVERIFIED: untested against Mail. Pattern from beeltec/mailmcp scripts/mail.js (MIT): create one
// level at a time, each time with the full "a/b" path as the name, then wait until Mail can see it,
// because the mail server creates the folder a moment later. Whether a "/" in the name nests the
// folder on every kind of account (Gmail, Exchange, iCloud) is not confirmed; the check after each
// step is what catches it if it does not.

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
    for (var i = 1; i <= parts.length; i++) {
      var path = parts.slice(0, i).join('/');
      if (acct.mailboxes.byName(path).exists()) {
        continue;
      }
      acct.mailboxes.push(Mail.Mailbox({ name: path }));
      var seen = false;
      while (!seen) {
        if (Date.now() - started > budget) {
          return fail('MAILBOX_NOT_CONFIRMED', 'Mail did not show the new folder in time: ' + path);
        }
        delay(0.25);
        seen = acct.mailboxes.byName(path).exists();
      }
      created = created.concat([path]);
    }
    return done({ accountId: String(acct.id()), path: String(req.path), created: created });
  } catch (e) {
    return fail(codeOf(e), textOf(e));
  }
}
