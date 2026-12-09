# Filing: every letter gets its month

sully keeps your Inbox short by moving each new message into a folder for its month, such as
`2026/12`, about a minute after it arrives. Mail you wrote goes into the same folder, so each month
holds both sides of a conversation. Nothing is deleted, and one command moves it all back.

## Known limits

> [!WARNING]
> Use sully 0.1.1 or newer for filing (`sully --version`). In 0.1.0 a Gmail move was reported as done
> when it was not, undo did not work, and Outlook folders were made on the Mac only. With the real
> Apple Mail on macOS 27, 0.1.1 has these limits:
>
> - **Gmail: the month label is added, but the message also stays in the Inbox.** Mail's scripting can
>   add a Gmail label but can't take the Inbox label off. To clear the Inbox, select the messages in
>   Mail and click Archive: they keep their month label. sully tells you how many messages this
>   happened to, and does not try them again. The [archive pass](#gmail-in-apple-mail-the-archive-pass)
>   can do this archiving for you, if you turn it on. It has not been run on a real Mac yet.
> - **Outlook: creating a month folder needs one more permission.** On Outlook (Exchange) accounts a
>   folder made by Mail's scripting stays on your Mac and never reaches Outlook. So sully creates each
>   new month folder with Mail's own **Mailbox > New Mailbox** command, which needs Accessibility (see
>   [the permissions](bridges.md#3-accessibility-only-for-outlook-folders)). Moving mail into a folder
>   that is already there does not need it. Mail's New Mailbox window is read in English: on a Mac set
>   to another language, sully stops and creates nothing.
> - **Outlook folders that 0.1.0 made exist on your Mac only.** If you ran `sully file` with 0.1.0 on
>   an Outlook account, delete the month folders it made (such as `2026/12`, and a stray
>   `2026/2026/12`) in Mail before filing with 0.1.1, after moving anything in them back to the Inbox.
>   sully 0.1.1 files into a folder that is already there, and can't tell a Mac-only one apart.
> - **The first full sync of a very large mailbox is slow.** Later syncs skip what is already known.
>
> Always start with `sully file --dry-run` to see what would move. It moves nothing. Gmail and Outlook side
> by side: [the limits at a glance](bridges.md#gmail-and-outlook-through-apple-mail-the-limits-at-a-glance).
> Details: [Tried on a real Mac](bridges.md#tried-on-a-real-mac).

## How it works

1. The watcher notices a new message in your Inbox, or one you wrote in Sent. Thunderbird tells sully
   at once; Apple Mail's index is checked every 15 seconds, and every 5 minutes when it is quiet.
2. It waits a minute (you choose how long), so you can read new mail before it moves.
3. It asks your mail program to create the month's folder if needed, and to move the message. In
   Gmail the message keeps its other labels and stays in All Mail. (Through Apple Mail it also stays
   in the Inbox: see [known limits](#known-limits).) On Outlook, a new month folder is made with Mail's
   New Mailbox command, one level at a time.
4. The mail program syncs the move to Gmail or Outlook, as if you had dragged it yourself.
5. Every move goes in a log. `sully unfile` uses it to move a day, a month or everything back, and
   mail moved back stays put.

Filing runs from fixed rules, never from a model, and never from anything a message says.

## Gmail in Apple Mail: the archive pass

On Gmail, Apple Mail's scripting can only add a label. When sully files a Gmail message through Apple
Mail, the message gets its month label (`2026/12`) and also stays in the Inbox. sully notes that in
its filing log and does not ask again.

The archive pass finishes the job, and only when you turn it on. For each message sully filed that is
still in a Gmail Inbox, it opens the message in Mail and uses Mail's own **Message > Archive**. That
takes the Inbox label off and keeps the month label, exactly as if you had pressed the Archive button.

```sh
sully archive --dry-run        # list what would be archived; nothing changes
sully archive                  # archive it now, up to 50 messages (archive.batch)
sully archive --limit 10       # at most 10 this time
```

To run it by itself, pick when, then set up the background job:

```sh
sully config set archive.every nightly    # or weekly, monthly; on-demand turns it off (the default)
sully config set archive.at 02:30         # the time of day
sully config set archive.day friday       # weekly: the day of the week; monthly: 1 to 28
sully schedule install                    # writes the job (Mac only)
```

It is careful on purpose:

- It only touches mail sully filed, in Gmail accounts, and only while Mail's own index shows the
  message in the Inbox with its month label.
- It goes one message at a time, and after each one checks that only that message left the Inbox.
- It stops at the first thing that does not go as planned, and says what happened.
- It never runs while the watcher or `sully file` is moving mail, and they wait for it.
- It needs Mail open, and two macOS permissions: Automation for System Events, and Accessibility.
  `sully doctor` checks both and says where to switch them on.

Archived mail is not gone. Find it in Mail by searching **All Mailboxes**, with `sully find`, or by
searching on the Gmail website. Outlook mail needs no archive pass (its moves are real moves), and
neither does Thunderbird, which moves Gmail mail out of the Inbox itself.

## Before anything moves

`sully file --dry-run` shows what would be filed, and nothing moves. Mail that was already in your
Inbox before setup is left alone unless you ask for a backfill: `sully file --backfill --dry-run`
shows the counts per month first, and `sully file --backfill --yes` then files them.

## Waiting longer, or keeping some mail in the Inbox

The wait is one setting: `sully config set file.delay 10m` gives you ten minutes instead of one.

Rules change what happens to some of your mail. They are checked in order and the first one that
matches wins. Say which mail with `--from`, `--to`, `--label`, `--list-id`, `--subject`, `--flagged`
or `--unread`, and what happens with `--keep` (leave it in the Inbox) or `--delay` (file it later).
A `*` in a pattern stands for anything.

```sh
sully config rule add --from boss@example.com --keep     # the boss stays in the Inbox
sully config rule add --flagged --delay 7d               # starred mail gets a week
sully config rule list                                   # see them, numbered
sully config rule remove 2                               # take rule 2 away
```

### Subjects and replies

A subject pattern is checked against the **whole subject line, as your mail program shows it**. Upper
and lower case do not matter, and spaces at the start and end are ignored. Nothing else is cleaned
up: a "Re:" or "Fwd:" in front is part of the subject. With Apple Mail this is certain. With Thunderbird
it is expected but not yet tried for real.

So a rule for `Team update*` matches "Team update: week 49", but **not** "Re: Team update: week 49".
To catch the replies and forwards too, give more than one pattern, or put a `*` in front:

```sh
# one rule, three patterns: any one of them is enough
sully config rule add --subject "Team update*" --subject "Re: Team update*" --subject "Fwd: Team update*" --keep

# or: "Team update" anywhere in the subject, whatever comes before it
sully config rule add --subject "*Team update*" --keep
```

Upper and lower case do not matter, so "Re: Team update*" also catches "RE: Team update". The second
way is shorter and also covers "FW:", a "Re:" on top of a "Fwd:", and other languages' ways of writing
them.
It also matches any subject that only mentions the words, so check it with `sully file --dry-run`.

In the settings file the same rule is written `subject = ["Team update*", "Re: Team update*"]`.

## Taking it back

`sully unfile` moves filed mail back to the Inbox (or to Sent, for mail you sent). It says how many
messages would move and asks first. In 0.1.0 it does not work for Gmail or Outlook: use 0.1.1 or
newer.

| Command | Moves back |
| --- | --- |
| `sully unfile --since 24h` | what was filed in the last day |
| `sully unfile --folder 2026/12` | what was filed into one month |
| `sully unfile --all` | everything sully ever filed |

Mail you move back stays where you put it: sully does not file it again unless you run
`sully file --refile`.

## What filing never does

The only changes sully asks your mail program for are "create this folder" and "move this message",
and, only if you turned the archive pass on, "archive this message sully filed" for Gmail in Apple
Mail. It never sends, replies, forwards, deletes, flags or marks mail as read. How each mail program is
asked, and what each one needs, is in [bridges.md](bridges.md).
