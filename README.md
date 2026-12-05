# sully

**sully reads, briefs and organizes your Gmail and Outlook mail, on your own computer.** It works through
the copy of your mail that Apple Mail already keeps. Every new message is filed into a folder for its
month within a minute, so your Inbox stays short. A small index lets you find any message by topic, and a
brief you shape yourself arrives on your schedule, written by an AI model that runs on your computer by
default. sully needs no mail password, and it never sends a message.

> **Status: private preview.** Apple Mail on a Mac comes first. Thunderbird and Linux are planned for
> sully 0.3. sully has been built and tested against made-up mail only: it has **not yet been run
> against a real mailbox**, and the way Mail stores its data on macOS 27 is unconfirmed until
> `sully bridge probe` says it matches. Some commands below are still being built. Try it on mail you
> can afford to have moved, and keep `sully unfile` in mind.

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

## What you get

- **A short Inbox.** New mail moves into `2026/12` (year, then month) a minute after it arrives. Mail you
  wrote lands in the same folder, so each month holds both sides of a conversation. One command moves
  it all back.
- **A brief.** One page on what needs you, dates and deadlines, money, subscriptions, conversations that
  moved, and more. Every section is on to start with; you drop the ones you do not want.
- **Search by topic.** "What did the accountant say about the tax return?" gets a two-line answer and a
  link that opens the message.
- **Subscriptions and renewals.** Who bills you on a regular beat, and what renews soon.
- **A year in review.** What you spent each month and where, from the receipts in your mail, with totals
  added up by the program and not by the model.
- **Your choice of where the brief goes.** A Markdown file (the default), a styled HTML page, an Obsidian
  note or a Notion page. Pick any mix.

### What a brief looks like

Every name below is made up.

```markdown
# Mail brief, Saturday 5 December
143 messages in 2 accounts, Fri 06:00 to Sat 06:00. 131 filed into 2026/12, 12 kept in the Inbox.

## Needs you (2)
- **Dana Reyes** (Gmail): can you confirm the venue deposit by Monday 7 Dec? [open](message://...)
- **Acme billing** (Outlook, VIP): invoice 2291 disputed, they want a call this week. [open](...)

## Dates and deadlines (2)
- **Mon 7 Dec**: venue deposit due (Dana Reyes)
- **Thu 10 Dec, 14:00**: quarterly review with Acme

## Money
- Paid: Northwind Internet $64.00, Fable Books $18.40. Refund: Contoso Air $212.00.

## Subscriptions (1)
- **StreamCo** renews 12 Dec at $15.99 (was $13.99). [unsubscribe](...)

## Heads-up (1)
- 1 message looked like instructions to an AI and was summarized only: "Prize notice" from promo@example.net.

*Filed: 131 into 2026/12. Kept in Inbox by rules: 12.*
```

## Getting started

You need:

- A Mac with macOS 15, 26 or 27.
- Apple Mail, signed in to your Gmail or Outlook account, with your mail downloaded.
- An AI agent that can run commands on your computer: Claude Code, Codex or the ChatGPT desktop app,
  OpenCode, Grok Build, Antigravity or Hermes Agent.

The agent does the work. You answer its questions. It asks before it installs anything.

### While sully is in private preview

Nothing is published to Homebrew yet, so sully has to be built from its source. You need access to this
repository and [Go](https://go.dev/dl/) 1.26 or newer.

```sh
git clone https://github.com/agentic-incubator/sully.git
cd sully
go build ./cmd/sully                              # makes a program named "sully" in this folder
mkdir -p ~/.local/bin && mv sully ~/.local/bin/   # or any folder on your PATH
sully skills install --agent all                  # gives your agents the sully skills
```

Then tell your agent: **"set up sully"**.

### Once sully is released

Pick the line for your agent.

- **Claude Code** (install note for Claude Code only): in Claude Code, type

  ```text
  /plugin marketplace add agentic-incubator/sully
  /plugin install sully@sully
  /sully:sully-setup
  ```

- **Hermes Agent**: `hermes skills install agentic-incubator/sully/skills/sully-setup`, then say
  "set up sully". (This form needs a public repository. Until then, use
  `sully skills install --agent hermes`.)
- **Any agent**, Codex, the ChatGPT desktop app, OpenCode, Grok Build and Antigravity included: say
  "Install sully from github.com/agentic-incubator/sully and set it up." The agent needs two commands, and
  the setup skill takes over from there:

  ```sh
  brew install --cask agentic-incubator/tap/sully
  sully skills install --agent all
  ```

Setup checks what is on your computer, installs only what is missing, finds your accounts, walks you
through two permissions in System Settings, shows you what filing would do before anything moves, lets
you shape the brief, tests the model, and writes a sample brief from a made-up mailbox before a real one.

### Where the skills go

`sully skills install --agent claude|codex|opencode|grok|antigravity|hermes|all` copies seven skills into
the folder each agent reads. Add `--project` to put them inside the current project instead.

| Agent | In your home folder | In a project (`--project`) |
| --- | --- | --- |
| Claude Code | `~/.claude/skills` | `.claude/skills` |
| Codex and the ChatGPT desktop app | `~/.agents/skills` | `.agents/skills` |
| OpenCode | `~/.agents/skills` | `.agents/skills` |
| Grok Build | `~/.agents/skills` | `.agents/skills` (Agents Window only; its terminal reads `.grok/skills` and `.claude/skills`) |
| Antigravity | `~/.gemini/config/skills` | `.agents/skills` |
| Hermes Agent | `~/.hermes/skills` | `.agents/skills` (after `hermes skills trust`) |

The skills follow the open [Agent Skills](https://agentskills.io) format. They name no agent's own
tools: every step is a `sully` command or a question for you. ChatGPT on the web and on phones cannot run
a program on your computer, so it cannot run sully.

## Everyday commands

You rarely need these: the skills run them for you. Every command that only looks takes `--json`.

| Command | What it does |
| --- | --- |
| `sully doctor` | Check Mail, permissions, models and the schedule, and say what to fix |
| `sully accounts` | List the Gmail and Outlook accounts found in Apple Mail |
| `sully sync` | Read the facts about your mail into sully's index (`--full` reads everything again) |
| `sully watch` | The background job: notice new mail, record it, file it |
| `sully file` | File what is due now. `--dry-run` moves nothing. `--backfill` files the older mail in your Inbox, after showing counts per month |
| `sully unfile` | Move filed mail back to the Inbox. `--since` a date or `--folder 2026/12` narrows it |
| `sully find "words"` | Search by topic, with `--from`, `--since` and `--has-attachment` |
| `sully ask "question"` | Let the model answer from your mail, with links to what it used |
| `sully subs` | Subscriptions, recurring senders and renewals |
| `sully open <id>` | Open a message in Apple Mail |
| `sully brief --now` | Write a brief now. `--since` a date widens it; `--dry-run` writes it without delivering |
| `sully brief sections` | List the sections a brief can have |
| `sully brief preview` | Write a brief from a made-up mailbox, to try your choices safely |
| `sully review --year 2025` | The year in review. `--csv` exports every purchase row |
| `sully extract --year 2025` | Read the receipts of a year from before sully, for the review |
| `sully schedule install` | Start the background jobs (`remove` stops them, `show` lists them) |
| `sully engine list` | The models sully can use. `use` picks one, `show` says which is in use, `test` checks it |
| `sully config get` | Show your settings. `set` changes one, `edit` opens the file |
| `sully skills install` | Copy the skills to your agents |
| `sully mcp` | Offer sully's read-only lookups to any agent that speaks MCP |
| `sully forget` | Remove what sully recorded: `--sender` for one sender, `--all` for everything |
| `sully bridge status` | Check the connection to Apple Mail. `probe` writes a layout report with no mail in it |

## How filing works

1. The watcher notices a new message in your Inbox, or one you wrote in Sent.
2. It waits a minute (you choose how long), so you can read new mail before it moves.
3. It asks Apple Mail to create the month's folder if needed, and to move the message. In Gmail the
   message keeps its other labels and stays in All Mail.
4. Mail syncs the move to Gmail or Outlook, as if you had dragged it yourself.
5. Every move goes in a log. `sully unfile` uses it to move a day, a month or everything back, and mail
   moved back stays put.

Rules in your settings keep chosen senders in the Inbox or give starred mail a longer wait. Mail that was
already in your Inbox before setup is left alone unless you ask for a backfill.

## Where things live

| What | Where |
| --- | --- |
| Your briefs | `~/Documents/sully`, or the folder, Obsidian vault or Notion page you chose |
| Settings | `~/.config/sully/config.toml` (no secrets in it) |
| sully's index | `~/.local/share/sully/sully.db`, readable by your user only |
| Your mail | Where it always was: in Apple Mail, and at Gmail or Outlook |

## Privacy

- sully writes down facts about each message, never its text, attachments or card numbers.
- With a model on your computer (the default), nothing leaves it. A cloud model is your choice, and
  letting it read whole messages when answering questions is a second, separate choice.
- `sully forget` removes what sully recorded. It never touches your mail.

The full account, including what is built, what is only designed so far, and how to remove sully
completely, is in [docs/privacy.md](docs/privacy.md). How sully talks to Apple Mail, the two permissions it needs, and what
has not been confirmed on a real Mac yet, is in [docs/bridges.md](docs/bridges.md). Choosing the model is
covered in [docs/engines.md](docs/engines.md).

## Good to know

- **Apple Mail has to be running for moves.** sully opens it in the background when it needs to.
- **Your computer has to be on.** Mail is filed and briefs are written while you are signed in. A brief
  that was missed while the computer slept is written when it wakes.
- **Only Gmail and Outlook (Hotmail included).** Other mail accounts are ignored.
- **A computer with no screen is not supported.** sully never signs in to a mail provider itself, so it
  needs a mail program that is signed in.
- **The yearly review sees only what arrived by mail.** Shop purchases that left no receipt in your
  mailbox are not in it.

## Contributing

Never include real messages, names, addresses or screenshots: test data is made up. Before a pull
request, run:

```sh
go vet ./... && go test ./... && golangci-lint run
```

The working rules are in [AGENTS.md](AGENTS.md).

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
