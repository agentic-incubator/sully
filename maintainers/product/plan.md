# sully: implementation plan for the views direction

Status: proposed, written 10 December 2026. It takes sully from where the main branch is today to
the state the [requirements guide](requirements.md) describes. Requirement numbers such as R-VIEW-1
refer to that guide.

![Three releases in order: 0.2.0 for Mac users, 0.3.0 for Linux users, 0.4.0 for Windows users, each with a gate before release.](assets/roadmap.svg)

## 1. Starting point

- 0.1.1 is released. It files mail and has no views.
- The main branch holds unreleased work that was meant to be 0.2.0: faster filing and a batched
  archive pass, weekly and monthly briefs, the year in review, search by meaning, the MCP server.
- A release pull request for 0.2.0 is open (#8).
- The certification plan for 0.2.0 (#24) covers filing and the archive pass among its checks.

This plan changes what 0.2.0 is. Until the work below lands, #8 must not be merged, and #24 needs
its filing and archive checks replaced by the checks in step 10.

## 2. Decisions to take first

| # | Decision | Recommendation |
| --- | --- | --- |
| D1 | Keep `sully unfile` for one release, so early users can move filed mail back to the Inbox | Keep it in 0.2.0 only, clearly marked as leaving. It is the one remaining change to mail, so removing it at once is also defensible |
| D2 | The default choice in the Inbox guide | "Bulk only". It keeps alerts from people and keeps sign-in codes in the Inbox |
| D3 | Offer "everything" on a provider where no rule can match every message | Offer it only where step 0 shows a rule that works |
| D4 | What `last 7d` means | The last 168 hours, as `--since 7d` means today |
| D5 | Names of the new commands and settings | As written in [surface.md](surface.md), unless changed before step 2 |

## 3. 0.2.0: Mac, Apple Mail, Gmail and Outlook

New capability comes first and removal comes late, so the main branch can always do at least what it
did before. Each step is one pull request and one issue. Each issue should be written so that an
agent can follow it alone, framed as situation, opportunity and impact.

### Step 0. Trial beside a live rule

- **Why:** the design rests on reading the code. No one has run sully beside a skip-the-Inbox rule.
- **Do:** on one Gmail and one Outlook test account, create the rule by hand. Use test mail only.
  Confirm that today's `sully sync`, `sully find` and `sully brief` see mail that never touched the
  Inbox. Try candidates for a Gmail filter that matches every message, and confirm Outlook's
  condition for all messages. Count how the bulk-only rule compares with sully's own bulk test.
- **Done when:** results are recorded as counts, with no real names or subjects, and D3 is decided.
- **Covers:** R-READ-1, R-READ-2, the first three rows of the risk table.

### Step 1. Periods

- **Do:** one parser that turns a period into a start and an end in the person's time zone. Add
  `[calendar]` with `week_starts` and `work_days`. Add `--when` to `sully find` and `when` to the
  `search` tool's filters. Let `stats` group by week and year.
- **Touches:** `internal/config`, `internal/query`, `cmd/sully/find.go`.
- **Done when:** every row of the period table has a test, including a week that crosses a year end,
  a day with a clock change, and each possible first day of the week.
- **Covers:** R-TIME-1 to R-TIME-6.

### Step 2. The view engine

- **Do:** read `[[view]]` blocks, with `use`, conditions, `when`, `group_by` and `limit`. Move the
  pattern matcher out of the filer so views can share it. Add `sully view`, `view list` and
  `view show`, with terminal, JSON and page output. Check views when the settings file is saved.
- **Touches:** `internal/config`, `internal/query`, `internal/render`, `cmd/sully`.
- **Done when:** a view's result equals the same conditions run through `sully find`, a broken view
  is reported in plain words and does not stop sully, and a test proves a view reads no message text
  and calls no model.
- **Covers:** R-VIEW-1 to R-VIEW-7, R-VIEW-9.

### Step 3. Curated views

- **Do:** ship the first set of views as a readable definitions file inside the program. Reuse the
  tests sully already has for bulk mail, receipts, travel, deliveries, invitations, security mail and
  code hosting. Add `views.skip`.
- **Touches:** `internal/query`, `internal/recipe` for what the brief sections already recognise.
- **Done when:** each curated view has a test on the made-up mailbox, and `sully view show <name>`
  prints a block that works when pasted into the settings file.
- **Covers:** R-CUR-1 to R-CUR-4.

### Step 4. Views for agents

- **Do:** add the `list_views` and `run_view` tools. Write the `sully-views` skill.
- **Touches:** `internal/query/tools.go`, `internal/mcp`, `skills/sully-views`, `internal/skills`.
- **Done when:** `TestToolsAreReadOnly` covers both tools, the recorded MCP conversations include
  them, and the skill installs for every agent.
- **Covers:** R-AGENT-1, R-AGENT-4.

### Step 5. The Inbox guide

- **Do:** add `sully inbox`, `inbox guide` and `inbox set`. Write the Gmail filter file. Write the
  Outlook steps. Add `[inbox]`. Add two checks to `sully doctor`: where new mail has been landing
  since the rule, and how much of All Mail or Archive the mail app has downloaded.
- **Touches:** `cmd/sully`, `internal/config`, `internal/query`, `cmd/sully/doctor.go`.
- **Done when:** the filter file imports cleanly in the step 0 test account, the Outlook steps match
  the settings page, and `TestNoSignIn` still passes.
- **Covers:** R-SETUP-1 to R-SETUP-8, R-READ-3, R-CUR-6.

### Step 6. Retire filing and the archive pass

- **Do:** remove `internal/filer`, `internal/archive`, `Organizer`, `Archiver`, the scripts that
  create folders, move and archive, and the archive schedule. The watcher stops at "record" and
  "fingerprint". `file`, `archive` and `config rule` become one-line notices. Old `[file]` and
  `[archive]` settings are read and ignored with one notice. Remove `skills/sully-file`. Rewrite
  the first rule in `AGENTS.md`.
- **Touches:** most of `cmd/sully`, `internal/bridge`, `internal/watch`, `internal/schedule`,
  `bridges/applemail`, `bridges/thunderbird`, `AGENTS.md`.
- **Done when:** a new test fails the build if a bridge can change mail, the never-sends tests cover
  every remaining script and the add-on's permissions, a 0.1.1 settings file loads with a notice,
  and `sully doctor` no longer asks for the Accessibility permission.
- **Covers:** R-READ-4, R-READ-5, R-AGENT-3, R-AGENT-5, section 8 of the requirements.

### Step 7. The brief after filing

- **Do:** remove the "Filed" section. Make wording and counts about the Inbox follow the `[inbox]`
  choice. Let a view be a brief section. End matching sections with a pointer to the full view.
- **Touches:** `internal/recipe`, `internal/brief`, `internal/query/window.go`.
- **Done when:** `sully brief preview` shows the new layout on the made-up mailbox for each of the
  three Inbox choices.
- **Covers:** R-BRIEF-1 to R-BRIEF-3, R-VIEW-8.

### Step 8. Setup and the other skills

- **Do:** rewrite step 5 of `sully-setup` as the Inbox guide. Remove filing from `sully-config` and
  `sully-doctor`. Reword the shared rules in every skill.
- **Done when:** a fresh setup on a Mac reaches a first brief and a first view without any filing
  step.
- **Covers:** R-AGENT-2, R-AGENT-5.

### Step 9. The user guides

- **Do:** a new promise in the README. Replace `docs/filing.md` with a views guide and an Inbox
  guide. Update the commands, architecture, bridges and privacy guides, the explainer and the plugin
  description. Add a short roadmap: Linux in 0.3.0, Windows in 0.4.0.
- **Done when:** nothing a user can read mentions filing as something sully does, the link check
  passes, and the explainer says only what 0.2.0 does plus the roadmap.
- **Covers:** R-Q-4.

### Step 10. Certify on a real Mac, then release

- **Do:** one real run of every capability the guides describe, on Apple Mail with Gmail and
  Outlook: setup from nothing, each Inbox choice, the watcher noticing mail outside the Inbox, every
  curated view, a view of your own, every period, the brief, find, ask, subscriptions, the year in
  review, the agent tools, and an upgrade from 0.1.1 with month folders in place.
- **Done when:** each has a dated result recorded as counts, R-Q-1 has a measured number, and the
  maintainer merges the release.
- **Covers:** R-Q-1, R-Q-3.

## 4. 0.3.0: Linux

The goal is parity with 0.2.0: the same commands, views, briefs, skills and tools. Only the reader
differs.

### Discovery

| Question | Why it decides the design |
| --- | --- |
| Is the Thunderbird add-on that is already built enough for reading at volume | It exists and has tests, but has had no real run |
| Can sully read Thunderbird's own mail files, opened read-only, with no add-on | It would remove an install step. It must not break rule 3 of the requirements |
| Does Thunderbird keep Gmail's All Mail on the computer by default | Views need mail that skipped the Inbox |
| Which other Linux mail apps keep a readable copy | "Some other appropriate means" if Thunderbird falls short |

### Work, once the reader is chosen

1. Finish the reader behind `bridge.Source`, read-only, with a guard test.
2. `sully open` for Thunderbird links.
3. Setup and doctor steps for Linux.
4. A real run of the step 10 checklist on Linux.

### Gate

The parity checklist in section 6 passes on a real Linux computer.

## 5. 0.4.0: Windows

sully does not build for Windows today. This release adds the platform and a reader.

### Discovery

| Candidate reader | What is known | What must be found out |
| --- | --- | --- |
| Thunderbird on Windows | The 0.3.0 reader should work as it is | Nothing new. It is the fallback |
| The classic Outlook app | It can be scripted from another program on the same computer | Whether reading at volume is fast enough, and how long it stays supported |
| The Outlook app that ships with Windows | It offers no scripting from other programs | Whether it keeps mail on the computer in a form sully may read without writing to it |
| Another service that ships with Windows | Nothing yet | Whether one exists that exposes the person's mail on the computer |

Work accounts managed by an IT department may forbid any of these. The Windows release should
state that plainly.

### Work, once the reader is chosen

1. Build sully for Windows and add it to the release.
2. Background jobs for Windows, as sully has for launchd and systemd.
3. Windows paths for the settings file, the index and the briefs.
4. The reader behind `bridge.Source`, read-only, with a guard test.
5. Setup, doctor and skills for Windows.
6. A real run of the step 10 checklist on Windows.

### Gate

The parity checklist in section 6 passes on a real Windows computer.

## 6. The parity checklist

A platform is at parity when all of these pass in a real run on it.

- [ ] Setup from nothing reaches a first brief, guided by an agent.
- [ ] Mail that never touched the Inbox is noticed within the watcher's interval.
- [ ] `sully doctor` reports what the mail app has downloaded, per account.
- [ ] Every curated view returns mail, and a view of your own works.
- [ ] Every period in the period table gives the right start and end.
- [ ] `sully open` opens the message in the mail app.
- [ ] The daily, weekly and monthly briefs and the year in review are written.
- [ ] `sully find`, `sully ask` and `sully subs` answer.
- [ ] The skills install, and `sully mcp` answers an agent.
- [ ] The background jobs survive a restart.
- [ ] Nothing in the mail changed during the run.

## 7. What this plan does not do

- It does not merge or release anything. The maintainer does that.
- It does not test with real mail. Trials use test accounts and made-up mail.
- It does not add a dependency. Views and periods use the standard library and the index sully has.
