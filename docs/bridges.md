# Bridges: how sully talks to your mail program

sully never signs in to Gmail or Outlook. It has no password and no token for them. Instead it works
through the mail program that is already on your computer and already signed in. The piece of sully
that does this is called a **bridge**.

- On a Mac the bridge is for **Apple Mail**. The first half of this page is about that one.
- On Linux, and on a Mac that uses it, the bridge is for **Thunderbird**. The second half of this
  page is about that one.

## Apple Mail in one picture

```
                reads (never writes)
  sully  <------------------------------  Mail's own files on your Mac
    |                                       - the index (who, when, subject, folder)
    |                                       - one file per downloaded message
    |
    |   asks, in two ways only
    +------------------------------>  Mail  ------>  Gmail / Outlook
          1. "create this folder"            Mail syncs the change,
          2. "move this message"             as if you had done it by hand
```

**Reading.** Mail keeps a list of every message in a file called the Envelope Index. sully opens
that file in read-only mode, so it cannot change it even by mistake. This is how sully learns the
sender, date, subject and folder of each message. When sully needs the words of one message, it reads
the file Mail saved for it. The words are held in memory only and are never written to disk.

**Changing.** sully can ask Mail for two things, and only these two: create a folder, and move a
message into a folder. It asks through five small scripts that live in `bridges/applemail/`. macOS
runs them with its built-in `osascript` program. Mail then syncs the change to Gmail or Outlook.

**What it can never do.** No script can send, reply, forward, delete, flag, or mark a message as
read. A test called `TestNeverSends` reads every script on every build and fails if one of those
words appears, or if a script does anything outside a short allowed list.

## The two permissions

macOS protects your mail. sully needs you to say yes twice. Both are given to **the app you run
sully from** (for example Terminal), not to sully by name.

### 1. Full Disk Access: lets sully read Mail's files

Without it, sully cannot see the index or any message.

1. Open **System Settings**.
2. Go to **Privacy & Security**, then **Full Disk Access**.
3. Switch on the app you run sully from (for example Terminal). Use the **+** button if it is not in
   the list.
4. Quit that app and open it again.

Shortcut, typed in Terminal:

```
open "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_AllFiles"
```

### 2. Automation: lets sully ask Mail to create folders and move mail

The first time sully asks Mail for something, macOS shows a box: *"Terminal" wants access to control
"Mail"*. Choose **Allow**.

If you chose Don't Allow, or the box never came:

1. Open **System Settings**.
2. Go to **Privacy & Security**, then **Automation**.
3. Find the app you run sully from and switch on **Mail** under it.

Shortcut:

```
open "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_Automation"
```

### Checking

Run `sully doctor`. It checks seven things, changes nothing, and never opens Mail:

| Check | What it means when it fails |
| --- | --- |
| macOS version | sully's Apple Mail support is built for macOS 15, 26 and 27. |
| Mail's data folder | Full Disk Access is missing, or Mail has never been set up. |
| Mail's index layout | This version of Mail stores its index in a way sully does not know yet. |
| Accounts on this Mac | The account list could not be read. sully will ask Mail instead. |
| osascript | The program macOS uses to run scripts was not found. |
| Permission to control Mail | The Automation permission is missing. |
| Mail is open | Mail is closed. sully opens it in the background when it needs to file mail. |

Each failed check comes with the steps to fix it.

## Good to know

- **Reading leaves Mail's index untouched, with one small side effect.** Mail's index is a SQLite
  database, and SQLite keeps two helper files beside it (their names end in `-wal` and `-shm`). Mail
  creates them whenever it is open. If Mail is closed and they are gone, reading the index puts back
  an empty pair. They hold no mail, and the index itself is never changed.
- **Mail does not need to be open for reading.** It does need to be open for creating folders and
  moving mail. If it is closed, sully opens it in the background and waits for it.
- **Only downloaded messages have text on your Mac.** If Mail has not downloaded a message, sully
  asks Mail for the text. If Mail is closed too, sully says the text is not available yet.
- **Gmail keeps one copy of each message and puts labels on it.** sully reports each Gmail message in
  one folder, picked in this order: Inbox, Sent, a year/month folder such as `2026/12`, any other
  label, All Mail. The full list of labels is kept as well.
- **Moves are sent in small batches** (25 messages at a time by default) so Mail stays responsive and
  a long run can be stopped between batches.
- **If Mail takes too long, sully stops asking.** Some of that batch may still have moved, so the
  rest is reported as "not tried" and is left for the next run.

## What has been checked, and what has not

This matters, so here it is plainly: **the Apple Mail bridge has not yet been run against a real
mailbox.** It was built from published notes by people who studied Mail's files, and tested against
made-up mail and a stand-in for `osascript`. No test reads real mail or talks to the real Mail.

What the published notes cover:

| macOS | Where the facts come from | What they cover |
| --- | --- | --- |
| 15 (15.6.1, 15.7.9) | macos-apps-mcp | The index layout. It has no message-id column, so sully reads the id from each message's file. |
| 26 (26.6) | cupertino | The index layout, column by column. |
| 27 | apple-tools (a real store of about 41,000 messages) | The index layout, the Gmail label table, and where message files are stored. |

What only a run on a real Mac can confirm (each spot in the code is marked `UNVERIFIED:`):

1. That the five scripts work in Mail at all. So far they have only been checked for correct
   JavaScript and for doing nothing outside the allowed list.
2. What a move does in Gmail: sully expects the Inbox label to go and the message to stay in All
   Mail.
3. Which folder Mail wants when sully looks a Gmail message up by its number.
4. The exact words macOS prints when it refuses a script, which sully reads to tell "Mail is closed"
   from "permission is missing".
5. How long Mail needs after it is opened in the background before it answers.
6. The two System Settings shortcuts above on macOS 27. The click paths are the safe fallback.
7. The `message://` links that open a message in Mail.
8. Details of the index: which number means "answered", how Bcc is stored, whether a newer message
   always has a higher row number, and what a brand-new folder's address looks like.
9. Folder names on a Mac set to a language other than English.
10. Whether Mail leaves SQLite's two helper files in place when it quits. If it does, reading never
    creates anything in Mail's folder.

If `sully doctor` says the index layout is not known, the layout report helps add support. It lists
table and column names only, never mail.

## For developers: testing without Mail

Nothing in the tests touches real mail. They use:

- `internal/bridge/applemail/applemailtest`: builds a made-up Mail folder (index, account list and
  message files) in a temporary folder, in the macOS 15 or the macOS 26/27 layout.
- `tools/fakeosascript`: a stand-in for `osascript`. It accepts only sully's own scripts and plays
  them against a small made-up Mail kept in a JSON file.

Three settings point the bridge somewhere else. They are how the tests and Linux CI run it:

| Setting | Replaces |
| --- | --- |
| `SULLY_MAIL_DIR` | `~/Library/Mail` |
| `SULLY_ACCOUNTS_DB` | `~/Library/Accounts/Accounts4.sqlite` |
| `SULLY_OSASCRIPT` | the `osascript` program |

Two safety rules follow from these settings:

- sully opens the real Mail by itself only when it reads `~/Library/Mail` and runs the real
  `osascript`. Point either one somewhere else and it never does.
- When sully reads a Mail folder other than `~/Library/Mail` and has no stand-in for `osascript`, it
  refuses to send any request to Mail. A made-up Mail folder must never be acted on in your real
  Mail.

## Credits

sully's Apple Mail bridge stands on work that others published. No code was copied from them; the
file layouts, the account lookup and the scripting patterns follow what they documented.

| Project | What sully learned from it | Licence |
| --- | --- | --- |
| [msgvault](https://github.com/kenn-io/msgvault) | The message file layout and how to match accounts in the system account list. | MIT. Copyright (c) 2025-2026 Wes McKinney |
| [mail-mcp](https://github.com/dastrobu/mail-mcp) | How to script Mail safely: one JSON answer per script, check that Mail is running first. | MIT. Copyright (c) 2024 Daniel Strobusch |
| [apple-tools](https://github.com/danielhopkins/apple-tools) | The index and storage layout on macOS 27, and why the index must be opened read-only but not "immutable". | MIT |
| [cupertino](https://github.com/mgcrea/cupertino) | The index columns on macOS 26. | MIT |
| [macos-apps-mcp](https://github.com/elfensky/macos-apps-mcp) | How the macOS 15 index differs. | MIT |
| [apple-pim](https://github.com/omarshahine/apple-pim) | The account lookup. | MIT |
| [mailmcp](https://github.com/beeltec/mailmcp) | Creating nested folders one level at a time. | MIT |
| [mailquery](https://github.com/dayler/mailquery) | Reading the account type. | MIT |
| [datalib](https://github.com/imbue-ai/datalib) | The meaning of the flag numbers. | MIT |
| [macfly](https://github.com/casoon/macfly) | Looking a message up by its number before moving it. | Apache-2.0 |

## Thunderbird in one picture

```
  sully  <--- a private connection --->  sully's helper  <--->  the sully add-on
  (find, brief, file)  on this computer  (started by            (inside Thunderbird)
                       only              Thunderbird)                   |
                                                                        v
                                               Thunderbird  ------>  Gmail / Outlook
                                               Thunderbird syncs the change,
                                               as if you had done it by hand
```

Thunderbird does not let other programs ask it about mail from outside. So sully brings a small
**add-on** that runs inside Thunderbird. The add-on answers sully's questions and carries out the two
changes sully may ask for.

There are three pieces:

1. **The add-on**, called "sully companion". You add it to Thunderbird once.
2. **The helper.** Thunderbird starts it when the add-on loads. It is the same `sully` program, in a
   mode where it only passes notes back and forth. Thunderbird finds it through one small file that
   `sully bridge install` writes (the "helper file").
3. **A private connection** between the helper and the sully you run. It lives in a folder only you
   can open, and it never leaves your computer. sully uses no network port for this.

**Reading.** sully asks the add-on for your accounts, your folders, and the details of each message:
who, when, subject, folder. When sully needs the words of one message, it asks for that one message.
The words are held in memory only and are never written to disk. sully never opens Thunderbird's own
files.

**Changing.** sully can ask for two things, and only these two: create a month folder such as
`2026/12`, and move a message into one. After every move the add-on looks again and tells sully, for
each message, whether it really moved.

**Thunderbird has to be open.** The add-on only runs while Thunderbird does. If Thunderbird is
closed, sully says so and tries again later. It never opens Thunderbird by itself.

## What the Thunderbird add-on may do

Thunderbird shows a list of permissions when you add the add-on. There are five, and each has one
job:

| Permission (its name in the add-on) | What it allows | Why sully needs it |
| --- | --- | --- |
| `accountsRead` | See your mail accounts and their folders | To know which accounts and folders exist. |
| `accountsFolders` | Create, rename or delete folders | To create the month folders. No smaller permission exists for creating a folder. The add-on has no code that renames or deletes one. |
| `messagesRead` | Read your messages | To read message details and, when asked, the words of one message. |
| `messagesMove` | Copy or move your messages | To move a message into its month folder. |
| `nativeMessaging` | Exchange notes with a program on this computer | To talk to the `sully` program, and only that one. |

The add-on does **not** ask for the permissions that would let it send mail, delete mail, change
flags or tags, mark mail as read, see your address book, or reach the internet. Thunderbird refuses
those actions for an add-on that lacks the permission.

Two of the five permissions allow more than sully wants. So there are rules on top, checked in the
add-on and again in sully:

- Filing only goes into **month folders**: a folder path with a year in it, such as `2026/12`.
- Mail is **never** moved into Trash, Junk, Drafts, Templates, the Outbox or the Archives, or into a
  folder inside one of them.
- The one other move is an **undo**: putting a message back into the Inbox, Sent or an ordinary
  folder.
- Only month folders are **created**. Nothing is renamed or deleted.
- The add-on accepts **eight requests** and refuses everything else: say hello, list accounts, list
  folders, list messages, get one message's details, get one message's words, create a month folder,
  move messages.

Tests read the add-on on every build. `TestAddonPermissions` fails if the list of permissions is
anything but these five. `TestAddonNeverSends` reads every script and fails if one uses a Thunderbird
function outside a short allowed list, or tries one of the tricks that could hide such a use.

## Setting Thunderbird up

You need Thunderbird 153 or newer, signed in to your mail account, and `sully` installed.

1. Run `sully bridge install`. It writes the helper file and saves the add-on as a file whose name
   ends in `.xpi`. It tells you where.
2. Open Thunderbird.
3. Open the menu (the three lines at the top right) and choose **Add-ons and Themes**.
4. Click the gear at the top of that page and choose **Install Add-on From File...**.
5. Pick the `.xpi` file from step 1.
6. Thunderbird lists what the add-on may do. Click **Add**.
7. Leave Thunderbird open and run `sully doctor`.

Where the helper file goes:

| System | File |
| --- | --- |
| Linux | `~/.mozilla/native-messaging-hosts/sully.json` |
| macOS | `~/Library/Mozilla/NativeMessagingHosts/sully.json`, and a second copy in `~/Library/Application Support/Mozilla/NativeMessagingHosts/` in case Thunderbird looks there instead |

The helper file holds four things: the name `sully`, where the `sully` program is, how to talk to it,
and the one add-on that may start it. It holds no password and no account name.

If `sully` later moves to another place on your computer, run `sully bridge install` again so the
helper file points at the new place.

### Checking Thunderbird

`sully doctor` checks four things for Thunderbird and changes nothing:

| Check | What it means when it fails |
| --- | --- |
| Thunderbird | Thunderbird was not found, or it was installed from Flatpak or Snap (see below). |
| Thunderbird helper file | The helper file is missing, damaged, or points at a place where `sully` no longer is. |
| Thunderbird add-on | Thunderbird is closed, or the add-on is not installed or is turned off. |
| Thunderbird add-on version | The add-on in Thunderbird is not the one this sully ships. |

Each failed check comes with the steps to fix it.

## Good to know about Thunderbird

- **One Thunderbird at a time.** If you run two Thunderbird profiles at once, sully talks to the one
  that started last.
- **A message is known by its Message-ID**, the id every mail carries. It stays the same when the
  message moves, so sully can still find the message afterwards.
- **Gmail shows one message in several folders**: the Inbox, each label, and All Mail. sully reports
  it once, picked in the same order as on a Mac: Inbox, Sent, a month folder, any other folder, All
  Mail. Thunderbird does not tell add-ons the full list of Gmail labels, so that list stays empty.
- **"Copied, not moved."** Some servers will not let a message leave its folder. Thunderbird then
  quietly makes a copy instead. The add-on notices, and sully reports that message as *copied, not
  moved* instead of calling it filed.
- **Moves are sent in batches** of up to 100 messages, with a result for each message.
- **The first sync looks closely at the last 30 days.** For those messages sully also reads the mail
  headers that tell newsletters and automatic mail apart. Older mail gets the basic details only.
- **Late mail is still found.** Each sync looks again at the last 48 hours, and sully remembers what
  it has already seen, so nothing is counted twice.
- **Three things are not known through Thunderbird:** whether you answered a message, its Gmail
  labels, and the time it arrived (sully uses the date written on the message).

## Thunderbird: what has been checked, and what has not

Plainly: **the Thunderbird bridge has not yet been run inside a real Thunderbird.** It was built from
Thunderbird's published add-on pages and its source code, and tested against a made-up mailbox and a
stand-in for Thunderbird. No test reads real mail, opens Thunderbird or uses the network.

What the tests do cover: the add-on's own logic (its tests run in Node against a stand-in for
Thunderbird), the helper, the connection, and the whole path from sully to the add-on and back. The
stand-in on the Go side and the real add-on are held to the same recorded conversation, so they
cannot drift apart unnoticed.

What only a run with a real Thunderbird can confirm (each spot in the code is marked `UNVERIFIED:`),
in the order a first trial should check them:

1. **Installing the add-on from a file.** The add-on is not signed by Thunderbird's add-on site.
   Thunderbird's source says it accepts such a file. A Linux package of Thunderbird could differ.
2. **Where macOS looks for the helper file.** The folder was read from Thunderbird's source, not
   tried. That is why sully writes a second copy.
3. **macOS and an unsigned `sully`.** macOS may ask, or refuse, when Thunderbird starts a `sully`
   that was not signed by Apple.
4. **Thunderbird from Flatpak or Snap.** These keep add-ons from starting other programs, so the
   add-on most likely cannot reach sully. `sully doctor` says so and suggests another way to install
   Thunderbird. Not supported yet.
5. **Reconnecting.** That the add-on finds the helper again by itself after Thunderbird restarts or
   the add-on is updated.
6. **Reading.** That accounts, folders, message details and message words come back the way
   Thunderbird's pages describe, and what happens for a message Thunderbird has not downloaded.
7. **What a move does in Gmail.** sully expects the Inbox label to go, the month label to appear, and
   the message to stay in All Mail. Gmail keeps sent mail in Sent whatever is done, so filing sent
   mail on Gmail is likely to be reported as *copied, not moved*.
8. **How Gmail shows the new folders.** `2026/12` should appear as the label `2026/12`.
9. **How soon a move is really done.** The add-on checks right after the move. A server that says no
   later, or Thunderbird in offline mode, has not been tried.
10. **Servers that only allow folders inside the Inbox.** Creating a month folder then fails with a
    message that says so. sully does not yet create it inside the Inbox instead.
11. **Exchange accounts** (set up in Thunderbird as "Exchange", not as IMAP). Creating folders and
    moving mail there has not been tried.
12. **Work or school Outlook read over IMAP** with the organisation's own address is listed as
    "other", not as Outlook, because nothing in Thunderbird says which it is.
13. **Opening a message in Thunderbird from sully.** The link is `mid:` followed by the Message-ID.
    Thunderbird's source accepts it on Linux. On macOS the way to hand it over is not settled.
14. **The words Thunderbird shows for each permission.** The table above gives the meaning, not the
    exact words.

Out of scope: a Linux server without a desktop. Thunderbird needs a screen and a signed-in person,
and sully does not run it hidden.

## For developers: testing without Thunderbird

Nothing in the tests touches a real Thunderbird or a real mailbox. They use:

- `bridges/thunderbird/test/`: the add-on's own tests. They run with `node --test` against
  `mock.js`, a stand-in for Thunderbird's add-on functions. `go test` runs them too, and skips them
  with a message when Node is not installed. CI fails if Node is missing.
- `internal/bridge/thunderbird/thunderbirdtest`: `NewFakeAddon` starts the real helper on a
  connection in a temporary folder, with a stand-in add-on behind it that plays the made-up mailbox
  in `testdata/thunderbird/mailbox.json`.
- `testdata/thunderbird/transcript.json`: a recorded conversation. The real add-on (in Node) and the
  stand-in (in Go) must both give exactly these answers.
- `testdata/thunderbird/guard_cases.json`: the move and folder rules as a table. The add-on's rules
  and sully's copy of them are both tested against it.

One setting points the bridge somewhere else. It is how the tests run it:

| Setting | Replaces |
| --- | --- |
| `SULLY_TB_SOCKET` | the place of the private connection (normally `sully/tb.sock` under `$XDG_RUNTIME_DIR` on Linux and under `~/Library/Application Support` on macOS) |

How the pieces talk: each note is a 4-byte length followed by JSON, at most 1 MB. A request looks
like `{"id": 7, "op": "folders", "args": {"account": "account1"}}`. The answer is
`{"id": 7, "ok": true, "result": ...}`, or
`{"id": 7, "ok": false, "error": {"code": "not_found", "message": "..."}}` when it could not be done.
The add-on also says two things without being asked: new mail arrived, and messages were moved.

`go run ./tools/mkxpi -o sully-thunderbird.xpi` packs the add-on. Packing twice gives the same file,
byte for byte.

## Credits for the Thunderbird bridge

No code was copied. The add-on and the helper follow what these pages and projects document.

| Source | What sully learned from it |
| --- | --- |
| [Thunderbird's add-on pages](https://webextension-api.thunderbird.net/en/latest/) | Which add-on functions and permissions exist, and what each one allows. |
| [thunderbird/webext-examples](https://github.com/thunderbird/webext-examples) | The shape of a current Thunderbird add-on. |
| [MDN: Native messaging](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_messaging) | How an add-on and a program on the same computer exchange notes, and the size limits. |
| Thunderbird's and Firefox's source code | Where the helper file goes, and that the helper keeps the add-on awake. |
