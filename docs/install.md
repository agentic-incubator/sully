# Installing sully

sully comes ready to run. Each [release](https://github.com/agentic-incubator/sully/releases/latest)
has a file for a Mac with an Apple chip and one for an Intel Mac. There is nothing to build, and you do
not need Go.

## You need

- **Apple Mail** on a Mac with macOS 15, 26 or 27, signed in to your Gmail or Outlook account.
  (Thunderbird and Linux are a preview in 0.2.0, for testers: see [bridges.md](bridges.md#thunderbird-a-preview)
  and the [roadmap](../README.md#coming-next).)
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
Apple Mail (two permissions in System Settings), offers to keep list mail out of your Inbox, lets you
shape the brief, tests the model, writes a sample brief from a made-up mailbox before a real one, and
ends with your first view.

## Without Homebrew

Each release has one file for each kind of Mac: `darwin_arm64` for an Apple chip, `darwin_amd64` for
Intel. (`linux_amd64` and `linux_arm64` are there too, for testers of the Linux preview.) In a
terminal, set `f` to yours, then run the rest:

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

### Coming from 0.1

sully 0.1 filed new mail into month folders such as `2026/12`. sully 0.2.0 only reads, so:

- **Your month folders from 0.1 stay as they are**, with their mail. sully does not move anything
  back. To bring mail back to the Inbox, drag it there in Apple Mail.
- **Old settings for 0.1's filing do not stop sully.** It says once, in plain words, which lines to
  delete from the settings file.
- **The background archive job from 0.1 is taken away** the next time you run
  `sully schedule install`. `sully doctor` says if one is still there.
- **To keep newsletters out of the Inbox now**, set up a Gmail filter or an Outlook rule yourself:
  [Keeping list mail out of the Inbox](inbox.md).

## Good to know

- **Apple Mail does not have to be open.** sully reads Mail's own files. Only for a message whose words
  Mail has not saved to disk does it ask Mail, and only while Mail is open: sully never opens it.
- **Your computer has to be on.** New mail is recorded and briefs are written while you are signed
  in. A brief that was missed while the computer slept is written when it wakes.
- **Only Gmail and Outlook (Hotmail included).** Other mail accounts are listed and left alone.
- **A computer with no screen is not supported.** sully never signs in to a mail provider itself, so
  it needs a mail program that is signed in.

## Removing sully

`sully schedule remove` stops the background jobs, and `sully forget --all` empties sully's index;
your mail stays where it is, as it always was. Every step, and
where each file lives, is in [leaving sully completely](privacy.md#leaving-sully-completely).
