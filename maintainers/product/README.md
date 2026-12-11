# sully: product documents

These are maintainer documents. They describe a proposed change of direction, written on
10 December 2026: sully stops filing and archiving mail, and offers views over the mail it already
indexes. Nothing here is a promise about a release until the work lands. The guides people read
before installing are in [`docs/`](../../docs/), and they describe only what a release does.

| Document | What is in it |
| --- | --- |
| [Requirements guide](requirements.md) | Where sully is today, personas, user journeys, use cases, the rules, the requirements, what is retired, risks |
| [View settings reference](views.md) | Every key of a view, how conditions combine, the kinds of mail, and a worked example for every use case |
| [Architecture](architecture.md) | How the parts fit today and after the change, with pictures |
| [Commands and API](surface.md) | Every command, the settings file, JSON output, the tools for models, files on the computer |
| [Skills and MCP](agents.md) | How an AI agent reaches sully, and what keeps that safe |
| [Implementation plan](plan.md) | The steps to 0.2.0 on a Mac, then 0.3.0 on Linux, 0.4.0 on Windows, and 0.5.0, where sully writes a view from a description |
| [What certifying 0.2.0 means now](certification.md) | The checks a release needs once sully changes no mail, replacing the gap list in issue #24 |

## The direction in six lines

1. sully never changes mail. It reads the copy the mail app keeps.
2. A skip-the-Inbox rule at Gmail or Outlook puts mail away. sully guides the person through making
   it, once, and never signs in.
3. Views replace month folders: by year, month, week, sender, company and kind of mail.
4. People define their own views in the settings file, and sully ships a curated set.
5. 0.2.0 serves Mac users, 0.3.0 Linux users, 0.4.0 Windows users.
6. In 0.5.0 a person describes a view in their own words and sully writes the settings, after a
   check, a preview and a yes. A follow-up idea: sully suggests views from counts it already keeps.

## Decided so far

| Date | Decision |
| --- | --- |
| 10 December 2026 | sully never files. It moves to views, and guides the person to a skip-the-Inbox rule: bulk only, or everything |
| 10 December 2026 | 0.2.0 Mac, 0.3.0 Linux, 0.4.0 Windows |
| 11 December 2026 | 0.5.0 adds describing a view in your own words |
| 11 December 2026 | `sully unfile` is removed at once. The maintainer is the only user, so nothing is kept for old installs |
| 11 December 2026 | The new command and setting names stand. There is no `sully inbox` command: the rule is made outside sully, so its steps live in the setup skill and a guide page, the choice is a setting, and the check is in `sully doctor` |
| 11 December 2026 | What certification means for 0.2.0 is to be redesigned. A proposal is in [certification.md](certification.md) |

## Pictures

The pictures in [`assets/`](assets/) are plain SVG files with no outside requests. Every name in
these documents is made up.
