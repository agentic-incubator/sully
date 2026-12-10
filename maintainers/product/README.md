# sully: product documents

These are maintainer documents. They describe a proposed change of direction, written on
10 December 2026: sully stops filing and archiving mail, and offers views over the mail it already
indexes. Nothing here is a promise about a release until the work lands. The guides people read
before installing are in [`docs/`](../../docs/), and they describe only what a release does.

| Document | What is in it |
| --- | --- |
| [Requirements guide](requirements.md) | Where sully is today, personas, user journeys, use cases, the rules, the requirements, what is retired, risks |
| [Architecture](architecture.md) | How the parts fit today and after the change, with pictures |
| [Commands and API](surface.md) | Every command, the settings file, JSON output, the tools for models, files on the computer |
| [Skills and MCP](agents.md) | How an AI agent reaches sully, and what keeps that safe |
| [Implementation plan](plan.md) | The steps to 0.2.0 on a Mac, then 0.3.0 on Linux and 0.4.0 on Windows |

## The direction in five lines

1. sully never changes mail. It reads the copy the mail app keeps.
2. A skip-the-Inbox rule at Gmail or Outlook puts mail away. sully guides the person through making
   it, once, and never signs in.
3. Views replace month folders: by year, month, week, sender, company and kind of mail.
4. People define their own views in the settings file, and sully ships a curated set.
5. 0.2.0 serves Mac users, 0.3.0 Linux users, 0.4.0 Windows users.

## Pictures

The pictures in [`assets/`](assets/) are plain SVG files with no outside requests. Every name in
these documents is made up.
