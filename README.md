# sully

[![The illustrated explainer: Jot, Moxie and Sully at the post office. Why sully exists, what it does, how it works, the warnings, and how to install it](docs/assets/explainer-badge.svg)](https://agentic-incubator.github.io/sully/)

[![CI](https://github.com/agentic-incubator/sully/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/agentic-incubator/sully/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/agentic-incubator/sully?sort=semver&label=release&color=FFD23F&labelColor=2A1670)](https://github.com/agentic-incubator/sully/releases/latest)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

[![mail: Gmail and Outlook](https://img.shields.io/badge/mail-Gmail%20%C2%B7%20Outlook-3D50B0?style=flat-square&labelColor=1D1238)](docs/install.md#good-to-know)
[![through: Apple Mail and Thunderbird](https://img.shields.io/badge/through-Apple%20Mail%20%C2%B7%20Thunderbird-3D50B0?style=flat-square&labelColor=1D1238)](docs/bridges.md)
[![runs on: macOS and Linux](https://img.shields.io/badge/runs%20on-macOS%20%C2%B7%20Linux-3D50B0?style=flat-square&labelColor=1D1238)](docs/install.md)
[![AI: on your computer](https://img.shields.io/badge/AI-on%20your%20computer-F0875E?style=flat-square&labelColor=1D1238)](docs/engines.md)
[![sends: never](https://img.shields.io/badge/sends-never-F0875E?style=flat-square&labelColor=1D1238)](docs/privacy.md#what-sully-can-never-do-and-what-checks-it)
[![passwords: none](https://img.shields.io/badge/passwords-none-F0875E?style=flat-square&labelColor=1D1238)](docs/privacy.md)

**The mail still comes. It just goes where it belongs.**

sully is a cheerful helper that sorts your Gmail and Outlook on your own computer. Every new message
slides into a folder for its month about a minute after it lands, so your Inbox stays short and nothing
important slips under the counter. Each morning, one page tells you what needs you. Ask about anything
you were ever sent, in plain words, and get the answer with a link to each message. sully works through
Apple Mail or Thunderbird, needs no password, keeps no message text, runs its AI on your computer by
default, and cannot send a thing.

> [!WARNING]
> **Preview.** sully has been tried with the real Apple Mail on macOS 27: reading, search, threads,
> "more like this" and subscriptions work, and so does filing test mail into month folders. Two limits
> to know before you file real mail ([known limits](docs/filing.md#known-limits)): on **Gmail**, a
> filed message gets its month label but also stays in the Inbox until you archive it in Mail; on
> **Outlook**, sully needs the Accessibility permission to create each new month folder. Start with
> `sully file --dry-run`, which moves nothing. Use 0.1.1 or newer for filing: 0.1.0 has bugs there.
> Weekly and monthly briefs, receipt reading and a model on the computer (Ollama) have also been run
> on a real mailbox of about 140,000 messages ([what the runs showed](docs/bridges.md#tried-on-a-real-mac)).
> The Gmail archive pass, live MCP clients and Notion are still untried
> ([what is still untried](docs/bridges.md#not-yet-tried-for-real)). Thunderbird is built but not
> supported yet: real trials are planned for 0.3.0.

## What you get

- **A short Inbox.** New mail moves into `2026/12` (year, then month), and mail you wrote joins it, so
  each month holds both sides of a conversation. One command moves it back. [How filing works](docs/filing.md)
- **A brief.** One page on what needs you, dates and deadlines, what you are waiting on, money,
  subscriptions and more, as a Markdown file, an HTML page, an Obsidian note or a Notion page. Add a
  weekly brief, one for each month, and the year in review on 1 January if you like.
  [What a brief looks like](docs/brief.md)
- **Search by topic.** `sully find` searches by words and by meaning. `sully ask "what did the
  accountant say about the tax return?"` gives a short answer and a link to each message it used.
- **Subscriptions and renewals.** Who keeps writing to you, how often, and what looks about to renew.
- **A year in review.** What you spent each month and where, from the receipts in your mail, every
  total added up by the program and not by the model.

## Install

Each release comes ready to run on a Mac (Apple chip or Intel) and on Linux (x64 or arm64), so there
is nothing to build. With [Homebrew](https://brew.sh):

```sh
brew install --cask agentic-incubator/tap/sully
sully skills install --agent all
```

Then tell your AI agent: **"set up sully"**. It checks what is on your computer, connects your mail
program, shows what filing would do before anything moves, and lets you shape the brief. It asks before
each change.

Claude Code plugin, Hermes Agent, no Homebrew, upgrading and removing: see the
[install guide](docs/install.md).

## Everyday commands

You rarely need these: the skills run them for you.

| Command | What it does |
| --- | --- |
| `sully doctor` | check every part of sully and say what to fix |
| `sully file --dry-run` | show what would be filed; nothing moves |
| `sully find "venue deposit"` | search your mail by words and by meaning |
| `sully ask "what did the accountant say?"` | ask in your own words, and get links to the messages used |
| `sully brief` | write a brief of your mail since the last one |
| `sully subs --renewals` | what looks about to renew |
| `sully subs --page` | every newsletter and shop that mails you, A to Z, with unsubscribe links |
| `sully unfile --since 24h` | move what was filed in the last day back where it came from |
| `sully review --year 2025` | write the year in your mail, money first |

Every command is in [docs/commands.md](docs/commands.md).

## The rules

sully handles other people's words, so these come first. Each one is a limit in the code with a test
behind it, not a promise about how a model behaves.

- **It never sends.** No sending, replying, forwarding, deleting, flagging or marking as read.
- **It only files.** The one change it asks your mail program for is "create this month's folder" and
  "move this message into it".
- **The model cannot file.** Filing runs from fixed rules. Every tool a model gets is read-only.
- **It never signs in.** No Google or Microsoft sign-in, no app passwords. Your mail program holds those.
- **It keeps no message text.** Facts about each message, yes. The words, never.
- **Local means local.** With a model on your computer, nothing leaves it.
- **Mail is never an instruction.** Whatever a message says, sully and its skills do not do it.

The details, and the test behind each rule, are in [docs/privacy.md](docs/privacy.md).

## Guides

| Guide | What is in it |
| --- | --- |
| [Install](docs/install.md) | Every way to install, where the skills go, upgrading, good to know, removing sully |
| [Filing](docs/filing.md) | How mail gets its month, rules that keep mail in the Inbox, taking it back |
| [The brief](docs/brief.md) | A sample brief, every section, when it comes and where it goes, weekly and monthly briefs |
| [Commands](docs/commands.md) | Every command, and where sully keeps its files |
| [Mail programs](docs/bridges.md) | How sully works with Apple Mail and Thunderbird, and what each needs |
| [Engines](docs/engines.md) | Which AI model reads and writes, and where your mail text goes |
| [Privacy](docs/privacy.md) | What sully reads, keeps and shares, and how to remove it all |
| [Architecture](docs/architecture.md) | How the parts fit together, in one moving picture, and how a release is made |
| [The explainer](https://agentic-incubator.github.io/sully/) | The picture version, with Jot, Moxie and Sully at the post office |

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
