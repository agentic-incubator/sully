# sully: commands and API

Status: proposed, written 10 December 2026 and updated 11 December 2026. "Today" means the main
branch. "Target" means 0.2.0 after filing is retired. The maintainer agreed the new names on
11 December 2026. Nothing new here is built yet.

sully has no network API and no library for other programs. Its whole surface is five things:

1. the commands a person or an agent types,
2. the settings file,
3. the JSON that commands print,
4. the tools `sully mcp` and `sully ask` offer a model,
5. the files sully keeps on the computer.

The skills are instructions that drive the commands. They are described in [agents.md](agents.md).

## 1. Rules every command follows

| Rule | Detail |
| --- | --- |
| Exit codes | `0` done. `1` the command could not do what was asked. `2` the command line was not understood |
| `--json` | Every command that only looks takes `--json` and prints one JSON object |
| Help | `sully help` lists commands. `sully help <command>` explains one |
| Message numbers | A message is named by its number in sully's index, as in `sully open 1204` |
| Times | A length of time counted back from now (`7d`, `24h`), a day (`2026-12-01`), or a full timestamp |
| Patterns | `*` matches anything and letter case is ignored, as in `*@fabrikam.example` |
| Plain words | Errors say what went wrong and what to do next |

## 2. Commands

### Accounts and the mail app

| Command | Today | Target |
| --- | --- | --- |
| `sully accounts` | List the accounts found and which are in use | Stays |
| `sully accounts use <email>... \| --all` | Choose the accounts | Stays |
| `sully bridge status` | Check that sully can read and move mail | Changes: checks reading only |
| `sully bridge probe` | Write a layout report of Apple Mail's index, with no mail in it | Stays |
| `sully bridge install`, `uninstall` | Set up or remove the Thunderbird add-on | Stays |
| `sully sync` | Read what is new into the index | Stays |

### Filing

| Command | Today | Target |
| --- | --- | --- |
| `sully file` | File mail into Year/Month folders | Retired |
| `sully unfile` | Move filed mail back | Retired |
| `sully archive` | Take filed mail out of a Gmail Inbox | Retired |
| `sully config rule list`, `add`, `remove` | Manage filing rules | Retired |
| `sully watch` | Record new mail and file what is due | Changes: records only |

Retired commands are removed outright in 0.2.0, `sully unfile` included. The maintainer is the only
user today, so nothing is kept for old installs. `sully help` no longer lists them.

### The skip-the-Inbox rule (no command of its own)

The rule is made by the person on Gmail's or Outlook's own settings page, outside sully. So sully
has no `inbox` command. Its parts live in places that already exist:

| Part | Where it lives |
| --- | --- |
| The steps to make, change or remove the rule | The `sully-setup` skill, and the guide page `docs/inbox.md` |
| Gmail's filters, which name senders and so differ for each person | `sully subs --gmail-filters FILE`, a file the person imports |
| The choice made for each account | The `[inbox]` setting, written with `sully config set` |
| Whether the rule is working | `sully doctor`, which compares where new mail has been landing with the choice |

### Views (new)

| Command | What it does |
| --- | --- |
| `sully view list` | List every view, curated and your own, with one line on each |
| `sully view <name>` | Show a view's mail, newest first, grouped as the view says |
| `sully view <name> --when P --group-by G` | Show it for another period or grouping, just this once |
| `sully view --from X --when P` | A one-off view from conditions, without saving it |
| `sully view <name> --page` | Write the view as a page beside your briefs |
| `sully view show <name>` | Print the view's definition, ready to copy into the settings file |

A one-off view takes every "which mail" key of the [view settings reference](views.md) as an
option, with dashes for underscores: `--from`, `--to`, `--company`, `--subject`, `--label`,
`--list` (for `list_id`), `--account`, `--folder`, `--direction`, `--kind`, `--unread`, `--flagged`,
`--answered`, `--has-attachment`, `--attachment-kind`, `--attachment-name`, `--open` and `--sender`.
An option given twice means either value. `--sort` and `--limit` change a view just this once, like
`--when` and `--group-by`.

Added in 0.5.0, for describing a view in your own words:

| Command | What it does |
| --- | --- |
| `sully view schema` | Print the settings reference a model needs to write a view: every key, every kind, every period |
| `sully view check` | Read a `[[view]]` block, say in plain words whether it is valid, and preview what it matches. Saves nothing |
| `sully view save` | Check a block again and write it into the settings file. `--replace` changes a view that exists |
| `sully view remove <name>` | Take one of your views out of the settings file |
| `sully view describe "words"` | Draft a view from your words with sully's own model, show it and its preview, and save it only when you say yes |

A follow-up idea for 0.5.0, not yet agreed:

| Command | What it does |
| --- | --- |
| `sully view suggest` | List a few views that would fit your mail, each with its reason in numbers and a preview. `--decline <name>` stops one being offered again |

Conditions on the command line: `--from`, `--to`, `--company`, `--label`, `--list`, `--subject`,
`--account`, `--folder`, `--direction`, `--kind`, `--unread`, `--flagged`, `--answered`,
`--has-attachment`, `--attachment-kind`, `--open`. They mirror the keys in the
[view settings reference](views.md), which also lists the periods.

### Finding and asking

| Command | Today | Target |
| --- | --- | --- |
| `sully find "words"` | Search by words and by meaning, with `--from`, `--to`, `--since`, `--until`, `--folder`, `--account`, `--has-attachment`, `--limit` | Stays. Gains `--when P` |
| `sully find --similar ID` | Mail that says much the same | Stays |
| `sully find --thread ID` | The whole conversation | Stays |
| `sully ask "question"` | An answer in plain words with links | Stays |
| `sully subs`, `--renewals`, `--page` | Who keeps writing, what renews, the unsubscribe page | Stays |
| `sully subs --gmail-filters FILE` | Write Gmail filters, one file per Gmail account, for the person to import | New |
| `sully open <id>` | Open one message in the mail app | Stays |
| `sully embed`, `--scheduled`, `--check`, `--recheck` | Prepare mail for search by meaning | Stays |

### The brief and the year in review

| Command | Today | Target |
| --- | --- | --- |
| `sully brief`, `--since D` | Write a brief now | Stays |
| `sully brief sections`, `preview`, `--next` | List sections, try settings on a made-up mailbox, say what is due | Stays. "Filed" leaves the list |
| `sully brief --rhythm weekly\|monthly`, `--month 2026-02` | The weekly and monthly briefs | Stays |
| `sully review --year Y`, `sully extract --year Y` | The year in review and its receipts | Stays |

### The model, background jobs, settings and upkeep

| Command | Today | Target |
| --- | --- | --- |
| `sully engine list`, `show`, `use`, `test` | Choose and check the model | Stays |
| `sully schedule install`, `remove`, `show` | Background jobs | Changes: no archive job |
| `sully config path`, `show`, `get`, `set`, `edit` | Settings | Stays. New keys below |
| `sully skills install`, `uninstall`, `list` | Give an agent sully's skills | Stays |
| `sully mcp` | The server for agents | Stays. Two more tools in 0.2.0, two more in 0.5.0 |
| `sully forget` | Empty the index of some mail. The mail stays | Stays |
| `sully doctor` | Check every part and say what to fix | Changes: drops filing checks and the Accessibility check. Adds two: where new mail is landing compared with the `[inbox]` setting, and how much the mail app has downloaded |
| `sully version` | Print the version | Stays |

## 3. The settings file

One TOML file, `~/.config/sully/config.toml`. It holds no secrets.

| Section | Holds | Target |
| --- | --- | --- |
| `[accounts]` | `use`, `client` | Stays |
| `[file]`, `[[file.rule]]` | `delay`, `folders`, `keep_unread`, `sent`, `batch`, and the rules | Retired. sully still starts, and says once which lines to delete |
| `[archive]` | `every`, `at`, `day` | Retired, the same way |
| `[watch]` | `poll`, `idle_poll`, `idle_after` | Stays |
| `[brief]` | `every`, `at`, `days`, `quiet`, `skip`, `length`, `deliver`, `order`, `output_dir`, `my_names`, and a table per section | Stays |
| `[rhythms]` | The weekly and monthly briefs and the yearly review | Stays |
| `[engine]`, `[embed]`, `[tools]` | The model, search by meaning, and limits on tools | Stays |
| `[review]`, `[obsidian]`, `[notion]` | The yearly review and where briefs go | Stays |
| `[calendar]` | `week_starts`, `work_days` | New |
| `[lists]` | Named lists of addresses or companies to reuse in views, such as `vip`. A list named like one sully ships, such as `dev`, adds to it | New |
| `[views]` | `skip`: curated views to hide. In the 0.5.0 follow-up, `suggest`: `weekly` or `never` | New |
| `[[view]]` | One block per view of your own | New |
| `[inbox]` | `bulk`: the accounts whose bulk mail skips the Inbox by the person's own rule | New |

The new parts, as a person would write them:

```toml
[calendar]
week_starts = "sunday"      # any day; the computer's region decides when left out
work_days   = "mon-fri"

[views]
skip = ["developer notifications"]

[[view]]
name     = "school"
from     = ["*@school.example.org"]
subject  = ["*newsletter*", "*trip*"]
when     = "this month"
group_by = "week"

[[view]]
name = "receipts last month"
use  = "receipts"
when = "last month"

[lists]
vip = ["boss@example.com", "*@family.example"]

[inbox]
bulk = ["dana@example.com"]   # a rule at the provider makes bulk mail skip the Inbox here
```

`[inbox]` changes nothing at the provider. It is a note of what the person set up there, so the
brief and `sully doctor` describe the Inbox correctly. An account not in the list is left alone.
There is no `everything` choice (D3, decided 14 December 2026): it also hides sign-in codes.
It is written like any setting: `sully config set inbox.bulk dana@example.com`.

The keys of a `[[view]]` block, in short. The [view settings reference](views.md) has every key,
how they combine, the kinds of mail, the messages for a broken view, and an example for every use
case.

| Group | Keys |
| --- | --- |
| Name | `name`, `about`, `use` |
| Which mail | `from`, `to`, `company`, `subject`, `list_id`, `label`, `account`, `folder`, `direction`, `kind`, `unread`, `flagged`, `answered`, `has_attachment`, `attachment_kind`, `attachment_name`, `open`, `sender` |
| When and how | `when`, `group_by`, `sort`, `limit`, `brief` |
| Shaping | `[view.except]` to leave mail out, `[[view.any]]` for alternatives, `"@list"` for a named list |

Several values in one key mean "any of these". Several keys mean "all of these".

## 4. JSON output

Today every looking command prints one object. `sully find --json` prints `query`, `count`,
`words_only` and `messages`. Each message is a summary:

| Field | Meaning |
| --- | --- |
| `id`, `thread_id` | Numbers in sully's index |
| `account`, `provider` | The account's address, and `gmail` or `outlook` |
| `date` | When the mail app received it, in UTC |
| `from`, `to`, `cc` | Names and addresses |
| `subject`, `folder`, `labels` | |
| `attachments` | Names and sizes. Never contents |
| `seen`, `flagged`, `bulk` | |
| `client_link`, `web_link` | Open the message in the mail app, or in the browser |

`sully view <name> --json`, as built in 0.2.0:

```json
{
  "view": "receipts last month",
  "about": "Receipts and invoices",
  "period": { "start": "2026-11-01T00:00:00-05:00", "end": "2026-12-01T00:00:00-05:00", "label": "November 2026" },
  "group_by": "week",
  "sort": "newest",
  "count": 14,
  "groups": [
    { "key": "2026-11-02", "label": "week of 2 November 2026", "count": 3, "messages": [ { "id": 1204, "subject": "Your receipt" } ] }
  ]
}
```

Each entry of `messages` is the same summary `sully find` prints. The example shows two of its
fields. `count` is every message that fits, shown or not; a group the limit cut short also has
`more`, the number left out. `period` is missing for a view over all time. With `--page`, `files`
lists the Markdown file and the page.

Proposed for `sully view check --json` in 0.5.0, the check and preview a drafted view gets before a
person is asked to say yes:

```json
{
  "valid": true,
  "problems": [],
  "reads_as": "Mail from anyone at school.example.org or pta@example.net, this month, by week, leaving out subjects with \"lunch menu\".",
  "preview": {
    "count": 41,
    "first": "2026-09-03", "last": "2026-12-09",
    "top_senders": [ { "name": "School Office", "count": 22 } ],
    "sample": [ { "id": 1310, "subject": "Winter concert", "from": "School Office", "date": "2026-12-08" } ]
  }
}
```

When `valid` is false, `problems` holds the plain-words messages from the
[view settings reference](views.md#9-when-a-view-is-wrong) and there is no preview.

Proposed for `sully view suggest --json` in the 0.5.0 follow-up:

```json
{
  "suggestions": [
    {
      "name": "school",
      "reason": "41 messages from 3 addresses at one organization since September. You answered 12.",
      "signal": "organization",
      "view": "[[view]]\nname = \"school\"\ncompany = [\"school.example.org\"]\n",
      "preview": { "count": 41 }
    }
  ]
}
```

## 5. Tools for models

`sully ask` and `sully mcp` offer the same tools. Every tool is read-only and runs on a read-only
connection to the index.

| Tool | What it returns | Target |
| --- | --- | --- |
| `search` | Summaries of mail found by words, meaning and filters. Never message text | Stays. Its filters gain `when` |
| `get_thread` | The messages of one conversation | Stays |
| `read_message` | The text of one message, fenced as data. Offered only when the person allows it | Stays |
| `find_similar_messages` | Mail that means much the same as one message | Stays |
| `subscriptions` | Senders that keep writing, how often, and the unsubscribe link | Stays |
| `senders` | Who writes most, who is answered, who is new | Stays |
| `attachments` | Files by name, kind, size, sender or date. Never contents | Stays |
| `stats` | Counts by sender, domain, label, folder or month | Stays. Gains week and year |
| `sql` | One read-only query on the index. Off unless `tools.sql` is on | Stays |
| `list_views` | Every view with its one-line description | New |
| `run_view` | A view's result, with an optional period and grouping | New |
| `view_schema` | The settings reference a model needs to write a view | New in 0.5.0 |
| `preview_view` | Whether a drafted view is valid, and what it would match. Saves nothing | New in 0.5.0 |
| `suggest_views` | A few suggested views with their reasons | 0.5.0 follow-up idea |

No tool saves a view. Saving changes the settings file, so it is done by the `sully view save`
command, which a skill can run and an MCP tool cannot.

Limits that apply to every tool: `tools.max_calls` (12 lookups for one question),
`tools.result_limit` (20 rows for one lookup) and `tools.read_max_chars` (8,000 characters of one
message).

## 6. Files on the computer

| What | Where | Target |
| --- | --- | --- |
| Briefs, reviews and pages | `~/Documents/sully`, or the folder, Obsidian vault or Notion page chosen | Stays. View pages are saved here too |
| Settings | `~/.config/sully/config.toml` | Stays |
| The index | `~/.local/share/sully/sully.db`, readable by the user only | Stays |
| The settings file before the last saved view | none | New in 0.5.0: one previous copy beside the settings file, kept by `sully view save` |
| The mail | In the mail app, and at Gmail or Outlook | Never touched |

## 7. Inside the program

These are not for outside use, and they are where a new platform or a new way to show a view plugs
in.

| Seam | Contract |
| --- | --- |
| `bridge.Source` | `Accounts`, `Folders`, `Messages` after a cursor, `Body` of one message, and `ClientLink`. A reader for a new mail app fills this and nothing else |
| `internal/query` | The one read API. Commands, tools and the brief all call it, so a view behaves the same everywhere |
| `internal/store` | The index, with a write handle for the syncer and a read-only handle for everything else |
