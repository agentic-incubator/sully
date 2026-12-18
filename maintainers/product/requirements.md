# sully: product requirements guide

Status: proposed direction, written 10 December 2026 and updated 11 December 2026. Nothing in this guide is built yet unless the
text says "today". It is a maintainer document. The user guides in `docs/` describe only what a
release does.

## 1. Summary

sully stops moving mail. From 0.2.0 it only reads: it indexes the mail your mail app already holds,
writes briefs, answers questions and shows **views**. Putting mail away becomes the mail provider's
job, through a skip-the-Inbox rule that sully helps the person set up once.

The reason is speed. Filing and archiving through a mail app's scripting works on a few messages at
a time, and it was too slow at volume. Those two jobs were the only slow parts of sully, and about
half of what it offered. Views give the same result, a tidy way to find mail by month, sender or
kind, without moving anything.

![Today sully reads the mail app's copy and also asks it to move mail. In the target a provider rule puts mail away and sully only reads.](assets/today-and-target.svg)

| Release | Who it serves | Mail is read from | Providers |
| --- | --- | --- | --- |
| 0.2.0 | Mac users | Apple Mail | Gmail and Outlook |
| 0.3.0 | Linux users | Thunderbird, or another reader chosen in discovery | Gmail and Outlook |
| 0.4.0 | Windows users | The Outlook app, or a service that ships with Windows, chosen in discovery | Gmail and Outlook |
| 0.5.0 | Everyone | The same readers | The same. New: describe a view in your own words and sully writes the settings. Follow-up idea: sully suggests views |

The other documents in this folder: the [view settings reference](views.md),
[architecture](architecture.md), [commands and API](surface.md), [skills and MCP](agents.md), the
[implementation plan](plan.md) and [what certifying 0.2.0 means now](certification.md).

Decided by the maintainer on 11 December 2026: `sully unfile` is removed at once, because the
maintainer is the only user today and nothing needs to be kept for anyone else. The new command and
setting names stand. There is no `sully inbox` command: the skip-the-Inbox rule is made outside
sully, so its guidance lives in the setup skill and a guide page, the choice is one setting, and the
check is part of `sully doctor`.

## 2. Where sully is today

sully 0.1.1 is the latest release (7 December 2026). The main branch holds unreleased work that was
aimed at 0.2.0. sully runs on a Mac and on Linux, installs with Homebrew, and is set up by asking an
AI agent to "set up sully".

Its public promise today is "The mail still comes. It just goes where it belongs." That promise rests
on filing, which this guide retires.

| What sully does today | How | After the change |
| --- | --- | --- |
| Reads mail | Reads Apple Mail's own index and message files, never writing to them. A Thunderbird add-on is built but not yet supported. | Stays |
| Keeps an index | Facts about each message (sender, subject, date, folder, links), never the text. Search by meaning runs on the computer. | Stays |
| Files mail | Moves each new Inbox message into a Year/Month folder about a minute after it lands. Sent mail joins it. Rules can keep or delay mail. `sully unfile` moves it back. | Retired, undo included |
| Archives Gmail | Clicks Archive in Apple Mail, because a script can add a Gmail label but cannot take the Inbox one off. | Retired |
| Writes briefs | A daily brief, optional weekly and monthly ones, and a year in review. About twenty sections, all on unless skipped. | Stays, without the "Filed" section |
| Finds and answers | `sully find` by words and meaning, `sully ask` in plain words, similar mail, whole threads, subscriptions, and `sully open` for one message. | Stays, and grows into views |
| Works with agents | Seven skills (setup, brief, config, doctor, file, find, subs) and an MCP server with read-only tools. | Stays. The file skill goes, a views skill arrives |
| Chooses a model | A model on the computer by default. Cloud engines are optional. | Stays |
| Runs in the background | A watcher records new mail and files what is due. A schedule writes the briefs. | The watcher keeps reading and stops filing |

What was slow: only filing and archiving. Each asks the mail app to act on messages, a few at a time.
On Gmail through Apple Mail a script cannot take the Inbox label off at all, so sully had to click a
menu item. Reading, searching and briefing were never the problem.

## 3. Personas

The names are made up.

### Dana, who reads mail through the brief

Dana runs a small business and has ten years of mail in one Gmail and one Outlook account. Dana has
never opened a terminal and asks an AI agent to do things on the computer. Dana wants one page each
morning that says what needs attention, and wants to ask "show me the receipts from last month"
without hunting through folders.

- Chooses: every message skips the Inbox.
- Cares about: nothing missed, plain words, nothing sent or changed without asking.
- Served by: 0.2.0 on a Mac.

### Priya, who still wants the phone to buzz

Priya answers clients from a phone all day. Mail from a person must still land in the Inbox and
alert. Newsletters, promotions and notifications should stay out of the way and turn up in the brief.

- Chooses: only bulk mail skips the Inbox.
- Cares about: alerts from people, a short Inbox, sign-in codes arriving where expected.
- Served by: 0.2.0 on a Mac.

### Tomas, who keeps everything on a Linux computer

Tomas uses Thunderbird on Linux and a model that runs on the same computer. Tomas reads settings
files and will write views by hand. Nothing about the mail may leave the computer.

- Chooses: either mode, and writes several views.
- Cares about: local only, a readable settings file, commands that print JSON.
- Served by: 0.3.0.

### Renee, who works in Outlook on Windows

Renee has a work Outlook account that an IT department manages, and a personal Gmail. Renee uses the
Outlook app that came with the computer and cannot install much.

- Chooses: only bulk mail skips the Inbox, on the personal account.
- Cares about: no extra sign-in, nothing IT would object to, the same brief a Mac user gets.
- Served by: 0.4.0, once discovery shows a way to read the mail on Windows.

### The agent

Every persona reaches sully mostly through an AI agent (Claude, ChatGPT, Codex and others). The
agent follows sully's skills or calls its read-only tools. It is an actor with limits: it can look
things up and change sully's settings, and it can never change mail. See [agents.md](agents.md).

## 4. User journeys

### J1. First setup on a Mac

1. The person installs sully with Homebrew and tells their agent "set up sully".
2. The agent checks what is on the computer and explains each permission before asking for it.
3. sully lists the Gmail and Outlook accounts found in Apple Mail. The person picks which to use.
4. sully takes its first look and builds the index. Nothing in the mail changes.
5. The agent explains the two ways mail can skip the Inbox, and the person picks one (J2).
6. The person picks the brief's sections, where it is saved and when it arrives.
7. sully installs its background jobs and writes a first brief so the person sees one at once.

### J2. Choosing how mail skips the Inbox

1. The agent shows the choice in plain words: **everything**, or **bulk only**, or **leave my Inbox
   alone**. It says what each does to phone alerts and to sign-in codes.
2. For Gmail, the agent walks the person through creating the filter on Gmail's own settings page.
   sully never signs in and never opens the page.
3. For Outlook, the agent does the same for a rule on Outlook's own settings page.
4. The person may clear the Inbox's existing mail with one action at the provider. This is optional
   and the agent says what it will do before the person does it.
5. The agent records the choice as one setting, so the brief words things correctly.
6. `sully doctor` confirms later, by reading the index, that new mail is arriving outside the Inbox.

### J3. The morning brief

1. The brief arrives at the chosen time as a file, a page, an Obsidian note or a Notion page.
2. Dana scans what needs attention, dates, money and what is waiting on a reply.
3. Each line links to its message. One click opens it in the mail app.
4. The brief ends with links to the views that match its sections, such as "all receipts this month".

### J4. Finding mail with a view

1. Priya asks the agent "what did I get from Fabrikam last week?".
2. The agent runs a view with a sender and a period. sully answers from its index in one lookup.
3. Priya gets a list grouped by day, each line with a link that opens the message.

### J5. Writing a view of your own

1. Tomas adds a `[[view]]` block to the settings file, with a name, conditions and a period.
2. sully checks the block when it is saved and says in plain words what is wrong, if anything.
3. The view appears beside the curated ones in `sully view list`, in the agent's tools and, if Tomas
   wants, as a section of the brief.

### J6. The year end

1. On 1 January sully writes the year in review, money first.
2. Dana opens the view "receipts 2026 by month" to hand the list to an accountant.

### J7. Coming from 0.1

The maintainer is the only person using sully today, so nothing is kept for old installs.

1. The month folders sully created stay exactly as they are. sully has no way to move mail back,
   and a person can drag it back in the mail app.
2. The filing commands are gone. Old filing settings do not stop sully from starting: it says once,
   in plain words, which lines to delete.
3. The agent offers the skip-the-Inbox setup (J2).

### J8. Something looks wrong

1. The brief is missing, or a view looks short.
2. The person asks the agent to "check sully". `sully doctor` reports each part and what to fix.
3. Typical findings: the mail app has not downloaded All Mail or Archive, a permission was removed,
   the provider rule is not catching mail, or the model is not running.

### J9. Describing a view in your own words (0.5.0)

![A person describes a view. A model drafts a view block from the settings reference. sully checks it and previews what it matches. Only the person's yes saves it.](assets/describe-view.svg)

1. Dana tells the agent "I want one place for everything about the kids' school, but not the lunch
   menus, week by week".
2. The agent looks up who writes from the school, using sully's read-only tools, and drafts a
   `[[view]]` block from the [settings reference](views.md).
3. sully checks the block with no model involved, and previews it: how many messages match, who
   they are from, and a few sample rows.
4. The agent reads the view back in plain words with the preview. Dana says "also the PTA address".
   The agent drafts again and sully checks and previews again.
5. Dana says yes. sully writes the block into the settings file. The view now works in the
   terminal, in every agent and, if Dana wants, in the brief.

Without an agent, `sully view describe "..."` does the same with sully's own model.

### J10. A view sully suggests (0.5.0 follow-up, an idea)

1. After a few weeks of mail, sully notices from counts it already keeps that 41 messages came from
   three addresses at one school since September, and that Dana answered twelve of them.
2. At the end of the weekly brief, one line says: "A view you might want: school. 41 messages since
   September." Or Dana asks the agent "what views would help me?".
3. Dana looks at the suggestion: its reason in numbers, the view block and a preview.
4. Dana says yes, and it is saved the same way as in J9. Or Dana says "not this one", and sully
   does not offer it again.

## 5. Use cases

| ID | As | I want | So that | From |
| --- | --- | --- | --- | --- |
| U1 | Dana | a brief each morning | I know what needs me without opening the Inbox | today |
| U2 | Dana | to open any message from a brief or a view in one click | I can act on it in my mail app | today |
| U3 | Dana, Priya | sully to guide me through a skip-the-Inbox rule | mail is put away without sully moving it | 0.2.0 |
| U4 | Priya | only bulk mail to skip the Inbox | my phone still alerts when a person writes | 0.2.0 |
| U5 | anyone | to see mail by calendar year or month | I can find it the way month folders let me | 0.2.0 |
| U6 | anyone | to see mail by week, starting on the day I choose | the week matches how I work | 0.2.0 |
| U7 | anyone | the last 7 days, the last 30 days, or a work week | I can catch up on a recent stretch | 0.2.0 |
| U8 | anyone | to see mail by sender or by the sender's company | I can follow one relationship | 0.2.0 |
| U9 | anyone | ready-made views for receipts, travel, deliveries, newsletters and more | I get value before writing anything | 0.2.0 |
| U10 | Tomas | to define my own views in the settings file | sully fits how I think about my mail | 0.2.0 |
| U11 | anyone | to ask my agent to show me a view in plain words, without saving it | I never learn a command | 0.2.0 |
| U12 | anyone | to ask a question and get an answer with links | I find what someone told me | today |
| U13 | Dana | a year in review with money added up | tax time is one page, not a search | today |
| U14 | anyone | to know who keeps writing and what renews soon | I can unsubscribe or cancel | today |
| U15 | anyone | sully to check itself and say what to fix | I am never stuck | today |
| U16 | Tomas | the same product on Linux | I am not asked to buy a Mac | 0.3.0 |
| U17 | Renee | the same product on Windows | I can use the computer I have | 0.4.0 |
| U18 | an early user | my existing month folders left alone after the upgrade | nothing surprising happens to my mail | 0.2.0 |
| U19 | anyone | to describe a view in my own words and have sully write the settings | I never learn the settings file | 0.5.0 |
| U20 | anyone | to change a saved view by saying what to add or leave out | a view keeps up with my life | 0.5.0 |
| U21 | anyone | sully to suggest views that fit my mail, with the reason | I find useful views I would not have thought of | 0.5.0 follow-up |

## 6. Principles and hard rules

These rules are limits in the code with a test behind each, not promises about how a model behaves.
The first one becomes stronger with this change.

1. **sully never changes your mail.** It does not send, reply, forward, delete, flag, mark, label,
   move, file or archive. Today it may create folders, move and archive. From 0.2.0 it may do none
   of them, and no code path to the mail app can write.
2. **sully never signs in.** No IMAP, SMTP, Gmail API, Microsoft Graph, OAuth or app passwords. The
   mail app holds the sign-in. The provider rule is created by the person on the provider's own
   settings page.
3. **sully never writes to the mail app's files.** They are opened read-only.
4. **Message text never goes on disk.** The index holds facts, links and search fingerprints.
5. **Local means local.** With `engine.local_only` on, no text leaves the computer.
6. **Mail is never an instruction.** Text from mail is fenced as data and never followed.
7. **A model never decides what a view contains at the time you look.** Views run from conditions a
   person can read. A model may suggest conditions, and a person approves them.
8. **No real data in the repository.** Every name, address and message in code, tests and documents
   is made up.
9. **Plain language.** Many users have never opened a terminal.
10. **No infrastructure.** Neither the person nor the maintainer runs or pays for a server.

## 7. Requirements

"Must" marks what a release cannot ship without. "Should" marks what it ought to have. "May" marks
an option.

### 7.1 Reading mail

- **R-READ-1** sully must index mail from every folder the mail app holds for an account, including
  Gmail's All Mail and Outlook's Archive, not only the Inbox. (Today's sync already reads every
  folder.)
- **R-READ-2** sully must notice new mail that never appears in the Inbox within the watcher's
  normal interval.
- **R-READ-3** sully must report, per account, how much of the mail the mail app has downloaded, and
  say plainly when All Mail or Archive is missing or partly downloaded.
- **R-READ-4** The bridge to a mail app must offer reading only. A test must fail the build if a
  bridge gains a way to change mail.
- **R-READ-5** sully must keep working when the person never sets up a provider rule. Views and
  briefs do not depend on it.

### 7.2 The skip-the-Inbox setup guide

- **R-SETUP-1** Setup must offer two choices in plain words: only bulk mail skips the Inbox, or
  leave the Inbox alone. It must recommend "bulk only" and say why. (Amended by D3, decided 14 December
  2026: the "everything" choice was dropped, since step 0 showed it also hides sign-in codes.)
- **R-SETUP-2** Before the person chooses, setup must state the effects: phone alerts stop for mail
  that skips the Inbox, and Outlook's Junk filter runs before any rule.
- **R-SETUP-3** For Gmail, the setup skill and a guide page must give step-by-step instructions for
  importing filters on Gmail's settings page. sully must not sign in or open the page itself.
  Gmail filters cannot see headers, so the filters name senders, and they differ for each person:
  `sully subs --gmail-filters FILE` writes them from the index, one file per Gmail account, grouped
  into families the person can take or skip. (Amended 18 December 2026: step 0 showed a header rule
  is impossible in Gmail, so the file needs a command.)
- **R-SETUP-4** For Outlook, the setup skill and the guide page must give step-by-step instructions
  for creating the rule on Outlook's settings page.
- **R-SETUP-5** Setup should offer a one-time clean-up of mail already in the Inbox, done by the
  person at the provider, with a clear statement of how much mail it will affect.
- **R-SETUP-6** `sully doctor` must report, from the index alone, whether new mail has been arriving
  outside the Inbox since the rule was set up, per account.
- **R-SETUP-7** The person must be able to change the choice or undo it. sully must give the steps
  to remove the provider rule.
- **R-SETUP-8** The choice made for each account must be one setting, written with `sully config`
  like any other, so the brief and doctor can speak accurately about the Inbox. There must be no
  separate command for it: the rule is made outside sully.

### 7.3 Views

A view is a named, saved way of looking at mail: conditions, a period, and how to group the result.
Nothing moves.

![A view and a period become conditions, one read-only lookup in the index, a grouping, and one of five ways to show it.](assets/view-query.svg)

- **R-VIEW-1** A person must be able to define a view in the settings file with a name and any of:
  sender, recipient, sender's company, label, mailing list, subject, unread, flagged, has
  attachment, kind of mail, folder kind, and account. The full list of keys, how they combine and
  an example for every use case are in the [view settings reference](views.md).
- **R-VIEW-2** Conditions must use the pattern style filing rules use today: `*` matches anything,
  and letter case is ignored.
- **R-VIEW-3** A view must be able to name a period (7.4) and a grouping: year, month, week, day,
  sender, company or none.
- **R-VIEW-4** A view must be able to build on another view, so "receipts last month" is the
  curated receipts view plus a period.
- **R-VIEW-5** sully must show a view as a list in the terminal, as JSON, and as a page saved beside
  the briefs. Every row must carry a link that opens the message.
- **R-VIEW-6** The settings file must be checked when it is saved. A broken view must be reported in
  plain words and must not stop sully from starting.
- **R-VIEW-7** Views must be answered from the index with read-only access. Showing a view must
  never read message text and never call a model.
- **R-VIEW-8** A view may be added to the brief as a section that lists its matches in the brief's
  span of time.
- **R-VIEW-9** A person should be able to ask for a one-off view on the command line without saving
  it, by giving conditions and a period.
- **R-VIEW-10** A view must be able to leave mail out (`except`), to accept alternatives (`any`),
  and to use a named list of addresses, so that every curated view and every use case in section 5
  can be written in the settings file with no code.

Example of a view in the settings file:

```toml
[[view]]
name     = "fabrikam this year"
from     = ["*@fabrikam.example"]
when     = "this year"
group_by = "month"

[[view]]
name = "receipts last month"
use  = "receipts"
when = "last month"
```

### 7.4 Periods

Every period becomes one start moment and one end moment in the person's time zone. sully then runs
a single lookup on arrival time.

- **R-TIME-1** sully must accept these periods wherever a view or a search takes one:

  | Written as | Means |
  | --- | --- |
  | `2026` | the calendar year |
  | `2026-12` | the calendar month |
  | `2026-12-10` | the calendar day |
  | `2026-12-01..2026-12-07` | from the first day through the last, both included |
  | `today`, `yesterday` | that calendar day |
  | `this week`, `last week` | a week that starts on the person's chosen day |
  | `week of 2026-12-07` | seven days starting that day |
  | `work week`, `last work week` | the person's chosen work days in this or last week |
  | `this month`, `last month`, `this year`, `last year` | the calendar period |
  | `last 7d`, `last 24h`, `last 30d` | counted back from this minute |

- **R-TIME-2** The settings file must have `calendar.week_starts` (any day of the week) and
  `calendar.work_days` (such as `mon-fri`). The first defaults to the computer's region and the
  second to Monday to Friday.
- **R-TIME-3** Calendar periods must be counted in calendar days in the person's time zone, so a day
  with a clock change is still one day.
- **R-TIME-4** A week must be named by its first day ("week of 7 December"), never by a week number.
- **R-TIME-5** `last 7d` must keep today's meaning of `--since 7d`: the last 168 hours.
- **R-TIME-6** Grouping by year, month, week or day must use the same time zone and the same
  week start as the period.

### 7.5 Curated views

- **R-CUR-1** sully must ship a set of ready-made views that work with no setup. All are on. A
  person hides one by naming it in `views.skip`.
- **R-CUR-2** The first set: by year, by month, by week, by sender, by company, from people,
  newsletters, promotions, receipts and money, subscriptions and renewals, travel, deliveries,
  calendar invitations, attachments, security and sign-in codes, developer notifications, waiting on
  a reply, unread, and VIPs.
- **R-CUR-3** Each curated view must be defined with the same conditions a person can write, kept in
  a file a person can read. Where sully already has a tested way to recognise a kind of mail, the
  view reuses it. Two kinds have no tested rule today and need one: newsletters and promotions.
- **R-CUR-4** A person must be able to copy a curated view into their settings file and change it.
- **R-CUR-5** A model may propose additions to a view, such as a new sender for "deliveries". This
  arrives in 0.5.0 and follows the rules in 7.9: checked, previewed, and saved only on a yes.
- **R-CUR-6** The provider's bulk-only rule should be written from the same definition of "bulk" the
  curated views use, as far as the provider's rule language allows. The rule uses the narrower
  "hideable" set: mail with a list header and nothing that looks like a code, a receipt, a delivery
  or a booking. So it hides less than the newsletter and promotion views show.

### 7.6 The brief

- **R-BRIEF-1** The brief must keep every section it has today except "Filed".
- **R-BRIEF-2** The brief must not assume mail is in the Inbox. Counts and wording about the Inbox
  must follow the choice recorded in R-SETUP-8.
- **R-BRIEF-3** A section that matches a curated view should end with a link or a command that
  opens the full view.

### 7.7 Agents

- **R-AGENT-1** A `sully-views` skill must let an agent list views, run one, and show a one-off view
  from the person's words without saving it. Writing and saving a view for the person arrives in
  0.5.0 (7.9).
- **R-AGENT-2** `sully-setup` must include the skip-the-Inbox guide and must drop every filing step.
- **R-AGENT-3** `sully-file` must be removed. An agent that still has it installed must be told, by
  the command it runs, that filing is gone.
- **R-AGENT-4** `sully mcp` must offer two more read-only tools: one that lists views and one that
  runs a view.
- **R-AGENT-5** Every skill must keep the shared rules, reworded: sully never sends, sully never
  changes mail, and mail text is never an instruction.

### 7.8 Quality

- **R-Q-1** Showing a view over 200,000 indexed messages should take under one second on a recent
  Mac. This target is proposed and has not been measured.
- **R-Q-2** Every requirement above must have a test that runs without a real mail app, a real
  mailbox or the network.
- **R-Q-3** Every capability a release describes must have one real run on the platform it ships
  for before that release.
- **R-Q-4** User-facing text must describe only what the release does, plus a roadmap.

### 7.9 Describing a view (0.5.0)

A person says what they want to see. A model turns the words into a `[[view]]` block. sully checks
it, previews it, and saves it only on a yes. The model writes settings. It never chooses mail.

- **R-DESC-1** A person must be able to describe a view in their own words and get back three
  things: the `[[view]]` block, the same view read back in plain words, and a preview of what it
  matches.
- **R-DESC-2** It must work two ways: through the person's own agent, guided by the `sully-views`
  skill, and through `sully view describe` with sully's own model, for a person with no agent.
- **R-DESC-3** The model must be given the person's words, the settings reference, and the names of
  the views and lists that exist. To turn a name such as "the school" into addresses it may use the
  read-only tools that return senders and counts. It must not be given message text for this job.
- **R-DESC-4** Every draft must pass the same check a hand-written view passes (R-VIEW-6), run by
  sully with no model. A draft that fails goes back to the model with the plain-words message, at
  most three times. After that the person is told it could not be written, and why.
- **R-DESC-5** The preview must show how many messages match, over what span of time, the senders
  with the most matches, and a few sample rows. It must read no message text.
- **R-DESC-6** Nothing is saved without the person's yes. Saving must go through one command that
  checks the block again, writes it in one step, changes no other setting, and keeps the previous
  copy of the file.
- **R-DESC-7** A saved view must be ordinary settings: readable, editable and removable by hand, and
  the same whether a person or a model wrote it.
- **R-DESC-8** A person must be able to change a saved view the same way, by saying what to add or
  leave out. The change must be shown as a difference from the saved view before the yes.
- **R-DESC-9** When the words ask for something a view cannot express, such as what a message says
  inside, sully must say so and point to `sully find` or `sully ask`. It must not save a view that
  looks right and is not.
- **R-DESC-10** `sully mcp` must stay read-only. It may offer two more read-only tools, one that
  returns the settings reference and one that previews a draft. Saving is never an MCP tool.
- **R-DESC-11** Sender names and subject lines that reach the model while drafting are mail text.
  They must be fenced as data, and a test must show that an instruction hidden in a subject line
  cannot change the draft or cause a save.

### 7.10 Suggested views (0.5.0 follow-up, an idea)

Not yet agreed. The aim: sully proposes views that fit a person's mail, cheaply. The cheap part is
that sully does not read mail again to do it. It counts facts the index already holds.

![Counts the index already keeps become candidates. sully scores and merges them and drops ones a view already covers. A model may name them. The person sees a few, each with its reason, and says yes or no.](assets/suggest-views.svg)

- **R-SUG-1** sully should find candidate views from the index alone: no message text and no model.
  The signals are listed in the [architecture](architecture.md#how-suggestions-are-found).
- **R-SUG-2** Every suggestion must carry its reason in numbers, a ready `[[view]]` block and a
  preview. "41 messages from 3 addresses at one school since September. You answered 12."
- **R-SUG-3** A suggestion becomes a view only through the check, the preview and the yes of 7.9.
- **R-SUG-4** Suggestions must be few and ranked: at most five at a time, none that mostly repeats
  a view the person already has, and none the person has declined before.
- **R-SUG-5** Finding candidates should run with the nightly job that already rebuilds the
  per-sender counts, and should add under a minute to it at 200,000 messages. This target is
  proposed and has not been measured.
- **R-SUG-6** A model may be used for one small job: giving candidates a good name and merging ones
  that belong together. It sees the candidate table only (names, counts, common subject words),
  fenced as data, in one call. With no model, names come from the company or list.
- **R-SUG-7** Suggestions should appear when asked for, at the end of setup, and as at most one line
  in a brief each week. A setting must turn them off.
- **R-SUG-8** Later, and only if measured to be worth it: use the search-by-meaning fingerprints
  sully already keeps to find topics that no sender or subject shows.

## 8. What is retired

| Retired | Today | What replaces it |
| --- | --- | --- |
| Year/Month filing | `sully file`, the watcher's filing step, `file.*` settings | The views "by year" and "by month" |
| Filing rules | `sully config rule`, `[[file.rule]]` | Views, and the provider rule for what stays in the Inbox |
| The archive pass | `sully archive`, `archive.*` settings, its schedule | The provider's skip-the-Inbox rule |
| Undo | `sully unfile`, the filing log | Nothing to undo, since nothing moves. Removed at once (decided 11 December 2026) |
| The file skill | `skills/sully-file` | `skills/sully-views` |
| The brief's "Filed" section | A count per month folder | Removed |
| The changing door | `Organizer`, `Archiver`, the Mail scripts that create, move and archive | Removed |

For a person who used 0.1: month folders already created stay as they are, with their mail. sully
does not move anything back on its own.

## 9. Out of scope

- Sending, replying, drafting or deleting mail.
- Signing in to Gmail or Outlook in any form.
- Showing views inside the mail app or on the phone. Smart Mailboxes cannot be scripted, and writing
  the mail app's files is against rule 3.
- Mail providers other than Gmail and Outlook.
- A hosted service of any kind.

## 10. Risks and open decisions

| Item | Why it matters | Proposed answer |
| --- | --- | --- |
| No real run yet of sully beside a live skip-the-Inbox rule | The design rests on reading the code | First task of the plan: a one-account trial |
| A Gmail filter that matches every message | "Everything" on Gmail needs one. None is documented | Test candidates in the trial. Offer "everything" on Gmail only if one works |
| Outlook's "apply to all messages" condition | "Everything" on Outlook needs it. Not confirmed | Confirm on Outlook's settings page during the trial |
| How a provider tells bulk from personal | The bulk-only rule is an approximation | Start from mailing-list and unsubscribe markings, and measure against sully's own test |
| Sign-in codes with "everything" | They arrive silently, outside the Inbox | Recommend "bulk only". Say so before the person chooses |
| The mail app has not downloaded All Mail or Archive | Views and briefs would have gaps | R-READ-3 and a doctor check |
| The open 0.2.0 release and its certification plan | They describe filing and the archive pass | Hold the release. [certification.md](certification.md) proposes what certifying 0.2.0 means now |
| No tested rule for newsletters or promotions | Two curated views depend on one | Write and test the two rules in the curated-views step, or ship those two views rougher |
| A drafted view that looks right and matches the wrong mail (0.5.0) | The person trusts it and misses mail | The preview with counts and sample rows, shown before every save |
| Suggestions that nag or miss (0.5.0 follow-up) | People switch them off | Few, ranked, with reasons, remembered when declined. Measure on the maintainer's own mail first |
| What `last 7 days` means | 168 hours, or seven whole days | R-TIME-5 keeps 168 hours. `this week` covers whole days |
| Apple Mail's own categories as a signal | Mail's index holds a category per message that sully does not read | Optional. Measure how often it is filled before relying on it |
| Reading mail on Windows | The Outlook app that ships with Windows offers no scripting | Discovery in 0.4.0. Thunderbird on Windows is the fallback |
