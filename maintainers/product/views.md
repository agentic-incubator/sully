# sully: the view settings reference

Status: proposed, written 11 December 2026. Nothing here is built yet. This is the full shape of the
settings that describe a view, with one worked example for every use case in the
[requirements guide](requirements.md). It is the contract three things rely on: a person writing a
view by hand (0.2.0), the curated views sully ships (0.2.0), and a model that drafts a view from a
person's own words (0.5.0).

A view never moves or changes mail. It is a saved question: which mail, from when, shown how.

## 1. Where views are written

Everything lives in the one settings file, `~/.config/sully/config.toml`.

| Section | Holds |
| --- | --- |
| `[calendar]` | When your week starts and which days you work |
| `[lists]` | Named lists of addresses you can reuse in any view, such as your VIPs |
| `[views]` | Which curated views to hide |
| `[[view]]` | One block per view of your own |

The curated views are written in exactly the same form and kept in a file inside the program.
`sully view show <name>` prints any of them, ready to copy and change.

## 2. The smallest view

```toml
[[view]]
name = "fabrikam"
from = ["*@fabrikam.example"]
```

`sully view fabrikam` then lists every message from that company, newest first, each with a link
that opens it in the mail app.

## 3. Every key

A `[[view]]` block answers five questions. Every key except `name` is optional.

### What is it called

| Key | Takes | Notes |
| --- | --- | --- |
| `name` | text | Required. Unique among your views and the curated ones. It is what you type and what an agent says |
| `about` | text | One line for `sully view list` and for agents choosing a view |
| `use` | a view name, or a list of names | Start from another view. A list means mail in any of them |

### Which mail

| Key | Takes | Matches |
| --- | --- | --- |
| `from` | patterns | The sender's address |
| `to` | patterns | Any address the mail was sent to, copies included. Useful for an alias such as `dana+shop@example.com` |
| `company` | patterns | The sender's company domain. `fabrikam.example` covers `news.fabrikam.example` and `billing.fabrikam.example` |
| `subject` | patterns | The subject line |
| `list_id` | patterns | A mailing list's own name |
| `label` | patterns | A Gmail label or an Outlook category |
| `account` | an address, `gmail` or `outlook` | One of your accounts, or every account at one provider |
| `folder` | a folder name, or `inbox`, `sent`, `archive` | Where the mail is now |
| `direction` | `received`, `sent`, `both` | Left out means `received`. Mail from one of your own addresses counts as sent, even when it lands in another of your inboxes |
| `kind` | one or more kinds from section 6 | What sort of mail it is |
| `unread`, `flagged`, `answered` | `true` or `false` | The marks your mail app keeps |
| `has_attachment` | `true` or `false` | |
| `attachment_kind` | `pdf`, `image`, `document`, `spreadsheet`, `presentation`, `archive`, `calendar`, `audio`, `video` | The kind of file attached |
| `attachment_name` | patterns | The attached file's name, such as `*statement*.pdf` |
| `open` | `waiting` or `needs-you` | A conversation where you wrote last and got no answer, or where someone is waiting on you. `waiting` shows your own last message, so it needs no `direction` |
| `sender` | `answered`, `new`, `unopened` | What sully knows about the sender: you have answered them, they first wrote in the last 30 days, or you rarely open their mail |

Trash, junk and drafts are never in a view.

### From when, and shown how

| Key | Takes | Notes |
| --- | --- | --- |
| `when` | a period | Left out means all time. Section 5 |
| `group_by` | `year`, `month`, `week`, `day`, `sender`, `company`, `list`, `none` | Left out means `none`. `list` groups by mailing list, which for a code host is one group per repository |
| `sort` | `newest`, `oldest` | Left out means `newest` |
| `limit` | a number | The most rows to show in each group. Left out means 100 |
| `brief` | `true` or `false` | Show this view as a section of the brief, for the brief's span of time |

### Two ways to shape a view further

`[view.except]` takes the same "which mail" keys and removes what they match.
`[[view.any]]` holds alternatives: the mail must match at least one of them.

```toml
[[view]]
name = "school"
from = ["*@school.example.org"]

[view.except]
subject = ["*lunch menu*"]
```

## 4. How conditions combine

- **Several values in one key mean any of them.** `from = ["a@example.com", "b@example.com"]` is
  mail from either.
- **Several keys mean all of them.** `from` plus `subject` is mail from that sender with that
  subject.
- **`[[view.any]]` blocks are alternatives.** The top-level keys must all match, and so must at
  least one `any` block.
- **`[view.except]` is taken away last.**
- **A pattern** is plain text where `*` stands for anything. Letter case is ignored.
  `*@fabrikam.example` is anyone at that company. `*invoice*` is any subject with that word.
- **`@name`** in `from`, `to` or `company` stands for a list in `[lists]`.
- **`use`** brings in another view's conditions. Your own keys then narrow it, and your `when`,
  `group_by`, `sort` and `limit` replace its own. With one view in `use`, whatever of `about`,
  `when`, `group_by`, `sort` and `limit` you leave out comes from that view. With a list of views,
  nothing does.

A view cannot test the text inside a message, and it cannot ask a model anything. That is on
purpose: every view is answered from the index in one lookup, and a person can read exactly why a
message is in it. To find mail by what it says, use `sully find` or `sully ask`.

## 5. Periods

Every period becomes one start and one end in your time zone.

| Written as | Means |
| --- | --- |
| `2026` | the calendar year |
| `2026-12` | the calendar month |
| `2026-12-10` | the calendar day |
| `2026-12-01..2026-12-07` | from the first day through the last |
| `today`, `yesterday` | that calendar day |
| `this week`, `last week` | a week starting on your chosen day |
| `week of 2026-12-07` | seven days starting that day |
| `work week`, `last work week` | your work days in this or last week |
| `this month`, `last month`, `this year`, `last year` | the calendar period |
| `last 7d`, `last 24h`, `last 30d`, `last 2w` | counted back from this minute, in hours (`h`), days (`d`) or weeks (`w`) |

Letter case and extra spaces do not matter. A work week runs from the first work day of the week
through the last, so with `work_days = "mon,wed,fri"` it covers Monday to Friday.

```toml
[calendar]
week_starts = "sunday"     # any day of the week
work_days   = "mon-fri"    # a range, or a list such as "sun,mon,tue,wed,thu"
```

Left out, `week_starts` follows the computer's region and `work_days` is Monday to Friday. Weeks
are named by their first day, never by a week number.

## 6. Kinds of mail

`kind` names a sort of mail sully can recognise from facts in the index: the headers a sender set,
the sender's address, the subject line and what is attached. A kind is a fixed, tested rule in the
program, not a model's opinion.

| Kind | What it means | Recognised by sully today |
| --- | --- | --- |
| `personal` | Written by a person to you | Yes, as "not bulk" |
| `bulk` | Sent by a system to many people: list mail, automated mail | Yes |
| `receipt` | Receipts, invoices, payment notices | Yes |
| `security` | Sign-in codes, password and account alerts | Yes |
| `travel` | Bookings, tickets, itineraries | Yes |
| `delivery` | Shipping and delivery notices | Yes |
| `subscription` | A sender that keeps writing or keeps charging | Yes, per sender |
| `invitation` | Mail carrying a calendar invitation | Yes, from the attached calendar file |
| `newsletter` | Bulk mail you subscribed to for what it says: not selling, not a receipt or a notice | Yes, since 0.2.0 |
| `promotion` | Bulk mail that sells: offers, sales, coupons | Yes, since 0.2.0 |

"Yes" means sully has a tested rule for it. The two rules added in 0.2.0 read only the sender and
the subject:

- **promotion**: bulk mail whose subject sells ("sale", "coupon", "20% off", "free shipping", "last
  chance", "new arrivals" and the like) or whose address does (`deals@`, `offers@`, `promo@`,
  `sales@`, `marketing@`, `shop@`, `store@`). A security notice is never a promotion.
- **newsletter**: bulk mail that is not a promotion, a receipt, a security notice, a booking or a
  delivery, and either says what it is ("newsletter", "digest", "roundup", "bulletin", "edition", or
  an address like `newsletter@`, `news@`, `digest@`, `editor@`) or comes from a list through a
  sender that has written at least twice from an address a person could write from. A code host's
  `notifications@` writes steadily too, but that is a notice, not a newsletter.

## 7. Named lists

```toml
[lists]
vip    = ["boss@example.com", "*@family.example"]
school = ["*@school.example.org", "pta@example.net"]
```

A list is used as `"@vip"` wherever addresses go. sully's existing VIP setting for the brief becomes
the `vip` list, so there is one place to name the people who matter.

## 8. A view for every use case

Each block below works on its own. The use case numbers are from the
[requirements guide](requirements.md#5-use-cases).

### By time (U5, U6, U7)

```toml
[[view]]
name     = "this year by month"
when     = "this year"
group_by = "month"

[[view]]
name = "december 2026"
when = "2026-12"

[[view]]
name     = "this week"
about    = "My week, starting on the day set in [calendar]"
when     = "this week"
group_by = "day"

[[view]]
name = "last seven days"
when = "last 7d"

[[view]]
name     = "work week from people"
kind     = "personal"
when     = "work week"
group_by = "day"

[[view]]
name = "the week we moved"
when = "week of 2026-03-02"
```

### By who (U8)

```toml
[[view]]
name     = "fabrikam this year"
company  = ["fabrikam.example"]
when     = "this year"
group_by = "month"

[[view]]
name      = "with priya"
about     = "Everything between Priya and me, both ways"
from      = ["priya@example.com"]
direction = "both"

[[view]]
name     = "vips"
from     = ["@vip"]
when     = "last 30d"

[[view]]
name     = "people I answer"
kind     = "personal"
sender   = "answered"
when     = "this month"
group_by = "sender"

[[view]]
name = "shopping alias"
to   = ["dana+shop@example.com"]
```

### By kind (U9, the curated set)

These are the curated views as they ship, from the file `internal/view/curated.toml` inside the
program. A person can copy any of them (`sully view show <name>` prints one) and change it.

```toml
[[view]]
name      = "by year"
about     = "Everything you received, year by year"
direction = "received"
group_by  = "year"
limit     = 20

[[view]]
name     = "by month"
about    = "This year, month by month"
when     = "this year"
group_by = "month"

[[view]]
name     = "by week"
about    = "This month, week by week"
when     = "this month"
group_by = "week"

[[view]]
name     = "by sender"
about    = "The last 30 days, by who wrote"
when     = "last 30d"
group_by = "sender"

[[view]]
name     = "by company"
about    = "The last 30 days, by the company that wrote"
when     = "last 30d"
group_by = "company"

[[view]]
name  = "vips"
about = "The people on your vip list, last 30 days"
from  = ["@vip"]
when  = "last 30d"

[[view]]
name  = "from people"
about = "Mail a person wrote to you, last 7 days"
kind  = "personal"
when  = "last 7d"

[[view]]
name     = "newsletters"
about    = "Newsletters you subscribed to, last 7 days"
kind     = "newsletter"
when     = "last 7d"
group_by = "sender"

[[view]]
name     = "promotions"
about    = "Offers, sales and coupons, last 7 days"
kind     = "promotion"
when     = "last 7d"
group_by = "company"

[[view]]
name     = "receipts"
about    = "Receipts, invoices and payment notices, this month"
kind     = "receipt"
when     = "this month"
group_by = "company"

[[view]]
name     = "subscriptions"
about    = "Senders that keep writing or keep charging, last 30 days"
kind     = "subscription"
when     = "last 30d"
group_by = "sender"

[[view]]
name  = "travel"
about = "Bookings, tickets and itineraries, this year"
kind  = "travel"
when  = "this year"

[[view]]
name  = "deliveries"
about = "Shipping and delivery notices, last 30 days"
kind  = "delivery"
when  = "last 30d"

[[view]]
name  = "invitations"
about = "Mail with a calendar invitation, last 30 days"
kind  = "invitation"
when  = "last 30d"

[[view]]
name           = "attachments"
about          = "Mail with files attached, last 30 days"
has_attachment = true
when           = "last 30d"
group_by       = "sender"

[[view]]
name  = "security"
about = "Sign-in codes, password and account alerts, last 7 days"
kind  = "security"
when  = "last 7d"

[[view]]
name     = "developer notifications"
about    = "What code hosts, build systems and cloud services tell you, without their marketing"
company  = ["@dev"]
kind     = "bulk"
when     = "last 7d"
group_by = "company"

[view.except]
kind = ["newsletter", "promotion"]

[[view]]
name     = "community and groups"
about    = "Groups, forums and communities you joined, last 7 days"
company  = ["@community"]
kind     = "bulk"
when     = "last 7d"
group_by = "company"

[[view]]
name     = "jobs and career"
about    = "Job alerts and career sites, last 30 days"
company  = ["@jobs"]
kind     = "bulk"
when     = "last 30d"
group_by = "company"

[[view]]
name     = "product news"
about    = "What the apps and tools you use say about themselves, last 30 days"
company  = ["@product"]
kind     = "bulk"
when     = "last 30d"
group_by = "company"

[view.except]
kind = ["promotion"]

[[view]]
name  = "waiting on a reply"
about = "Conversations where you wrote last and got no answer"
open  = "waiting"

[[view]]
name  = "needs you"
about = "Conversations where someone is waiting on you"
open  = "needs-you"

[[view]]
name   = "unread"
about  = "Mail you have not opened, last 30 days"
unread = true
when   = "last 30d"
```

Hiding a curated view:

```toml
[views]
skip = ["developer notifications", "promotions"]
```

### Developer notifications

For a person who writes software, one code host can send more mail than everyone else together:
a message for every pull request, every build, every dependency update. The curated view gathers
all of it in one place, and smaller views cut it by what happened.

The services are a named list, `@dev`, that sully ships: the well-known code hosts, package
registries, build and deploy services, cloud providers, and model and API providers. A list of your
own with the same name adds to it:

```toml
[lists]
dev = ["ci.internal.example", "status.hosting.example"]
```

The view takes only bulk mail, so a person who works at one of these companies and writes to you
stays with your other mail from people. It leaves out newsletters and promotions, because the same
companies also send marketing (section 6 says how sully tells them apart).

Smaller views, each built on the big one:

```toml
[[view]]
name     = "dev: builds and deploys"
about    = "Build, test, publish and deploy results"
use      = "developer notifications"
group_by = "list"

[[view.any]]
to = ["ci_activity@noreply.github.com"]

[[view.any]]
subject = ["*run failed*", "*build failed*", "*deploy failed*", "*deployed*", "*successfully published*", "*pipeline*"]

[[view]]
name    = "dev: failures"
about   = "Only what broke"
use     = "dev: builds and deploys"
subject = ["*failed*", "*failing*", "*error*"]
when    = "last 24h"

[[view]]
name    = "dev: dependency updates"
use     = "developer notifications"
subject = ["*bump * from * to *", "*update dependency*", "*chore(deps)*", "*security update*"]

[[view]]
name  = "dev: needs me"
about = "Where I was mentioned, assigned or asked to review"
use   = "developer notifications"
to    = ["mention@noreply.github.com", "assign@noreply.github.com", "review_requested@noreply.github.com"]

[[view]]
name = "dev: account and access"
about = "New tokens, new apps, new sign-ins"
use  = "developer notifications"
kind = "security"

[[view]]
name = "dev: billing"
use  = "developer notifications"
kind = "receipt"

[[view]]
name    = "dev: one repository"
list_id = ["*widgets.example-org.github.com*"]
when    = "this week"
```

How the smaller views tell mail apart, using only facts in the index:

| Signal | Where it is | Example |
| --- | --- | --- |
| Why you got it | A code host copies each notice to an address that names the reason. `to` matches copies | `ci_activity@`, `mention@`, `assign@`, `author@`, `state_change@`, `subscribed@`, `review_requested@`, `security_alert@` at `noreply.github.com` |
| Which repository | The mailing list name on each notice | `widgets.example-org.github.com` |
| What happened | The subject line, which these services write to a fixed shape | "Run failed", "Deploy failed for", "Successfully published", "Bump x from 1 to 2" |
| Marketing or not | The kind of mail | Newsletters and promotions are left out |

One limit to know about: a receipt for a developer service often comes from a payment company, not
from the service. `kind = "receipt"` with a subject pattern such as `*receipt from*` in a view of
your own catches those.

This design came from reading the senders and subject lines of a real mailbox on 11 December 2026.
Nothing from that mailbox is in this document. The reason addresses and the list name form are as
that mail showed them and as the code host documents them. How sully stores a list name in its
index was not checked, which is why the pattern above has a `*` at each end.

### Community, jobs and product news

Three more curated views work like developer notifications: each reads a list of public domains
that sully ships, takes only bulk mail, and a list of your own with the same name adds to it.

- `community and groups` reads `@community`: groups, forums and neighbourhood sites.
- `jobs and career` reads `@jobs`: job boards and career sites.
- `product news` reads `@product`: apps and tools writing about themselves. Their sales are left
  to the promotions view.

```toml
[lists]
community = ["club.groups.example.org"]
jobs = ["careers.example.com"]
product = ["updates.app.example"]
```

sully ships one more list, `keep`, that no view reads. It names senders whose mail always reaches
the Inbox: messages from people sent through a social network, meeting and work-app notices, and
bank mail. The Gmail filter file (`sully subs --gmail-filters`) never names a sender on it, nor a
school or public office, which it knows by the domain (.edu, .k12, .gov and the like).

### Building on another view (U9, U13)

```toml
[[view]]
name = "receipts last month"
use  = "receipts"
when = "last month"

[[view]]
name     = "money this year"
about    = "For tax time: receipts and statements, by month"
use      = ["receipts", "statements"]
when     = "this year"
group_by = "month"

[[view]]
name            = "statements"
attachment_kind = "pdf"
attachment_name = ["*statement*"]
```

### A view of your own (U10)

```toml
[[view]]
name     = "school"
about    = "Everything from the school except lunch menus"
from     = ["@school"]
when     = "this month"
group_by = "week"
brief    = true

[view.except]
subject = ["*lunch menu*"]
```

### A project or an event, from several kinds of sender

```toml
[[view]]
name = "house move"
when = "2026-02-01..2026-06-30"

[[view.any]]
company = ["movers.example", "utility.example"]

[[view.any]]
subject = ["*lease*", "*change of address*"]

[[view.any]]
from = ["agent@lettings.example"]
```

### Mail you could let go of (U14)

```toml
[[view]]
name     = "never opened"
about    = "Bulk senders whose mail I rarely open"
kind     = "bulk"
sender   = "unopened"
when     = "last 30d"
group_by = "sender"
```

### One account, or one place

```toml
[[view]]
name    = "outlook inbox this week"
account = "outlook"
folder  = "inbox"
when    = "this week"

[[view]]
name      = "what I sent last week"
direction = "sent"
when      = "last week"
group_by  = "day"
```

### A one-off from an agent (U11)

Nothing is saved. The agent passes the same keys on the command line or to the `run_view` tool:

```
sully view --from "*@fabrikam.example" --when "last week" --group-by day --json
```

## 9. When a view is wrong

sully checks every view when the settings file is saved and again when it starts. A broken view is
reported in plain words and skipped. It never stops sully.

| What is wrong | What sully says |
| --- | --- |
| A key it does not know | `view "school": "form" is not a setting. Did you mean "from"?` |
| A period it cannot read | `view "school": "lats week" is not a period. Try "last week" or "2026-12".` |
| A kind it does not know | `view "money": "bills" is not a kind of mail. The kinds are: personal, bulk, receipt, ...` |
| Two views with one name | `Two views are called "school". Rename one.` |
| `use` names a missing view | `view "money": there is no view called "statments".` |
| Views that use each other in a circle | `view "a" uses "b", and "b" uses "a".` |
| A list that is not defined | `view "vips": there is no list called "vip" in [lists].` |
| No condition and no period | `view "all": this would show every message. Add a condition or a period.` |
| A name a curated view has | `"receipts" is a curated view. Pick another name, or add it to views.skip first.` |

## 10. Where each key comes from

| Key | The index already holds the fact | First needed in |
| --- | --- | --- |
| `from`, `to`, `company`, `subject`, `list_id`, `label`, `account`, `folder` | Yes | 0.2.0 |
| `unread`, `flagged`, `answered`, `has_attachment`, `attachment_kind`, `attachment_name` | Yes | 0.2.0 |
| `direction` | Yes, from the folder kind and your own addresses | 0.2.0 |
| `kind`, except `newsletter` and `promotion` | Yes, as tested rules the brief uses | 0.2.0 |
| `kind = "newsletter"`, `kind = "promotion"` | No rule yet | 0.2.0, for two curated views |
| `open` | Yes, the brief's "waiting on" and "needs you" rules | 0.2.0 |
| `sender` | Yes, the per-sender counts rebuilt each night | 0.2.0 if cheap, otherwise later |
| `when`, `group_by`, `sort`, `limit` | Yes, arrival time is indexed | 0.2.0 |
| `use`, `[view.except]`, `[[view.any]]`, `[lists]`, `about`, `brief` | Settings only | 0.2.0 |

"The index already holds the fact" was read from the schema and the query code on the main branch.
It was not run against a real mailbox for this document.
