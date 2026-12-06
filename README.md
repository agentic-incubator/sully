# sully

**sully reads, briefs and organizes your Gmail and Outlook mail, on your own computer.** It works
through the copy of your mail that Apple Mail or Thunderbird already keeps. Every new message is filed
into a folder for its month about a minute after it arrives, so your Inbox stays short. A small index
lets you find any message by topic. A brief you shape yourself arrives on your schedule, and at the end
of a year sully can add up your receipts. The writing is done by an AI model that runs on your computer
by default. sully needs no mail password, and it never sends a message.

The picture version, with Jot, Moxie and their friend Sully at the post office, is the
[explainer](docs/index.html). It will be on GitHub Pages later.

> **Status: preview, not yet tried for real.** Everything in the design's first three phases is built
> and tested: filing through Apple Mail (0.1); search, questions, the brief, the receipts and the
> yearly review (0.2); Thunderbird and Linux (0.3). **Nothing has been tried yet against a real Apple
> Mail, a real Thunderbird, a live model, a live MCP client or Notion**: every test uses made-up mail
> and stand-ins. Try it on mail you can afford to have moved, and keep `sully unfile` in mind.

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

- **A short Inbox.** New mail moves into `2026/12` (year, then month) about a minute after it arrives.
  Mail you wrote lands in the same folder, so each month holds both sides of a conversation. One
  command moves it back.
- **Search by topic.** `sully find` searches by words and by meaning. Ask "what did the accountant
  say about the tax return?" with `sully ask`, and you get a short answer and a link to each message
  it used.
- **A brief.** One page on what needs you, dates and deadlines, what you are waiting on, money,
  subscriptions, conversations that moved, and more. Every section is on to start with; you drop the
  ones you do not want. It goes where you choose: a Markdown file (the default), a styled HTML page,
  an Obsidian note or a Notion page.
- **Subscriptions and renewals.** Who keeps writing to you, how often, and what looks about to renew.
- **A year in review.** What you spent each month and where, from the receipts in your mail, with
  every total added up by the program and not by the model. You run it when you want it.

### What a brief looks like

Every name below is made up.

```markdown
# Mail brief, Saturday 5 December
10 messages in 2 accounts, Fri 10:00 to Sat 06:00 (PST). 6 filed into 2026/12.

Dana Reyes needs the venue deposit confirmed by Mon 7 Dec.

## Needs you (2)

- **Dana Reyes** (Gmail, VIP): can you confirm the venue deposit of $450.00 by Mon 7 Dec? [open](message://...)
- **Riley Chen** (Outlook, cc): wants sign-off on the Q1 plan by Thu 10 Dec, 14:00. [open](message://...)

## Dates and deadlines (2)

- **Mon 7 Dec**: venue deposit due (Dana Reyes)
- **Thu 10 Dec, 14:00**: Q1 plan sign-off (Riley Chen)

## Waiting on (1)

- **Sam Okafor**: you asked for the kitchen quote on Mon 30 Nov. [open](message://...)

## Subscriptions (1)

- **StreamCo**: renewal expected Sat 12 Dec. [unsubscribe](https://...)

## Heads-up (1)

- **Prize desk promo@example.net**: "Prize notice" looked like instructions to an AI and was summarized only.

*Filed: 6 into 2026/12.*
```

## Getting started

You need:

- **Apple Mail** on a Mac with macOS 15, 26 or 27, **or Thunderbird** 153 or newer on a Mac or on
  Linux (not the Flatpak or Snap kind). Either one signed in to your Gmail or Outlook account.
- An AI agent that can run commands on your computer: Claude Code, Codex or the ChatGPT desktop app,
  OpenCode, Grok Build, Antigravity or Hermes Agent.

The agent does the work. You answer its questions. It asks before it installs anything.

### Install

Each release comes ready to run on a Mac (Apple chip or Intel) and on Linux (x64 or arm64), so there
is nothing to build. Pick the line for your agent.

- **Claude Code**: in Claude Code, type

  ```text
  /plugin marketplace add agentic-incubator/sully
  /plugin install sully@sully
  /sully:sully-setup
  ```

- **Hermes Agent**: `hermes skills install agentic-incubator/sully/skills/sully-setup`, then say
  "set up sully".
- **Any agent**, Codex, the ChatGPT desktop app, OpenCode, Grok Build and Antigravity included: say
  "Install sully from github.com/agentic-incubator/sully and set it up." The agent needs two
  commands, and the setup skill takes over from there:

  ```sh
  brew install --cask agentic-incubator/tap/sully
  sully skills install --agent all
  ```

Setup checks what is on your computer, installs only what is missing, finds your accounts, connects
your mail program (two permissions in System Settings for Apple Mail, a small add-on for Thunderbird),
shows you what filing would do before anything moves, lets you shape the brief, tests the model, and
writes a sample brief from a made-up mailbox before a real one.

Later, `brew upgrade sully` brings the newest release. Your settings and index stay.

### Without Homebrew

Each [release](https://github.com/agentic-incubator/sully/releases/latest) has one file for each kind
of computer: `darwin_arm64` for a Mac with an Apple chip, `darwin_amd64` for an Intel Mac,
`linux_amd64` and `linux_arm64` for Linux. In a terminal, set `f` to yours, then run the rest:

<!-- x-release-please-start-version -->
```sh
v=0.1.0
f=sully_${v}_darwin_arm64.tar.gz
cd "$(mktemp -d)"
curl -fsSLO "https://github.com/agentic-incubator/sully/releases/download/v$v/$f"
curl -fsSLO "https://github.com/agentic-incubator/sully/releases/download/v$v/checksums.txt"
grep " $f\$" checksums.txt | shasum -a 256 -c     # prints "OK"; on Linux use sha256sum -c
mkdir -p ~/.local/bin && tar xzf "$f" -C ~/.local/bin sully
sully version
```
<!-- x-release-please-end -->

`~/.local/bin` has to be on your PATH; any folder that is works too. sully is not signed by Apple yet.
A file fetched with `curl` runs as it is, but one downloaded with a browser carries a mark that makes
macOS refuse to start it. Clear that mark with `xattr -d com.apple.quarantine ~/.local/bin/sully`.
Homebrew does this for you.

### Building it yourself

Only needed to work on sully: [Go](https://go.dev/dl/) 1.26 or newer, a copy of this repository, then
`go build ./cmd/sully` in it.

### Where the skills go

`sully skills install --agent claude|codex|opencode|grok|antigravity|hermes|all` copies seven skills
into the folder each agent reads. Add `--project` to put them inside the current project instead.

| Agent | In your home folder | In a project (`--project`) |
| --- | --- | --- |
| Claude Code | `~/.claude/skills` | `.claude/skills` |
| Codex and the ChatGPT desktop app | `~/.agents/skills` | `.agents/skills` |
| OpenCode | `~/.agents/skills` | `.agents/skills` |
| Grok Build | `~/.agents/skills` | `.agents/skills` (Agents Window only; its terminal reads `.grok/skills` and `.claude/skills`) |
| Antigravity | `~/.gemini/config/skills` | `.agents/skills` |
| Hermes Agent | `~/.hermes/skills` | `.agents/skills` (after `hermes skills trust`) |

The skills follow the open [Agent Skills](https://agentskills.io) format. They name no agent's own
tools: every step is a `sully` command or a question for you. ChatGPT on the web and on phones cannot
run a program on your computer, so it cannot run sully.

## Commands

You rarely need these: the skills run them for you. This is the list `sully help` prints, without the
options. `sully help <command>` explains one, and every command that only looks takes `--json`.

| Command | What it does |
| --- | --- |
| `sully accounts` | list the mail accounts sully found, and which it uses |
| `sully accounts use <email>... \| --all` | choose which accounts sully works with |
| `sully bridge status` | check that sully can read and move mail in your mail app |
| `sully bridge probe` | write a layout report of Apple Mail's index (no mail) |
| `sully bridge install` | set a mail app up for sully (Thunderbird needs an add-on) |
| `sully bridge uninstall` | take away what `bridge install` wrote for Thunderbird |
| `sully sync` | read what is new in your mail app into sully's index |
| `sully watch` | the background service: record new mail, file what is due |
| `sully file` | file mail into Year/Month folders now |
| `sully unfile --since D \| --folder F \| --all` | move filed mail back to where it came from |
| `sully find "words"` | search your mail by words and by meaning |
| `sully find --similar ID` | mail that says much the same as one message |
| `sully find --thread ID` | the whole conversation a message belongs to |
| `sully ask "question"` | ask about your mail in your own words |
| `sully subs` | newsletters, shops and services that keep writing to you |
| `sully open <id>` | open one message in your mail app |
| `sully brief` | write a brief of your mail since the last one |
| `sully brief sections` | the sections a brief can have, and their options |
| `sully brief preview` | try your brief's settings on a made-up mailbox |
| `sully review --year Y` | write the year in your mail: money first, then the rest |
| `sully extract --year Y` | read a year's receipts, so the review can add them up |
| `sully embed` | prepare mail for search by meaning (catch up) |
| `sully engine list` | the engines sully can use to answer and to write |
| `sully engine show` | the engine in use, and where mail text goes |
| `sully engine use <engine>` | choose the engine and its model |
| `sully engine test` | check that the engine answers, uses tools and is not misled |
| `sully schedule install` | watch your mail and write your brief in the background |
| `sully schedule remove` | stop the background jobs and remove them |
| `sully schedule show` | how the background jobs are doing, and when a brief is due |
| `sully config path` | print where the settings file is |
| `sully config show` | print every setting |
| `sully config get <key>` | print one setting, for example file.delay |
| `sully config set <key> <value>` | change one setting |
| `sully config edit` | edit the settings file; it is checked before it is saved |
| `sully config rule list` | list the filing rules |
| `sully config rule add <conditions> --keep \| --delay D` | add a filing rule (see `sully help config`) |
| `sully config rule remove N` | remove filing rule number N |
| `sully skills install --agent NAME\|all` | give your agent sully's skills |
| `sully skills uninstall --agent NAME\|all` | take them away again |
| `sully skills list` | which agents have sully's skills |
| `sully mcp` | an MCP server: lets an agent ask about your mail |
| `sully forget --sender X \| --folder F \| --all` | empty sully's index of some mail (the mail itself stays) |
| `sully doctor` | check every part of sully and say what to fix |
| `sully version` | print sully's version |

## How filing works

1. The watcher notices a new message in your Inbox, or one you wrote in Sent. Thunderbird tells sully
   at once; Apple Mail's index is checked every 15 seconds, and every 5 minutes when it is quiet.
2. It waits a minute (you choose how long), so you can read new mail before it moves.
3. It asks your mail program to create the month's folder if needed, and to move the message. In
   Gmail the message keeps its other labels and stays in All Mail.
4. The mail program syncs the move to Gmail or Outlook, as if you had dragged it yourself.
5. Every move goes in a log. `sully unfile` uses it to move a day, a month or everything back, and
   mail moved back stays put.

Rules in your settings keep chosen senders in the Inbox or give starred mail a longer wait. Mail that
was already in your Inbox before setup is left alone unless you ask for a backfill
(`sully file --backfill`, which shows the counts per month first).

## Where things live

| What | Where |
| --- | --- |
| Your briefs and reviews | `~/Documents/sully`, or the folder, Obsidian vault or Notion page you chose |
| Settings | `~/.config/sully/config.toml` (no secrets in it) |
| sully's index | `~/.local/share/sully/sully.db`, readable by your user only |
| Your mail | Where it always was: in Apple Mail or Thunderbird, and at Gmail or Outlook |

## Privacy

- sully writes down facts about each message, never its text, attachments or card numbers.
- With a model on your computer (the default), nothing leaves it. A cloud model is your choice, and
  letting it read the text of your mail is a second, separate choice (`engine.tools`).
- `sully forget` removes what sully recorded. It never touches your mail.

The full account, including how to remove sully completely, is in [docs/privacy.md](docs/privacy.md).
How sully talks to Apple Mail and Thunderbird, what each needs, and what has not been tried on real
software yet, is in [docs/bridges.md](docs/bridges.md). Choosing the model is covered in
[docs/engines.md](docs/engines.md).

## Good to know

- **The mail program has to be running for moves.** sully opens Apple Mail in the background when it
  needs to. It never opens Thunderbird: until you do, Thunderbird's mail waits.
- **Your computer has to be on.** Mail is filed and briefs are written while you are signed in. A
  brief that was missed while the computer slept is written when it wakes.
- **Only Gmail and Outlook (Hotmail included).** Other mail accounts are listed and left alone.
- **A computer with no screen is not supported.** sully never signs in to a mail provider itself, so
  it needs a mail program that is signed in.
- **The yearly review sees only what arrived by mail.** Shop purchases that left no receipt in your
  mailbox are not in it. Run `sully review --year 2025` by hand; no job runs it for you.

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
