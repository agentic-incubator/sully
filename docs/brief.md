# The brief: one page on what matters

A brief is a short read of your mail since the last one: what needs you, dates and deadlines, what you
are waiting on, money, subscriptions, conversations that moved, and what was filed. Every section is on
to start with; you drop the ones you do not want.

## What a brief looks like

Every name below is made up.

```markdown
# Mail brief, Saturday 5 December
10 messages in 2 accounts, Fri 10:00 to Sat 06:00 (PST). 6 filed into 2026/12.

Dana Reyes needs the venue deposit confirmed by Mon 7 Dec.

## Needs you (2)

- **Dana Reyes** (Gmail, VIP): can you confirm the venue deposit of $450.00 by Mon 7 Dec? [open](message://...)
- **Riley Chen** (Outlook, cc): wants sign-off on the Q1 plan by Thu 10 Dec, 14:00. [open](message://...)

## Dates and deadlines (2)

- **Mon 7 Dec**: venue deposit due (Dana Reyes)
- **Thu 10 Dec, 14:00**: Q1 plan sign-off (Riley Chen)

## Waiting on (1)

- **Sam Okafor**: you asked for the kitchen quote on Mon 30 Nov. [open](message://...)

## Subscriptions (1)

- **StreamCo**: renewal expected Sat 12 Dec. [unsubscribe](https://...)

## Heads-up (1)

- **Prize desk promo@example.net**: "Prize notice" looked like instructions to an AI and was summarized only.

*Filed: 6 into 2026/12.*
```

Each `open` link opens that message in your mail program.

## The sections

They come in this order unless you set `brief.order`. `sully brief sections` lists each one with its
options, and `sully config set brief.skip newsletters,attachments` leaves some out.

| Section | What it holds |
| --- | --- |
| `at-a-glance` | Three lines on top: counts, the one thing that matters most, what was filed |
| `needs-you` | Direct mail with a question or request, threads waiting on your reply, mail from VIPs |
| `deadlines` | Meetings, due dates and expiries found in the mail, as real dates |
| `waiting-on` | Threads where you wrote last and nobody has answered |
| `money` | Receipts, invoices, charges and refunds with amounts |
| `subscriptions` | New subscriptions, renewals coming up, price changes |
| `threads` | Conversations that moved, a line each |
| `people` | New senders who look personal or are customers, not bulk |
| `travel` | Bookings, check-ins, itinerary changes |
| `deliveries` | Shipped, out for delivery, return-by dates |
| `attachments` | Files received, by type |
| `newsletters` | Bulk mail as headlines, as a count, or left out |
| `security` | Sign-ins, password resets, new devices |
| `filed` | How much went into which month folder, and what a rule kept back |
| `heads-up` | Mail that looked like instructions to an AI, and links that were removed. Always on, always last |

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
