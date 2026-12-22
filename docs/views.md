# Views: your mail, seen your way

A **view** is a saved way of looking at your mail: who it is from, what kind of mail it is, which
period, and how it is grouped. "Receipts this month, by company" is a view. So is "everything from
the school this year, by month".

A view shows mail wherever it is: in the Inbox, in Gmail's All Mail, in Outlook's Archive or in any
folder. Nothing moves. Showing a view reads sully's index on your computer only. It never reads the
words of a message and never asks an AI model, so it is quick, and it works with no model at all.

```sh
sully view list                       # every view you have
sully view receipts                   # this month's receipts, by company
sully view receipts --when last month # the same view, for last month
```

## The ready-made views

sully comes with 23 views that work with no setup. `sully view list` shows them all, each with one
line on what it shows.

| Group | Views |
| --- | --- |
| By time and by who | by year, by month, by week, by sender, by company, vips, from people |
| Kinds of mail | newsletters, promotions, receipts, subscriptions, travel, deliveries, invitations, attachments, security |
| Where it comes from | developer notifications, community and groups, jobs and career, product news |
| Conversations | waiting on a reply, needs you |
| Unread | unread |

A view leaves out the trash, junk and drafts. It shows mail you received, unless it asks for mail you
sent too.

To hide ready-made views you never use:

```sh
sully config set views.skip promotions,unread
```

## Another period, another grouping, just this once

Any view can be shown another way without changing it:

| Option | What it changes | Example |
| --- | --- | --- |
| `--when P` | the period | `sully view newsletters --when "last week"` |
| `--group-by G` | how the mail is grouped: `year`, `month`, `week`, `day`, `sender`, `company`, `list` or `none` | `sully view receipts --group-by month` |
| `--sort S` | `newest` or `oldest` first | `sully view travel --sort oldest` |
| `--limit N` | the most messages in each group (100 unless the view says otherwise) | `sully view unread --limit 20` |
| `--page` | also write the view as a page in your brief folder, each message with a link that opens it | `sully view receipts --page` |
| `--json` | answer in JSON, for scripts and agents | `sully view receipts --json` |

A period is one of these:

| Write | Means |
| --- | --- |
| `today`, `yesterday` | that day |
| `this week`, `last week`, `work week` | a calendar week; your week starts on the day your region uses, or on `calendar.week_starts` |
| `this month`, `last month`, `this year`, `last year` | a calendar month or year |
| `2026-12`, `2026` | one month or one year |
| `2026-12-01..2026-12-07`, `week of 2026-12-07` | a span of days |
| `last 7d`, `last 30d` | the days up to now |

Each message in a view shows its date, who sent it, its subject and a number. `sully open 1234`
opens message 1234 in your mail program.

## A one-off view

When no view covers what you want, ask for it with options. Nothing is saved.

```sh
sully view --from "*@fabrikam.example" --when "this year" --group-by month
sully view --kind promotion --when "last 7d"
sully view --open waiting
```

The options are the same conditions a saved view has (see the table below), with `-` in place of `_`:
`--from`, `--to`, `--company`, `--subject`, `--label`, `--list`, `--account`, `--folder`, `--kind`,
`--direction`, `--unread`, `--flagged`, `--answered`, `--has-attachment`, `--attachment-kind`,
`--attachment-name`, `--open` and `--sender`. Give one twice for either value.

## Writing your own

Your own views go in sully's settings file as `[[view]]` blocks. `sully config path` prints where the
file is, and `sully config edit` opens it and checks it before it is saved.

```toml
[[view]]
name     = "school"
about    = "Everything from the school, this year"
from     = ["*@school.example.org"]
when     = "this year"
group_by = "month"
```

Then `sully view school` shows it. `sully view show receipts` prints any view, ready-made or your own,
in this form, so the easiest start is to copy one, give it a new name and change it. A view of your own
with the same name as a ready-made one takes its place.

**Which mail.** A message is in the view when every condition holds. A `*` in a pattern stands for
anything, and upper and lower case do not matter.

| Condition | Holds when | Example |
| --- | --- | --- |
| `from`, `to` | the sender, or a person it was sent to, matches | `from = ["*@fabrikam.example"]` |
| `company` | the company that wrote matches: its web address, or a list | `company = ["northwind.example"]` |
| `subject` | the whole subject line matches | `subject = ["*invoice*"]` |
| `list_id` | the mailing list it came through matches | `list_id = ["*.lists.example.org"]` |
| `label`, `folder`, `account` | it carries that Gmail label, sits in that folder (`inbox`, `sent`, `archive` or a name), or is in that account | `account = ["dana@example.com"]` |
| `kind` | sully sorted it as that kind: `personal`, `bulk`, `receipt`, `security`, `travel`, `delivery`, `subscription`, `invitation`, `newsletter` or `promotion` | `kind = ["receipt"]` |
| `direction` | `received`, `sent` or `both` (received unless you say) | `direction = "both"` |
| `unread`, `flagged`, `answered`, `has_attachment` | it is, or with `false` it is not | `unread = true` |
| `attachment_kind`, `attachment_name` | it has a file of that kind (`pdf`, `image`, `document`, `spreadsheet`, `presentation`, `archive`, `calendar`, `audio`, `video`) or name | `attachment_kind = ["pdf"]` |
| `open` | the conversation is `waiting` (you wrote last) or `needs-you` (someone waits on you) | `open = "needs-you"` |
| `sender` | the sender is one you have `answered`, a `new` one (first wrote in the last 30 days), or one whose mail you leave `unopened` (you open almost none of it) | `sender = "new"` |

**How to show it.** `when`, `group_by`, `sort` and `limit` work like the options above.

**More than one way in, and exceptions.** Conditions under `[[view.any]]` add other ways in: the
message needs to match at least one of them. Conditions under `[view.except]` leave mail out.
`use = ["receipts"]` starts from another view: the message must be in it, and your conditions narrow
it further.

```toml
[[view]]
name     = "work travel"
use      = ["travel"]
account  = ["dana@contoso.example"]

[view.except]
subject = ["*holiday*"]
```

**Lists.** A pattern that starts with `@` means a named list. sully ships three: `@vip` (the people
you list as important, empty to start with), `@dev` (code hosts, build systems, cloud services and
the like) and `@community` (groups and forums). A list of your own with the same name adds to it:

```toml
[lists]
dev    = ["builds.example.com"]
family = ["*@reyes.example"]
```

The ready-made "developer notifications" view is `company = ["@dev"]`, bulk mail only, without the
newsletters and promotions those companies also send.

If a view is written wrong, sully says what is wrong in plain words and leaves that view out. The
other views still work, and so does everything else. `sully view list` and `sully config edit` say
which views have a problem.

## Views in the brief

Add `brief = true` to a view of your own and it becomes a section of your daily brief, after sully's
own sections. Sections such as Receipts and Newsletters end with a pointer to the ready-made view that
holds all of it, such as "All of it: `sully view receipts`". [The brief](brief.md#your-views-in-the-brief)
has the details.

## Views for your agent

An AI agent can show views for you. With sully's skills installed (`sully skills install --agent all`),
ask your agent "show me my receipts this month" or "what's still waiting on an answer". The agent runs
`sully view` and shows you the result. An agent connected through `sully mcp` has two read-only tools,
`list_views` and `run_view`, that give the same answers.

## Keeping list mail out of the Inbox

Views show newsletters and receipts wherever they are, so you can let them skip your Inbox if you
like. sully does not do that for you: you set a filter in Gmail or a rule in Outlook yourself, once.
sully writes the Gmail filters for you to import. [Keeping list mail out of the Inbox](inbox.md) walks
through it.
