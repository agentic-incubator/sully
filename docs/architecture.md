# Architecture: how sully fits together

sully is one small program that sits beside the mail program you already use. It never talks to Gmail
or Outlook itself. It reads the copy of your mail that Apple Mail or Thunderbird keeps on your
computer, writes down a few facts about each message, files new mail into month folders, and answers
your questions. This page shows how those parts fit together.

<p align="center">
  <img src="assets/how-it-works.svg" width="880" alt="How sully works, in three rows. All day, in the background: Gmail and Outlook stay signed in to your mail program, Apple Mail or Thunderbird, which keeps a copy on your computer; sully watches that copy, read-only. Recorded at once, filed a minute later: sully writes only facts into its index straight away (who, when, subject and a search fingerprint, never the words); about a minute later it files the message into its month folder by fixed rules, never by the AI, by asking the mail program to create a folder and move the message, and logs every move so sully unfile can put it back. When you ask, and every morning: you ask with sully ask, or your own agent asks through sully mcp; an AI model answers through read-only tools, and each morning one writes the brief with no tools at all; sully's own model runs on your computer by default; answers come with links, and the brief arrives as Markdown, HTML, an Obsidian note or a Notion page. Underneath: sully never sends, needs no password and keeps no message text.">
</p>

## The big idea: three jobs, three rows

The picture has three rows because sully does three different jobs, at three different times.

| Row | When | What happens | Who decides |
| --- | --- | --- | --- |
| **Watch** | All day | sully notices new mail in the mail program's copy and writes down facts about it | A timer |
| **File** | About a minute later | sully moves the mail into the folder for its month, such as `2026/12` | Fixed rules you can read and change |
| **Answer** | When you ask, and every morning | An AI model reads what it needs and answers, or writes your brief | You, by asking |

The rows are kept apart on purpose. The AI sits only in the last row, and nothing in that row can
move, change or send mail. Filing happens in the middle row, from rules, and no model ever reaches it.

## Following one letter

Here is what happens to one new message, step by step.

1. **It arrives.** Gmail or Outlook receives it, and your mail program downloads it as usual. sully
   plays no part in this. It never signs in.
2. **sully notices.** The watcher (`sully watch`, running in the background) looks at the mail
   program's copy every 15 seconds while mail is arriving. When no new mail has come for an hour, when
   the computer runs on battery, or when a check takes a long time, it looks every 5 minutes instead.
   Thunderbird can also tap sully on the shoulder the moment mail arrives.
3. **sully writes down facts.** Who sent it and to whom, when, the subject and which folder it sits in
   go into sully's index, a small database in your home folder. The words of the message do not. They
   stay in the mail program's copy, and sully reads them into memory only when it needs them.
4. **sully files it.** Once the message has waited in the Inbox for the delay (one minute unless you
   change `file.delay`), the filer checks your rules. If no rule says to keep it, sully asks the mail
   program to make sure the month folder exists and to move the message into it. Sent mail goes beside
   the mail it answers. The mail program then makes the same change on Gmail or Outlook.
5. **sully writes it in the log.** Every move is recorded, so `sully unfile` can put any of it back.
6. **sully makes a search fingerprint.** Last of all, a search model turns the subject and the start
   of the text (up to 6,000 characters) into a list of numbers (an *embedding*), so you can later
   search by meaning and not only by exact words. Only the numbers are kept; the text is dropped.

If the search model is not running, only step 6 waits. sully tries it again after 5 minutes, then 10,
20 and 40, then once an hour. Watching and filing carry on at their usual pace the whole time.

More on filing, rules and undoing: [filing.md](filing.md).

## The two doors to a mail program

Everything sully does with a mail program goes through one of two doors.

| | The reading door | The changing door |
| --- | --- | --- |
| **What it can do** | List accounts, folders and messages, and read one message into memory | Two things only: "make sure this folder exists" and "move these messages into it" |
| **Apple Mail** | Reads Mail's own index and message files, opened read-only | Asks Mail through its own scripting (`osascript`) |
| **Thunderbird** | A small companion add-on that sully talks to through Thunderbird's native messaging | The same add-on |

The filing code is handed the changing door and nothing else, so it has no way to send, delete, flag or
mark mail. Tests check every script and the add-on's permissions on every build. For the two
permissions a Mac asks for, and how to set up Thunderbird, see [bridges.md](bridges.md).

## Where the AI fits

The AI reads and writes text. It never touches your mail program. Looking things up yourself needs no
AI at all: `sully find` and `sully subs` read the index directly.

- **Answering with `sully ask`.** The model gets a short list of tools, such as "search mail" and
  "read one message", and every one of them works through a read-only connection to the index. One
  question may use 12 tool calls (`tools.max_calls`). Mail text comes back fenced in as data, and any
  link in the answer that did not come from your mail is removed.
- **Your own agent, through `sully mcp`.** It gets the same read-only tools, with mail text fenced the
  same way. Its model runs wherever your agent runs, so `engine.local_only` does not cover it, and it
  can't read whole messages unless you turn that on. See
  [other agents](engines.md#other-agents-sully-mcp).
- **Writing the brief and the yearly review.** The model that writes gets no tools at all, only the
  instructions and the text. A guard then checks the result: it removes links and money amounts that
  sully did not supply, and lists any mail that looked like it was giving the model orders under
  "Heads-up". Totals are added up by sully, never by the model.
- **Where it runs.** On your computer by default (Ollama, LM Studio or llama.cpp). With
  `engine.local_only` on, sully refuses any setting that would send text elsewhere.

Choosing a model: [engines.md](engines.md). What the brief holds and where it goes:
[brief.md](brief.md).

## The parts

sully is written in Go and ships as one file. The code is split into parts that each do one job.

| Part | What it does |
| --- | --- |
| `cmd/sully` | The commands you type. One file, `wiring.go`, connects the index, the mail program, the model and the tools |
| `internal/bridge` | The two doors to a mail program, with `applemail` and `thunderbird` behind them and a made-up mail program for tests |
| `internal/syncer` | Copies the facts about new mail into the index |
| `internal/store` | The index itself (SQLite), including the read-only connection the AI's tools use |
| `internal/watch` | The background loop: notice, record, file, then fingerprint, with the timings above |
| `internal/filer` | The rules, the month folders, the delay, the log and undo |
| `internal/embed` | Search fingerprints and search by meaning |
| `internal/query` | Every way to look things up (search, threads, subscriptions, senders, open loops), shared by the commands, `sully mcp` and the AI |
| `internal/engine`, `internal/agent`, `internal/mcp` | Talking to a model, the question-and-tools loop behind `sully ask`, and the server for other agents |
| `internal/brief`, `internal/guard`, `internal/render`, `internal/deliver` | Writing, checking, laying out and delivering the brief |
| `internal/review` | Receipts and the yearly review |
| `internal/schedule`, `internal/skills` | The background jobs, and the skills for your agent |

The full list, with the rules every part follows, is in [AGENTS.md](../AGENTS.md).

## What keeps it honest

The limits on this page are not promises about how a model behaves. They are limits on what the
program can do, and a test fails the build if one is broken. A few of them:

- `TestNeverSends` and `TestAddonPermissions`: the scripts and the add-on can only read, create a
  folder and move a message.
- `TestToolsAreReadOnly`: every tool the AI gets is read-only.
- `TestAPIRequestHasNoTools`: the model that writes a brief gets no tools.
- `TestNoSignIn`: there is no sign-in code and no password.

The whole list, more than forty tests, is in the privacy guide under
[what sully can never do](privacy.md#what-sully-can-never-do-and-what-checks-it).

## How a release is made

You never build sully yourself. Every release is ready to run.

1. Changes land on `main` with messages like `feat:` or `fix:`. A tool called release-please keeps a
   pull request open that adds them up into the next version.
2. Merging that pull request tags the release. GoReleaser then builds sully for macOS and Linux, on
   both kinds of chip, packs the Thunderbird add-on, and writes a checksum for every file.
3. GitHub records where each file was built (an *attestation*), and the Homebrew cask in
   `agentic-incubator/homebrew-tap` is updated.
4. Four fresh computers (Linux and macOS, Intel and ARM) then download the release without signing
   in, check the checksum and the attestation, and run `sully version`. Once the cask is updated, they
   install it with Homebrew too.

How to install it: [install.md](install.md).
