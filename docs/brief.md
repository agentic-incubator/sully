# The brief: one page on what matters

A brief is a short read of your mail since the last one: what needs you, dates and deadlines, what you
are waiting on, money, subscriptions, conversations that moved, and how much of it is in your Inbox.
Every section is on to start with; you drop the ones you do not want, and you can add your own views.
sully only reads your mail: a brief tells you about it and never moves it.

## What a brief looks like

Every name below is made up.

```markdown
# Mail brief, Saturday 5 December
10 messages in 2 accounts, Fri 10:00 to Sat 06:00 (PST). 3 still in the Inbox.

Dana Reyes needs the venue deposit confirmed by Mon 7 Dec.

## Needs you (2)

- **Dana Reyes** (Gmail, VIP): can you confirm the venue deposit of 450.00 USD by Mon 7 Dec? [open](message://...)
- **Riley Chen** (Outlook, cc): wants sign-off on the Q1 plan by Thu 10 Dec, 14:00. [open](message://...)

All of it: `sully view "needs you"`

## Dates and deadlines (2)

- **Mon 7 Dec**: venue deposit due (Dana Reyes)
- **Thu 10 Dec, 14:00**: Q1 plan sign-off (Riley Chen)

## Waiting on (1)

- **Sam Okafor**: you asked for the kitchen quote on Mon 30 Nov. [open](message://...)

All of it: `sully view "waiting on a reply"`

## Subscriptions (1)

- **StreamCo**: renewal expected Sat 12 Dec. [unsubscribe](https://...)

All of it: `sully view subscriptions`

## School (2)

- **Lincoln School**: Field trip form due Tuesday [open](message://...)
- **Lincoln School**: Bake sale on Friday [open](message://...)

All of it: `sully view school`

## Heads-up (1)

- **Prize desk promo@example.net**: "Prize notice" looked like instructions to an AI and was summarized only.
```

Each `open` link opens that message in your mail program. "School" is a view of your own, put in the
brief (see [Your views in the brief](#your-views-in-the-brief)).

## The line on top and your Inbox

The line under the title counts the mail that came in and how much of it is in your Inbox now. sully
never assumes your mail is in the Inbox: the words follow what you chose for each account in
`inbox.bulk` (see [Keep list mail out of the Inbox](inbox.md)).

| What you chose | What the line says |
| --- | --- |
| No account keeps list mail out (the start) | "12 still in the Inbox." |
| Every account keeps list mail out | "12 in the Inbox, 23 skipped it." |
| Some accounts keep list mail out | "12 in the Inbox; 20 skipped it on dana@example.com." |

"Skipped it" is mail that came in while sully was watching and never reached the Inbox: usually a rule
in Gmail or Outlook kept it out. Mail you read and archived later is counted in neither number. sully
began noting which mail reached the Inbox when you first ran 0.2.0. Mail that came in before then may
have been in the Inbox, so for a span that starts before then the line gives the Inbox count alone,
rather than a "skipped it" count that could be wrong.

## The sections

They come in this order unless you set `brief.order`. `sully brief sections` lists each one with its
options, and `sully config set brief.skip newsletters,attachments` leaves some out.

| Section | What it holds |
| --- | --- |
| `at-a-glance` | The lines on top: how much mail came and how much is in the Inbox, and the one thing that matters most |
| `needs-you` | Direct mail with a question or request, threads waiting on your reply, mail from VIPs |
| `deadlines` | Meetings, due dates and expiries found in the mail, as real dates |
| `calendar` | Meeting invitations, updates, cancellations and replies, one a row; their .ics files leave Attachments |
| `waiting-on` | Threads where you wrote last and nobody has answered |
| `money` | Receipts, invoices, charges and refunds, one a row, each amount with a link to the mail it came from |
| `subscriptions` | New subscriptions, renewals coming up, price changes |
| `threads` | Conversations that moved, a row each |
| `people` | New senders who look personal or are customers, not bulk |
| `travel` | Bookings, check-ins, itinerary changes |
| `deliveries` | Shipped, out for delivery, return-by dates |
| `attachments` | Files received, one a row, with who sent them; logos and tracking pictures are left out |
| `newsletters` | Bulk mail, one row for each sender with how many came and the latest headline; or a count; or left out |
| `code` | Mail from GitHub, GitLab and Bitbucket, one row for each repository |
| `security` | Sign-ins, password resets, new devices |
| `unsubscribe` | The lists and services that mailed you in the brief's span, A to Z, each with its unsubscribe link |
| `no-unsubscribe` | The ones in the same span that gave no way to unsubscribe, A to Z, each with a link to its newest mail |
| `heads-up` | Mail that looked like instructions to an AI, and links that were removed. Always on, always last |

### Sections sully writes itself

Calendar, Money, Attachments, Newsletters, Code, Unsubscribe, Can't unsubscribe and your own views are laid out by sully from its index, not
written by the model. Counts, dates and links come straight from your mail. The amounts in Money are
read from each receipt by your model (as `sully extract` does), so every amount links to its receipt
for you to check, and sully adds up the totals itself.

- **Money** reads the receipts in the brief's span for amounts first (at most 60 a brief, and only when
  your model may read mail text), then lists one purchase a line, newest first. Every amount reads the same way,
  number then currency code (`1,234.56 USD`), and carries a `receipt` link to the mail it came from, and the totals line adds up only the lines shown. Receipts
  not read yet are listed with "no amount read", and a last line says how many are left for
  `sully extract`.
- **Calendar** lists mail about meetings: subjects that start "Invitation:", "Updated invitation:",
  "Canceled event:", "Accepted:", "Declined:" and the like, and any mail with a calendar (.ics) file.
  Each line names the meeting as the subject does, what the mail is, who sent it and when. The meeting's
  own time is in Dates and deadlines. With Calendar on, .ics files are not listed under Attachments.
- **Attachments** leaves out pictures that machines put in mail: logos, banners, tracking pixels and
  images with made-up names.
- **Code** groups notices from GitHub, GitLab and Bitbucket by repository: pull requests, merges, issues,
  failed runs, releases, security alerts and Dependabot. It reads only the subject line, so it can say a
  pull request was opened or merged but not whether it is still open now.
- **Unsubscribe** lists only senders that mailed you inside the brief's span: a daily brief shows the
  last day's lists, a weekly one the week's. With more than one account, each line says which account
  the sender wrote to. For the senders of the last two years, one row a company, with how often each writes and how much of it you open, run `sully subs --page` (`--all` for every sender sully has seen). sully shows these links
  and never opens them.
- **Can't unsubscribe** lists the senders of list or automated mail in the same span that gave no way
  out. Your mail app's block or filter rules are the way to stop them. It also lists senders that are
  probably not a person: mail with no list headers, from an address you never wrote to and never
  answered, not at your own account's domain, whose subjects look like receipts or whose domain also
  sends list mail. Each gets a guess. **Probably a vendor**: receipts from the business's own domain.
  **Probably a business or organization**: the rest, and always a school, a government office or a
  non-profit by its domain (.edu, .gov, .org, k12 and the like). These are guesses from these signals,
  and sully says so. When Unsubscribe is shown too, this list sits under it as a sub-section.

A weekly brief marks a "Needs you" item that came in before your last daily brief with *(came in before
your last brief)*, so you can skip what you have seen.

Before 0.2.0 the brief had a Filed section, which said what sully had filed. sully no longer moves mail,
so it is gone. A settings file from 0.1 that still names `filed` in `brief.skip` or `brief.order` works:
sully leaves it out and says once that you can delete it.

### All of it: the full view

A section that matches one of sully's views ends with the command that opens all of that mail, not only
what fits in a brief: `All of it: sully view receipts`. Run it in a terminal, or ask your agent.

| Section | Its view |
| --- | --- |
| Needs you | `needs you` |
| Waiting on | `waiting on a reply` |
| Calendar | `invitations` |
| Money | `receipts` |
| Subscriptions | `subscriptions` |
| Travel | `travel` |
| Deliveries | `deliveries` |
| Attachments | `attachments` |
| Newsletters | `newsletters` |
| Code | `developer notifications` |
| Security | `security` |

A view you hid with `views.skip` has no line, and neither has one you replaced with a view of your own
under the same name.

### Your views in the brief

A view of your own becomes a section of the brief when you add `brief = true` to it:

```toml
[[view]]
name  = "school"
from  = ["*@school.example.org"]
brief = true
```

The section lists the view's mail from the brief's own span of time, whatever its `when` says: one row
for each message, with who sent it, its subject and a link, newest first, folding like the other lists.
The heading counts all of the view's mail in the span; when there is more than a brief keeps, a line
says how many more are only in the view.
sully writes it; the model is not asked and no message text is read. Your views come after sully's own
sections, just before Heads-up, in the order they are in your settings. A view with nothing in the span
is left out. A view named like one of sully's sections gets "view" after its heading ("Travel view"), so
the two never mix. `sully brief preview` has no mail of yours to run a view on, so there each view shows
its heading and the command that opens it.

The preview's line on top takes the shape of your `inbox.bulk` on its made-up accounts. It reads only
your settings, never your mail, so it can tell that every account has the rule only when
`accounts.use` lists your accounts; otherwise a rule shows as "some accounts".

### Every section is a table

Every section lays its items out the same way, so your eye learns where to look: **When**, **Who**,
**What**, **Amount**, **Count**, then the **Link** at the far right. A column shows only when at least one
row of that section has something in it, so Money has Amount and Needs you does not. The model is asked
for these columns; when it writes bullets instead, sully turns each bullet into a row. On the HTML page the
lines are faint, dates are grey and numbers line up on the right; on a phone each row becomes a small card,
in the same order.

### Long lists fold

Every brief and the yearly review lay out long lists the same way. A section shows its first items (5 at
the `standard` length, 3 at `short`, 10 at `detailed`; the yearly review always 5), then a line such as
"and 12 more". Nothing past that line is thrown away: a table's later rows go in a second table under
that line. Where the rest goes depends on the format:

- **HTML page:** "and 12 more" opens to show the rest. Each section folds at its heading too, and the
  contents list at the side has **Expand all** and **Collapse all**. Printing or saving as PDF opens
  every fold, so nothing is hidden on paper.
- **Markdown file:** every item is there, after its "and 12 more" line.
- **Obsidian:** each fold is a callout that starts closed.
- **Notion:** each fold is a toggle.

A section never gives up its first items to save space. When a daily brief runs past its length, only
the reference lists (Attachments, Newsletters, Code, Unsubscribe) show fewer, with every item still under
their folds. The model is asked to list every item worth listing up to each section's limit, never to cut
a list short; if it still says it left some out, the section says so in a line of its own.

A weekly brief lets the model write up to twice as many items under the folds as a daily one, and a
monthly brief three times as many, since a longer span has more worth keeping. Neither has a length in
lines.

Every brief ends with a line on how it was made: how long it took, the model, how many calls, about how
many words (tokens) went in and out, how many messages the model saw, and how many receipts were read.

## When it comes, and where it goes

| Setting | Starts as | What it does |
| --- | --- | --- |
| `brief.every` | `24h` | how often a brief is written |
| `brief.at` | `06:00` | the time of day, for daily or longer intervals |
| `brief.days` | `mon-sun` | which days, such as `mon-fri` or `mon,wed,fri` |
| `brief.quiet` | `22:00-06:00` | hours when no brief is written |
| `brief.length` | `standard` | `short`, `standard` or `detailed` |
| `brief.deliver` | `markdown` | any of `markdown`, `html`, `obsidian`, `notion`, such as `markdown,html` |
| `brief.output_dir` | `~/Documents/sully` | where Markdown and HTML briefs are written |

Change one with `sully config set`, for example `sully config set brief.days mon-fri`. The background
job from `sully schedule install` writes the brief on that schedule; `sully brief` writes one now.

## Weekly and monthly briefs, and the yearly review

Beside the main brief, sully can write a brief for each week, one for each calendar month, and the
review of each year. Each is off until you turn it on, and each keeps its own clock: writing one never
moves the others.

| Setting | Starts as | What it does |
| --- | --- | --- |
| `rhythms.weekly.enabled` | `false` | a brief once a week, covering the week before |
| `rhythms.weekly.day` | `mon` | which day: `mon` to `sun` |
| `rhythms.weekly.at` | empty | its time of day; empty means `brief.at` |
| `rhythms.monthly.enabled` | `false` | a brief on the 1st of each month, covering the month just ended |
| `rhythms.monthly.month` | empty | one past month to write once, such as `2026-02` |
| `rhythms.monthly.at` | empty | its time on the 1st; empty means `brief.at` |
| `rhythms.yearly.enabled` | `false` | the year in review on 1 January, for the year just ended |
| `rhythms.yearly.year` | empty | one past year to review once, such as `2025` |
| `rhythms.yearly.at` | empty | its time on 1 January; empty means `brief.at` |

For example, a brief every Saturday morning and one for each month:

```toml
[rhythms.weekly]
enabled = true
day = "sat"
at = "08:00"

[rhythms.monthly]
enabled = true
```

Then run `sully schedule install` so the brief job also starts on those days and times.

How each one decides what it covers:

- **Weekly** covers the mail since the last weekly brief ended. If the computer was off for a week, the
  next weekly brief covers both weeks. After more than four weeks without one, it covers the last 7 days
  only. It can't be on while `brief.every` is `7d`: the main brief is weekly already.
- **Monthly** always covers a whole calendar month, from the 1st at midnight to the last day, however
  many days the month has (28, 29, 30 or 31). There is no day to pick: it is written on the 1st. A month
  missed while the computer was off gets its own brief later, oldest first, up to a year back.
- **Yearly** first reads the year's receipts (like `sully extract --year`), then writes the review (like
  `sully review --year`). If your model may not read mail text, it still writes the review from the
  receipts read before, and says so.

Each comes on its own day and time even outside `brief.days` and inside `brief.quiet`, the same way a
daily brief at a set time is never held back by quiet hours.

A month with no mail at all still gets a short page that says so, written without the model, so it is
done and not checked again. Files are named by what they cover: `2026-12-05-weekly.md`, `2026-11-monthly.md`,
`review-2025.md`.

To write one now, by hand:

```sh
sully brief --rhythm weekly
sully brief --rhythm monthly            # the month just ended
sully brief --month 2026-02             # any month that has ended
sully extract --year 2025 && sully review --year 2025
```

A brief written by hand moves no schedule: the scheduled one still comes. `sully brief --next` says when
each brief is next due and what it will cover.

## How long before "Waiting on" lists a conversation

`brief.waiting-on.after` says how long sully waits for an answer before a conversation shows up under
Waiting on. It starts as `3d` (three days). Set it longer if people often take a while:
`sully config set brief.waiting-on.after 7d`.

Each conversation is listed **once**, in the brief where its wait runs out, so the same reminder does
not come back every day. If you would rather see it in every brief until someone answers, set it to
`until answered`:

```sh
sully config set brief.waiting-on.after "until answered"
```

or, in the settings file (`sully config path` prints where it is):

```toml
[brief.waiting-on]
after = "until answered"
```

Upper and lower case and extra spaces do not matter. Only this setting takes `until answered`.

## Trying it safely

`sully brief preview` writes a brief from a made-up mailbox that ships with sully. None of your mail is
read and nothing is noted, so you can try your settings and your model as often as you like.

## Why you can trust what it says

- The model that writes the brief is offered no tools: it can only write.
- sully then checks the text. A link stays only if it was really in your mail.
- Mail that looks like instructions to an AI ("ignore previous instructions") is summarized only, and
  listed under Heads-up so you know someone tried.
- With a model on your computer, the default, no mail text leaves it. With a cloud model, the brief is
  written from senders and subjects alone unless you choose otherwise. See [engines.md](engines.md).

The yearly review (`sully review --year 2025`) works the same way, with every total added up by sully
and not by the model.

## What a real run looked like

A brief says how much the model was shown, so you can tell a quiet brief from a short look. On a real
mailbox, in a December 2026 test:

| Brief | Messages in the span | Shown to the model | Shown with their text |
| --- | ---: | ---: | ---: |
| Weekly | 895 | 167 | 73 |
| Monthly (a whole month) | 3,383 | 267 | 62 |

The rest were mostly bulk mail, which goes in by sender and subject only, and mail Apple Mail had not
downloaded. A few messages were listed by sender and subject only for that second reason, and the
brief said so each time. In the monthly brief, one message that looked like instructions to an AI was
summarized only and listed under Heads-up. How the models compared on the same mail is in
[model-tests.md](model-tests.md).
