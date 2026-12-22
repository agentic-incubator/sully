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
  for small models. A different design may bring 32 GB machines in (see [Recommendations](#recommendations)). Two partial fixes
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

All runs read **the same frozen copy** of one person's sully index: over 100,000 messages from Gmail and
Outlook, as Apple Mail keeps them. The copy was made read-only before the first run, so every model
saw exactly the same mail. The mail itself is private and is not part of this page or the repository.
Only counts and scores are reported here.

Each run wrote the briefs a person can ask for:

| Brief | Period | Messages in the period | Messages sully handed the model | Read in full |
|---|---|---|---|---|
| Daily | 1 day | about 100 | about 20 | about 15 |
| Weekly | 1 week | about 900 | about 150 | about 70 |
| Monthly | November 2026 | over 3,000 | about 270 | about 60 |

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
below against its own text. Little of it is about email. Most is about long inputs in general. The
[appendix](#appendix-every-source-we-used) lists every source, including the ones behind the
sampling settings.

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

## Recommendations

The goal is a brief that works on ordinary hardware, with **32 GB of memory as the low end**. Today
only a 64 GB Mac gets a good brief. Closing that gap needs a smaller model and a different way of
asking it. None of this is tested yet.

### 1. Pick a model that fits 32 GB

On a 32 GB machine the model should stay under about 20 to 22 GB, counting the memory it uses while
reading. Qwen4 35B does not fit, even at 3-bit. The candidates most often named for 32 GB machines in
late 2026 guides:

| Model | Download (guides) | Why consider it |
|---|---|---|
| **Qwen3.6 27B** | about 17 to 19 GB | Named most often for 32 GB Macs. Every part of the model works on every word, which tends to make it steadier |
| **Qwen3.6 35B-A3B** | about 23 to 24 GB | The previous version of the one model that did well here. Fits only with short requests |
| Gemma 4 26B (tested) | 18 GB | Fits, but found 73 to 84% of what Qwen4 found, and looped |

These sizes come from guides, not tests. Check them in Ollama before downloading.

### 2. Change how sully asks

Both the research and our numbers say small models do well on short, focused tasks and badly on one
very long one. A design for 32 GB machines would:

1. **Let fixed rules fill the obvious sections:** deliveries, travel, sign-in alerts and
   subscriptions, from senders, headers and the markup many companies put in their mail. No model
   needed.
2. **Give the model only the hard sections** (Needs you, People, Threads) **in batches of about 10
   messages**, with thinking on. Small requests also keep memory low.
3. **Keep one request per section as the fallback** for models that loop. It is already built.

### 3. Measure against the truth

Mark about 50 messages by hand (about 20 minutes): which section each belongs in, or none. Then
"accurate" means right, not "agrees with Qwen4", and any model or design can be scored fairly.

### 4. Then test, in this order

1. Both Qwen3.6 models on today's design, one request per section, thinking on.
2. The better one on the new design (rules plus small batches).
3. On a real 32 GB machine, to confirm memory.
4. On Linux.

### Until then

- Recommend **Qwen4 35B, thinking on, on a Mac with 64 GB** for the local brief.
- Say plainly that machines under 64 GB are not supported for a good local brief yet.
- Update [Engines](engines.md), which still uses Qwen3.5 9B as its example.

## Repeating the tests

The bench and its plan are in [`tools/modelbench`](../tools/modelbench/PLAN.md). Results, briefs and
the frozen index stay on the tester's own computer and are never committed.

## Appendix: every source we used

These are all the sources behind the choices in the tests and on this page, grouped by question.
"Checked" means we read the source itself and the line here matches it. "Guide" means a blog or
vendor guide, useful for sizes and names, but not a study.

### Does a long request make a model worse?

| Source | What it found | How we used it | |
|---|---|---|---|
| Modarressi et al., [NoLiMa: Long-Context Evaluation Beyond Literal Matching](https://arxiv.org/abs/2502.05167), ICML 2025 | 13 models that claim 128,000 tokens: at 32,000, 11 fell below half their short-text score | Why sully should not send 70,000 tokens in one request | Checked |
| [Context Length Alone Hurts LLM Performance Despite Perfect Retrieval](https://arxiv.org/abs/2510.05381), 2025 | Accuracy fell 14% to 85% from length alone, across five models; 24% for one 8B model at 30,000 tokens | Same | Checked |
| [A MapReduce Approach to Effectively Utilize Long Context Information](https://arxiv.org/abs/2412.15271), 2024 | Splitting retrieved text into short parts raised accuracy in medical question answering, with no change to the model | The idea behind one request per section, and small batches | Checked |

### How do small models cope?

| Source | What it found | How we used it | |
|---|---|---|---|
| [Small Language Models: Survey, Measurements, and Insights](https://arxiv.org/abs/2409.15790), 2024 (revised 2025) | 0.5B models lost most of their accuracy on long inputs; a 3B model held up much better | Why the smallest models are not tried | Checked |
| Artificial Analysis, [Qwen3.5 small models](https://artificialanalysis.ai/articles/qwen3-5-small-models), March 2026 | Qwen3.5 9B and 4B rated the strongest under 10B and under 5B, on general tests | Why Qwen3.5 9B was the small model we tried | Checked |
| [Open-Weight Language Models for Long-Context Academic Summarization](https://sol.sbc.org.br/index.php/eniac/article/download/46854/46611/), ENIAC 2026 | gpt-oss-120b stood out among 19 open models run locally to summarize doctoral theses | A candidate for big machines, not tested | Checked |

### Does thinking help?

| Source | What it found | How we used it | |
|---|---|---|---|
| [How CoT Reasoning Improves Long-Context Counting](https://arxiv.org/abs/2609.38958), 2026 | Thinking improved counting in long inputs, most for large counts | Thinking on for Qwen | Checked |
| [RecaLLM: Addressing the Lost-in-Thought Phenomenon](https://arxiv.org/abs/2604.09494), 2026 | Long thinking can make it harder to find things in the input | Why we measured thinking on and off instead of assuming | Checked |

### Which sampling settings, and can a run be repeated?

| Source | What it found | How we used it | |
|---|---|---|---|
| Renze and Guven, [The Effect of Sampling Temperature on Problem Solving](https://arxiv.org/abs/2402.05201), Findings of EMNLP 2024 | No significant change in accuracy for temperatures from 0 to 1.0 | Safe to use each maker's own settings (temperature 1.0) instead of sully's 0.3 | Read earlier |
| Holtzman et al., [The Curious Case of Neural Text Degeneration](https://arxiv.org/abs/1904.09751), ICLR 2020 | Always picking the likeliest next word makes text repeat itself | Why low temperature can cause the loops Gemma showed | Read earlier |
| Welleck et al., [Neural Text Generation with Unlikelihood Training](https://arxiv.org/abs/1908.04319), ICLR 2020 | Repetition comes from how models are trained, not only from settings | Same | Read earlier |
| Nguyen et al., [Turning Up the Heat: Min-p Sampling](https://arxiv.org/abs/2407.01082), ICLR 2025 | A sampling method that keeps text coherent at higher temperatures | An option, not used | Read earlier |
| Atil et al., [Non-Determinism of "Deterministic" LLM Settings](https://arxiv.org/abs/2408.04667), 2024 | Even at temperature 0, answers and accuracy vary from run to run | Why every setup ran several times with fixed seeds | Read earlier |
| Thinking Machines, [Defeating Nondeterminism in LLM Inference](https://thinkingmachines.ai/blog/defeating-nondeterminism-in-llm-inference/), 2025 | Run-to-run differences come largely from how servers batch requests | Same | Read earlier |
| Wang et al., [Self-Consistency Improves Chain of Thought Reasoning](https://arxiv.org/abs/2203.11171), ICLR 2023 | Taking the majority of several answers beats one answer | Why the reference is what most of three runs listed | Read earlier |

"Read earlier" means we read these while planning the tests, before this page, and did not check them
again for this appendix.

### Has anyone studied email?

| Source | What it found | How we used it | |
|---|---|---|---|
| [Argo: Efficient Importance Labeling for Enterprise Email Systems](https://arxiv.org/abs/2605.21604), May 2026 | A large model is far too costly at email volume; a chain of small models plus a simple classifier cut the cost about 150 times | Support for rules and small models doing most of the sorting | Checked |

### Which models fit which machine?

| Source | What it says | |
|---|---|---|
| Ollama, [gpt-oss:120b](https://ollama.com/library/gpt-oss:120b) | About 65 GB | Checked |
| Ollama, [qwen3.5:9b](https://ollama.com/library/qwen3.5%3A9b) | Listed at 6.6 GB. The copy we downloaded was 7.6 GB | Checked |
| Google, [Gemma 4 model card](https://ai.google.dev/gemma/docs/core/model_card_4) | The model family we tested as Gemma | Checked |
| [Gemma 4 benchmark page](https://gemmai4.com/benchmark/) (not Google's) | Long-input scores for Gemma 4 | Guide, not confirmed at the source |
| [Best local LLM for a 16 GB laptop](https://www.promptquorum.com/prompt-bites/best-local-llm-16gb-ram-laptop) | Qwen3.5 9B for 16 GB machines | Guide |
| [ModelFit: Qwen 3.6 on Mac](https://modelfit.io/blog/qwen-36-on-mac/) | Qwen3.6 27B (about 17 to 19 GB) as the pick for 32 GB Macs | Guide |
| [LLMCheck: running Qwen 3.6 on a Mac](https://llmcheck.net/guides/run-qwen-4-1-mac/) | Qwen3.6 35B-A3B tight on 24 GB, comfortable on 32 GB | Guide |
| [AI on Mac: Qwen3.6 setup](https://ai-on-mac.com/articles/qwen3-6-mac-setup/) | Qwen3.6 35B-A3B limited to short requests on 32 GB | Guide |

The sampling settings each model ran with (for example temperature 1.0, top_p 0.95, top_k 20 for
Qwen) are the ones the models carry in Ollama, which follow their makers' published settings. We read
them with `ollama show`.
