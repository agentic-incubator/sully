# Which local model can write the brief? What we tested, December 2026

sully's goal is to read and brief your mail with a model that runs on your own computer, so no mail
text leaves it. On 8 December 2026 we tested whether today's free-to-download models can do that well
enough. This page sets out what we ran, what we measured, and what it means. It is a record of
evidence, not a guide. [Engines](engines.md) is the guide to choosing a model.

## The short answer

- **Only one model we tried writes a brief as good as we want:** Qwen4 35B with thinking on. Its three
  runs agreed closely with each other, and the others never matched it. It is the yardstick here,
  not proven correct: nobody has checked its briefs message by message.
- **It needs a big Mac.** Plan on **64 GB of memory**. A 3-bit copy of the same model might fit in
  48 GB. Both are estimates from what the model used on a 128 GB Mac: nothing ran on a smaller one.
- **Smaller models are not good enough yet.** Gemma 4 26B, Gemma 4 12B and Qwen3.5 9B listed only
  about half to four-fifths of what Qwen4 listed. Gemma also sometimes repeated itself until sully
  had to stop it.
- **We tested only on a Mac.** Linux and Windows are untested. sully does not run on Windows today.
- **The way sully asks matters as much as the model.** Today sully sends a whole week or month of
  mail in one request of up to 73,000 tokens. Research and our own numbers both say that is too much
  for small models. A different design may bring smaller machines back in later. Two partial fixes
  are built (see [What we changed](#what-we-changed-in-sully-along-the-way)).

| Your machine | What we can say |
|---|---|
| Mac with 64 GB or more | **Should work** with Qwen4 35B, thinking on (3-bit safest). Measured on a 128 GB Mac |
| Mac with 48 GB | **Probably works** with Qwen4 35B at 3-bit. Not yet confirmed |
| Mac with less than 48 GB | **Not good enough today.** The models that fit list too little |
| Linux | **Not tested** |
| Windows | **Not supported** by sully today, and not tested |

## How we tested

### The mail

All runs read **the same frozen copy** of one person's sully index: 140,109 messages from Gmail and
Outlook, as Apple Mail keeps them. The copy was made read-only before the first run, so every model
saw exactly the same mail. The mail itself is private and is not part of this page or the repository.
Only counts and scores are reported here.

Each run wrote the briefs a person can ask for:

| Brief | Period | Messages in the period | Messages sully handed the model | Read in full |
|---|---|---|---|---|
| Daily | 1 day | 123 | 21 | 16 |
| Weekly | 1 week | 874 | 152 | 72 |
| Monthly | November 2026 | 3,383 | 267 | 61 |

"Handed" means the messages sully picked by its own rules as worth a look. The model chooses from
those and writes the brief. Step 2 also made the 2026 yearly review, the subscriptions page and the
receipt rows for 100 receipts.

### The machine

- MacBook Pro, Apple M4 Max, 128 GB of memory, macOS 27.2.1. Memory was never short, so the memory
  figures below are what each model used, not what a smaller Mac would allow.
- Ollama 0.40.21. Every model ran in Ollama on the same machine, one at a time.
- Each model used its maker's recommended sampling settings (for example temperature 1.0), with a
  fixed seed per run so a run can be repeated.

### How a brief was scored

There is no answer key yet: nobody has marked by hand which messages *should* be in each section.
So each brief was compared with a **reference**: what most of three runs of Qwen4 35B (thinking on)
listed.

- **Recall** is the share of the reference's messages that a run also listed. 100% means it found
  everything the reference found.
- **Precision** is the share of a run's messages that the reference also listed. Low precision means
  a run listed many messages the reference did not. Those are not always wrong: some may be real
  finds the reference skipped. Nobody has checked them by hand.
- **Left out** is a section that should have had items (sully handed it messages, or the reference
  listed some) but came back empty.
- **Looped** means the model kept writing the same lines until it hit the length limit, and sully
  wrote no brief.

The scoring tool is in the repository: [`tools/modelbench`](../tools/modelbench/PLAN.md). It records
times, memory, token counts and scores, never mail text.

```mermaid
flowchart LR
    A[Frozen copy<br/>of the index] --> B[Fresh copy<br/>for each run]
    B --> C[sully writes daily,<br/>weekly, monthly]
    C --> D[Bench proxy<br/>logs sizes and settings]
    D --> E[Ollama<br/>runs the model]
    C --> F[Briefs<br/>stay on the Mac]
    F --> G[Score against<br/>the reference]
```

## The setups we ran

| Setup | Model | Memory class | Thinking | Requests | Runs |
|---|---|---|---|---|---|
| **Reference** | Qwen4 35B, 4-bit | 64 GB Mac | On | One per brief | 3 |
| Qwen4 no thinking | Qwen4 35B, 4-bit | 64 GB Mac | Off | One per brief | 3 |
| Qwen4 3-bit | Qwen4 35B, 3-bit | 48 GB Mac | On | One per brief | 3 |
| Gemma 26B | Gemma 4 26B | 32 GB Mac | Off | One per brief | 3 + 2 |
| Gemma 26B per section | Gemma 4 26B | 32 GB Mac | Off | One per section | 2 |
| Gemma 12B | Gemma 4 12B | 16 GB Mac | Off | One per brief | 3 + 2 |
| Gemma 12B per section | Gemma 4 12B | 16 GB Mac | Off | One per section | 1 |
| Qwen3.5 9B per section | Qwen3.5 9B | 16 GB Mac | On | One per section | 1 |

Gemma 4 runs with thinking off because, given room to think, it thinks until it runs out of room and
writes nothing. "One per section" is a new setting, described [below](#what-we-changed-in-sully-along-the-way).
Gemma's "3 + 2" are three runs in the first round and two in the second, after a change to sully's
Gemma settings. The tests stopped early, by choice, once the pattern was clear: runs stopped by hand
are left out of the numbers.

## Results

### Quality

Recall against the reference: the middle of each setup's runs, with the lowest and highest in
brackets. Where a setup ran in two rounds, the row gives the range over all its runs.

| Setup | Daily | Weekly | Monthly |
|---|---|---|---|
| **Qwen4 35B, thinking on** (the reference: each run against the majority of all three, itself included, so this shows how steady it is) | 100% (73 to 100) | 97% (97 to 100) | 93% (87 to 99) |
| Qwen4 35B 3-bit, thinking on | 100% | 94% (94 to 97) | 87% (84 to 96) |
| Qwen4 35B, thinking off | 45% (45 to 55) | 81% (81 to 88) | 53% (41 to 63) |
| Gemma 4 26B | 55 to 91% | 72 to 84% | 70 to 78%, or looped (1 in 5) |
| Gemma 4 26B, per section | 73% (64 to 82) | 84% (81 to 88) | 75% |
| Gemma 4 12B | 73 to 82% | 16% or 81%, or looped (2 in 4) | 89% once, looped 3 times in 4 |
| Gemma 4 12B, per section | 55% | 72% | 74% |
| Qwen3.5 9B, per section | 64% | 56% | 54% |

```mermaid
xychart-beta horizontal
    title "Monthly brief: share of the reference's messages found (%)"
    x-axis ["Qwen4 35B 4-bit", "Qwen4 35B 3-bit", "Gemma 12B, 1 of 4 runs", "Gemma 26B per section", "Gemma 12B per section", "Gemma 26B", "Qwen3.5 9B per section", "Qwen4 no thinking"]
    y-axis "Recall (%)" 0 --> 100
    bar [93, 87, 89, 75, 74, 73, 54, 53]
```

What stands out:

1. **Thinking is what makes Qwen4 good.** The same model with thinking off dropped to Gemma's level
   or below, and left Dates and deadlines empty in every run.
2. **3-bit Qwen4 is nearly as good as 4-bit,** and uses about 5 to 8 GB less memory.
3. **The smaller models leave whole sections out.** Gemma 12B, writing a weekly brief as one request,
   once left out six sections. Qwen3.5 9B's request for "Needs you" in the monthly brief (36,000
   tokens of mail) came back almost empty.
4. **Even the reference misses things.** Subscriptions in the weekly brief was empty in all three
   reference runs. That needs a fix in sully, whatever the model.

### Speed

Minutes per brief, the middle run:

| Setup | Daily | Weekly | Monthly |
|---|---|---|---|
| Qwen4 35B, thinking on | 2.4 | 6.0 | 7.6 |
| Qwen4 35B 3-bit, thinking on | 2.4 | 5.8 | 10.0 |
| Qwen4 35B, thinking off | 0.7 | 2.0 | 2.5 |
| Gemma 4 26B | 0.6 | 1.8 to 2.1 | 2.9 to 3.4 |
| Gemma 4 26B, per section | 0.6 | 1.6 | 2.5 |
| Gemma 4 12B | 1.0 | 3.1 to 4.1 | 5.2 |
| Gemma 4 12B, per section | 1.1 | 3.2 | 4.6 |
| Qwen3.5 9B, per section | 7.4 | 17.7 | 24.1 |

A loop cost up to 20 minutes before sully gave up (16 to 20 minutes in step 2, about 5 minutes with
the new limit). Qwen3.5 9B is slow because it thinks through 7,700 to 15,300 tokens before each short
answer.

### Memory

The most memory Ollama's model process used during each brief:

| Setup | Model file | Daily | Weekly | Monthly | Highest in a run |
|---|---|---|---|---|---|
| Qwen4 35B, 4-bit | 36 GB | 29 to 30 GB | 34 GB | 39 GB | 49 GB (reading receipts) |
| Qwen4 35B, 3-bit | 30 GB | 25 GB | 28 GB | 32 GB | 41 GB (reading receipts) |
| Gemma 4 26B | 18 GB | 17 GB | 17 GB | 17 GB | 17 GB |
| Gemma 4 12B | 7.7 GB | 7.4 GB | 7.4 GB | 7.4 GB | 7.4 GB |
| Qwen3.5 9B | 7.6 GB | 6.7 GB | 6.7 GB | 6.7 GB | 6.7 GB |

- **Qwen4 is bigger than its name.** Ollama reports 56.4 billion parameters for "35B".
- **Qwen4's memory climbed during every run,** brief after brief, and was highest while reading
  receipts. We have not found out why yet. One likely cause is Ollama loading a second copy of the
  model for receipt requests, which use different settings.
- **macOS keeps part of memory for itself and your apps.** By default a model cannot use all of it;
  the share is commonly reported as about two-thirds to three-quarters, and we have not measured it.
  At three-quarters that is about 36 GB on a 48 GB Mac and 48 GB on a 64 GB Mac. On 64 GB the
  3-bit copy (41 GB at most) fits, and the 4-bit copy's briefs fit but its receipt reading (49 GB)
  does not until the climb above is fixed. On 48 GB the 3-bit briefs (32 GB) fit but its receipt
  reading (41 GB) does not. That is why 64 GB is the advice and 48 GB only a "probably".

### Reliability

| Setup | Briefs written | Looped (no brief) |
|---|---|---|
| Qwen4 35B, all three setups | 27 | 0 |
| Gemma 4 26B, one request per brief | 14 | 1 (a monthly) |
| Gemma 4 12B, one request per brief | 8 | 5 (2 weekly, 3 monthly) |
| Gemma 4 26B and 12B, per section | 10 | 0 |
| Qwen3.5 9B, per section | 3 | 0 |

The loops happened even with Google's own recommended settings. They depended on luck in each run:
the same brief looped in one run and finished in the next. Two builds of sully are mixed in this
table: on the first, sending one request per brief, Gemma looped 5 times in 17 briefs. On the last
build, with the new limits, it looped once in 11 as one request and never in 10 per section.

### Receipts and the yearly review

These ran only in the first round, for Qwen4 (three ways), Gemma 26B and Gemma 12B, and were fine
with all of them. Reading 100 receipts, every setup matched 23 to 27 of the reference's 27 purchase
rows. Gemma 26B also added about 10 rows the reference did not have, against
0 to 4 for Qwen4. The 2026 yearly review was written in every run that reached it.

## What we changed in sully along the way

| Change | Where it is |
|---|---|
| Gemma 4 writes with thinking off, Google's sampling settings, and a cap on answer length | Merged into main ([PR 14](https://github.com/agentic-incubator/sully/pull/14)) |
| `sully brief --json` says how many messages each section was handed (for scoring) | Branch `model-bench`, not merged |
| A setting, `brief.requests = section`, that sends each section's mail in its own request. The default, `fewest`, works as before | Branch `brief-per-section`, not merged |
| A shorter answer limit for models that write without thinking (16,384 tokens), one retry when an answer is cut off, and a brief that still arrives with a note when one section is lost | Branch `brief-per-section`, not merged |

On the same build, one request per section gave no loops in 10 Gemma briefs, against 1 in 11 as one
request. That is too few runs to prove it fixes the loops. It did not make Gemma pick better.

## What the research says

We looked for published, recent work on models for this kind of task, and checked each source
below against its own text. Little of it is about email. Most is about long inputs in general.

- **Long inputs hurt nearly every model.** NoLiMa (ICML 2025) tested 13 models that claim to take at
  least 128,000 tokens. At 32,000 tokens, 11 of them fell below half of their score on short text.
  Our weekly and monthly requests are 66,000 to 73,000 tokens.
  [NoLiMa](https://arxiv.org/abs/2502.05167)
- **Length alone hurts, even when the model finds the facts.** In a 2025 study, an 8B model padded
  to 30,000 tokens found the facts as well as before, yet its answers were 24% less accurate. Across
  five models and tasks the drop ranged from 14% to 85%.
  [Context length alone hurts](https://arxiv.org/abs/2510.05381)
- **The smallest models are hit hardest.** In a survey of small models, the 0.5B ones lost most of
  their accuracy as inputs grew, while a 3B model held up much better.
  [Small language models survey](https://arxiv.org/abs/2409.15790)
- **Splitting a long input into short parts helps,** without changing the model. A medical
  question-answering study raised accuracy this way.
  [Map-reduce study](https://arxiv.org/abs/2412.15271)
- **For email specifically,** the closest work (May 2026) labels the importance of work email. It
  found a large model far too costly at that volume, and built a cheaper chain of small models and a
  simple classifier instead, about 150 times cheaper.
  [Argo](https://arxiv.org/abs/2605.21604)
- **Thinking helps some long-input tasks and hurts others.** It improved counting in long inputs in
  one 2026 study, and made finding things in the input harder in another. In our tests it clearly
  helped. [Thinking helps counting](https://arxiv.org/abs/2609.38958) ·
  [Thinking can hurt finding things](https://arxiv.org/abs/2604.09494)
- **For small machines,** Qwen3.5 9B and 4B were rated the strongest models under 10B and under 5B
  in March 2026, mostly on general tests, not long mail.
  [Artificial Analysis](https://artificialanalysis.ai/articles/qwen3-5-small-models)
- **For big machines,** gpt-oss-120b stood out among 19 open models run locally to summarize
  doctoral theses (ENIAC 2026). It needs about 65 GB.
  [ENIAC 2026 paper](https://sol.sbc.org.br/index.php/eniac/article/download/46854/46611/)

## What we did not test

- **Linux.** sully is built for Mac and Linux, but no brief has been written on Linux with a real
  model. Memory works differently there: the model must fit in the graphics card's own memory, or run
  partly or wholly on the main processor, which is much slower. We have no numbers for either.
- **Windows.** sully does not run on Windows today.
- **Other model servers:** LM Studio and llama.cpp. Memory and speed may differ from Ollama.
- **Other models:** gpt-oss-120b (see the research above) and Qwen3.5 4B. Qwen3.5 9B with thinking
  off.
- **Qwen4 with one request per section.** The run was stopped early.
- **Qwen4 3-bit on a 48 GB machine,** or with a smaller context window (64,000 tokens would be enough
  with one request per section).
- **The truth.** Every score is against Qwen4, not against a hand-marked answer key.

## How much to trust these numbers

- **One mailbox.** Another person's mail may score differently.
- **Few runs.** Three runs per setup at most, one for some. The spread between runs was wide: the
  same model and brief ranged from 73% to 100% recall.
- **The reference is a model.** A message "missed" may be one Qwen4 listed without need.
- **Inputs matched.** Every run saw the same messages; prompts differed only by a random marker sully
  adds to each request, which kept prompt sizes within 1%.

## What would bring smaller machines back

Both the research and our numbers point the same way: small models do well on short, focused tasks.
A design for them would:

1. **Let fixed rules pick the obvious sections:** deliveries, travel, sign-in alerts and
   subscriptions, from senders, headers and the markup many companies put in their mail.
2. **Give the model the hard sections in small batches,** about 10 messages a request, instead of a
   whole section at once.
3. **Score it against a hand-marked answer key** of about 50 messages, so "good enough" has a real
   meaning.

That is a few days of work, and it is not started.

## Repeating the tests

The bench and its plan are in [`tools/modelbench`](../tools/modelbench/PLAN.md). Results, briefs and
the frozen index stay on the tester's own computer and are never committed.
