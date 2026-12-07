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
>   happened to, and does not try them again. A later version is planned to do this archiving for you,
>   if you turn it on.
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
> Always start with `sully file --dry-run` to see what would move. It moves nothing. Details:
> [Tried on a real Mac](bridges.md#tried-on-a-real-mac).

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

The only changes sully asks your mail program for are "create this folder" and "move this message".
It never sends, replies, forwards, deletes, flags or marks mail as read. How each mail program is
asked, and what each one needs, is in [bridges.md](bridges.md).
