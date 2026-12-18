# Commands

You rarely need these: the skills run them for you. This is the list `sully help` prints, without the
options. `sully help <command>` explains one, and every command that only looks takes `--json`.

## Your accounts and your mail program

| Command | What it does |
| --- | --- |
| `sully accounts` | list the mail accounts sully found, and which it uses |
| `sully accounts use <email>... \| --all` | choose which accounts sully works with |
| `sully bridge status` | check that sully can read and move mail in your mail app |
| `sully bridge probe` | write a layout report of Apple Mail's index (no mail) |
| `sully bridge install` | set a mail app up for sully (Thunderbird needs an add-on) |
| `sully bridge uninstall` | take away what `bridge install` wrote for Thunderbird |
| `sully sync` | read what is new in your mail app into sully's index |

How sully talks to each mail program is in [bridges.md](bridges.md).

## Filing

> Use 0.1.1 or newer for filing, and start with `sully file --dry-run`. On Gmail a filed message also
> stays in the Inbox, and on Outlook new month folders need the Accessibility permission. See
> [known limits](filing.md#known-limits).

| Command | What it does |
| --- | --- |
| `sully watch` | the background service: record new mail, file what is due |
| `sully file` | file mail into Year/Month folders now |
| `sully unfile --since D \| --folder F \| --all` | move filed mail back to where it came from |
| `sully archive` | take mail sully filed out of a Gmail Inbox (Apple Mail; off unless you run it or schedule it) |
| `sully config rule list` | list the filing rules |
| `sully config rule add <conditions> --keep \| --delay D` | add a filing rule (see `sully help config`) |
| `sully config rule remove N` | remove filing rule number N |

How filing works, step by step, is in [filing.md](filing.md). Why Gmail in Apple Mail needs the
archive pass, and how to schedule it with `archive.every`, `archive.at` and `archive.day`, is in
[filing.md](filing.md#gmail-in-apple-mail-the-archive-pass).

## Finding and asking

| Command | What it does |
| --- | --- |
| `sully find "words"` | search your mail by words and by meaning |
| `sully find --similar ID` | mail that says much the same as one message |
| `sully find --thread ID` | the whole conversation a message belongs to |
| `sully find --when P` | mail from a period: `today`, `yesterday`, `this week`, `last week`, `work week`, `this month`, `last year`, `2026-12`, `2026-12-01..2026-12-07`, `week of 2026-12-07`, `last 7d` |
| `sully view list` | every view: the 23 ready-made ones (receipts, newsletters, promotions, travel, deliveries, security, developer notifications, community and groups, jobs and career, product news, unread and more) and the ones you wrote as `[[view]]` blocks in the settings file |
| `sully view <name>` | a view's mail, newest first, grouped the way the view says (`--when P`, `--group-by G`, `--sort`, `--limit N` change it just this once; `--json` answers in JSON) |
| `sully view <name> --page` | the view also as a page in your brief folder, each message with a link that opens it |
| `sully view --from X --when P` | a one-off view without saving it. It takes every condition a view does: `--to`, `--company`, `--subject`, `--label`, `--list`, `--account`, `--folder`, `--kind`, `--direction`, `--unread`, `--flagged`, `--answered`, `--has-attachment`, `--attachment-kind`, `--attachment-name`, `--open`, `--sender` |
| `sully view show <name>` | a view's settings, ready to copy into the settings file |
| `sully ask "question"` | ask about your mail in your own words |
| `sully subs` | newsletters, shops and services that keep writing to you |
| `sully subs --page` | senders of list mail from the last 2 years with at least 2 mails, one row a company, A to Z, with unsubscribe links, mails a month, how much you opened and a warning on senders of mail you may need, as a page in your brief folder (`--since`, `--min N`, `--all` change what it covers) |
| `sully subs --gmail-filters FILE` | Gmail filters that keep list mail out of the Inbox, one file per Gmail account, grouped into families with a label each (`sully/Newsletters` and the like). sully writes the file only; you import it in Gmail. See [Keeping list mail out of the Inbox](inbox.md) |
| `sully open <id>` | open one message in your mail app |
| `sully embed` | prepare mail for search by meaning (catch up) |
| `sully embed --scheduled` | the nightly job: prepare what waits, until embed.until |
| `sully embed --check` | how much mail text is on this computer, account by account |
| `sully embed --recheck` | prepare again the mail that was prepared from its subject alone |

## The brief and the year in review

| Command | What it does |
| --- | --- |
| `sully brief` | write a brief of your mail since the last one |
| `sully brief sections` | the sections a brief can have, and their options |
| `sully brief preview` | try your brief's settings on a made-up mailbox |
| `sully brief --rhythm weekly` | write the weekly brief now: the mail since the last weekly one |
| `sully brief --rhythm monthly` | write the monthly brief now: the calendar month just ended |
| `sully brief --month 2026-02` | write the monthly brief of a month that has ended |
| `sully brief --next` | when each brief is next due, and what it will cover |
| `sully review --year Y` | write the year in your mail: money first, then the rest |
| `sully extract --year Y` | read a year's receipts, so the review can add them up |
| `sully extract --year Y --again` | read the year's receipts again, after a newer sully or a better engine |

What a brief looks like, every section it can have, and the weekly, monthly and yearly briefs are in
[brief.md](brief.md).

## The model

| Command | What it does |
| --- | --- |
| `sully engine list` | the engines sully can use to answer and to write |
| `sully engine show` | the engine in use, and where mail text goes |
| `sully engine use <engine>` | choose the engine and its model |
| `sully engine test` | check that the engine answers, uses tools and is not misled |

Choosing one is covered in [engines.md](engines.md).

## Background jobs, settings and skills

| Command | What it does |
| --- | --- |
| `sully schedule install` | watch your mail and write your brief in the background |
| `sully schedule remove` | stop the background jobs and remove them |
| `sully schedule show` | how the background jobs are doing, and when a brief is due |
| `sully config path` | print where the settings file is |
| `sully config show` | print every setting |
| `sully config get <key>` | print one setting, for example file.delay |
| `sully config set <key> <value>` | change one setting |
| `sully config edit` | edit the settings file; it is checked before it is saved |
| `sully config set calendar.week_starts sunday` | the day your week starts on (left out, it is the day your region uses) |
| `sully config set calendar.work_days mon-fri` | the days of your work week, for `work week` |
| `sully config set views.skip promotions,unread` | hide some of sully's ready-made views (`sully view list` shows them all) |
| `sully skills install --agent NAME\|all` | give your agent sully's skills |
| `sully skills uninstall --agent NAME\|all` | take them away again |
| `sully skills list` | which agents have sully's skills |
| `sully mcp` | an MCP server: lets an agent ask about your mail |

## Upkeep

| Command | What it does |
| --- | --- |
| `sully forget --sender X \| --folder F \| --all` | empty sully's index of some mail (the mail itself stays) |
| `sully doctor` | check every part of sully and say what to fix |
| `sully version` | print sully's version |

## Where things live

| What | Where |
| --- | --- |
| Your briefs and reviews | `~/Documents/sully`, or the folder, Obsidian vault or Notion page you chose |
| Settings | `~/.config/sully/config.toml` (no secrets in it) |
| sully's index | `~/.local/share/sully/sully.db`, readable by your user only |
| Your mail | Where it always was: in Apple Mail or Thunderbird, and at Gmail or Outlook |

The full list, logs and Thunderbird's helper file included, is in
[privacy.md](privacy.md#where-it-lives).
