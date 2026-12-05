// sully-script: accounts
//
// Lists the accounts Mail is signed in to. Reads only. Used when the system accounts file can't be read.
// Input:  one JSON argument (ignored).
// Output: {ok, data: {accounts: [{id, name, emails, type, server, enabled}]}, error: {code, message}}
//
// UNVERIFIED: untested against Mail. Pattern from mail-mcp's list_accounts.js (MIT, Daniel Strobusch).
// What "account type" returns for an Exchange account is unknown: the dictionary has no value for it.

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

function describe(a) {
  var emails = [];
  var raw = a.emailAddresses();
  if (raw) {
    for (var j = 0; j < raw.length; j++) {
      emails = emails.concat([String(raw[j])]);
    }
  }
  var type = '';
  try {
    type = String(a.accountType());
  } catch (ignored) {
    type = '';
  }
  var server = '';
  try {
    server = String(a.serverName());
  } catch (ignored) {
    server = '';
  }
  return {
    id: String(a.id()),
    name: String(a.name()),
    emails: emails,
    type: type,
    server: server,
    enabled: Boolean(a.enabled())
  };
}

function run(argv) {
  try {
    var Mail = Application('Mail');
    if (!Mail.running()) {
      return fail('MAIL_NOT_RUNNING', 'Mail is closed.');
    }
    var list = Mail.accounts();
    var out = [];
    for (var i = 0; i < list.length; i++) {
      out = out.concat([describe(list[i])]);
    }
    return done({ accounts: out });
  } catch (e) {
    return fail(codeOf(e), textOf(e));
  }
}
