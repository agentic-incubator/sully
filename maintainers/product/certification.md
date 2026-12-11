# sully: what certifying 0.2.0 means now

Status: proposed, written 11 December 2026. It replaces the gap list in the certification plan
(issue #24), which was written when 0.2.0 still filed and archived mail. Requirement numbers refer
to the [requirements guide](requirements.md).

## 1. Why the old plan no longer fits

The old plan had eleven gaps. Its hardest ones were about changing mail: the batched archive pass,
Outlook filing and undo, and the scheduled archive job. Its hard rules existed to keep those tests
from touching real mail: a filing rule limited to test subjects, a settings backup, stop at the
first surprise.

0.2.0 no longer changes mail, so those gaps disappear and the question changes. It used to be
"did sully move the right messages and nothing else". It is now three questions:

1. **Does sully see all the mail,** wherever the provider's rule put it?
2. **Does every view, period and brief show the right mail?**
3. **Can we show that sully changed nothing?**

## 2. The rule for the release

Unchanged from the maintainer's rule for 0.2.0, restated for the new scope:

> A capability ships in 0.2.0 only if it has a passing check at each level that applies to it.
> Anything else is listed on the roadmap and is not described as working.

## 3. Three levels of proof

| Level | What it is | Where it runs | What it proves |
| --- | --- | --- | --- |
| A. Built-in tests | `go test`, against the made-up mailboxes and the in-memory mail client | Every pull request | The rule is right on known mail. Also the limits: read-only tools, no sign-in, no way to change mail |
| B. A real run | The same commands on the maintainer's Mac, Apple Mail, one Gmail and one Outlook account | By hand, before release | It works on real mail at real size, with real permissions |
| C. Nothing changed | A fingerprint of the mailbox taken before and after the real run | With every level B run | sully left the mail exactly as it found it |

Level C is new and is the heart of the change. The fingerprint is read from Apple Mail's own index,
read-only, per account: how many messages are in each folder, how many are unread, how many are
flagged, and how many carry each label. Two fingerprints taken around a run must be equal, apart
from mail that arrived during the run, which is counted separately. The fingerprint holds counts
only, so it is safe to keep.

## 4. What leaves the plan

| Old gap | Why it leaves |
| --- | --- |
| 1. Batched archive and the faster lookup | The archive pass is removed |
| 2. Outlook filing and undo | Filing and `sully unfile` are removed |
| 3. The scheduled archive job | The job is removed |
| The test-only filing rule, and restoring it afterwards | sully cannot file, so there is nothing to limit |

## 5. What stays

| Old gap | Still needed because |
| --- | --- |
| 4. The watcher, brief and embed jobs fire on time by themselves | Unchanged capability. The watcher is simpler, and still must survive a restart |
| 5. A real agent over MCP | Unchanged, and it gains the two view tools |
| 6. Obsidian and Notion delivery, and the guide for them | Unchanged |
| 7. The Claude Code engine and OpenRouter, and their refusal when local-only is on | Unchanged |
| 8. LM Studio and llama.cpp | Unchanged |
| 9. Older macOS versions | Unchanged. Run the checks there, or say which version was used |
| 10 and 11. A fresh install from the real release | Unchanged, after release |

The docs split by audience and the explainer clean-up in the old plan also stay. The explainer needs
more than a clean-up now: its filing and archive scenes describe things 0.2.0 will not do.

## 6. What is new

Each row is one check. "Level" says which proofs it needs.

### Seeing all the mail

| # | Check | Level | Passes when |
| --- | --- | --- | --- |
| N1 | Mail that never touched the Inbox is indexed, on Gmail with a bulk-only rule | A, B, C | Test messages that skipped the Inbox appear in `sully find` within the watcher's interval |
| N2 | The same on Outlook, where the rule moves mail to the Archive folder | A, B, C | As N1 |
| N3 | "Everything skips", on each provider where a rule for it exists | B, C | As N1, for mail from a person. If no rule exists on a provider, the guide must not offer it there |
| N4 | The brief includes mail that skipped the Inbox | A, B | A brief written after N1 and N2 lists the test messages in the right sections |
| N5 | `sully doctor` says how much of All Mail or Archive the mail app has downloaded | A, B | The number matches a count taken by hand in Mail, per account |
| N6 | `sully doctor` says whether new mail is landing where the recorded choice says it should | A, B | It reports correctly with the rule on, and again after the rule is switched off |

### Showing the right mail

| # | Check | Level | Passes when |
| --- | --- | --- | --- |
| N7 | Every period in the period table | A, B | Level A: each gives the right start and end, including a week with a clock change. Level B: three periods are checked against a count taken by hand |
| N8 | The week start and the work week follow `[calendar]` | A, B | Changing `week_starts` moves the same message between weeks as expected |
| N9 | Every curated view | A, B | Level A: each returns exactly the expected made-up messages. Level B: each returns mail, and a sample of 20 rows per view is read by the maintainer and counted as right or wrong |
| N10 | A view of your own, with `use`, `except`, `any` and a named list | A, B | The examples in [views.md](views.md) load and return what they describe |
| N11 | A broken view | A | Each message in the "when a view is wrong" table appears, and sully still starts |
| N12 | A view agrees with `sully find` | A | The same conditions through both give the same messages |
| N13 | Speed | B | A view over the maintainer's full index is timed. The target is under one second at 200,000 messages. Record the number whatever it is |
| N14 | Every row opens | B | `sully open` on rows from three views opens the right message in Mail |
| N15 | The agent tools `list_views` and `run_view` | A, B | Covered by the read-only test, and used by a real agent in the old gap 5 |

### Changing nothing

| # | Check | Level | Passes when |
| --- | --- | --- | --- |
| N16 | The fingerprint is equal around the whole real run | C | Equal, apart from mail that arrived |
| N17 | The bridge has no way to change mail | A | A test fails the build if the bridge contract gains a method that changes mail, or a script or add-on call does |
| N18 | Accessibility is no longer asked for | A, B | `sully doctor` is green on a Mac where sully has no Accessibility permission |
| N19 | The removed commands are gone | A | `sully file`, `unfile`, `archive` and `config rule` are unknown commands, and no skill mentions them |
| N20 | Old filing settings do not break startup | A | A settings file with `[file]` and `[archive]` loads, with one plain message naming the lines to delete |

## 7. Hard rules for a real run

Shorter than before, because the risk is smaller.

- sully cannot change mail, so a real run may read the maintainer's real accounts. **Reports hold
  counts only:** no names, addresses, subjects, folder names or amounts leave the private audit
  folder, and nothing real is committed.
- **The provider rule is the one thing that changes mail, and the maintainer makes it by hand.**
  For the first runs, scope it to test mail: a rule that makes only subjects starting with
  `SULLY-TEST` skip the Inbox. Widen it to bulk mail, or to everything, only on purpose.
- Test messages are sent by the maintainer, not by an agent. sully never sends.
- Take the fingerprint before the first command and after the last. If they differ in any way that
  arriving mail does not explain, stop and keep both.
- Do not skip or disable a test to get green. Do not merge or release. The maintainer merges.

## 8. The harness

The old plan proposed `tools/certify`. It is still worth having, and it becomes simpler: it has no
filing rule to install and no settings to restore.

- `certify fingerprint` writes the counts-only fingerprint for level C.
- `certify run` runs the level B checks that need no person, reads sully's `--json` output, and
  writes a counts-only report.
- Checks that need a person (send a test message, look at a page, read 20 rows) print a short
  numbered list and wait.
- Its own logic is tested against the in-memory mail client in every pull request. Real runs never
  happen there.

## 9. What "certified" looks like

One table in `maintainers/certification.md`, one row per capability the user guides describe:

| Capability | A | B | C | macOS | Date | Result |
| --- | --- | --- | --- | --- | --- | --- |
| Mail outside the Inbox is seen, Gmail, bulk only | pass | pass | pass | 27 | 2026-12-14 | 12 of 12 seen within 60 seconds |

(The row above is an example of the form, not a result.)

0.2.0 is certified when every row is "pass" at every level that applies, or the capability has
moved to the roadmap and out of the user guides.

## 10. The release itself

Two things about the open release pull request (#8) need a decision before it is merged:

- **Its notes tell the old story.** They list the Gmail archive pass and faster filing as new in
  0.2.0, and 0.2.0 will ship neither. The notes should say what a person gets: views, the Inbox
  guide, and that sully no longer moves mail. The lines for work that was built and then removed can
  be hidden the same way one line was hidden before.
- **It must wait** for the view work to land and for the table in section 9 to be complete.

## 11. What happens to issue #24

Rewrite it from this document rather than patching it, and keep it self-contained so an agent can
follow it alone: situation, opportunity, impact, then the steps. Its machine table, its docs split
and its explainer rule carry over. Its gap list is replaced by sections 5 and 6 here.
