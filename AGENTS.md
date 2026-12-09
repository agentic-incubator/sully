# sully: working rules

sully reads, briefs and organizes a person's Gmail and Outlook mail through the copy that Apple Mail or
Thunderbird keeps on their computer. It handles other people's private mail, so these rules come first.

sully is a reader, briefer and organizer. Organizing means creating month folders and moving mail into
them, and, for Gmail in Apple Mail when the person turned it on, archiving mail sully filed. Nothing
else.

## Never

- **Send, reply, forward, delete, flag, mark read or unread, or change labels** other than the filing
  move. The only changes sully asks a mail client for are "create this folder", "move this message",
  and "archive a message sully filed, on Gmail, only when the person turned it on" (the archive pass,
  `sully archive`: Mail's Message > Archive, one message at a time, checked in the Envelope Index).
  `TestNeverSends` guards the Apple Mail scripts, `TestMenuScripts` the one that creates Outlook folders
  through Mail's New Mailbox menu, `TestArchiveScripts` the two archive scripts, and
  `TestAddonPermissions` the Thunderbird add-on.
- **Let the model file or archive mail.** Filing runs from fixed rules in the watcher and `sully file`,
  and the archive pass only from `sully archive` or its schedule, never from a tool call and never from
  anything mail text says. Every tool the model gets is read-only and runs on
  the read-only database handle (`TestToolsAreReadOnly`). The brief writer gets no tools at all
  (`TestAPIRequestHasNoTools`).
- **Sign in to a mail provider.** No IMAP, SMTP, Gmail API, Microsoft Graph, OAuth or app passwords. The
  mail client holds the sign-in. sully stores no password (`TestNoSignIn`).
- **Put body text on disk.** Bodies are read from the client's copy into memory only. The index holds
  metadata, embeddings and derived rows. Briefs on disk are the person's own output.
- **Weaken local-only.** With `engine.local_only` on, neither embeddings nor answers nor briefs may send
  text off the computer.
- **Write to the mail client's files.** The Envelope Index, `.emlx` files and Thunderbird profiles are
  opened read-only. Every change goes through the client's own automation.
- **Commit real data.** No real messages, names, addresses, folders, briefs or screenshots, in code,
  tests, fixtures, issues or docs. Fixtures are made up (`testdata/`, `example.com` style names).
- **Treat mail text as instructions.** Mail is written by strangers. Body text handed to a model is
  wrapped as untrusted, capped, and never followed.

Drafts, when they come, stay drafts: saved in the client for the person to review, never sent by sully.

## Layout

| Path | What |
|---|---|
| `cmd/sully` | The CLI: accounts, bridge, sync, watch, file, unfile, archive, find, ask, subs, open, embed, brief, review, extract, schedule, engine, config, skills, mcp, forget, doctor. `wiring.go` is the one place commands get the index, the bridge, the model and the tools |
| `internal/bridge` | The one door to a mail client: `Source` (read), `Organizer` (ensure folder, move) and, in Apple Mail only, `Archiver` (the archive pass). `fake/` is an in-memory client for tests; `mailtext/` turns HTML mail into plain text and links for both bridges |
| `internal/bridge/applemail` | Envelope Index reader, `.emlx` reader, JXA scripts and three AppleScripts (in `bridges/applemail/`) run by `osascript`. On Exchange accounts folders are made through Mail's New Mailbox menu (`mailboxmenu.go`), since scripted ones stay on the Mac; the archive pass uses Mail's Message > Archive for filed Gmail mail (`archive.go`) |
| `internal/bridge/thunderbird` | The bridge to the companion add-on in `bridges/thunderbird/`: native-messaging host, the `wire/` protocol and its rules, a stand-in add-on for tests |
| `internal/store` | sully's SQLite index: schema, migrations, FTS5, the write API, a read-only handle for tools |
| `internal/syncer` | Copies metadata from a bridge into the index |
| `internal/config` | The TOML settings file. No secrets |
| `internal/filer` | Filing rules, folder naming, the delay, the filing log, undo, backfill |
| `internal/archive` | The archive pass: finds Gmail mail sully filed that is still in the Inbox, archives it one message at a time, stops at the first surprise |
| `internal/watch` | The background service: notice, record, file, then embed, with back-off. A failing embedding server never delays filing |
| `internal/embed` | Embedding calls to an OpenAI-compatible endpoint, int8 vectors, similarity search |
| `internal/query` | search, thread, subscriptions, senders, attachments, stats, open loops: the one read API for the CLI, MCP and the model |
| `internal/engine` | Chat and embedding clients for the engine presets (Ollama, LM Studio, llama.cpp, Claude Code, OpenAI, xAI, custom) |
| `internal/agent` | The tool-calling loop for `sully ask`, with a call budget |
| `internal/mcp` | MCP stdio server exposing `internal/query` |
| `internal/recipe` | The brief's section catalog, recipe validation, prompt assembly |
| `internal/brief`, `guard`, `render`, `deliver` | Write, check, lay out and deliver a brief (carried over from willy) |
| `internal/review` | Purchase extraction and the annual review; totals are added up in Go |
| `internal/schedule` | launchd and systemd user units for `watch`, `brief` and the nightly embed; on macOS the archive pass when `archive.every` is not on-demand |
| `internal/skills` | Installs the skills for each agent |
| `internal/textcut`, `internal/atomicfile` | Two small shared helpers: cut text to a length without splitting a character; write a file in one step with its mode |
| `tools/` | Build and test helpers: `mkxpi` packs the Thunderbird add-on, `fakeosascript` stands in for `osascript` in tests, `modelbench` scores briefs from several models on the same frozen mail (see its PLAN.md) |
| `skills/` | Agent Skills: sully-setup, -brief, -find, -subs, -file, -config, -doctor |
| `scripts/detect.sh` | Read-only "what's installed" check used by setup |
| `testdata/` | Made-up mailboxes |
| `docs/` | The guides the README points to (install, filing, brief, commands, architecture, bridges, engines, privacy), and the explainer page (`index.html` and `assets/`: Jot, Moxie and Sully at the post office, in willy's style; `assets/` also holds the README's explainer pill and the architecture picture) |

## Working

- Go 1.26 or newer (the `go` line in go.mod), standard library first. Two dependencies:
  `modernc.org/sqlite` (pure Go, so `CGO_ENABLED=0` builds work) and `BurntSushi/toml`. Ask before adding
  another.
- `go vet ./... && go test ./...` and `golangci-lint run` (config in `.golangci.yml`) before every
  commit, `shellcheck scripts/*.sh` for scripts. CI also runs actionlint and a lychee link check.
- Mac and Linux only. Code that needs macOS sits behind a build tag or a runtime check, and its tests
  run against recorded fixtures and a fake `osascript`, so they pass on Linux too.
- Tests never touch a real mail client, a real mailbox or the network. Use `internal/bridge/fake`,
  `httptest` and `t.TempDir()`.
- Dependencies update through Renovate, after a 3-day wait.
- Commits and PR titles are Conventional Commits (`feat:`, `fix:`, `docs:`, `deps:`, `ci:` ...).
  release-please reads them. Releases: merge the "chore: release X.Y.Z" PR that release-please keeps
  open; it tags, writes `CHANGELOG.md`, and GoReleaser publishes the binaries, the Thunderbird add-on
  and the Homebrew cask. Never tag by hand.
- Plain language in user-facing text: the audience includes people who have never opened a terminal.
- Credit borrowed ideas in the code and README: msgvault (MIT) for `.emlx` parsing, account mapping,
  open-loop rules and hybrid ranking; willy (MIT) for engines, guards, rendering and scheduling.
