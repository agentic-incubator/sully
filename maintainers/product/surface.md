# sully: commands and API

Status: proposed, written 10 December 2026. "Today" means the main branch. "Target" means 0.2.0
after filing is retired. New names are proposals until they are built.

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
| `sully unfile` | Move filed mail back | Retired, unless kept for one release (see the plan) |
| `sully archive` | Take filed mail out of a Gmail Inbox | Retired |
| `sully config rule list`, `add`, `remove` | Manage filing rules | Retired |
| `sully watch` | Record new mail and file what is due | Changes: records only |

A retired command stays as a name for one release. It changes nothing and prints one line that says
filing is gone and points to views.

### The Inbox guide (new)

| Command | What it does |
| --- | --- |
| `sully inbox` | Show, per account, the choice made (everything, bulk only, left alone) and where new mail has been landing |
| `sully inbox guide --account EMAIL --mode everything\|bulk\|none` | Print the steps for that provider. For Gmail, also write the filter file to import |
| `sully inbox set --account EMAIL --mode M` | Record the choice after the person has made the rule at the provider |

None of these signs in or changes mail. The person creates the rule on the provider's own settings
page.

### Views (new)

| Command | What it does |
| --- | --- |
| `sully view list` | List every view, curated and your own, with one line on each |
| `sully view <name>` | Show a view's mail, newest first, grouped as the view says |
| `sully view <name> --when P --group-by G` | Show it for another period or grouping, just this once |
| `sully view --from X --when P` | A one-off view from conditions, without saving it |
| `sully view <name> --page` | Write the view as a page beside your briefs |
| `sully view show <name>` | Print the view's definition, ready to copy into the settings file |

Conditions on the command line: `--from`, `--to`, `--company`, `--label`, `--list`, `--subject`,
`--account`, `--folder`, `--unread`, `--flagged`, `--has-attachment`, `--bulk`, `--personal`.
Periods are listed in the [requirements guide](requirements.md#74-periods).

### Finding and asking

| Command | Today | Target |
| --- | --- | --- |
| `sully find "words"` | Search by words and by meaning, with `--from`, `--to`, `--since`, `--until`, `--folder`, `--account`, `--has-attachment`, `--limit` | Stays. Gains `--when P` |
| `sully find --similar ID` | Mail that says much the same | Stays |
| `sully find --thread ID` | The whole conversation | Stays |
| `sully ask "question"` | An answer in plain words with links | Stays |
| `sully subs`, `--renewals`, `--page` | Who keeps writing, what renews, the unsubscribe page | Stays |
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
| `sully mcp` | The server for agents | Stays. Two more tools |
| `sully forget` | Empty the index of some mail. The mail stays | Stays |
| `sully doctor` | Check every part and say what to fix | Changes: drops filing checks, adds the Inbox rule and download checks |
| `sully version` | Print the version | Stays |

## 3. The settings file

One TOML file, `~/.config/sully/config.toml`. It holds no secrets.

| Section | Holds | Target |
| --- | --- | --- |
| `[accounts]` | `use`, `client` | Stays |
| `[file]`, `[[file.rule]]` | `delay`, `folders`, `keep_unread`, `sent`, `batch`, and the rules | Retired. Read and ignored, with one notice |
| `[archive]` | `every`, `at`, `day` | Retired. Read and ignored, with one notice |
| `[watch]` | `poll`, `idle_poll`, `idle_after` | Stays |
| `[brief]` | `every`, `at`, `days`, `quiet`, `skip`, `length`, `deliver`, `order`, `output_dir`, `my_names`, and a table per section | Stays |
| `[rhythms]` | The weekly and monthly briefs and the yearly review | Stays |
| `[engine]`, `[embed]`, `[tools]` | The model, search by meaning, and limits on tools | Stays |
| `[review]`, `[obsidian]`, `[notion]` | The yearly review and where briefs go | Stays |
| `[calendar]` | `week_starts`, `work_days` | New |
| `[views]` | `skip`: curated views to hide | New |
| `[[view]]` | One block per view of your own | New |
| `[inbox]` | The choice per account: `everything`, `bulk` or `none` | New |

The new parts, as a person would write them:

```toml
[calendar]
week_starts = "sunday"      # any day; the computer's region decides when left out
work_days   = "mon-fri"

[views]
skip = ["code hosting"]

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

[inbox]
"dana@example.com"  = "bulk"
"dana@example.net"  = "everything"
```

Keys of a `[[view]]` block:

| Key | Takes | Notes |
| --- | --- | --- |
| `name` | text | Required and unique |
| `use` | the name of another view | Start from that view's conditions |
| `from`, `to` | patterns | An address or a pattern |
| `company` | patterns | The sender's company domain, such as `fabrikam.example` |
| `label` | patterns | A Gmail label or an Outlook category |
| `list_id` | patterns | A mailing list |
| `subject` | patterns | |
| `account` | an address, `gmail` or `outlook` | |
| `folder` | a folder, or a kind: `inbox`, `sent`, `archive` | |
| `unread`, `flagged`, `has_attachment` | `true` or `false` | |
| `kind` | `bulk` or `personal` | Mail sent by systems to many people, or the rest |
| `when` | a period | Left out means all time |
| `group_by` | `year`, `month`, `week`, `day`, `sender`, `company`, `none` | |
| `limit` | a number | Rows per group |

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

Proposed for `sully view <name> --json`:

```json
{
  "view": "receipts last month",
  "period": { "start": "2026-11-01T00:00:00-05:00", "end": "2026-12-01T00:00:00-05:00", "label": "November 2026" },
  "group_by": "week",
  "count": 14,
  "groups": [
    { "label": "week of 2 November", "count": 3, "messages": [ { "id": 1204, "subject": "Your receipt" } ] }
  ]
}
```

Each entry of `messages` is the same summary `sully find` prints. The example shows two of its
fields.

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

Limits that apply to every tool: `tools.max_calls` (12 lookups for one question),
`tools.result_limit` (20 rows for one lookup) and `tools.read_max_chars` (8,000 characters of one
message).

## 6. Files on the computer

| What | Where | Target |
| --- | --- | --- |
| Briefs, reviews and pages | `~/Documents/sully`, or the folder, Obsidian vault or Notion page chosen | Stays. View pages are saved here too |
| Settings | `~/.config/sully/config.toml` | Stays |
| The index | `~/.local/share/sully/sully.db`, readable by the user only | Stays |
| The Gmail filter file | none | New: written to the brief folder by `sully inbox guide`, for the person to import |
| The mail | In the mail app, and at Gmail or Outlook | Never touched |

## 7. Inside the program

These are not for outside use, and they are where a new platform or a new way to show a view plugs
in.

| Seam | Contract |
| --- | --- |
| `bridge.Source` | `Accounts`, `Folders`, `Messages` after a cursor, `Body` of one message, and `ClientLink`. A reader for a new mail app fills this and nothing else |
| `internal/query` | The one read API. Commands, tools and the brief all call it, so a view behaves the same everywhere |
| `internal/store` | The index, with a write handle for the syncer and a read-only handle for everything else |
