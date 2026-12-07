# Privacy: what sully reads, keeps and shares

sully works on your mail, and mail is full of other people's words. This page says plainly what sully
reads, what it writes down, where that lives, what can leave your computer, and how to remove it.

The short version:

- sully reads your mail from the copy your mail program already keeps on your computer. It has no
  password for Gmail or Outlook and never signs in to them.
- It writes down **facts about** each message (who, when, subject, folder), never the message itself.
- With a model on your own computer, which is the default, **nothing leaves your computer**.
- It can ask your mail program for two things only: create a folder, and move a message into it. It
  cannot send, reply, forward, delete, flag or mark anything.
- `sully forget` removes what sully wrote down.

> **Where sully stands today (December 2026).** sully is a public preview. Every part this page
> describes is built and has a command: the index, filing, search, questions, subscriptions, the
> brief, the receipts and the yearly review, the connection for other agents, and both mail programs
> (Apple Mail on a Mac, Thunderbird on a Mac or on Linux). sully has been run once with the real Apple
> Mail on macOS 27 ([tried on a real Mac](bridges.md#tried-on-a-real-mac)). Everything else, Thunderbird
> and live models included, was tested against made-up mail only: see
> [not yet tried for real](bridges.md#not-yet-tried-for-real).

## What sully reads

| What | With Apple Mail | With Thunderbird | When |
| --- | --- | --- | --- |
| Facts about each message: sender, recipients, date, subject, folder, labels, read and starred marks, size, the names and sizes of attachments, and the unsubscribe address a sender offers | Mail's own index file, opened read-only | The sully add-on inside Thunderbird answers sully's questions | When it syncs, and when new mail arrives |
| The text of a message | The file Mail saved for that message. If Mail has not downloaded it, sully asks Mail for the text | The add-on hands over that one message | Only when the text is needed (see below), and only into memory |
| Which accounts are Gmail or Outlook | The account list macOS keeps | The add-on lists them | At setup and when it syncs |

sully reads the text of a message for four jobs. Each time, the text is held in memory, used, and
dropped. It is never written to a file or a log.

| Job | How much text | Which command |
| --- | --- | --- |
| Make a **search fingerprint**: a list of numbers that lets sully find mail by meaning | The subject and about the first 5,000 characters, read from the copy your mail program already keeps on this computer. Mail it has not downloaded is prepared from its subject alone, unless you switch on `embed.fetch_from_mail` | The watcher (new mail), the nightly job from `sully schedule install`, and `sully embed` |
| **Answer a question** you ask | Up to 8,000 characters of each message the model opens, and at most 12 lookups for one question | `sully ask` |
| **Write your brief** | Of each message likely to matter: up to 2,000 characters, 60,000 in all, for a small model. For a large model (`engine.context_tokens`), up to 8,000 characters of each message, and half of what one call to the model holds in all. Bulk mail goes in by sender and subject only | `sully brief`, and the brief job from `sully schedule install` |
| **Read a receipt** and note the purchase for the yearly review | Up to 6,000 characters of each receipt-like message | The watcher (at most 5 per check) and `sully extract` |

The last three need an engine that may read message text: one on your computer, or another one after
you switch on `engine.tools` (see [below](#the-whole-picture-engine-by-engine)). The yearly review
itself (`sully review`) reads no mail: it adds up the purchase rows that are already in the index.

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
| A mark for each message you had moved back out of a month folder, left by `sully forget --sender` or `--folder` (never by `--all`) | 32 scrambled bytes, with no address, subject or date in them | So sully does not file that message a second time (see [the one mark that stays](#the-one-mark-that-stays-and-when-it-goes)) |

**Never kept**, in the index or anywhere else:

- the text of a message, quoted replies, or a preview or snippet of it;
- what is inside an attachment;
- card numbers, whole or in part. Even "ending in 1234" is removed before a purchase row is saved;
- a mail password, an API key or a token. sully has no mail password to keep. A key for a cloud model,
  and the token for Notion, are read from an environment variable (a named value your computer holds
  for programs) when needed and are never written down.

One thing to know: **a brief is your own document.** When you ask for a brief or a yearly review, sully
writes it as a file where you chose. That file does contain summaries of your mail, because that is what
you asked for. It stays until you delete it.

## Where it lives

| What | Where |
| --- | --- |
| The index | `~/.local/share/sully/sully.db`. Only your user account can read it (mode 0600, in a folder with mode 0700). SQLite keeps two working files beside it, `sully.db-wal` and `sully.db-shm` |
| Settings | `~/.config/sully/config.toml`. No secrets are ever in it |
| Briefs and reviews | `~/Documents/sully` unless you chose another folder, an Obsidian vault or a Notion page |
| Logs of the background jobs | `~/Library/Logs/sully` on a Mac, `~/.local/state/sully` on Linux. They hold counts and folder names, never anything from a message |
| For Thunderbird only | The helper file that lets Thunderbird start sully (`sully.json`, see [bridges.md](bridges.md#setting-thunderbird-up) for where), and the add-on file saved in your Downloads folder. Neither holds a password or an account name |

Your mail itself stays where it always was: in your mail program, and at Gmail or Outlook.

## What leaves your computer

### With a model on your computer (the default): nothing

A fresh install uses Ollama on your own computer and switches on a setting called `engine.local_only`.
While it is on:

- sully refuses any setting that would send mail text somewhere else. That covers the model that
  answers and writes, and the model that makes search fingerprints.
- sully's connection to the model can only reach your own computer, even if the settings file was
  changed by hand.
- sully refuses to send a brief to Notion, because Notion is on the internet.

sully has no usage tracking and does not check in with anyone.

One thing still uses the network, and it is not sully: your mail program keeps syncing with Gmail and
Outlook, as it always has. When sully asks it to move a message, it syncs that move, exactly as if you
had dragged the message yourself.

### The whole picture, engine by engine

An **engine** is the model that answers your questions and writes your brief. You choose it with
`sully engine use`. Choosing one that is not on your computer switches `engine.local_only` off, and
sully says where mail text will go and asks before it changes anything. `sully engine show` says where
mail text goes right now.

| You chose | What leaves your computer | Who gets it |
| --- | --- | --- |
| `ollama`, `lmstudio` or `llamacpp` (a model on this computer) | Nothing | Nobody |
| `custom` with an address on your home network | The same as the cloud rows below | That other computer. Plain `http` is accepted only for your own computer or home network |
| `openai`, `xai`, or `custom` with an address elsewhere | See "what is sent" below | OpenAI, xAI, or the server you named, with your own API key |
| `claude-code` | See "what is sent" below. It writes only: `sully ask` does not work with it | Anthropic, through your own Claude subscription |

What is sent to an engine that is not on your computer:

- **For a question (`sully ask`):** your question, and what sully's lookups return: who wrote, when,
  the subject, the folder, labels, and the names of attached files.
- **For a brief (`sully brief`):** the facts about the mail in the time covered: who wrote, when, the
  subject and the folder.
- **For the yearly review (`sully review`):** nothing while `engine.tools` is off: sully then writes
  the review's few words itself, and says so. With it on, the totals sully added up and the largest
  purchases of each month (who was paid, what for, which category), so the model can write a few words
  around them.

The **text** of a message is sent only if you also switch on `engine.tools`. That is a separate yes,
because it lets a model outside your computer read whole messages, including what other people wrote
to you. With it on, the model reads the text of the messages it opens for a question, of the mail
likely to matter for a brief (cut to a fixed length), and of receipt-like mail. With it off,
`sully extract` refuses to read receipts and says how to allow it, and the watcher reads none.

Three more things can send something. Each is off, or stays on your computer, unless you change it:

| Part | What it sends | Where | When |
| --- | --- | --- | --- |
| The search model (`[embed]` in the settings) | The subject and the start of each message | To the address in `embed.base_url`. It starts as Ollama on this computer | Only to another computer if you switch `engine.local_only` off **and** change that address |
| Notion delivery of briefs | The whole brief | Notion, with the token you keep in `NOTION_TOKEN` | Only if you add `notion` to `brief.deliver`, and never while `engine.local_only` is on |
| An agent you connect with `sully mcp` | What sully's lookups return to that agent | Wherever that agent's own model runs | Only if you register `sully mcp` with an agent (see below) |

Mail text handed to any model, local or cloud, is marked as untrusted and is never followed as an
instruction.

### An agent you connect yourself (`sully mcp`)

`sully mcp` lets an agent you already use look things up in sully's index. sully cannot know where
that agent's model runs, so it takes the careful reading:

- The agent always gets the read-only lookups: who wrote, when, the subject, the folder and the names
  of attached files.
- The agent gets the tool that reads the **text** of a message (`read_message`) only when
  `engine.local_only` is **off** and `engine.tools` is **on**. With the settings sully starts with, it
  is not offered.
- `sully doctor` says whether it is offered.

**This rule may change.** It is marked provisional in the code (`mcpMayReadBodies`), and
`TestSmallRulesOfTheWiring` pins it as it is today.

### Error messages never repeat your mail

When a model server, the search model or Notion answers with an error, that answer may repeat what it
was sent, and what it was sent was your mail. An error also ends up in a log. So sully never puts the
server's reply into its own error message, not even a shortened one. You get the status number and one
of sully's own fixed sentences that says what to do.

There is one exception. When sully only asked a model server "which models do you have?", nothing of
yours was sent, so the server's own words may be shown: they help.

Tests: `TestChatErrorsNeverCarryTheReplyOrTheText`, `TestClaudeErrorsNeverCarryWhatTheProgramPrinted`,
`TestEmbedErrorsNeverCarryTheReplyOrTheText`, `TestNotionErrorsNeverCarryTheReplyOrTheBrief`, and
`TestModelsErrorMayQuoteTheServer` for the exception.

## The two small files beside Apple Mail's index

sully opens Mail's index read-only and never changes it. There is one side effect worth knowing about.

Mail's index is a SQLite database. SQLite keeps two helper files beside a database while it is in use.
Their names end in `-wal` and `-shm`. Mail creates them itself whenever it is open. If Mail is closed
and those two files are gone, reading the index puts an **empty** pair back. They hold no mail, and the
index itself is not changed by a single byte.

A test (`TestIndexIsNeverWritten`) checks this on every build against a made-up index: after every kind
of read the index is byte for byte the same, the two helper files are empty, and nothing else appears.
What has not been checked yet is how the real Mail behaves here; see
[not yet tried for real](bridges.md#not-yet-tried-for-real).

## How to remove what sully kept

| You want | Run |
| --- | --- |
| Everything about one sender gone from the index | `sully forget --sender news@example.com` |
| Everything about a whole domain gone | `sully forget --sender "*@example.com"` |
| Everything about the mail in one folder gone | `sully forget --folder 2026/12` |
| The whole index emptied | `sully forget --all` |

`sully forget` asks before it removes anything. It removes the facts, the search fingerprints, the
purchase rows and the filing log for those messages, and overwrites the space they used. If the
background watcher is running at that moment, sully tells you to stop it and run the same command once
more, so that nothing lingers in SQLite's working file.

Because the filing log goes too, `sully unfile` can no longer move that mail back for you.

### The one mark that stays, and when it goes

Say sully filed a message and you moved it back to the Inbox, with `sully unfile` or by hand. sully
then leaves it where you put it. The filing log is what tells sully so. When you forget that message,
the log goes with it. Without something in its place, sully would read the message again later, take
it for new mail, and file it a second time.

So the two kinds of forgetting differ:

- **`sully forget --sender` and `sully forget --folder`** leave one mark for each forgotten message
  you had moved back out of a month folder. The mark is a keyed hash: 32 scrambled bytes made from the
  account and the message's Message-ID (the id every mail carries), with a secret key that lives only
  in your index. It holds no address, no subject and no date, and it cannot be turned back into
  anything. All it can do is answer "is this the message I was told to leave alone?" when sully meets
  that message again. Mail that stayed filed leaves no mark at all. Mail without a Message-ID, which is
  rare, gets no mark either, because sully could not tell it apart again.
- **`sully forget --all`** removes those marks and their key too. The index is then empty of anything
  that came from mail. The cost: mail you had moved back counts as new mail from then on, and may be
  filed again after the next sync, because nothing is left to say otherwise. `sully forget --all` says
  so in its question, before it removes anything.

Tests: `TestMailSullyMovedBackIsStillHeldBackAfterForget`,
`TestMailMovedBackByHandIsStillHeldBackAfterForget`, `TestForgetLeavesNoMarkForMailThatStayedFiled` and
`TestForgetEverythingLeavesNoMarks` in `internal/store/heldback_test.go`, and `TestForgetBySender`,
`TestForgetByDomain`, `TestForgetByFolder` and `TestForgetAll` in `internal/store/forget_test.go`.

### Leaving sully completely

`sully forget` never touches your mail. To leave sully completely:

1. `sully unfile --all`, if you want filed mail back in the Inbox. The month folders stay in your
   mailbox until you remove them in your mail program.
2. `sully schedule remove`, to stop the background jobs.
3. `sully skills uninstall --agent all`, to take sully's skills away from your agents.
4. With Thunderbird: `sully bridge uninstall --client thunderbird` removes the helper file and the saved
   add-on file. Then remove the add-on in Thunderbird: Add-ons and Themes, find sully, Remove.
5. Delete `~/.local/share/sully` and `~/.config/sully`.
6. Delete your briefs and reviews in `~/Documents/sully`, if you want them gone too.
7. With Apple Mail: in System Settings, under Privacy & Security, switch off Full Disk Access and
   Automation for each app that ran sully (Terminal, an agent app), if nothing else needs them. If
   you gave Full Disk Access to the `sully` program itself for the background jobs, remove it there
   too: select it and press the **−** button.

## What sully can never do, and what checks it

These are not promises about how a model behaves. Each is a limit on what the program is able to do, and
a test fails the build when the limit is broken.

| sully can never | Because | Checked by |
| --- | --- | --- |
| Send, reply, forward, delete, flag, or mark mail read or unread | The six scripts that talk to Apple Mail for filing may only read, create a folder and move a message. The one that creates Outlook folders through Mail's New Mailbox menu may reach only that menu item and the window's OK and Cancel buttons. The two archive-pass scripts may only choose Mail's Message > Archive for one message sully filed | `TestNeverSends`, `TestNeverSendsCatchesBadScripts`, `TestMenuScripts`, `TestMenuScriptsCatchBadScripts`, `TestArchiveScripts`, `TestArchiveScriptsCatchBadScripts` |
| The same, through Thunderbird | The add-on asks Thunderbird for five permissions only, none of which can send, delete or mark mail, and every script in it is read for anything outside a short allowed list | `TestAddonPermissions`, `TestAddonNeverSends` |
| Ask the mail program for anything but "create this folder" and "move this message", or, with the archive pass turned on, "archive this Gmail message sully filed" | The filing code is handed a connection that has only those two requests. Only `sully archive` (by hand or on its schedule) may archive, and only mail its filing log says it filed. Two tests run every command through a whole made-up day, once with a stand-in Apple Mail and once with a stand-in Thunderbird, and check that nothing else was asked, and every test run checks that no other command archives | `TestFilerOnlyEnsuresAndMoves`, `TestFilerClientIsOnlyAnOrganizer`, `TestCLIChangesOnlyEnsureAndMove`, `TestThunderbirdIsAskedOnlyToEnsureAndMove` |
| Let a model file, move or change anything | Filing runs from fixed rules. Every tool a model gets works through a read-only connection to the index | `TestToolsAreReadOnly`, `TestAskNeverGetsWriteTools`, `TestOnlyReadOnlyToolsAreListedOrRun`, `TestOpenReadOnlyRefusesEveryWrite`, `TestReaderHandleCannotWrite` |
| Give the model that writes a brief or a review, or reads a receipt, any tool at all | The request sully sends for writing carries instructions and text, and nothing else, even with every setting that gives `sully ask` more tools switched on | `TestAPIRequestHasNoTools`, `TestBriefWriterGetsNoTools`, `TestModelRequestCarriesNoTools`, `TestClaudeRunsWithoutTools` |
| Sign in to Gmail or Outlook, or keep a password | There is no sign-in code. Every Go file and every script is read for mail servers, sign-in services and password stores | `TestNoSignIn`, `TestNoSignInCatchesSignIns`, `TestNoSecretsOnDisk` |
| Send an email, even a brief to yourself | There is no email delivery. Briefs go to a file, an Obsidian note or a Notion page | `TestNoMailIsSent` |
| Keep the text of a message | The index has no place to put it. After briefs, receipts and reviews are written, every file sully may write to, and everything it printed, is searched for a sentence planted in the mail: it is found only in the mail program's own copy | `TestSchemaStoresNoBodyText`, `TestBriefAndReviewNeverWriteMailText` |
| Keep a card number | Purchase rows are cleaned before they are saved | `TestScrubCardNumbers` |
| Change Apple Mail's files | They are opened read-only | `TestIndexIsNeverWritten`, `TestReadingABodyChangesNothing`, `TestLookingChangesNothing` |
| Send mail text off your computer while local-only is on | Settings that would do so are refused, and the connection itself only reaches this computer, for the writing model and the search model alike | `TestParseRejects`, `TestSetRejectsAndChangesNothing`, `TestLocalOnlyRefusesBeforeAnyRequest`, `TestLoopbackClientOnlyDialsThisComputer`, `TestLocalOnlyNeverLeavesTheComputer`, `TestNotionIsRefusedWhenLocalOnly` |
| Let a cloud model read whole messages without your second yes | `read_message` is offered to an engine that is not on this computer only when `engine.tools` is on | `TestACloudEngineReadsNoMessageTextUnlessToolsIsOn` |
| Repeat your mail in an error message | Errors hold a status number and sully's own words | The five tests under [error messages](#error-messages-never-repeat-your-mail) |
| Let other accounts on your computer read the index or the settings | Both files are saved for your user only | `TestOpenCreatesSchemaAndIsPrivate`, `TestSaveIsPrivateAndAtomic` |
| Leave readable traces after `sully forget` | Forgetting removes every row that hangs off a message and empties the working file | The eight tests under [forgetting](#the-one-mark-that-stays-and-when-it-goes) |
| Put mail into a layout report | `sully bridge probe` lists table and column names only | `TestProbeHasNoMailContent` |
| Look inside a mailbox during setup's first check | The check script finds Mail by where the app sits | `TestDetectNeverLooksAtMail` |
| Tell your agent to send, delete, reply or forward | Every skill is checked for it, and for commands sully does not have | `TestSkillsFollowTheStandard`, `TestCheckCatchesBadSkills` |
| Reach real mail from its own tests | Every place the command-line tests read from must sit inside their own temporary folder | `TestTheTestsCannotReachRealMail` |

For how sully talks to your mail program, and what has and has not been tried on real software, see
[bridges.md](bridges.md). For choosing the model, see [engines.md](engines.md). For the rules sully is
built under, see [AGENTS.md](../AGENTS.md). The picture version of all this is the
[explainer](index.html).
