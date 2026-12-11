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
- **Views use no model.** Showing a view is one lookup by fixed code, every time.
- **From 0.5.0 a model may write a view's settings,** from a person's own words. It writes
  conditions and never chooses mail. sully checks the draft with no model, previews what it
  matches, and saves it only when the person says yes.

![A person describes a view. A model drafts a view block from the settings reference. sully checks it and previews what it matches. Only the person's yes saves it.](assets/describe-view.svg)

| Part of describing a view | Who does it | Uses a model |
| --- | --- | --- |
| Turn words into a `[[view]]` block | The person's agent, or sully's own model in `sully view describe` | Yes |
| Check every key, kind and period | sully, with the checker hand-written views get | No |
| Preview: count, senders, sample rows | sully, from the index | No |
| Decide | The person | No |
| Save | `sully view save`, a command. Never an MCP tool | No |
| Show the view, today and every day after | sully, from the saved conditions | No |

### How suggestions are found

A follow-up idea for 0.5.0, not yet agreed. Reading every message with a model to work out what
views a person might want would be slow and costly. sully does not need to. The index already keeps
counts that show how a person's mail is shaped, and most good views follow from them.

![Counts the index already keeps become candidates. sully scores and merges them and drops ones a view already covers. A model may name them. The person sees a few, each with its reason, and says yes or no.](assets/suggest-views.svg)

**Step 1. Count.** Each signal is a grouping over facts the index holds. None reads message text.

| Signal | The pattern | Becomes a view like | Fact it comes from |
| --- | --- | --- | --- |
| Your own labels | You already sort mail into a label or folder at the provider | One view per label you use | Labels and folders |
| An organization | Several people at one company or school write to you, and you answer some | "school", "the accountant's office" | Sender domain, per-sender counts, whether you replied |
| People you answer | A small set of people you reply to most | "people I answer", or a VIP list | Whether you replied, per sender |
| A group | The same handful of people keep appearing together on conversations | "family", "the committee" | Recipients of each message |
| A busy list | A mailing list that sends steadily | One view per list, or "newsletters I open" | The list's own name, how often it writes |
| A company that sends a lot | One company behind many sending addresses | "everything from that shop" | Company domain |
| Never opened | Bulk senders whose mail you almost never open | "never opened", a list to unsubscribe from | Opened count per sender |
| A repeating subject | One sender, the same subject shape each time, such as a monthly statement | "statements", "school newsletter" | Subject words with numbers and dates removed |
| A file habit | A sender whose mail nearly always carries the same kind of file | "statements" by attached PDF | Attachment names and kinds |
| An alias | Mail sent to one of your other addresses or a plus-address | "shopping alias" | Recipient address |
| A burst | A cluster of travel, delivery or receipt mail in a short span | "trip in March", "the house move" | The kinds sully recognises, by date |
| A long conversation | A thread with many messages and people over weeks | A view for that project | Thread size |
| A kind you get a lot of | A curated view that is hidden but would match much mail | Turning that curated view back on | The curated rules |

**Step 2. Score and prune.** Each candidate gets a score from how much mail it covers, how recent it
is, how much the person engages with it (opens, answers), and how cleanly it holds together (one
company, one list). Then sully drops any candidate that mostly repeats a view the person already
has, merges candidates that match nearly the same mail, removes ones the person declined before,
and keeps the top five.

**Step 3. Name, optionally with a model.** A candidate already has a workable name: the company,
the list, the label. A model may improve names and merge candidates that belong together. It is
given the candidate table only, a few dozen rows of names, counts and common subject words, fenced
as data. That is one small call, not a pass over the mail.

**Step 4. Show.** Each suggestion carries its reason in numbers, a ready `[[view]]` block and a
preview. It is saved only through the same check, preview and yes as a described view.

**What it costs.** The counting runs with the nightly job that already rebuilds the per-sender
counts. Each signal is one grouped query on indexed columns, so the expectation is seconds, not
minutes, at 200,000 messages. That is an expectation from reading the schema. It has not been
measured, and the plan measures it before anything is built.

**Three more signals, each with a catch.**

| Signal | What it could add | The catch |
| --- | --- | --- |
| What you search for | A search you repeat is a view you want | sully would have to keep a count of your searches. It keeps none today. It would stay on the computer and be opt-in |
| Search by meaning | Grouping the fingerprints sully already keeps could find topics no sender or subject shows | Only for people who turned search by meaning on. Grouping 200,000 fingerprints is real work, and the groups still need names. Measure before committing |
| Apple Mail's own categories | Mail's index holds a category for each message | sully does not read them today, and how often they are filled is unknown |

The rule "the model cannot file" no longer needs a guard of its own, because nothing in sully can
file.

## 6. What keeps it honest

Each limit is checked by a test that fails the build.

| Limit | Today's test | In the target |
| --- | --- | --- |
| sully never sends | `TestNeverSends`, `TestAddonPermissions` | Kept, and widened: no script or add-on call may change mail at all |
| Moves happen only by fixed rules | `TestMenuScripts`, `TestArchiveScripts` | Removed with the scripts they guard |
| The AI's tools are read-only | `TestToolsAreReadOnly` | Kept. Covers the two view tools in 0.2.0 and the schema, preview and suggestion tools in 0.5.0. No tool can save a view |
| The brief writer has no tools | `TestAPIRequestHasNoTools` | Kept |
| sully never signs in | `TestNoSignIn` | Kept |
| The bridge can only read | none | New: the bridge contract has no method that changes mail |
| A view never reads message text | none | New |
| A drafted view is saved only after sully's own check | none | New in 0.5.0 |
| Mail text cannot steer a draft | none | New in 0.5.0: a made-up subject line carrying an instruction changes nothing |
| Suggestions come from counts alone | none | New with suggestions: finding candidates reads no message text and calls no model |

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

![Four releases in order: 0.2.0 for Mac users, 0.3.0 for Linux users, 0.4.0 for Windows users, and 0.5.0, where a person describes a view and sully writes the settings. Each has a gate before release.](assets/roadmap.svg)
