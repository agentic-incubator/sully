# Installing sully

sully comes ready to run. Each [release](https://github.com/agentic-incubator/sully/releases/latest)
has one file for each kind of computer: a Mac with an Apple chip or an Intel chip, and Linux on x64 or
arm64. There is nothing to build, and you do not need Go.

## You need

- **Apple Mail** on a Mac with macOS 15, 26 or 27, **or Thunderbird** 153 or newer on a Mac or on
  Linux (not the Flatpak or Snap kind). Either one signed in to your Gmail or Outlook account.
- An AI agent that can run commands on your computer: Claude Code, Codex or the ChatGPT desktop app,
  OpenCode, Grok Build, Antigravity or Hermes Agent. ChatGPT on the web and on phones cannot run a
  program on your computer, so it cannot run sully.

The agent does the work. You answer its questions. It asks before it installs anything.

## With Homebrew

[Homebrew](https://brew.sh) installs the sully made for your computer in one line. Pick the line for
your agent.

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
your mail program (two permissions in System Settings for Apple Mail, a third for Outlook folders, a
small add-on for Thunderbird), shows you what filing would do before anything moves, lets you shape
the brief, tests the model, and writes a sample brief from a made-up mailbox before a real one.

> With 0.1.0, stop at the filing preview: do not turn on filing or the watcher. 0.1.1 fixes filing;
> read its [known limits](filing.md#known-limits) first.

## Without Homebrew

Each release has one file for each kind of computer: `darwin_arm64` for a Mac with an Apple chip,
`darwin_amd64` for an Intel Mac, `linux_amd64` and `linux_arm64` for Linux. In a terminal, set `f` to
yours, then run the rest:

<!-- x-release-please-start-version -->
```sh
v=0.1.1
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

Then give your agents the skills with `sully skills install --agent all`, and tell your agent
**"set up sully"**.

## Building it yourself

Only needed to work on sully: [Go](https://go.dev/dl/) 1.26 or newer, a copy of this repository, then
`go build ./cmd/sully` in it.

## Where the skills go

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
tools: every step is a `sully` command or a question for you.

## Upgrading

1. **The program.** With Homebrew: `brew upgrade sully`. Without it, run the download steps above
   again with the new version.
2. **The skills.** Run `sully skills install --agent all` again: it replaces them with the new
   version's. In Claude Code, run `claude plugin marketplace update sully` and
   `claude plugin update sully@sully` in a terminal instead, then start a new session.
3. **Check it.** `sully version` shows the new version and `sully doctor` checks everything. Your
   settings, your index and the background jobs carry over.

## Good to know

- **The mail program has to be running for moves.** sully opens Apple Mail in the background when it
  needs to. It never opens Thunderbird: until you do, Thunderbird's mail waits.
- **Your computer has to be on.** Mail is filed and briefs are written while you are signed in. A
  brief that was missed while the computer slept is written when it wakes.
- **Only Gmail and Outlook (Hotmail included).** Other mail accounts are listed and left alone.
- **A computer with no screen is not supported.** sully never signs in to a mail provider itself, so
  it needs a mail program that is signed in.

## Removing sully

`sully schedule remove` stops the background jobs, `sully unfile --all` moves everything sully filed
back, and `sully forget --all` empties sully's index; your mail stays where it is. Every step, and
where each file lives, is in [leaving sully completely](privacy.md#leaving-sully-completely).
