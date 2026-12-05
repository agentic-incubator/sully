// sully-script: ping
//
// Asks whether Mail is open and whether sully is allowed to talk to it. Reads only.
// Input:  one JSON argument (ignored).
// Output: {ok, data: {running, scriptable, version}, error: {code, message}}
//
// UNVERIFIED: untested against Mail. The "application version" read is a real Apple Event, so it is
// what triggers (or is refused by) the Automation permission; running() only looks for the process.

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
    var Mail = Application('Mail');
    if (!Mail.running()) {
      return done({ running: false, scriptable: false, version: '' });
    }
    var version = String(Mail.applicationVersion());
    return done({ running: true, scriptable: true, version: version });
  } catch (e) {
    return fail(codeOf(e), textOf(e));
  }
}
