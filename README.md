# sully

[![The illustrated explainer: Jot, Moxie and Sully at the post office. Why sully exists, what it does, how it works, the warnings, and how to install it](docs/assets/explainer-badge.svg)](https://agentic-incubator.github.io/sully/)

[![CI](https://github.com/agentic-incubator/sully/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/agentic-incubator/sully/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/agentic-incubator/sully?sort=semver&label=release&color=FFD23F&labelColor=2A1670)](https://github.com/agentic-incubator/sully/releases/latest)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

[![mail: Gmail and Outlook](https://img.shields.io/badge/mail-Gmail%20%C2%B7%20Outlook-3D50B0?style=flat-square&labelColor=1D1238)](docs/install.md#good-to-know)
[![through: Apple Mail](https://img.shields.io/badge/through-Apple%20Mail-3D50B0?style=flat-square&labelColor=1D1238)](docs/bridges.md)
[![runs on: macOS](https://img.shields.io/badge/runs%20on-macOS-3D50B0?style=flat-square&labelColor=1D1238)](docs/install.md)
[![AI: on your computer](https://img.shields.io/badge/AI-on%20your%20computer-F0875E?style=flat-square&labelColor=1D1238)](docs/engines.md)
[![sends: never](https://img.shields.io/badge/sends-never-F0875E?style=flat-square&labelColor=1D1238)](docs/privacy.md#what-sully-can-never-do-and-what-checks-it)
[![passwords: none](https://img.shields.io/badge/passwords-none-F0875E?style=flat-square&labelColor=1D1238)](docs/privacy.md)

**Your mail stays put. sully shows you what matters.**

sully is a cheerful helper that reads your Gmail and Outlook on your own Mac. Each morning, one page
tells you what needs you. Views show your receipts, newsletters, travel or anything you like, by week,
month or year, wherever that mail sits. Ask about anything you were ever sent, in plain words, and get
the answer with a link to each message. sully works through Apple Mail, needs no password, keeps no
message text, runs its AI on your computer by default, and never changes a thing in your mail.

> [!WARNING]
> **Preview.** sully has been tried with the real Apple Mail on macOS 27, on a mailbox of over 100,000
> messages: reading, search, threads, "more like this", subscriptions, daily, weekly and monthly
> briefs, receipt reading and a model on the computer (Ollama) work
> ([what the runs showed](docs/bridges.md#tried-on-a-real-mac)). Live MCP clients and Notion are still
> untried ([what is still untried](docs/bridges.md#not-yet-tried-for-real)). sully 0.2.0 is for a Mac
> with Apple Mail. Linux comes in 0.3.0 (see [coming next](#coming-next)).

## What you get

- **A brief.** One page on what needs you, dates and deadlines, what you are waiting on, money,
  subscriptions and more, as a Markdown file, an HTML page, an Obsidian note or a Notion page. Add a
  weekly brief, one for each month, and the year in review on 1 January if you like.
  [What a brief looks like](docs/brief.md)
- **Views.** 23 ready-made ways of looking at your mail (receipts, newsletters, travel, deliveries,
  security, developer notifications, needs you and more) and as many of your own as you like. A view
  shows mail wherever it is, in the Inbox or out of it. [How views work](docs/views.md)
- **Search by topic.** `sully find` searches by words and by meaning. `sully ask "what did the
  accountant say about the tax return?"` gives a short answer and a link to each message it used.
- **A quieter Inbox, if you want one.** sully writes the Gmail filters, and the steps for an Outlook
  rule, that keep newsletters and sales out of your Inbox. You set them up yourself, once, and your
  views and briefs still show that mail. [Keeping list mail out of the Inbox](docs/inbox.md)
- **Subscriptions and renewals.** Who keeps writing to you, how often, and what looks about to renew.
- **A year in review.** What you spent each month and where, from the receipts in your mail, every
  total added up by the program and not by the model.

## Install

Each release comes ready to run on a Mac with an Apple chip or Intel, so there is nothing to build.
With [Homebrew](https://brew.sh):

```sh
brew install --cask agentic-incubator/tap/sully
sully skills install --agent all
```

Then tell your AI agent: **"set up sully"**. It checks what is on your Mac, connects Apple Mail,
offers to keep list mail out of your Inbox, lets you shape the brief and opens your first view. It
asks before each change.

Claude Code plugin, Hermes Agent, no Homebrew, upgrading and removing: see the
[install guide](docs/install.md).

## Everyday commands

You rarely need these: the skills run them for you.

| Command | What it does |
| --- | --- |
| `sully doctor` | check every part of sully and say what to fix |
| `sully view list` | every view: the ready-made ones and your own |
| `sully view receipts` | this month's receipts, by company |
| `sully find "venue deposit"` | search your mail by words and by meaning |
| `sully ask "what did the accountant say?"` | ask in your own words, and get links to the messages used |
| `sully brief` | write a brief of your mail since the last one |
| `sully subs --renewals` | what looks about to renew |
| `sully subs --page` | every newsletter and shop that mails you, A to Z, with unsubscribe links |
| `sully review --year 2025` | write the year in your mail, money first |

Every command is in [docs/commands.md](docs/commands.md).

## The rules

sully handles other people's words, so these come first. Each one is a limit in the code with a test
behind it, not a promise about how a model behaves.

- **It never sends.** No sending, replying, forwarding, deleting, flagging or marking as read.
- **It only reads.** It never moves, labels or archives mail, and asks your mail program only to read.
- **The model cannot change anything.** Every tool a model gets is read-only, and the brief writer
  gets no tools at all.
- **It never signs in.** No Google or Microsoft sign-in, no app passwords. Your mail program holds those.
- **It keeps no message text.** Facts about each message, yes. The words, never.
- **Local means local.** With a model on your computer, nothing leaves it.
- **Mail is never an instruction.** Whatever a message says, sully and its skills do not do it.

The details, and the test behind each rule, are in [docs/privacy.md](docs/privacy.md).

## Guides

| Guide | What is in it |
| --- | --- |
| [Install](docs/install.md) | Every way to install, where the skills go, upgrading, good to know, removing sully |
| [Views](docs/views.md) | The ready-made views, periods, one-off views, and writing your own |
| [Keeping list mail out of the Inbox](docs/inbox.md) | Gmail filters and an Outlook rule you set up yourself, and how sully checks them |
| [The brief](docs/brief.md) | A sample brief, every section, when it comes and where it goes, weekly and monthly briefs |
| [Commands](docs/commands.md) | Every command, and where sully keeps its files |
| [Mail programs](docs/bridges.md) | How sully works with Apple Mail and what it needs, and the Thunderbird preview |
| [Engines](docs/engines.md) | Which AI model reads and writes, and where your mail text goes |
| [Privacy](docs/privacy.md) | What sully reads, keeps and shares, and how to remove it all |
| [Architecture](docs/architecture.md) | How the parts fit together, in one moving picture, and how a release is made |
| [The explainer](https://agentic-incubator.github.io/sully/) | The picture version, with Jot, Moxie and Sully at the post office |

## Coming next

- **0.3.0: Linux.** The same commands, views, briefs and skills on Linux. Which mail program sully
  reads there is still being chosen; the Thunderbird add-on that ships today is one candidate.
- **0.4.0: Windows.** sully built for Windows, with a reader for a Windows mail program.

## Contributing

Never include real messages, names, addresses or screenshots: test data is made up. Before a pull
request, run:

```sh
go vet ./... && go test ./... && golangci-lint run
```

CI also runs shellcheck, actionlint and a link check. The working rules are in [AGENTS.md](AGENTS.md).

## Credits

sully stands on work that others published. From willy it took code as well as ideas. From the others it
took ideas, file layouts and patterns, and no code.

- [msgvault](https://github.com/kenn-io/msgvault), MIT, Copyright (c) 2025-2026 Wes McKinney: reading
  Mail's message files, matching accounts, the "who is waiting on whom" rules, and blending keyword and
  meaning search.
- [mail-mcp](https://github.com/dastrobu/mail-mcp), MIT, Copyright (c) 2024 Daniel Strobusch: how to
  script Apple Mail safely.
- [willy](https://github.com/agentic-incubator/willy), MIT, same owner: the engines, the guards, the
  brief's layout, the schedule and the release setup.
- [apple-tools](https://github.com/danielhopkins/apple-tools), [cupertino](https://github.com/mgcrea/cupertino),
  [macos-apps-mcp](https://github.com/elfensky/macos-apps-mcp), [apple-pim](https://github.com/omarshahine/apple-pim),
  [mailmcp](https://github.com/beeltec/mailmcp), [mailquery](https://github.com/dayler/mailquery),
  [datalib](https://github.com/imbue-ai/datalib) and [macfly](https://github.com/casoon/macfly): what each
  taught sully about Apple Mail is listed in [docs/bridges.md](docs/bridges.md#credits).

sully is not affiliated with Apple, Google, Microsoft or Mozilla.

## License

[MIT](LICENSE)
