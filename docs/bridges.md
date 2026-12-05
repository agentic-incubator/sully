# Bridges: how sully talks to your mail program

sully never signs in to Gmail or Outlook. It has no password and no token for them. Instead it works
through the mail program that is already on your computer and already signed in. The piece of sully
that does this is called a **bridge**.

- On a Mac the bridge is for **Apple Mail**. This page is about that one.
- On Linux the bridge will be for **Thunderbird**. See the short note at the end.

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

## Thunderbird: coming in 0.3

The Thunderbird bridge, for Linux and for Macs that use Thunderbird, is planned for sully 0.3. It
will follow the same rules: read what the mail program already has, and ask it for the same two
changes only.
