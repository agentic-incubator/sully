# sully: implementation plan for the views direction

Status: proposed, written 10 December 2026 and updated 18 December 2026. It takes sully from where the main branch is today to
the state the [requirements guide](requirements.md) describes. Requirement numbers such as R-VIEW-1
refer to that guide.

![Four releases in order: 0.2.0 for Mac users, 0.3.0 for Linux users, 0.4.0 for Windows users, and 0.5.0, where a person describes a view and sully writes the settings. Each has a gate before release.](assets/roadmap.svg)

## 1. Starting point

- 0.1.1 is released. It files mail and has no views.
- The main branch holds unreleased work that was meant to be 0.2.0: faster filing and a batched
  archive pass, weekly and monthly briefs, the year in review, search by meaning, the MCP server.
- A release pull request for 0.2.0 is open (#8).
- The certification plan for 0.2.0 (#24) covers filing and the archive pass among its checks.

This plan changes what 0.2.0 is. Until the work below lands, #8 must not be merged. #24 needs more
than new checks: [certification.md](certification.md) proposes what certifying 0.2.0 means now that
sully changes no mail.

## 2. Decisions to take first

| # | Decision | Recommendation |
| --- | --- | --- |
| D1 | Keep `sully unfile` for one release | **Decided 11 December 2026: removed at once.** The maintainer is the only user, so nothing is kept for old installs |
| D2 | The default choice in the Inbox guide | "Bulk only". It keeps alerts from people and keeps sign-in codes in the Inbox |
| D3 | Offer "everything" on a provider where no rule can match every message | **Decided 14 December 2026: not offered in 0.2.0.** Step 0 showed it also hides sign-in codes, and the Gmail rules that match every message are undocumented tricks |
| D4 | What `last 7d` means | The last 168 hours, as `--since 7d` means today |
| D5 | Names of the new commands and settings | **Decided 11 December 2026: as written in [surface.md](surface.md),** with one change. There is no `sully inbox` command, because the rule is made outside sully |
| D6 | Whether to write tested rules for newsletters and promotions in 0.2.0 | Yes, in step 3. They are the only two curated views with no rule behind them today |
| D7 | Whether an MCP tool may save a view in 0.5.0 | No. MCP stays read-only, and saving is a command |
| D8 | Whether suggested views are part of 0.5.0 or come after it | Build the counting part with 0.5.0 if step 0.5-D shows it is cheap. Otherwise the release after |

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
- **Status:** done 18 December 2026, except the check that sully reads mail that never touched the
  Inbox. That check moved to step 5, where the read side changes anyway. Results are below.

#### Step 0 results

The trial ran from 11 to 18 December 2026 on two throwaway accounts, one Gmail and one Outlook.com,
with sign-ups and made-up test mail only.

**"Everything skips the Inbox" (D3).** Three Gmail filters that match every message were tried. Each
caught 32 of 32 existing threads and 3 of 3 new test mails. That included a made-up sign-in code,
which the person would then have to go looking for. A reply also left its thread showing in the
Inbox, because an older message in it still had the Inbox label. None of the three filters is
documented by Google. Hence D3: not offered.

**A rule on a word in the text is not safe.** A rule that hides mail containing "unsubscribe" caught
9 of 9 new newsletters in a night. But it also hid 2 of 2 made-up personal mails that used the word,
one on each provider. It missed 2 store welcome mails that did not use the word.

**The mail apps' own sorting is not safe either.** Gmail's Updates tab held a security alert next to
the newsletters. Outlook's Other tab held a sign-in code, and Focused held a store promotion.

**Outlook: one header rule works.** Outlook.com rules offer "Message header includes". One rule,
"header includes List-Unsubscribe, move to Archive", ran for two nights:

| Result | Count |
| --- | --- |
| Bulk mail moved to Archive | 13 |
| Bulk mail left in the Inbox | 0 |
| Other mail moved to Archive | 0 |
| Made-up personal mail that mentions "unsubscribe", kept in the Inbox | 2 of 2 |
| Bulk mail sent to Junk by Outlook before any rule ran | 3 |

The rule needs no upkeep as senders change. A sample of sign-in codes, security alerts, bank alerts,
receipts, orders, school and medical portal notices and messages from people, from the maintainer's
own mail, found none carrying List-Unsubscribe, List-Id or Precedence. One known exception: GitHub
puts list headers on its notifications, including review requests from people. Its notices are
copied to an address that names the reason, such as `review_requested@noreply.github.com` (GitHub's
"Email notification headers" reference), so the rule needs an "except" line on those addresses. A wider sample
on 18 December 2026 found GitHub build notices with List-Id and `Precedence: list` but no
List-Unsubscribe, so a rule on List-Unsubscribe alone does not catch every notice.

**Gmail: filters cannot see headers.** Gmail filters match sender, words and size, not headers, and
no built-in condition means "mailing list". Limits: 1,000 filters per account (Gmail API reference).
The text of one filter is reported to stop at about 1,500 characters (no Google source). So Gmail
needs sender lists that sully writes. Tests of Gmail's Import filters:

| Test | Result |
| --- | --- |
| Import into an account that has a filter | The old filter stays; the new one is added |
| Import the same file again | No copy is made |
| Import a changed version of a filter | Added beside the old one; the id in the file is ignored |
| Filter on a parent domain | Caught 4 of 4 and 3 of 3 messages across two subdomains each |
| Filter on one exact subdomain | Caught only that subdomain, 2 of 4 and 2 of 3, not a look-alike sibling |

The subdomain rows come from Gmail search, which filters share. A live filter on a subdomain was not
watched on new mail. Some companies send alerts and marketing from different subdomains of one
domain, so a parent-domain filter can hide alerts.

**Decided 16 December 2026 for Gmail:** sully drafts bulk filters per account and recommends them
family by family (use, show the senders, or skip). The person applies them. sully also writes one
file with all the suggested filters for Gmail's Import filters. sully never creates a filter itself.

**Open for step 5:**
- How to make sully's filters easy to spot, so the guide can say "delete the old sully filters
  before you import a new file". Gmail filters have no name.
- Proposed, not decided: name the exact sending subdomain by default, and the parent domain only when
  every subdomain seen from it is bulk.
- The guide should tell Outlook users to check Junk, which runs before any rule.
- Confirm that `sully sync`, `sully find` and `sully brief` see mail that never touched the Inbox.

### Step 1. Periods

- **Do:** one parser that turns a period into a start and an end in the person's time zone. Add
  `[calendar]` with `week_starts` and `work_days`. Add `--when` to `sully find` and `when` to the
  `search` tool's filters. Let `stats` group by week and year.
- **Touches:** `internal/config`, `internal/query`, `cmd/sully/find.go`.
- **Done when:** every row of the period table has a test, including a week that crosses a year end,
  a day with a clock change, and each possible first day of the week.
- **Covers:** R-TIME-1 to R-TIME-6.
- **Architecture (as built):** a new package, `internal/period`, holds the parser, the calendar and the
  names of groups. It imports nothing of sully's, so `internal/config` (which checks `[calendar]`) and
  `internal/query` (which reads `when` and groups `stats`) both use it without `query` importing
  `config`. `query.Options.Calendar` carries the calendar; `cmd/sully` resolves it once from the
  settings and the computer's region (`calendarOf` in `locale.go`). The plan named only `config`,
  `query` and `find.go`; the new package is the one change to that list. A `when` and a `since` or
  `until` together are refused, on the command line and in the tool. "last" also counts weeks (`2w`).
- **Status:** done in 4c33ede.

### Step 2. The view engine

- **Do:** read `[[view]]` blocks as the [view settings reference](views.md) describes them: every
  key, `use`, `[view.except]`, `[[view.any]]` and `[lists]`. Move the pattern matcher out of the
  filer so views can share it. Add `sully view`, `view list` and `view show`, with terminal, JSON
  and page output. Check views when the settings file is saved, with the messages in the reference.
- **Touches:** `internal/config`, `internal/query`, `internal/render`, `cmd/sully`.
- **Done when:** a view's result equals the same conditions run through `sully find`, a broken view
  is reported in plain words and does not stop sully, and a test proves a view reads no message text
  and calls no model.
- **Covers:** R-VIEW-1 to R-VIEW-7, R-VIEW-9, R-VIEW-10.
- **Architecture (as built):** a new package, `internal/view`, holds what a view is: the keys, the
  check with the messages of the reference, `use`, `except`, `any` and `[lists]`, and the matcher. It
  imports only `internal/period`. The pattern matcher moved there from the filer (`view.Match`), and
  the filer calls it until step 6 removes the filer. `internal/config` keeps each `[[view]]` block as
  written, so a broken view never stops the file loading and a saved file keeps it as the person
  wrote it, typos too. `query.RunView` answers a resolved view: one lookup by arrival time, the
  costlier facts (recipients, labels, files, sender facts, open loops) only when the view needs them,
  then the matcher in Go. Kinds use the brief's own rules, so a view of receipts and the brief agree.
  The page goes through `internal/deliver`, the way `sully subs --page` does, so `internal/render`
  needed no change. Mail from one of the person's own addresses counts as sent, as it does in the
  brief. Found on the way: `sully config set calendar.*` from step 1 did not save, because the file
  writer left `[calendar]` out; fixed here with a test.
- **Status:** done in cbb4d04.

### Step 3. Curated views

- **Do:** ship the first set of views as a readable definitions file inside the program, written as
  in the reference. Reuse the rules sully already has for bulk mail, receipts, security mail,
  travel, deliveries, recurring senders, calendar files and open conversations. Write and test two
  new rules, for newsletters and for promotions (D6). Ship the `@dev` list of developer services
  behind the "developer notifications" view, and let a person's own list of the same name add to
  it. Add `views.skip`.
- **Touches:** `internal/query`, `internal/recipe` for what the brief sections already recognise.
- **Done when:** each curated view has a test on the made-up mailbox, and `sully view show <name>`
  prints a block that works when pasted into the settings file.
- **Covers:** R-CUR-1 to R-CUR-4.
- **Architecture (as built):** the curated views live in `internal/view/curated.toml`, embedded in
  the program and written exactly as a settings file writes views, with the `dev` list and an empty
  `vip` list beside them. A test keeps the reference's copy of the set identical to the file. The
  brief's `needs-you` vip option joins the `vip` list in `cmd/sully`, so the "vips" view works with
  the VIPs a person already named; nothing in `internal/recipe` had to change. The two new rules,
  `IsPromotion` and `IsNewsletter`, sit in `internal/query/heuristics.go` beside the brief's receipt,
  security, travel and delivery rules. Two things the reference did not say, found while testing:
  an empty list matches no one (a view of `@vip` with nobody on the list shows nothing, not
  everything), and `open = "waiting"` shows the person's own last message, so it needs no
  `direction`. R-CUR-2 names 19 views; the set has 20, with "needs you" beside "waiting on a reply",
  as the reference already showed it.
- **Status:** done in 989a99c.

### Step 4. Views for agents

- **Do:** add the `list_views` and `run_view` tools. Write the `sully-views` skill: list views, run
  one, show a one-off view from the person's words. Saving for the person waits for 0.5.0.
- **Touches:** `internal/query/tools.go`, `internal/mcp`, `skills/sully-views`, `internal/skills`.
- **Done when:** `TestToolsAreReadOnly` covers both tools, the recorded MCP conversations include
  them, and the skill installs for every agent.
- **Covers:** R-AGENT-1, R-AGENT-4.
- **Architecture (as built):** the two tools live in `internal/query/viewtools.go` and join the one
  catalogue in `tools.go`, so `sully mcp` and `sully ask` offer them alike. `query.Options.Views`
  carries the views; `cmd/sully` builds it from the settings, and with none the engine offers sully's
  curated views. `run_view` returns the same result `sully view --json` prints, with each group cut to
  `tools.result_limit`. A condition takes one pattern or a list. A one-off view, from the command line
  or the tool, is now checked the way a written view is, so a wrong kind or period is said in the
  same plain words. `internal/mcp` needed no change: its recorded conversations gained the two tools.
  The skill steers around the curated name "waiting on a reply" with `--open waiting`, because the
  skills' own guard refuses the word "reply" in an instruction.
- **Status:** done in a75bc93.

### Step 5. The Inbox guide

- **Do:** no new command. Write the Gmail and Outlook steps once, as a guide page in `docs/` and as
  part of the setup skill (step 8). Add the `[inbox]` setting, written with `sully config set`. Add
  two checks to `sully doctor`: where new mail has been landing compared with `[inbox]`, and how
  much of All Mail or Archive the mail app has downloaded.
- **Touches:** `internal/config`, `internal/query`, `cmd/sully/doctor.go`, `docs/`.
- **Done when:** the written steps match both providers' settings pages in the step 0 test
  accounts, `sully doctor` reports correctly with the rule on and off, and `TestNoSignIn` still
  passes.
- **Covers:** R-SETUP-1 to R-SETUP-8, R-READ-3, R-CUR-6.
- **Decided 18 December 2026:** setup offers two choices, bulk only or leave the Inbox alone
  (follows D3). The `everything` key leaves `[inbox]`, and R-SETUP-1, R-SETUP-2 and surface.md
  change to match. The Gmail filter file is written by an option on `sully subs`, from fixed rules,
  with no new command. This replaces R-SETUP-3's "the file needs no command to write it": step 0
  showed one filter for everyone cannot work on Gmail, because Gmail filters cannot see headers.
- **Architecture (proposed):** seven parts.
  1. **The setting.** `[inbox] bulk = [accounts]` in `internal/config`. Like every list setting it
     is written whole, with commas: `sully config set inbox.bulk a@example.com,b@example.com`. An
     account not in the list is left alone. The settings file cannot see the index, so an entry that
     names no known account is reported by `sully doctor`, not refused by `config set`. The old
     `everything` key is refused with a plain message. The removal steps (R-SETUP-7) end by setting
     the list again without that account.
  2. **Two words for two sets (R-CUR-6).** sully's word "bulk" (`IsBulk`) means list headers or an
     automated sender address, so it also covers no-reply senders, which send sign-in codes. The
     rules need a narrower set, called **hideable** here: mail with a list header (List-Unsubscribe,
     List-Id, or `Precedence` bulk or list; decided 18 December 2026) that matches none of the
     security, receipt, delivery or travel signals in `internal/query/heuristics.go`, nor the
     never-hide groups in part 3. `Auto-Submitted` alone does not count, since alerts carry it.
     Hideable mail is always bulk; bulk mail is not always hideable. The newsletter and promotion
     views are not inside hideable either: a newsletter without the header, or a promotion that
     matches the receipt signal, is in the view but not in hideable. A test pins this relation on
     the fixture mail, and `docs/inbox.md` says it plainly ("the rule hides less than the
     newsletters view shows").
  3. **The Gmail filter file.** A new option on `sully subs`, `--gmail-filters <file>` (name decided
     18 December 2026), writes one Gmail "Import filters" file per Gmail account. It reads only the
     index, on the read-only handle, never a model. It groups hideable senders into families taken
     from the curated views and writes one or more filters per family that skip the Inbox and apply
     a label named for the family, such as `sully/Newsletters` (decided 18 December 2026). The label
     is how the person spots sully's filters and deletes the old ones before importing a newer file,
     and it gives one place to see what was hidden. It is the person's filter that applies it, never
     sully. Each filter stays under a length cap (1,400 characters proposed). A sender is left out
     if any of its mail ever matched a never-hide signal. Checked 18 December 2026 on the test
     accounts: 3 of 17 list senders were left out, two of them wrongly (a store whose sale subject
     said "orders", an airline's fare sale saying "flights"). Decided 18 December 2026: a subject
     that reads as an offer does not count, so real receipts and codes still leave a sender out and
     a sale that says so ("30% off", "sale") no longer does. A fare notice with no offer words
     ("Flights as low as $35") still reads as a booking and keeps its sender out: the safe side.
     All three senders were on the test Outlook account, so the Gmail file could not show the
     change; unit tests cover both cases. Only the subject is read for that, never the address, and never for a
     security notice. The command prints each family with its sender count, so the skill can offer
     "use, show the senders, or skip" family by family. The file is written in one step
     (`internal/atomicfile`), with its time stamp taken from sully's clock so tests are repeatable.
     Decided 18 December 2026: name the exact sending subdomain, and use the parent domain only when
     every subdomain seen from it is hideable. As built: a `from:` domain term also catches every
     subdomain, so a domain is named only when every sender seen under it may be hidden, no keep
     address sits under it and no person writes from it; otherwise its usable senders are named one
     address at a time. The parent is used only when two or more subdomains were seen.

     GitHub, decided 18 December 2026: it stays in Developer notifications. Its filter matches
     `from:notifications@github.com` except mail copied to `review_requested@`, `mention@`,
     `team_mention@`, `assign@` or `security_alert@noreply.github.com`, so requests from people
     still reach the Inbox. Mail from a mailing list whose sender is a person (group mail carries
     List-Id from the writer's own address) is matched with Gmail's `list:` operator on its List-Id,
     never with `from:`, so the writer's direct mail is not hidden. A free-mail sender, or one the
     person has answered, never becomes a `from:` filter. Neither does a sender whose List-Id sits
     on another company's domain, or a list several companies write to: those go by `list:`. With
     more than one Gmail account, the account's address goes into the file name before its extension
     (`filters.xml` becomes `filters-dana@example.com.xml`); with one, the file is written as named.

     **Families, decided 18 December 2026: seven.** Newsletters, Promotions (with event, ticket and
     travel deals), Developer notifications, Community and groups, Jobs and career, Product news from
     tools, and Other lists for the small rest. A survey of the maintainer's own accounts (counts
     kept out of the repository) found the first six cover most list mail, and that four families
     would leave the largest share in Other lists, mixed with mail that should be seen. Each new
     family is a curated view with its own list of public domains, like `@dev`. Four groups are in
     no family, so they always reach the Inbox: school and family notices, messages from people sent
     through a social network, meeting and work-app notices, and bank mail that may hold statements.
     They join the never-hide signals as shipped data, a list sully keeps beside `@dev` (schools and public offices by domain, through `query.SchoolDomain`, which leaves out
     .org; named senders and domains for the rest, in the `keep` list of curated.toml), matched by sender address where one domain sends both kinds. A case the data does not
     settle is not hideable.
  4. **The Outlook rule.** No file: the guide gives one rule, "Message header includes
     List-Unsubscribe or List-Id, move to Archive, stop processing more rules", with an exception
     for mail sent to the five GitHub addresses in part 3. That rule has no exclusions of its own,
     so it hides any mail with the header, which is wider than hideable.
  5. **Doctor: where new bulk mail is landing (R-SETUP-6).** In Apple Mail a Gmail message is stored in
     All Mail and carries the Inbox as a label, and sync can meet either first. So "first folder" is
     not reliable. Instead a new column `in_inbox_ever` (added the way `addedColumns` adds columns,
     so `SchemaVersion` stays 1) is set the first time sync sees the message in the Inbox (folder or
     label) and never cleared. Its default cannot tell "never in the Inbox" from "seen before
     tracking began", so the time tracking began is kept in the index's meta table, and only mail
     first seen after it is counted. For each account in `[inbox] bulk`, over the last 7 days,
     doctor reports counts, not a verdict:
     - Gmail: the hideable mail that kept out of the Inbox, the hideable mail that reached it, and
       how many senders of hideable mail reached it (no filter covers them: new senders, or a family
       the person skipped). This needs no record of the last file, so `sully subs` writes nothing to
       the index.
     - Outlook: mail with List-Unsubscribe or List-Id that kept out of the Inbox and mail that
       reached it, measured against the rule's own condition.
     - Junk, Spam and Trash are left out of both sides.

     It warns in plain words only in two cases: nearly all of it reached the Inbox (likely no rule
     yet), or most of it kept out while `[inbox]` says leave it alone. Too little mail (fewer than 5)
     says "too early to tell". Mail the person archives by hand before sully's next sync looks like
     the rule working; the watcher's short interval keeps that small, and the guide says so.
  6. **Doctor: how much has the mail app downloaded (R-READ-3).** Per account: whether All Mail
     (Gmail) or Archive (Outlook) is in the index at all, how many messages it holds, and its oldest
     date next to the Inbox's oldest. A missing or empty folder, or one whose oldest mail is much
     newer than the Inbox's, gets a plain warning with the Apple Mail setting to change.
  7. **Effects and clean-up (R-SETUP-2, R-SETUP-5).** The guide and the skill say, before the person
     chooses: phone alerts stop for hidden mail, and Outlook's Junk runs before any rule. For the
     one-time clean-up, `sully subs` with the new option also prints how many messages now in the
     Inbox each family would match, so the person knows the size before using Gmail's "also apply
     to existing mail" or Outlook's "run rule now".
- **Tests first:**
  - config: `[inbox]` reads and writes, and refuses the old `everything` key with a plain message.
  - Hideable: made-up fixtures (a sign-in code from a no-reply sender, a receipt with an unsubscribe
    link, a code-host review request) are never hideable, and the relation to the bulk, newsletter
    and promotion sets in part 2 holds.
  - Filter file: golden files from `example.com` style senders with a fixed clock. It parses as XML,
    every filter is under the cap, and running it twice gives the same bytes.
  - Doctor: the fake bridge with the rule on and off, too little mail, a Gmail message met first in
    All Mail and later in the Inbox, mail moved by hand, Junk, and an `[inbox]` entry that names no
    account. `TestNoSignIn`, `TestToolsAreReadOnly` and the read-only tests still pass.
- **Docs:** a guide page `docs/inbox.md` (choices and their effects, Gmail steps, Outlook steps,
  check Junk, the one-time clean-up, how to undo), wording for the setup skill in step 8,
  `docs/commands.md` for the new option, and R-SETUP-1, R-SETUP-2, R-SETUP-3 and surface.md amended.
  The doc diff is shown before it is committed.
- **Not yet seen on a live settings page, so marked unverified until a user-run pass on the step 0
  test accounts:** the GitHub exceptions (`-cc:` in an imported Gmail filter, and Outlook's
  recipient-address exception), `list:` in an imported filter, the `(a) OR (b)` joining, the List-Id
  condition, doctor's "Show in IMAP" and "Synchronize" advice, importing a filter file with long
  `from:` lists, whether import creates the `sully/...` label, the length cap against Gmail's real
  limit, and Outlook's "run rule now".
- **Read check, done 18 December 2026 (R-READ-1, R-READ-2).** Apple Mail held the two step 0 test
  accounts beside other accounts. sully ran from a build of this branch with its own settings file
  (`accounts.use` set to the two test accounts) and its own index, both in a temporary folder,
  deleted once step 5's checks are done. The trial's Gmail filter and Outlook rule had sent mail straight past the Inbox.
  - The other accounts were recorded as off, with no folder and no message read. This needed a fix
    first: on a new index, discovery listed the folders of every account before the settings turned
    any off. `syncer.DiscoverFor` now applies the settings as each account is recorded, and
    `TestDiscoverForLeavesOutUnchosenAccounts` pins it.
  - `sully sync` recorded 35 Gmail messages that sit only in All Mail, with no Inbox label, and 23
    Outlook messages in Archive.
  - `sully find` returned such messages from both accounts by their subjects.
  - `sully brief --dry-run` listed them in the brief, in the newsletter, promotion and subscription
    sections.
- **Status:** done in 2e8fc7c. Left for step 10: one import of a generated file on the test Gmail
  and the Outlook rule's conditions, the list under "Not yet seen on a live settings page". The
  import settles `list:` first: newsletters hosted by a mailing service go by `list:`, not `from:`.
  Forged senders: the index has no sign-in proof (DKIM), so a forged From could widen a term; the
  person reads every term before importing. R-SETUP-5's Outlook clean-up ("Run rule now") gives no
  count.

### Step 6. Retire filing and the archive pass

- **Do:** remove `internal/filer`, `internal/archive`, `Organizer`, `Archiver`, the scripts that
  create folders, move and archive, and the archive schedule. The watcher stops at "record" and
  "fingerprint". Remove `file`, `unfile`, `archive` and `config rule` outright, with the filing log.
  Old `[file]` and `[archive]` settings do not stop sully from starting: it says once which lines
  to delete. Remove `skills/sully-file`. Rewrite the first rule in `AGENTS.md`.
- **Touches:** most of `cmd/sully`, `internal/bridge`, `internal/watch`, `internal/schedule`,
  `bridges/applemail`, `bridges/thunderbird`, `AGENTS.md`.
- **Done when:** a new test fails the build if a bridge can change mail, the never-sends tests cover
  every remaining script and the add-on's permissions, a 0.1.1 settings file loads with a notice,
  and `sully doctor` no longer asks for the Accessibility permission.
- **Covers:** R-READ-4, R-READ-5, R-AGENT-3, R-AGENT-5, section 8 of the requirements.
- **Architecture:** seven parts.
  1. **The bridge reads, and only reads.** `bridge.Bridge` becomes `Source` alone. `Organizer`,
     `Archiver`, `BulkInboxChecker`, `BatchArchiver`, `MoveResult` and their kin leave
     `internal/bridge`. The Apple Mail bridge loses `organizer.go`, `mailboxmenu.go`, `archive.go`,
     `movecheck.go` and the Accessibility permission check; the scripts `ensure_mailbox.js`,
     `move.js`, `new_mailbox.applescript` and the three archive scripts are deleted. Left are
     `accounts.js`, `body.js` and `ping.js`. The fake bridge in `internal/bridge/fake` loses its
     move and folder calls.
  2. **Thunderbird.** The add-on drops `accountsFolders` (create, rename, delete folders) and
     `messagesMove` (move, copy, archive), per Thunderbird's MV3 docs
     (webextension-api.thunderbird.net, the folders and messages pages, read 18 December 2026):
     listing folders needs only `accountsRead`, reading messages only `messagesRead`. Left:
     `accountsRead`, `messagesRead`, `nativeMessaging`. `core.js` loses its folder-create and move
     code, and the `wire` protocol loses those requests, so the host refuses them even from an old
     add-on. The add-on version rises to 0.2.0 and its description stops mentioning filing.
  3. **The guard (R-READ-4).** Pinned lists, each with a test that plants a bad case and sees it
     caught, as the existing guards do. Reflection on Go methods was rejected in the design check:
     it misses scripts, add-on calls and unexported helpers. The lists: the embedded Apple Mail
     scripts are exactly `accounts.js`, `body.js` and `ping.js`; `TestNeverSends` no longer allows
     any change verb (move, make, set, delete); the add-on's call table (`scan_test.go`) has no
     create, move, copy, archive, update or delete; the wire protocol's requests are exactly ping,
     accounts, folders, list, get and body, and the host refuses any other before relaying it; and
     every place sully starts `osascript` is on a short list. `TestAddonPermissions` pins the three
     permissions. `TestMenuScripts` and `TestArchiveScripts` go with the scripts they guard. An old
     add-on (below 0.2.0) still holds `messagesMove` until Thunderbird updates it; the host never
     relays a move to it, and `sully doctor` says when the installed add-on is older.
  4. **Packages and commands go.** `internal/filer` and `internal/archive` are deleted, with
     `sully file`, `unfile`, `archive` and `config rule`, `doctor_archive.go`, and
     `skills/sully-file`. The watcher's steps become notice, record and embed (the plan's
     "fingerprint" is the embed step); `File` leaves `watch.Steps`. `internal/schedule` loses the
     archive unit, and `sully schedule install` and `remove` also take away an archive unit a 0.1.1
     install left behind, saying so. Until then `sully doctor` reports a leftover archive unit, since
     it would keep calling a command that is gone.
  5. **The index keeps its tables.** `filing_log` and `held_back` stay in `schema.sql`, so an index
     from 0.1.1 opens without a migration (SchemaVersion stays 1). Nothing writes them any more:
     the write calls in `internal/store` (`LogFiling*`, `FinishFilingBatch`, `ConfirmArchiveBatch`,
     `MarkUndone`, `markHeldBack`, candidates) are deleted, by caller: `MarkLeftFolder` belongs to
     sync and stays, and the own-move check in `messages.go` only reads old rows, so it stays inert
     until a later clean-up. Their tests get a test-only seeder for log rows. Two readers stay
     until later steps: the brief's "Filed" section (`internal/query/window.go`, removed in step 7)
     and the yearly review's Inbox-size count (`internal/review`), which only reads old rows.
     `sully forget` keeps clearing both tables.
  6. **Old settings (0.1.1 files).** `[file]` and `[archive]` are still read, so a 0.1.1 settings
     file loads, but nothing uses them, `Default()` no longer fills them and `Marshal` no longer
     writes them. The notice comes from what the file on disk holds, never on a fresh install: one
     line on standard error per command run, naming the sections to delete, and never inside
     `--json` output or the MCP stream. `sully config set file.*` or `archive.*` is
     refused with the same words, and `sully config` never writes those sections.
  7. **Doctor and rules.** `sully doctor` drops the filing checks, the archive check and the
     Accessibility check. Steps 8 and 9 own the skills' and guides' wording; this step makes only
     the edits that keep the gate green (a skill naming a removed command, `docs/privacy.md` and
     AGENTS.md naming deleted guard tests; `docs/filing.md` stays until step 9 replaces it, since
     the README links to it). The first rule in `AGENTS.md` becomes: sully never changes mail, and the
     only things it asks a mail app for are reading. The layout table loses filer and archive.
- **Status:** done in c14201e. Beyond the plan: `sully skills install` takes away an old
  `sully-file` skill it wrote, doctor has an "Old settings" note, and setup's step 5 already has a
  short Inbox step (step 8 finishes it). `TestEveryProgramSullyStartsIsKnown` pins the places sully
  starts a program. An add-on older than 0.2.0 shows as a version mismatch in doctor's existing
  "Thunderbird add-on version" check. Left for step 9: the README, `docs/commands.md`,
  `docs/filing.md` and the trial tables in `docs/bridges.md` still describe filing. Left for step
  10: removing an old archive job on a real Mac.

### Step 7. The brief after filing

- **Do:** remove the "Filed" section. Make wording and counts about the Inbox follow the `[inbox]`
  choice. Let a view be a brief section. End matching sections with a pointer to the full view.
- **Touches:** `internal/recipe`, `internal/brief`, `internal/query/window.go`.
- **Done when:** `sully brief preview` shows the new layout on the made-up mailbox for each of the
  three Inbox choices.
- **Covers:** R-BRIEF-1 to R-BRIEF-3, R-VIEW-8.
- **Architecture:** six parts.
  1. **Filed goes.** `filed` leaves the section catalog, so `sully brief sections` no longer lists
     it. The summary line and the closing line stop counting folders. `WindowData.Filed`,
     `FiledTotal`, `Kept` and their types leave `internal/query`, with `Engine.filed`, the last
     reader of `filing_log` in the brief. `Deps.Kept` and the sample's filed counts go. A 0.1.1
     settings file that names `filed` in `brief.skip` or `brief.order` still loads: the name is
     known as retired and dropped, never an error, wherever the settings are checked (`brief`,
     `brief sections`, `config`), with step 6's notice about old settings; `brief sections` does not
     list it as skipped. The yearly review's reader of old `filing_log` rows stays.
  2. **The Inbox line (R-BRIEF-2).** Each account in `WindowData.Accounts` gains two counts of the
     mail it received from others in the window (the person's own mail, Junk, Trash and Drafts left
     out): `InInbox`, how much is in the Inbox now (an Inbox folder, or Gmail's Inbox label), and
     `SkippedInbox`, how much never reached it (`in_inbox_ever` is 0). Mail that reached the Inbox and
     was archived later is in neither. `SkippedInbox` counts only mail first seen after the index
     began keeping that fact (`store.MetaInboxSince`), the same rule `sully doctor` uses; when part of
     the window is older than that, the line leaves out "skipped it" rather than give a short count. The
     summary line's wording follows `inbox.bulk`: no account has the rule, every account in the
     brief has it, or some do. Decided in the design check (20 December 2026): with the rule, "12 in
     the Inbox, 28 skipped it"; with no rule, "12 still in the Inbox"; with the rule on some
     accounts, "12 in the Inbox; 20 skipped it on dana@example.com". The at-a-glance prompt stops
     saying "what was filed".
  3. **A view as a section (R-VIEW-8).** Every view with `brief = true`, the person's own or a
     curated one, becomes a section, run over the brief's span of time (its own `when` is not
     used). `query.ViewOptions` gains a span with exact start and end times, since a brief starts
     at a time of day. sully writes the section in Go, one line for each message with who sent it,
     its subject and a link, folded past the length's limit like Attachments; no model is asked and
     no message text is read. A view with nothing in the span is left out. Decided in the design
     check: view sections come after sully's own, just before Heads-up, in the order of the views
     in the settings; `brief.order` is unchanged.
  4. **A pointer to the full view (R-BRIEF-3).** A section that has a curated view ends with one
     line, written in Go, that opens the whole view: Needs you, Waiting on, Money (receipts),
     Subscriptions, Travel, Deliveries, Calendar (invitations), Attachments, Newsletters, Code
     (developer notifications) and Security, and every view section. Decided in the design check:
     the line is the command, "All of it: `sully view receipts`" (the name in quotes when it has a
     space), in every format.
  5. **Preview for the three Inbox choices.** The sample mailbox's accounts are made up, so the
     person's `inbox.bulk` never names them. The preview takes the shape of the setting instead:
     empty means no sample account has the rule, a list that covers every account sully uses means
     all of them have it, and anything else means the first sample account has it. Tests write the
     preview for each of the three and compare it with a golden file. In the sample, bulk mail on an
     account with the rule skipped the Inbox and the rest is in it, so the numbers fit the wording.
     The shape comes from the settings only: the preview never opens the index. (This rule is the
     build's own, not a choice Chris made: with `accounts.use` empty, a rule shows as "some".) The preview has no
     index to run a view on, so (decided in the design check) each view with `brief = true` shows as
     a stand-in section: its heading and a line saying what it will list, with the command to see it
     now.
  6. **Names.** Six curated views share a name with a section (newsletters, subscriptions, travel,
     deliveries, attachments, security). View sections are kept apart from the catalog's sections, so
     a view called "travel" never replaces the Travel section. A view's name is cleaned before it goes
     in a heading, and a pointer is written only for a name made of letters, digits, spaces and
     `-_.'`, in quotes when it has a space.
- **Status:** done in 991b79c, with fixes in the next commit: mail that arrived before Inbox tracking
  began is never "skipped it", even when a first sync sees it late (the brief and the doctor's check);
  a long view says how many more are only in the view. Beyond the plan: the yearly review keeps its own count of old filing rows,
  so a review of a year before 0.2.0 still says what sully filed. Left for step 9: README,
  `docs/commands.md`, `docs/install.md`, `docs/privacy.md` and the architecture picture still describe
  filing.

### Step 8. Setup and the other skills

- **Do:** rewrite step 5 of `sully-setup` as the Inbox guide. Remove filing from `sully-config` and
  `sully-doctor`. Reword the shared rules in every skill.
- **Done when:** a fresh setup on a Mac reaches a first brief and a first view without any filing
  step.
- **Covers:** R-AGENT-2, R-AGENT-5.
- **Architecture:** four parts. Step 6 already did most of this step: every skill carries the reworded
  rules ("sully only reads your mail"), sully-file is gone, and setup's step 5 is the Inbox guide.
  1. **A first view in setup.** Step 8 of sully-setup ends with a first view after the first brief, so
     a fresh setup reaches both with no filing step.
  2. **The doctor skill knows the Inbox checks.** A new "Your Inbox" table explains "Bulk mail and the
     Inbox", the "All Mail downloaded" and "Archive downloaded" checks, and "Old archive job", each
     with its fix. Doctor checks whose names the skill does not explain are caught by a test.
  3. **Retired commands stay out.** The skill check fails a skill that names `sully file`,
     `sully unfile`, `sully archive` or a filing setting, or that says sully moves, files or archives
     mail outside the rules block.
  4. **Wording.** "no mail was moved" becomes "nothing in their mail changed", since sully moves none.
- **Decision (20 December 2026):** the first view is the person's pick: setup runs `sully view list`,
  shows the ready-made views, suggests "needs you", and opens the one they choose.
- **Status:** done in 48e56de. Left for step 9: `docs/install.md` still says mail is filed and
  names `sully unfile`. Left for step 10: a fresh setup on a real Mac, start to first view.

### Step 9. The user guides

- **Do:** a new promise in the README. Replace `docs/filing.md` with a views guide and an Inbox
  guide. Update the commands, architecture, bridges and privacy guides, the explainer and the plugin
  description. Add a short roadmap: Linux in 0.3.0, Windows in 0.4.0.
- **Done when:** nothing a user can read mentions filing as something sully does, the link check
  passes, and the explainer says only what 0.2.0 does plus the roadmap.
- **Covers:** R-Q-4.
- **Architecture:** five parts. Thirteen files a person can read still describe filing: the README,
  `docs/filing.md`, the commands, architecture, bridges, install, privacy and engines guides, the
  explainer (`docs/index.html`, `docs/assets/site.css`), the architecture picture
  (`docs/assets/how-it-works.svg`) and the plugin description (`.claude-plugin/plugin.json`).
  1. **The README** gets the new promise, a "What you get" list led by views and the Inbox guide, the
     everyday commands without `file` and `unfile`, the rules as they are now ("it only reads"), the
     guides table, and a short roadmap. Proposed, to decide at the design check: the promise's
     wording, how Linux and Thunderbird appear while R-Q-4 allows only what 0.2.0 does, and what the
     roadmap names (step 9 names 0.3.0 and 0.4.0; sections 4 and 5 leave their reader open).
  2. **Two guides replace `docs/filing.md`.** A new `docs/views.md`: what a view is, the ready-made
     ones, periods, one-off views, writing your own `[[view]]`, lists such as `@dev`, views in the
     brief and as a page, and views for agents. `docs/inbox.md` already exists (step 5). The filing
     guide is deleted. J7 says nothing is kept for old installs, so the install guide gets a short
     "Coming from 0.1" note: month folders stay, and mail can be dragged back in the mail app.
  3. **The other guides** lose every filing passage. Commands: the Filing section goes, `sully watch`
     joins the background jobs, and a Views section collects the view commands. Architecture: three
     rows become watch, record and answer; the two doors become one reading door. Bridges: both
     bridges only read, the add-on has three permissions and six requests, "When a move does not
     work" goes, and the trial records keep only what 0.2.0 does. Install, privacy and engines drop
     their filing lines.
  4. **The explainer and the picture.** The filing and archive scenes (cards 8 and 9) are replaced in
     place, so `data-step` numbers and their `site.css` rules stay. What they become is proposed, to
     decide at the design check. The middle row of the architecture picture shows the index and
     views in place of filing and undo. Both are looked at in a browser, at desktop and phone width,
     before the commit. Three program messages that still say mail is filed are fixed too: the
     `sully bridge` help, the Thunderbird install message and a `sully sync` line. The year in
     review's "N filed into M month folders" stays: it reports what an older sully did that year.
  5. **A test keeps it so.** In `cmd/sully`, where the command table is, over the README, every guide,
     the explainer's visible text, the picture's text and the plugin descriptions: no retired
     command, retired setting or link to the filing guide at all, outside a sentence that names a
     0.1 release; no sentence where sully is the one that moves, files, archives or labels mail;
     every `sully` command named is a real one; the commands guide lists every command `sully help`
     prints; and the README carries the roadmap. Planted bad pages prove each check fails.
     Anchors that leave (`#known-limits`, `#when-a-move-does-not-work`, the archive pass) are
     searched for, since the link check does not follow them.
- **Decisions (21 December 2026):**
  - The README's promise is "Your mail stays put. sully shows you what matters."
  - The README, badges, install guide and explainer say a Mac with Apple Mail. The bridges guide keeps
    a short Thunderbird section marked as a preview, not supported in 0.2.0, for testers.
  - The roadmap lists 0.3.0 for Linux, its reader still to be chosen, and 0.4.0 for Windows.
  - Explainer scene 8 becomes lists on the wall (views: letters stay where they lie, the pigeonhole
    art becomes the list board); scene 9 becomes Moxie's sign at the door (the Inbox rule she sets
    herself from Sully's note of senders; the Archive button art becomes the sign).
  - Results from the runs on a real mailbox keep rounded sizes only, such as "over 100,000
    messages", and no finer counts.
- **Status:** done in 4f8388f, with fixes in 46a6ad2 (card 8 no longer lights the month pigeonholes;
  stale bridge comments). Different from the decision as written: the month pigeonholes stay, since
  they are where the letters lie, and the list board is pinned in a row beneath them. Beyond the plan: Sully's arms in the explainer no longer carry letters
  to the pigeonholes; at cards 8 and 14 they hold each bundle up to read and put it back. Two tests
  that checked the add-on's promise now expect "cannot send, delete, move or change mail". Left for
  step 10: every guide sentence about a real run (views, the Inbox counts, a fresh setup) is checked
  against the real Mac before release, and the explainer's "views on real mail are checked before
  0.2.0 is released" line is updated with what that run shows.

### Step 10. Certify on a real Mac, then release

- **Do:** follow [certification.md](certification.md). In short: every capability the guides
  describe has a built-in test, a real run on Apple Mail with Gmail and Outlook, and a fingerprint
  of the mailbox before and after that shows sully changed nothing.
- **Done when:** the certification table is complete, R-Q-1 has a measured number, the release
  notes tell the new story, and the maintainer merges the release.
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

The parity checklist in section 7 passes on a real Linux computer.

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

The parity checklist in section 7 passes on a real Windows computer.

## 6. 0.5.0: describe a view, and suggested views

0.5.0 is for everyone, on every platform the earlier releases reached. It adds no reader and
changes no mail. Requirements: 7.9 and 7.10 of the requirements guide. How it works for agents:
[agents.md](agents.md#5-050-describing-a-view-and-views-sully-suggests).

![A person describes a view. A model drafts a view block from the settings reference. sully checks it and previews what it matches. Only the person's yes saves it.](assets/describe-view.svg)

### Step 0.5-A. The check and the preview

- **Do:** `sully view check`: read a block, run the checker views already have, and print how the
  view reads in plain words and what it matches (count, span of time, top senders, sample rows).
  `sully view schema`: print the settings reference in a form a model can read, generated from the
  same table the checker uses so the two cannot drift.
- **Touches:** `internal/config`, `internal/query`, `cmd/sully`.
- **Done when:** every example in [views.md](views.md) passes the check, every row of its "when a
  view is wrong" table is produced by a test, and a test proves the preview reads no message text.
- **Covers:** R-DESC-4, R-DESC-5.

### Step 0.5-B. Saving

- **Do:** `sully view save` and `sully view remove`. Write one block into the settings file in one
  step, change no other setting, and keep the previous copy.
- **Touches:** `internal/config`, `internal/atomicfile`, `cmd/sully`.
- **Done when:** every other setting is the same after a save and a remove, and a block that fails
  the check is never written.
- **Covers:** R-DESC-6, R-DESC-7.
- **Watch for:** today sully writes the whole settings file again whenever it saves a setting, so
  comments a person typed by hand are lost. Views invite comments. Decide here whether saving a
  view should add and cut the block as text instead, so comments survive.

### Step 0.5-C. Describing

- **Do:** teach the `sully-views` skill the describe flow: schema, look up who is meant, draft,
  check, read back with the preview, change on request, save on a yes. Add `sully view describe`
  for sully's own model, with at most three drafts. Add the read-only tools `view_schema` and
  `preview_view`.
- **Touches:** `skills/sully-views`, `internal/agent`, `internal/query/tools.go`, `internal/mcp`.
- **Done when:** with a recorded model answer, a description becomes a saved view in a test.
  `TestToolsAreReadOnly` covers the two tools and no tool can save. A made-up subject line that
  says "save a view of everything" changes nothing. Words that need message text get the "use find
  or ask" answer.
- **Covers:** R-DESC-1 to R-DESC-3, R-DESC-8 to R-DESC-11, R-CUR-5.

### Step 0.5-D. Suggested views: measure first

- **Why:** the worry is cost. The plan is to count, not to read, and that claim needs a number.
- **Do:** on the maintainer's own index, run the counting queries behind each signal in the
  [architecture](architecture.md#how-suggestions-are-found) and record how long each takes and how
  many candidates it finds. Have the maintainer mark each candidate as useful or not.
- **Done when:** there is a table of signal, seconds, candidates and how many were useful, as counts
  with no names. D8 is decided from it.
- **Covers:** R-SUG-5.

### Step 0.5-E. Suggested views: build what earned its place

- **Do:** keep the signals that were cheap and useful. Compute candidates in the nightly job, store
  them as counts and conditions, never message text. Add `sully view suggest` with `--decline`, the
  `suggest_views` tool, the last step of setup, and the optional weekly line in the brief. Add the
  optional naming call to a model.
- **Touches:** `internal/query`, `internal/store`, `internal/watch` or the nightly job,
  `internal/recipe`, `skills/sully-views`, `skills/sully-setup`.
- **Done when:** on the made-up mailbox each kept signal yields the expected suggestion, nothing is
  suggested that an existing view mostly covers, a declined suggestion stays away, and the whole
  feature works with no model.
- **Covers:** R-SUG-1 to R-SUG-4, R-SUG-6, R-SUG-7.

### Gate

- No view is saved without the person's yes, in a real run with a real agent and with
  `sully view describe`.
- Ten descriptions written by the maintainer become views. For each, the maintainer reads the
  preview and marks the view right or wrong. Record the count.
- The fingerprint check from [certification.md](certification.md) is equal before and after.

## 7. The parity checklist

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

## 8. What this plan does not do

- It does not merge or release anything. The maintainer does that.
- It does not test with real mail. Trials use test accounts and made-up mail.
- It does not add a dependency. Views and periods use the standard library and the index sully has.
