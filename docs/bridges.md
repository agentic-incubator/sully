# Bridges: how sully talks to your mail program

sully never signs in to Gmail or Outlook. It has no password and no token for them. Instead it works
through the mail program that is already on your computer and already signed in. The piece of sully
that does this is called a **bridge**.

- On a Mac the bridge is for **Apple Mail**. The first part of this page is about that one.
- On Linux, and on a Mac that uses it, the bridge is for **Thunderbird**. The second part of this
  page is about that one.

Both bridges can ask the mail program for the same two changes and no others: "create this folder"
and "move this message". The Apple Mail bridge has one more, used only for Gmail and only when you
turn it on: "archive a message sully filed" (the [archive pass](filing.md#gmail-in-apple-mail-the-archive-pass)).

> **Today (December 2026).** Both bridges are built, and every command works through either one.
> The Apple Mail bridge has now been run with the real Apple Mail on macOS 27: reading works, filing
> works with two known limits (Gmail mail also stays in the Inbox until the archive pass runs; Outlook
> folders need the Accessibility permission), and the archive pass, Gmail undo, weekly and monthly
> briefs, yearly review, search by meaning, launchd scheduling and MCP have all been run on it. See
> [Tried on a real Mac](#tried-on-a-real-mac). The Thunderbird bridge has still only met stand-ins:
> see [Not yet tried for real](#not-yet-tried-for-real). **Thunderbird is built and ships with sully,
> but it is not supported yet: real trials on Linux and a Mac are planned for 0.3.0.**

**Which mail program sully uses.** The setting `accounts.client` decides. It starts as `auto`, which
means every mail program that is set up on this computer: Apple Mail when its mail folder is there,
Thunderbird once you ran `sully bridge install --client thunderbird`, or both. With both, each
account's mail is filed through the program it lives in, and when one program is closed, only its
mail waits. Set `accounts.client` to `applemail` or `thunderbird` to use one only, or add
`--client applemail` or `--client thunderbird` to `sully accounts`, `sully bridge status` and
`sully bridge install` for one run.

On this page:

- [Apple Mail in one picture](#apple-mail-in-one-picture), [the permissions](#the-permissions)
  and [good to know](#good-to-know)
- [Thunderbird in one picture](#thunderbird-in-one-picture), [what the add-on may do](#what-the-thunderbird-add-on-may-do),
  [setting it up](#setting-thunderbird-up) and [good to know](#good-to-know-about-thunderbird)
- [When a move does not work](#when-a-move-does-not-work)
- [Tried on a real Mac](#tried-on-a-real-mac) and [not yet tried for real](#not-yet-tried-for-real)
- [For developers](#for-developers-testing-without-mail) and [credits](#credits)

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

**Changing.** sully can ask Mail for two things: create a folder, and move a message into a folder.
If you turn on the archive pass, it can also archive a Gmail message it filed. It asks through eight
small scripts that live in `bridges/applemail/`. macOS
runs them with its built-in `osascript` program. Mail then syncs the change to Gmail or Outlook.

One of them is different. On Outlook (Exchange) accounts, a folder made by Mail's scripting stays
on your Mac and never reaches Outlook. So there sully creates a missing month folder the way you
would: it picks the parent folder in Mail's sidebar, chooses **Mailbox > New Mailbox**, checks that
the window says the folder will go in the right place, types the one name, and clicks OK. Then it
checks in Mail's index that exactly that folder appeared and nothing else. If anything does not
match, it cancels the window, creates nothing, and stops filing. This needs one more permission
(below), and only when a new month folder is needed.

**Archiving, for Gmail only.** Mail's scripting can only add a label to a Gmail message, so a Gmail
message sully files stays in the Inbox too. The archive pass (`sully archive`, off unless you turn it
on) takes such a message out of the Inbox the way you would: it opens the message in its own window
and chooses **Message > Archive** from Mail's menu, through System Events. It does that for one
message at a time, only for mail sully filed, and checks in Mail's index afterwards that only that
message left the Inbox and that it kept its month label. Two more small scripts do this; a test
(`TestArchiveScripts`) checks they can click that one menu item and nothing else. It needs the same
permissions as the New Mailbox script (below).

**What it can never do.** No script can send, reply, forward, delete, flag, or mark a message as
read. A test called `TestNeverSends` reads every script on every build and fails if one of those
words appears, or if a script does anything outside a short allowed list. The New Mailbox script has
its own test, `TestMenuScripts`: it may reach only the New Mailbox menu item and the window's OK and
Cancel buttons, and click OK only once.

## The permissions

macOS protects your mail. sully needs you to say yes twice, and once more if you file Outlook mail or turn on the archive pass. Both usually go to **the app that runs
sully**, not to sully by name: Terminal when you type sully commands there, or the agent app (for
example a desktop AI app) when an agent runs sully for you. Each app that runs sully needs its own
yes. For the background jobs, Full Disk Access can go to the `sully` program alone: see
[when sully runs in the background](#when-sully-runs-in-the-background) below.

### 1. Full Disk Access: lets sully read Mail's files

Without it, sully cannot see the index or any message.

1. Open **System Settings**.
2. Go to **Privacy & Security**, then **Full Disk Access**.
3. Switch on the app that runs sully (for example Terminal, or your agent app). Use the **+** button
   if it is not in the list.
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

### 3. Accessibility: only for Outlook folders

sully needs this only to create a new month folder on an Outlook (Exchange) account, through Mail's
New Mailbox command. It lets the app that runs sully use the menus of other apps. Moving mail, and
everything on Gmail, works without it.

1. Open **System Settings**.
2. Go to **Privacy & Security**, then **Accessibility**. (On macOS 27 it may be listed under
   **Device Control and Data Access**.)
3. Switch on the app that runs sully. Use the **+** button if it is not in the list.
4. Quit that app and open it again.

The first time, macOS may also ask whether that app may control **System Events**. Choose **Allow**.

Shortcut:

```
open "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_Accessibility"
```

While sully creates the folder, Mail comes to the front for a moment, the parent folder is selected
in its sidebar, and its New Mailbox window opens and closes. Leave Mail open with its main window
showing. sully puts the sidebar selection back afterwards when Mail can say what it was; sometimes it
can't, and then a different folder stays selected. If creating a folder fails, the watcher waits an
hour before trying the New Mailbox window again for that account, so Mail is not pulled to the front
every few minutes.

Not tried yet: the background watcher (launchd) creating an Outlook folder. There the Accessibility
switch is probably needed for the `sully` program itself, as with Full Disk Access below.

### 4. The archive pass: System Events and Accessibility

`sully archive` needs these too, for Gmail in Apple Mail. Choosing a menu item in Mail goes through
System Events, so macOS asks twice. If you already allowed them for Outlook folders, nothing more is
needed:

- **Automation for System Events.** The first time, macOS asks whether the app that runs sully may
  control System Events. Choose **OK**. If you said no: **System Settings**, **Privacy & Security**,
  **Automation**, find that app, and switch on **System Events** under it.
- **Accessibility.** In **System Settings**, **Privacy & Security**, **Accessibility**, switch on the
  app that runs sully (use **+** to add it if it is not listed). Shortcut:

  ```
  open "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_Accessibility"
  ```

For the scheduled archive pass, launchd starts `sully` itself, so these most likely go to the `sully`
program, as Full Disk Access does below. That has not been tried on a real Mac yet. `sully doctor`
checks both and says which is missing.

### When sully runs in the background

`sully schedule install` sets up two background jobs for your Mac's own job runner, launchd: the
watcher (`sully watch`) and the brief (`sully brief --scheduled`). They run as you, only while you
are signed in. (The watcher files mail.) launchd starts the `sully` program itself, not Terminal or any other app. So for these
jobs, macOS asks about **the `sully` program alone**, and you can give Full Disk Access to it instead
of to a whole app:

1. Find the `sully` program the jobs start. After `sully schedule install`, type this in Terminal:

   ```
   plutil -extract ProgramArguments.0 raw ~/Library/LaunchAgents/io.github.agentic-incubator.sully.brief.plist
   ```

   It prints a place such as `/opt/homebrew/bin/sully`. If you set up the watcher only, use
   `io.github.agentic-incubator.sully.watch.plist` instead.
2. In **System Settings**, **Privacy & Security**, **Full Disk Access**, press the **+** button.
3. In the window that opens, press **Command-Shift-G**, paste the place from step 1, and press
   Return. Choose **Open**.
4. Make sure the switch next to `sully` is on.

These steps have not been tried on a real Mac yet. If `sully` does not show up in the list, the
safe fallback is to give Full Disk Access to Terminal as above.

This lets the background jobs read Mail without giving Full Disk Access to Terminal or to an agent
app. `sully schedule install` does not change any permission itself. Commands you type in Terminal
still need Terminal's own access. After you upgrade sully, check that the switch next to `sully` is
still on.

### Checking

Run `sully doctor`. It changes nothing and never opens Mail. Seven of its checks are about Apple Mail
(`sully bridge status` runs just these seven):

| Check | What it means when it fails |
| --- | --- |
| macOS version | sully's Apple Mail support is built for macOS 15, 26 and 27. |
| Mail's data folder | Full Disk Access is missing, or Mail has never been set up. |
| Mail's index layout | This version of Mail stores its index in a way sully does not know yet. |
| Accounts on this Mac | The account list could not be read. sully will ask Mail instead. |
| osascript | The program macOS uses to run scripts was not found. |
| Permission to control Mail | The Automation permission is missing. |
| Mail is open | Mail is closed. sully opens it in the background when it needs to file mail. |

With a Gmail account in Apple Mail, or the archive pass scheduled, `sully doctor` also runs
**Archive pass (Gmail in Apple Mail)**. It asks System Events whether Mail's Message menu has an
Archive item, which clicks nothing and never opens Mail. A missing permission is a note while the pass
only runs when you ask, and a problem once it is scheduled.

Each failed check comes with the steps to fix it.

If `sully doctor` says the index layout is not known, run `sully bridge probe`. It writes a layout
report that helps add support. The report lists table and column names only, never mail.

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
- **Moves are sent in small batches.** sully files up to 200 messages in one go (the setting
  `file.batch`) and hands them to Mail 25 at a time, so Mail stays responsive and a long run can be
  stopped between batches.
- **If Mail takes too long, sully stops asking.** Some of that batch may still have moved, so the
  rest is reported as "not tried" and is left for the next run.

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
   mode where it only passes notes back and forth. Thunderbird finds it through one small file (the
   "helper file").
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

A request that breaks one of these rules gets the answer **refused**. What sully does with that
answer is under [When a move does not work](#when-a-move-does-not-work).

Tests read the add-on on every build. `TestAddonPermissions` fails if the list of permissions is
anything but these five. `TestAddonNeverSends` reads every script and fails if one uses a Thunderbird
function outside a short allowed list, or tries one of the tricks that could hide such a use.

## Setting Thunderbird up

You need Thunderbird 153 or newer, signed in to your mail account, and `sully` installed. Thunderbird
installed from Flatpak or Snap is not supported yet: there the add-on cannot reach sully.

1. Run `sully bridge install --client thunderbird`. It writes the helper file and saves the add-on
   into your Downloads folder, as a file whose name ends in `.xpi`. It tells you where. Add
   `--dry-run` to see what would be written without writing it.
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

If `sully` later moves to another place on your computer, run
`sully bridge install --client thunderbird` again so the helper file points at the new place.

To undo the setup, run `sully bridge uninstall --client thunderbird`. It removes the helper file and
the saved add-on file, and tells you how to remove the add-on inside Thunderbird (Add-ons and Themes,
find sully, Remove). Your mail and its month folders stay as they are.

Plain `sully bridge install`, with no `--client`, goes through each mail program in use. For Apple
Mail there is nothing to install: it says so and names the [permissions](#the-permissions)
instead. For a Thunderbird that is already set up, it writes the helper file and the add-on file
again. When Thunderbird is not in use, it ends by saying that
`sully bridge install --client thunderbird` sets it up.

### Checking Thunderbird

The Thunderbird bridge brings four checks for `sully doctor`. They change nothing:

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
- **Moves are sent in batches** of up to 100 messages, with a result for each message.
- **The first sync reads everything, and looks closely at the last 30 days.** For mail from those
  30 days sully also reads the mail headers that tell newsletters and automatic mail apart. Older
  mail gets the basic details only.
- **Late mail is still found.** Each sync looks again at the last 48 hours, and sully remembers what
  it has already seen, so nothing is counted twice.
- **Three things are not known through Thunderbird:** whether you answered a message, its Gmail
  labels, and the time it arrived (sully uses the date written on the message).

## When a move does not work

A move can fail in three different ways, and sully treats each one differently.

| What happened | What sully does | Does it try again? |
| --- | --- | --- |
| The mail program is closed, or a permission is missing | Stops the run, counts nothing as failed, and says what is needed | Yes, on the next run |
| One message could not be moved (it was not found, the mail program gave no answer, or it said "not possible here") | Counts it and lists it with the reason | Yes. It waits one minute, then two, then four, up to an hour between tries. After a restart it asks again at once |
| The answer for one message was **refused** or **copied, not moved** | Tells you once, with the reason, and writes the reason into the filing log | **No. It is tried once and then held for good** |

The last row needs explaining, because it is the only time sully gives up.

- **Refused** means the bridge's own fixed rules said no, for example to a move into Trash. The rules
  do not change, so asking again would get the same answer every time.
- **Copied, not moved** means the mail program made a copy in the month folder and left the original
  where it was. Some mail servers will not let a message leave its folder, and Thunderbird then
  quietly copies instead. The add-on notices, because it looks in both folders after every move.
  Asking again could leave yet another copy, so sully must not.

A held message is not recorded as filed. sully leaves it alone from then on: on the next check, a
month later, after a restart, and in a backfill. The memory of it is the filing log itself, so it
survives a restart. `sully unfile` is not affected: you ask for that yourself each time.

Today only the Thunderbird bridge gives these two answers. The Apple Mail bridge never does.

**How you find out.** The run that tried the move lists the message under "could not be moved", with
the reason. When the background watcher tried it, the watcher's log says how many could not be moved.
After that, every `sully file` and `sully file --dry-run` says how many messages are held, in a line
that starts with the count and ends "sully asked once and does not ask again". `sully doctor` lists
held mail too.

**Gmail's sent mail through Thunderbird.** Gmail keeps sent mail in Sent whatever is done to it. So
with `file.sent` on, which is how sully starts, filing a Gmail message you sent is expected to end as
a copy: it gets the month label and stays in Sent as well. sully then reports it as copied, not
moved, once, and holds it. UNVERIFIED: this has not been seen with a real Thunderbird. The stand-in
used in the tests answers this way, and Thunderbird's "just mark it as deleted" setting is expected
to look the same.

## Tried on a real Mac

sully 0.1.0 was run with the real Apple Mail on macOS 27, on a large mailbox with several Gmail and
Outlook (Exchange) accounts in it. 0.1.1 was then tried on the same Mac, on test messages only. From
7 to 9 December 2026 a build with the 0.2.0 features ran on that Mac and mailbox again: about 140,000
messages in five accounts (filing, archive and undo ran on 4 test messages only). The numbers below are
counts the runs printed. No mail, names, addresses or amounts from them are kept in this repository.

**What worked:** reading the accounts, folders and messages; search (`sully find`); whole
conversations; "more like this" (`sully find --similar`); and the list of subscriptions
(`sully subs`).

**What 0.1.0 got wrong, and what 0.1.1 and 0.2.0 do:**

| What | In 0.1.0 | In 0.1.1 and 0.2.0 |
| --- | --- | --- |
| Filing a Gmail message out of the Inbox | The month label was added, the message also stayed in the Inbox, and sully said it had moved. | The same in Mail, which can only add a label by script, but sully now says so and does not try again. In 0.2.0, `sully archive` clears the Inbox (below). |
| Creating a folder on Outlook | The folder was made on the Mac only (and, once, a stray extra level). Outlook never saw it, and a "moved" message stayed in Outlook's Inbox. | Made with Mail's New Mailbox command, one level at a time, and checked in the index. |
| Undo (`sully unfile`) for Outlook | It failed: Exchange gives a message a new id when it moves. | sully finds the message by its Message-ID. Filing a test message and moving it back both worked. |
| Undo (`sully unfile`) for Gmail | It did not work. | Tried on 4 archived test messages in 0.2.0: Mail adds the Inbox label back while keeping the month label, sully reports that honestly, and `sully archive` never archives those messages a second time. Label-only filings that never left the Inbox are skipped as nothing to move back. |
| The first full sync of a very large mailbox | It was very slow. | Faster, and later syncs skip what is already known. |

### Gmail and Outlook through Apple Mail: the limits at a glance

Both kinds of account were tried for real. Reading and search work on both. Filing works on both, with
these limits, which come from Apple Mail's scripting and not from sully:

| | Gmail | Outlook (Exchange) |
| --- | --- | --- |
| Reading, search, conversations | Work | Work |
| Filing a message | Adds the month label, but the message also stays in the Inbox. Mail's scripting can add a label and cannot take one off. | A real move. Outlook sees it. |
| Making the month folder | A label, made by Mail. No extra permission. | Needs the Accessibility permission: sully uses Mail's **Mailbox > New Mailbox** command, in English. A folder made by Mail's scripting stays on the Mac. |
| Clearing the Inbox | Archive in Mail by hand, or run the [archive pass](filing.md#gmail-in-apple-mail-the-archive-pass) (tried on 4 test messages in 0.2.0). | Nothing to do. |
| Undo (`sully unfile`) | Tried on 4 archived test messages in 0.2.0: Mail adds Inbox back while keeping the month label, sully reports that honestly, and `sully archive` never re-archives them. | Works: sully finds the message again by its Message-ID, because Exchange gives it a new id when it moves. |
| Mail that Mail has not downloaded | Listed by sender and subject only. | The same. On the Mac tested, most of one Outlook.com (Hotmail) account was not downloaded, so little of it can be read or searched by meaning. |

Two more limits that apply to both: reading Mail's files needs Full Disk Access (a mode that works
without it is still an [open issue](https://github.com/agentic-incubator/sully/issues/3)), and the
first full sync of a very large mailbox takes a long while.

**What the December 7–9 runs showed (0.2.0 features, macOS 27.2.1, Apple Mail, local Ollama):**

| What | What happened |
| --- | --- |
| Gmail filing (`file`, `--backfill`, `watch`) | 4 test messages got the `2026/12` label (watcher filed a new test message in about 12 seconds); stayed in Inbox as documented. |
| Gmail archive pass (`sully archive`) | 4 of 4 test messages archived (1 via `--limit 1` in 55 seconds, then 3 via `--limit 5` in 68 seconds): left the Inbox, kept `2026/12`, stayed in All Mail, and nothing else left any Inbox. `archive --dry-run` then showed 0 waiting. Missing Accessibility permission returned `-25211` and was caught by `sully doctor`. Open message windows with matching titles caused `sully archive` to leave those messages alone until the windows were closed. |
| Gmail undo (`sully unfile`) | Before archive: 0 to move back (still in Inbox). After archive: 4 found; Mail added Inbox back while keeping `2026/12`, reported honestly; `sully archive --dry-run` stayed at 0. |
| Watcher back-off (`sully watch`) | Stepped down from fast polling to the idle interval after a slow check and stopped cleanly on interrupt. |
| Background jobs (`sully schedule install/show/remove`) | Installed and loaded all 4 launchd agents (`watch`, `brief`, `embed`, `archive`), reported their state, and removed all 4 cleanly. |
| A weekly brief over 895 messages | Written. The model was shown 167 of the 895, 73 of them with their text; 3 were listed by sender and subject only, because Mail had not downloaded their text. |
| A monthly brief over a whole calendar month (3,383 messages) | Written. The model was shown 267, 62 of them with their text. One message that looked like instructions to an AI was listed under Heads-up. |
| Brief rhythms & delivery (`sully brief`) | `--next` showed all 4 rhythms; `preview` wrote Markdown and HTML from the made-up mailbox; a live brief (39 messages) delivered Markdown, HTML and an Obsidian vault note with front matter. Email delivery was refused as unavailable (sully sends no mail). |
| Reading a year of receipts & yearly review (`sully extract`, `sully review --year`) | 1,512 receipt-like messages yielded 391 purchases, then 40 repeats counted once, so 351–352 receipts from 99–100 merchants (367 invalid/payment rows dropped). `sully review --year` wrote the finished Markdown and HTML review page in 19 seconds. |
| Preparing mail & searching by meaning (`sully embed`, `sully find`) | `embed --check` scanned 140,382 messages; a catch-up run prepared 23,306 in 12 minutes (31.6/s), and the final 356 waiting finished in 17 seconds (21.2/s); `embed --recheck` finished in 0.6 seconds with 0 waiting. `find` returned 5 semantic results (`words_only: false`); `find --similar` returned 3. |
| `sully engine test` against Ollama on this Mac | All 9 checks passed: writing, not obeying a planted instruction, using tools, not obeying one planted in mail read by a tool, and search by meaning. |
| Forgetting mail (`sully forget`) | Refused without `--yes`; removed 2 synthetic test messages and their address on an isolated copy of the index. |
| MCP server (`sully mcp`) | Over stdio JSON-RPC, listed 9 read-only tools, answered `stats` and `search`, and refused `read_message` while reading message text was off. |
| Comparing models on one frozen copy of the mailbox | Written up in [model-tests.md](model-tests.md). |

What these runs do not cover: the scheduled archive pass under launchd, Thunderbird, a mail program
other than Apple Mail on macOS 27, and any model server other than Ollama.

Start with **preview** filing: `sully file --dry-run` and `sully file --backfill --dry-run` show
what would move, and move nothing. More in [filing.md](filing.md#known-limits).

## Not yet tried for real

This matters, so here it is plainly. Apart from the hand runs [above](#tried-on-a-real-mac),
**sully has been built and tested against made-up mail and stand-ins only.** No automated test reads
real mail, talks to a real mail program, calls a real model, or uses the network. Each spot in the code that
still needs a hands-on trial carries a comment that starts with `UNVERIFIED:`. This section gathers
them.

| Never run against | What stood in for it in the tests |
| --- | --- |
| Real Apple Mail on macOS 15 or 26 (macOS 27 was tried: see [above](#tried-on-a-real-mac)) | A made-up Mail folder and a stand-in for `osascript` |
| Real Thunderbird | A stand-in for Thunderbird's add-on functions, and a stand-in add-on |
| A real model server other than Ollama (LM Studio, llama.cpp, OpenAI, xAI) or the real Claude Code | A small server inside the tests, and a stand-in `claude` program |
| A real agent connected through `sully mcp` | Recorded conversations |
| Notion | A small server inside the tests |
| A Linux computer | The tests run on Linux in CI, but the Linux-only parts were written from manuals |
| A real release | A practice build |
| Creating an Outlook folder from the background watcher (launchd), and Accessibility for the `sully` program | Only `sully file` typed in an app that has Accessibility was tried |

### Real Apple Mail

The Apple Mail bridge was built from published notes by people who studied Mail's files.

| macOS | Where the facts come from | What they cover |
| --- | --- | --- |
| 15 (15.6.1, 15.7.9) | macos-apps-mcp | The index layout. It has no message-id column, so sully reads the id from each message's file. |
| 26 (26.6) | cupertino | The index layout, column by column. |
| 27 | apple-tools (a real store of about 41,000 messages) | The index layout, the Gmail label table, and where message files are stored. |

What only a run on a real Mac can confirm. The run on macOS 27 [above](#tried-on-a-real-mac)
answered the first two in part:

1. That the six scripts work in Mail at all. On macOS 27, filing and undo were tried, with the
   results above. macOS 15 and 26 are still untried, and so is the New Mailbox window on a Mac set
   to a language other than English.
2. What a move does in Gmail: sully expected the Inbox label to go and the message to stay in All
   Mail. On macOS 27 the month label is added but the Inbox label stays: Mail's scripting can only
   add a Gmail label. How Mail files Gmail's sent mail is part of the same question.
3. Which folder Mail wants when sully looks a Gmail message up by its number.
4. The exact words macOS prints when it refuses a script, which sully reads to tell "Mail is closed"
   from "permission is missing".
5. How long Mail needs after it is opened in the background before it answers.
6. The two System Settings shortcuts above on macOS 27. The click paths are the safe fallback.
7. The `message://` links that open a message in Mail.
8. Details of the index: which number means "answered", how Bcc is stored, whether a newer message
   always has a higher row number, whether a message keeps its number when Mail moves it, and what a
   brand-new folder's address looks like. For Outlook (Exchange) accounts the run on macOS 27 showed
   that a message does **not** keep its id when it moves.
9. Folder names on a Mac set to a language other than English.
10. Whether Mail leaves SQLite's two helper files in place when it quits. If it does, reading never
    creates anything in Mail's folder.
11. **The archive pass under launchd.** Running `sully archive` from a terminal was tried on macOS 27
    (4 of 4 test messages archived, `-25211` confirmed for missing Accessibility). Still untried:
    which app macOS asks about for System Events and Accessibility when launchd starts the scheduled
    archive pass, and running the archive pass on macOS 15 or 26.

### Real Thunderbird

**Planned for 0.3.0.** Until then, treat Thunderbird as a preview: it is built and tested against
stand-ins, and has not been run with a real Thunderbird or a real mailbox.

The Thunderbird bridge was built from Thunderbird's published add-on pages and its source code.

What the tests do cover: the add-on's own logic (its tests run in Node against a stand-in for
Thunderbird), the helper, the connection, and the whole path from sully to the add-on and back. The
stand-in on the Go side and the real add-on are held to the same recorded conversation, so they
cannot drift apart unnoticed.

What only a run with a real Thunderbird can confirm, in the order a first trial should check them:

1. **Installing the add-on from a file.** The add-on is not signed by Thunderbird's add-on site.
   Thunderbird's source says it accepts such a file. A Linux package of Thunderbird could differ.
2. **Where macOS looks for the helper file.** The folder was read from Thunderbird's source, not
   tried. That is why sully writes a second copy.
3. **macOS and an unsigned `sully`.** macOS may ask, or refuse, when Thunderbird starts a `sully`
   that was not signed by Apple.
4. **Thunderbird from Flatpak or Snap.** These keep add-ons from starting other programs, so the
   add-on most likely cannot reach sully. The Thunderbird check says so and suggests another way to
   install Thunderbird. Not supported yet.
5. **Reconnecting.** That the add-on finds the helper again by itself after Thunderbird restarts or
   the add-on is updated.
6. **Reading.** That accounts, folders, message details and message words come back the way
   Thunderbird's pages describe, and what happens for a message Thunderbird has not downloaded.
7. **What a move does in Gmail.** sully expects the Inbox label to go, the month label to appear, and
   the message to stay in All Mail. For sent mail, see
   [Gmail's sent mail](#when-a-move-does-not-work) above.
8. **Whether a second try leaves a second copy.** That is the reason a copied message is held. The
   stand-in keeps one copy however often it is asked, so no test can show it.
9. **How Gmail shows the new folders.** `2026/12` should appear as the label `2026/12`.
10. **How soon a move is really done.** The add-on checks right after the move. A server that says no
    later, or Thunderbird in offline mode, has not been tried.
11. **Servers that only allow folders inside the Inbox.** Creating a month folder then fails with a
    message that says so. sully does not yet create it inside the Inbox instead.
12. **Exchange accounts** (set up in Thunderbird as "Exchange", not as IMAP). Creating folders and
    moving mail there has not been tried.
13. **Work or school Outlook read over IMAP** with the organisation's own address is listed as
    "other", not as Outlook, because nothing in Thunderbird says which it is.
14. **Opening a message in Thunderbird from sully.** The link is `mid:` followed by the Message-ID.
    Thunderbird's source accepts it on Linux. On macOS the way to hand it over is not settled.
15. **The words Thunderbird shows for each permission, and its menu names.** The table and the steps
    above give the meaning, not the exact words.

Out of scope: a Linux server without a desktop. Thunderbird needs a screen and a signed-in person,
and sully does not run it hidden.

### A real model server

Ollama has now answered real requests from `sully ask`, `sully engine test`, search by meaning, the
brief writer and the receipt reader (see [above](#tried-on-a-real-mac) and
[model-tests.md](model-tests.md)). LM Studio, llama.cpp and the cloud engines have only talked to a
small server inside the tests that answers the way a model server does. So these are not confirmed:

1. That any model named in [engines.md](engines.md) calls sully's tools reliably. `sully engine test`
   is the judge on your computer.
2. The exact words LM Studio and llama.cpp use when a model is missing, which sully reads to give the
   right fix.
3. How Ollama, LM Studio and llama.cpp list a model's name (with or without `:latest`).
4. The labels some search models want in front of the text. For one newer model the labels are not
   known, so sully sends none.
5. Claude Code as an engine. The tests run a stand-in program named `claude`.

### A real agent over MCP

`sully mcp` is checked against recorded conversations and a test that feeds it nonsense. No real
agent has connected to it yet. Two details about older agents were written from memory of the MCP
specification and are marked in the code: when tool notes and structured answers arrived.

### Notion

Sending a brief to Notion is checked against a small server inside the tests, never against Notion
itself. The shape of tables and nested lists follows Notion's published reference. Links that open a
message in your mail program are left out of the Notion page, because it is not known whether Notion
accepts them.

### Linux, and the first release

- The `systemd` units for the background service were written from the systemd manual and have not
  been run on a Linux computer. The same goes for reading the battery state on a Linux laptop, and
  for opening a `mid:` link with `xdg-open`.
- Publishing to Homebrew has only been rehearsed with a practice build. A real publish has never
  run; the first release is the first try, and its install check then installs sully on macOS and
  Linux the way a person would.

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

### Credits for the Thunderbird bridge

No code was copied. The add-on and the helper follow what these pages and projects document.

| Source | What sully learned from it |
| --- | --- |
| [Thunderbird's add-on pages](https://webextension-api.thunderbird.net/en/latest/) | Which add-on functions and permissions exist, and what each one allows. |
| [thunderbird/webext-examples](https://github.com/thunderbird/webext-examples) | The shape of a current Thunderbird add-on. |
| [MDN: Native messaging](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_messaging) | How an add-on and a program on the same computer exchange notes, and the size limits. |
| Thunderbird's and Firefox's source code | Where the helper file goes, and that the helper keeps the add-on awake. |
