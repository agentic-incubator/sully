# sully: architecture for the views direction

Status: proposed, written 10 December 2026. It describes how sully is built today and how it changes
when filing is retired. The user-facing picture of today's sully is
[docs/architecture.md](../../docs/architecture.md). The reasons for the change are in the
[requirements guide](requirements.md).

## 1. The change in one picture

Today sully has two doors to a mail app: one that reads and one that changes. The changing door is
what made sully slow, because a mail app's scripting moves a few messages at a time. The target has
one door. A rule at Gmail or Outlook puts mail away the moment it arrives, and sully only reads.

![Today sully reads the mail app's copy and also asks it to create folders, move and archive mail. In the target a provider rule puts mail away and sully only reads.](assets/today-and-target.svg)

| | Today | Target |
| --- | --- | --- |
| Doors to the mail app | Reading and changing | Reading only |
| Who puts mail away | sully, through the mail app, a few messages at a time | The provider, at arrival |
| How you find mail by month | Open the month folder in the mail app | Ask sully for the view |
| Permissions on a Mac | Full Disk Access to read Mail's files. Automation to ask Mail for its accounts and to move mail. Accessibility to create Outlook folders and to archive | Full Disk Access and Automation. Accessibility is no longer needed |
| Scripts sent to Mail | List accounts, check Mail answers, fetch one message's text, create a folder, move, archive | The first three only. None of them changes mail |
| Slowest job | The archive pass | Building search fingerprints, which already runs at night |

## 2. Following one message

![A new message reaches Gmail or Outlook. The provider's rule stores it outside the Inbox. The mail app downloads it and sully reads it into its index. The brief, search and views include it.](assets/arrival.svg)

1. **It arrives.** Gmail or Outlook receives the message. If the person set up a skip-the-Inbox
   rule, the provider applies it now. Gmail leaves the Inbox label off, so the message sits in All
   Mail. Outlook moves it into the Archive folder.
2. **The mail app downloads it** like any other mail. sully plays no part and never signs in.
3. **sully notices.** The watcher looks at the mail app's copy every 15 seconds while mail is
   arriving, and every 5 minutes when it is quiet or the computer is on battery. It reads every
   folder of the account, so mail that never touched the Inbox is seen too.
4. **sully writes down facts**: who sent it and to whom, when, the subject, the folder, mailing-list
   markings and a link that opens it. The words stay in the mail app's copy.
5. **sully makes a search fingerprint** in the background, so search by meaning can find it.
6. **Nothing else happens.** There is no filing step and no log of moves, because nothing moves.

With no provider rule the path is the same, except that the message sits in the Inbox. sully does
not depend on the rule.

## 3. The parts

Questions flow down to one read API and on to the index. Facts flow up from the mail app's copy.
No arrow leads back to the mail app.

![Commands, agents, sully ask and the scheduled briefs all use internal/query, which reads sully's index. The syncer fills the index through the read-only bridge. The parts that change mail are retired.](assets/components.svg)

| Part | Today | In the target |
| --- | --- | --- |
| `cmd/sully` | Every command | Loses `file`, `unfile`, `archive` and `config rule`. Gains `view` |
| `internal/bridge` | `Source` reads. `Organizer` creates folders and moves. `Archiver` archives | Only `Source` remains |
| `internal/bridge/applemail` | Reads Mail's index and message files. Runs scripts to list accounts, fetch text, move and archive | Reads only. The scripts that create folders, move and archive are removed |
| `internal/bridge/thunderbird` | An add-on that reads and moves | Reads only. Supported from 0.3.0 |
| `internal/syncer` | Copies facts into the index and looks again at the Inbox and Sent | Unchanged in what it reads. The second look no longer serves filing |
| `internal/store` | The index, with a filing log and a list of held-back mail | The same index. The filing log is kept for reading and no longer written |
| `internal/watch` | Notice, record, file, fingerprint | Notice, record, fingerprint |
| `internal/filer`, `internal/archive` | Filing rules and the archive pass | Removed. The pattern matcher moves to where views can use it |
| `internal/query` | Search, threads, senders, subscriptions, stats | Adds views and periods |
| `internal/config` | Settings, including `file.*` and `archive.*` | Adds `[[view]]`, `views.skip` and `[calendar]`. Old filing keys are read and ignored with one notice |
| `internal/recipe`, `internal/brief` | The brief's sections, including "Filed" | Without "Filed". A view can be a section |
| `internal/mcp`, `internal/agent` | Read-only tools for agents and for `sully ask` | Two more read-only tools: list views, run a view |
| `internal/schedule` | Background jobs for watching, briefs, the nightly fingerprints and the archive pass | Without the archive pass |
| `internal/skills`, `skills/` | Seven skills | `sully-file` goes, `sully-views` arrives, `sully-setup` gains the provider guide |

## 4. How a view is answered

![A view and a period become conditions, one read-only lookup in the index, a grouping, and one of five ways to show it.](assets/view-query.svg)

1. **Find the view.** It is one of the curated views that ship with sully, or a `[[view]]` block in
   the settings file. A view may build on another with `use`.
2. **Work out the period.** Words such as `last week` or `2026-12` become a start moment and an end
   moment in the person's time zone, using `calendar.week_starts` and `calendar.work_days`.
3. **Build the conditions.** Sender, recipient, company, label, mailing list, subject and the rest
   become conditions on the index. Patterns use `*` and ignore letter case, the way filing rules do
   today.
4. **Run one lookup.** The index already sorts mail by arrival time, so a period is one range. The
   lookup runs on the read-only connection that the AI's tools use.
5. **Group.** By year, month, week, day, sender or company, in the person's time zone.
6. **Show it** as a list in the terminal, as JSON, as a page, through an agent tool or as a brief
   section. Each row carries a link that opens the message.

No step reads message text and no step calls a model. That is what makes a view fast and what makes
its contents explainable: the person can read the conditions.

### What the index already holds

Views need no new table. The index today keeps, for every message: the account, the folder and its
kind (inbox, sent, archive, all, trash, junk, drafts), the arrival time, the subject, the sender and
the sender's domain, every recipient, labels, read and flagged marks, mailing-list and unsubscribe
headers, attachment names and sizes, and links that open the message. It also keeps a per-sender
summary and the purchases read from receipts.

### Where the setup choice lives

The choice from the setup guide (everything, bulk only, or left alone) is kept per account in the
settings file. The brief and `sully doctor` read it. The provider rule itself lives at the
provider, and sully cannot read it. `sully doctor` infers whether it is working from where new mail
has been landing.

## 5. Where the AI fits

Nothing changes here, and one thing becomes simpler.

- **`sully ask`** gives a model a short list of read-only tools and a budget of calls.
- **`sully mcp`** gives the person's own agent the same tools.
- **The brief writer** gets no tools at all.
- **Views use no model.** A model may suggest a condition for a view, such as a new delivery
  company, and the person approves it before it is saved.

The rule "the model cannot file" no longer needs a guard of its own, because nothing in sully can
file.

## 6. What keeps it honest

Each limit is checked by a test that fails the build.

| Limit | Today's test | In the target |
| --- | --- | --- |
| sully never sends | `TestNeverSends`, `TestAddonPermissions` | Kept, and widened: no script or add-on call may change mail at all |
| Moves happen only by fixed rules | `TestMenuScripts`, `TestArchiveScripts` | Removed with the scripts they guard |
| The AI's tools are read-only | `TestToolsAreReadOnly` | Kept. Covers the two new view tools |
| The brief writer has no tools | `TestAPIRequestHasNoTools` | Kept |
| sully never signs in | `TestNoSignIn` | Kept |
| The bridge can only read | none | New: the bridge contract has no method that changes mail |
| A view never reads message text | none | New |

## 7. Other computers

The seam is `bridge.Source`: list accounts, list folders, list messages after a cursor, read one
message's text, and give a link that opens a message. Because the target only reads, a new platform
needs one thing: a reader that fills that contract from mail already on the computer.

| Release | Platform | Candidate readers | Open question |
| --- | --- | --- | --- |
| 0.2.0 | Mac | Apple Mail's index and message files | None. This is today's reader |
| 0.3.0 | Linux | The Thunderbird add-on that is already built. Or Thunderbird's own mail files, opened read-only, with no add-on | Which is simpler to install and keeps Gmail's All Mail complete |
| 0.4.0 | Windows | Thunderbird, with the 0.3.0 reader. The classic Outlook app through its scripting. The Outlook app that ships with Windows | Whether the shipped Outlook app keeps mail on the computer in a form sully may read |

Everything above the bridge (the index, views, briefs, tools, skills) is shared. Background jobs
need a Windows counterpart to today's launchd and systemd units.

![Three releases in order: 0.2.0 for Mac users, 0.3.0 for Linux users, 0.4.0 for Windows users, each with a gate before release.](assets/roadmap.svg)
