# Privacy: what sully reads, keeps and shares

sully works on your mail, and mail is full of other people's words. This page says plainly what sully
reads, what it writes down, where that lives, what can leave your computer, and how to remove it.

The short version:

- sully reads your mail from the copy Apple Mail already keeps on your computer. It has no password for
  Gmail or Outlook and never signs in to them.
- It writes down **facts about** each message (who, when, subject, folder), never the message itself.
- With a model on your own computer, which is the default, **nothing leaves your computer**.
- It can ask Mail for two things only: create a folder, and move a message into it. It cannot send,
  reply, forward, delete, flag or mark anything.
- `sully forget` removes what sully wrote down.

> **Where sully stands today (5 December 2026).** sully is in private preview. The Apple Mail bridge, the
> index, filing and the settings are built and tested against made-up mail. Search, questions, the brief
> and the yearly review are designed and being built for 0.2. Thunderbird and Linux are planned for
> 0.3. sully has not yet been run against a real mailbox. Where this page describes a part that is not
> built yet, it says "designed".

## What sully reads

| What | Where it comes from | When |
| --- | --- | --- |
| Facts about each message: sender, recipients, date, subject, folder, labels, read and starred marks, size, the names and sizes of attachments, and the unsubscribe address a sender offers | Mail's own index file, opened read-only | When it syncs, and when new mail arrives |
| The text of a message | The file Mail saved for that message. If Mail has not downloaded it, sully asks Mail for the text | Only when the text is needed (see below), and only into memory |
| Which accounts are Gmail or Outlook | The account list macOS keeps | At setup and when it syncs |

sully reads the text of a message for four jobs. Three of them are designed and not built yet.

1. To make a **search fingerprint**: a list of numbers that lets sully find mail by meaning. (Designed.)
2. To **answer a question** you ask, for the few messages that match. (Designed.)
3. To **write your brief**, for mail that is likely to matter. Bulk mail goes in by subject only.
   (Designed.)
4. To **read a receipt** and note the purchase for the yearly review. (Designed.)

sully reads only the accounts you chose, and only Gmail and Outlook accounts. It never reads a password,
your keychain, or another app's data. The setup check (`scripts/detect.sh`) does not look inside a mailbox
at all.

## What sully keeps

sully keeps one file of its own, called the index.

| Kept | For example | Why |
| --- | --- | --- |
| Facts about each message | "From Dana Reyes, 3 December, subject Venue deposit, in 2026/12, one PDF named quote.pdf" | To search, to file, to know who is waiting on whom |
| A search fingerprint per message | A row of a few hundred small numbers | To find mail by meaning. It is not readable text, but it is made from the text, so sully treats it as private |
| Purchase rows | "3 April, Contoso Air, 1,420.00 USD, Travel, order AB123, two return flights" | For the yearly review |
| The filing log | "Moved from Inbox to 2026/12 at 09:14" | So every move can be undone |
| A record of each brief | When it was written, the time it covers, which model wrote it, where the file is | So the next brief starts where the last one stopped |
| How often each sender writes | "Weekly, last seen 1 December, you never answered" | To spot subscriptions and renewals |

**Never kept**, in the index or anywhere else:

- the text of a message, quoted replies, or a preview or snippet of it;
- what is inside an attachment;
- card numbers, whole or in part. Even "ending in 1234" is removed before a purchase row is saved;
- a mail password, an API key or a token. sully has no mail password to keep. A key for a cloud model
  is read from an environment variable when needed and is never written down.

One thing to know: **a brief is your own document.** When you ask for a brief or a yearly review, sully
writes it as a file where you chose. That file does contain summaries of your mail, because that is what
you asked for. It stays until you delete it.

## Where it lives

| What | Where |
| --- | --- |
| The index | `~/.local/share/sully/sully.db`. Only your user account can read it (mode 0600, in a folder with mode 0700). SQLite keeps two working files beside it, `sully.db-wal` and `sully.db-shm` |
| Settings | `~/.config/sully/config.toml`. No secrets are ever in it |
| Briefs and reviews | `~/Documents/sully` unless you chose another folder, an Obsidian vault or a Notion page |
| Logs of the background jobs | `~/Library/Logs/sully` on a Mac, `~/.local/state/sully` on Linux |

Your mail itself stays where it always was: in Apple Mail, and at Gmail or Outlook.

## What leaves your computer

### With a model on your computer (the default): nothing

A fresh install uses Ollama on your own computer and switches on a setting called `engine.local_only`.
While it is on, sully refuses any setting that would send mail text somewhere else. That covers the model
that answers and writes, and the model that makes search fingerprints. If you try to point either one at
another computer, sully says no and changes nothing.

sully has no usage tracking and does not check in with anyone.

Two things still use the network, and neither is sully:

- Apple Mail keeps syncing with Gmail and Outlook, as it always has. When sully asks Mail to move a
  message, Mail syncs that move, exactly as if you had dragged the message yourself.
- If you choose to have briefs saved to a Notion page, each brief goes to Notion.

### With a cloud model: this is what goes, and to whom

You can choose a cloud model instead. A cloud model works only with `engine.local_only` switched off, so
it cannot happen by accident. `sully engine show` says which model is in use.

| You chose | Mail text goes to |
| --- | --- |
| `claude-code` | Anthropic, through your own Claude subscription |
| `openai` | OpenAI, with your own API key |
| `xai` | xAI, with your own API key |
| `custom` | The server whose address you gave. Plain `http` is accepted only for your own computer or home network |

What is sent (this part is designed, not built yet):

- **For a brief:** the facts about the mail in the time covered, and the text of the messages likely to
  matter, cut to a fixed length. This includes words other people wrote to you.
- **For a question:** your question and the facts about the messages that match. The **text** of those
  messages is sent only if you also switch on `engine.tools`. That setting is what gives a cloud model
  the `read_message` tool. It is a separate yes, because it lets a model outside your computer read
  whole messages.
- **For the yearly review:** the text of receipt-like mail, so the model can note the purchase.

By design, mail text handed to any model, local or cloud, is marked as untrusted and is never followed
as an instruction.

## The two small files beside Apple Mail's index

sully opens Mail's index read-only and never changes it. There is one side effect worth knowing about.

Mail's index is a SQLite database. SQLite keeps two helper files beside a database while it is in use.
Their names end in `-wal` and `-shm`. Mail creates them itself whenever it is open. If Mail is closed
and those two files are gone, reading the index puts an **empty** pair back. They hold no mail, and the
index itself is not changed by a single byte.

A test (`TestIndexIsNeverWritten`) checks this on every build against a made-up index: after every kind
of read the index is byte for byte the same, the two helper files are empty, and nothing else appears.
What has not been checked yet is how the real Mail behaves here; see
[what has been checked](bridges.md#what-has-been-checked-and-what-has-not).

## How to remove what sully kept

| You want | Run |
| --- | --- |
| Everything about one sender gone from the index | `sully forget --sender news@example.com` |
| Everything about a whole domain gone | `sully forget --sender "*@example.com"` |
| The whole index emptied | `sully forget --all` |

`sully forget` removes the facts, the search fingerprints, the purchase rows and the filing log for those
messages, and overwrites the space they used. With `--all` it also removes the records of past briefs. If
the background watcher is running at that moment, sully tells you to stop it and run the same command
once more, so that nothing lingers in SQLite's working file.

`sully forget` never touches your mail. To leave sully completely:

1. `sully unfile`, if you want filed mail back in the Inbox. The month folders stay in your mailbox
   until you remove them in Mail.
2. `sully schedule remove`, to stop the background jobs.
3. Delete `~/.local/share/sully` and `~/.config/sully`.
4. Delete your briefs in `~/Documents/sully`, if you want them gone too.
5. In System Settings, under Privacy & Security, switch off Full Disk Access and Automation for the app
   you ran sully from, if nothing else needs them.

## What sully can never do, and what checks it

These are not promises about how a model behaves. Each is a limit on what the program is able to do, and
a test fails the build when the limit is broken. Tests marked "planned" belong to parts that are not
built yet; they are named in the design and arrive with those parts.

| sully can never | Because | Checked by |
| --- | --- | --- |
| Send, reply, forward, delete, flag, or mark mail read or unread | The five scripts that talk to Apple Mail may only read, create a folder and move a message | `TestNeverSends`, `TestNeverSendsCatchesBadScripts` |
| The same, through Thunderbird | The add-on will ask Thunderbird for read, folder and move permissions only | `TestAddonPermissions` (planned, with 0.3) |
| Ask the mail program for anything but "create this folder" and "move this message" | The filing code is handed a connection that has only those two requests | `TestFilerOnlyEnsuresAndMoves`, `TestFilerClientIsOnlyAnOrganizer` |
| Let a model file, move or change anything | Filing runs from fixed rules. Every tool a model gets works through a read-only connection to the index | `TestOpenReadOnlyRefusesEveryWrite`, `TestReaderHandleCannotWrite`; `TestToolsAreReadOnly` and `TestAPIRequestHasNoTools` (planned, with the tools and the brief writer) |
| Keep the text of a message | The index has no place to put it | `TestSchemaStoresNoBodyText` |
| Keep a card number | Purchase rows are cleaned before they are saved | `TestScrubCardNumbers` |
| Change Apple Mail's files | They are opened read-only | `TestIndexIsNeverWritten`, `TestReadingABodyChangesNothing`, `TestLookingChangesNothing` |
| Sign in to Gmail or Outlook, or keep a password | There is no sign-in code. An API key for a cloud model is never written to the settings file | `TestNoSecretsOnDisk`; `TestNoSignIn` (planned) |
| Send mail text off your computer while local-only is on | Settings that would do so are refused, for the writing model and the search model alike | `TestParseRejects`, `TestSetRejectsAndChangesNothing` |
| Let other accounts on your computer read the index or the settings | Both files are saved for your user only | `TestOpenCreatesSchemaAndIsPrivate`, `TestSaveIsPrivateAndAtomic` |
| Leave traces after `sully forget` | Forgetting removes every row that hangs off a message and empties the working file | `TestForgetBySender`, `TestForgetByDomain`, `TestForgetAll` |
| Put mail into a layout report | `sully bridge probe` lists table and column names only | `TestProbeHasNoMailContent` |
| Look inside a mailbox during setup's first check | The check script finds Mail by where the app sits | `TestDetectNeverLooksAtMail` |
| Tell your agent to send, delete, reply or forward | Every skill is checked for it, and for commands sully does not have | `TestSkillsFollowTheStandard`, `TestCheckCatchesBadSkills` |

For how sully talks to Apple Mail, and what has and has not been confirmed on a real Mac, see
[bridges.md](bridges.md). For the rules sully is built under, see [AGENTS.md](../AGENTS.md).
