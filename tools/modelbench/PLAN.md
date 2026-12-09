# Model bench: a test plan for brief quality

Status: step 1 built (the bench below); step 2 not started. Each step starts only after the one before it is reviewed.

## Why

On a real mailbox, smaller local models wrote briefs with fewer items, and some left whole sections out.
On the same month of mail, one model listed 30 subscriptions and another listed 1; a 12B model dropped
five sections the model writes. The sections sully writes itself (Money, Calendar, Code, Unsubscribe,
Attachments, Newsletters) came out the same for every model.

What we did not know:

- How much of the gap is the model's size, and how much is thinking (on for one model, off for another)?
- How much is the way sully asks: the whole week or month in one request of 60,000 to 75,000 tokens?
- Which settings to recommend for each amount of memory, with evidence rather than a feeling.

So we measure first, change one thing at a time, and measure again with the same bench.

## What stays fixed

- **The mail.** A copy of the index, taken once and pointed to with `SULLY_DB`. Runs use `--no-sync` and
  `--dry-run`, so nothing is added to the copy and nothing is noted as briefed.
- **The windows.** Fixed dates, not "the last 24 hours": one day (`--since <date>`), one week
  (`--since <date>`), and one calendar month (`--rhythm monthly --month <YYYY-MM>`). With the frozen index,
  a window never gains mail between runs.
- **The settings.** One settings file per run (`SULLY_CONFIG`), changed only in what that run tests.
- **The year.** The 2026 review (`sully review --year 2026 --out <folder>`), written from the same frozen
  index.
- **The machine.** One model at a time, unloaded before the next, so no run is slowed by another.

Real briefs, the index copy and every result stay on the computer they were made on. Nothing from a
real mailbox goes into this repository.

## What is measured

For every run, every section:

1. **Found:** the items the brief lists (its rows, and the count in its heading).
2. **Candidates:** how many messages sully handed the model for that section. This needs one small
   change: `sully brief --dry-run --json` reports the number of candidates per section (counts only,
   no text).
3. **Agreement:** each brief row links to its message. Against a reference run (the biggest model, with
   thinking on), the share of the reference's linked messages this run also listed (recall), and the share
   of this run's linked messages the reference also listed (precision). Links are compared, never text.
4. **Left out:** a section with candidates but no rows, or missing from the brief.
5. **Time, and memory:** time per brief, the model server's peak memory, and tokens read and written
   (from the server's answer).

For the yearly review, where sully adds up every number itself and the model only writes a few words:

6. **Receipts read.** The review is only as good as the purchase rows behind it, and reading receipts is
   the model's job (`sully extract`). On a fixed sample of receipt mails (about 100, from the frozen index),
   each model's rows are compared with the reference's, field by field: kind, merchant, amount, currency
   and date. A row counts as matched when kind, amount and currency agree. The scorer reports matched,
   missed, extra, and how many mails each model could not read ("amount could not be read").
7. **Words kept.** How many of the model's sentences sully had to take out because they named an amount
   it did not add up, and whether every section that has numbers got its sentence.

The receipt test runs on its own copy of the index, so the rows each model writes never mix.

The scorer writes two CSV files and one short Markdown summary per bench run.

## Steps

### Step 1: the bench (about 2 hours)

- `sully brief --dry-run --json` adds per-section candidate counts. A unit test checks that only counts
  are reported.
- `tools/modelbench`: a script that takes a list of runs (model, settings), runs each window in turn
  with a frozen index, and records time and peak memory, then scores the briefs as above.
- A proxy built into the bench sets each run's model settings (thinking, sampling) and records how each
  answer ended (finished, or cut at the limit) and the token counts, never the text.

### Step 2: baselines (about 1.5 hours of machine time)

| Run | Model | Thinking |
|---|---|---|
| A (reference) | Qwen4 35B-A3B, 4-bit | on |
| B | Qwen4 35B-A3B, 4-bit | off |
| C | Qwen4 35B-A3B, 3-bit | on |
| D | Gemma 4 26B-A4B, MLX | off |
| E | Gemma 4 12B, MLX | off |

Each run writes the daily, weekly and monthly briefs and the 2026 review, and reads the receipt sample.

A against B answers "how much does thinking matter?". B against D answers "how much does the model
matter, thinking aside?".

### Step 3: ask in smaller pieces (about a day, one PR)

Behind a setting, so today's way stays the default until the scores say otherwise:

- **Section by section.** One request per section, or per small group, with only that section's
  candidates. sully already splits a window into several requests when `engine.context_tokens` is small;
  the bench can try that first, at no cost, before new code.
- **More found by rules.** Subscriptions, Deliveries, Travel and Security can mostly be told by sender and
  subject. sully lists those candidates as facts, and the model writes the words.
- **Check and ask again.** A section with candidates that comes back empty is asked for once more, alone.

### Step 4: score again, and tune (about half a day)

- The same five runs with the new way, scored against the same reference.
- Each model family gets a profile (thinking, sampling, requests at once) tuned against the scores.
- The memory tiers in docs/engines.md are set from the results.

## How to run the bench

1. **Freeze the mail once.** Copy the index while nothing writes to it, into a folder outside this
   repository, and make the copy read-only. The bench never opens it: each run works on its own clone.

   ```sh
   python3 -c "import sqlite3; sqlite3.connect('file:'+'$HOME/.local/share/sully/sully.db'+'?mode=ro', uri=True).execute(\"VACUUM INTO 'frozen.db'\")"
   chmod 400 frozen.db
   ```

2. **Write a plan.** Start from `example-plan.json`: the sully to test, the frozen index, a settings file
   every run starts from, the windows, and the runs. Keep the real plan next to the frozen index, not here.
   - `set` holds sully settings for one run (`sully config set` keys).
   - `override` replaces fields in every request the bench's proxy forwards to the model server, such as
     `reasoning_effort`, `temperature`, `top_p` and `top_k`. A `null` takes a field out.
   - Repeat each run with a fixed `seed` (1, 2, 3) and give the repeats one `group`. A model's results
     wobble from run to run; the summary shows the middle of its runs and the lowest and highest. When
     `reference` names a group, the reference is what more than half of its runs listed, and its own
     runs scored against it show the noise floor: a smaller gap between two models means nothing.
   - `steps` are other reports each run writes as given, such as the subscriptions page.
   - `reports` is where the readable briefs, review and pages go, one folder per run.

3. **Run it.**

   ```sh
   go build -o modelbench ./tools/modelbench
   ./modelbench -plan /path/to/plan.json run            # every run, then the scores
   ./modelbench -plan /path/to/plan.json run -only D,E  # some runs again
   ./modelbench -plan /path/to/plan.json score          # the scores again, from what is there
   ```

   Each run gets a folder in `out`: its settings, its clone of the index, each step's answer from sully
   (`daily.json`, `review.json`, `receipts.json`) and the briefs. `calls.jsonl` notes every request the
   proxy forwarded: the settings sent, how the answer ended, and its token counts, never text.

4. **Read the scores.** `summary.md` has a table per window (time, peak memory, requests, answers cut at
   the limit, rows, recall and precision against the reference, sections left out), then the review and
   the receipts. `sections.csv` and `steps.csv` have every number.

   "Same mail as ref" must say yes. There is no way to hold sully's clock still, so `--rhythm weekly` and
   rules like "3 days without an answer" move with the day: run the runs you compare on the same day, and
   run the reference again when a step starts days later.

## Done means

- Every run's score is in one table: found, recall and precision per section, time, memory.
- The smallest recommended model leaves no section with candidates empty, and its recall against the
  reference is written down for each section, so the trade-off for a smaller machine is stated, not guessed.
