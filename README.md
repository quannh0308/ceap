<img src="web/public/logo.svg" width="72" height="72" alt="CEAP logo: a loop around a data point that leaves as an arrow forward">

# CEAP

<!-- story:start -->
**CEAP reads your data, learns what drives it, picks where to act next, and checks whether it worked. In your own AWS account.**

<!-- brief:start -->
### What CEAP wrote by itself about 77,072,751 taxi rides

CEAP loaded the TLC yellow taxi trips (77,072,751 rides, January to June
2015) on a dev stage and wrote this brief with no person prompting it.
Quoted word for word from its Summary page, as it read on 21 Dec 2026 at
10:47 UTC:

> **CEAP's brief**
>
> CEAP analysed TLC yellow: 77,072,751 taxi rides, Jan 2015 to Jun 2015, with 2 outside tables: weather and zones. It reads this as city taxi trips in New York (from the time, the place, the amount and the distance), and you as the operator.
>
> **CEAP learnt**
>
> 1. A surcharge is above 0 on weekday rides 16:00 to 19:59 and not at the same weekend hours. Effect unknown, needs a test. *In force · Not your call*
> 2. The top 15 of 262 zones hold 47.2% of weekday rides (25,653,405 of 54,379,602).
> 3. A test on the 15 busiest zones needs new versions of the data to report.
>
> **Built** 10 tables in S3 Tables (2.0 GB), 4 model finders, 1 tip model not in use yet and 71 knowledge entries.
>
> **Runs on its own** after each new version and daily at 04:00 UTC (Glue, Step Functions, Bedrock), Mondays at 03:00 UTC (Glue, Step Functions). Next: 28 Dec.
>
> **Costs** under 0.01 USD a quiet day and 0.05 USD a day over 14 days (estimates; Glue only so far).
>
> **CEAP suggests**
>
> 1. Send "busy here now" by zone and hour to dispatch. You, the operator. *Data agrees · Your call*
> 2. Give drivers a where-to-wait list of the zones that hold the weekday rides. The fleet owner; you can ask them.
>
> 1 more action did not fit here: see Actions.
>
> Written for TLC yellow version 2, 21 Dec 10:47 UTC. Built, Runs and Cost: now.

This quote is the Engineer view. The owner's view of the same brief leaves out
**Built** and **Costs**, which are about CEAP itself.

At scale: CEAP also understood NYC yellow, 962,681,221 rides from 2011 to
2016, unaided in 48 minutes from upload to brief.

<img src="docs/img/tlc-yellow-summary.png" width="800" alt="The TLC yellow Summary page at 1280 px: CEAP's brief with what it analysed, three things it learnt, what it built, what runs on its own, what it costs, and two suggested actions, the first marked Data agrees, Your call">

How it flows. The last three steps run as model recipes
([how CEAP learns](docs/13-how-ceap-learns.md)):

```mermaid
flowchart LR
  data["Your data<br/>in your AWS account"] --> understand["Understand<br/>stories, checks, models"]
  understand --> brief["Brief<br/>written by CEAP"]
  brief --> pick["Pick targets<br/>a model recipe"]
  pick --> send["Send<br/>through your budgets"]
  send --> measure["Measure<br/>against a control group"]
```
<!-- brief:end -->

### Example: a taxi company

The taxi company imports its trip data into CEAP, in its own AWS account. CEAP stores the data. It then builds models that forecast demand by zone and hour, and flag zones that act unusually. Another model predicts trip time. A daily scoring run picks the zone-hours where demand will be high or trips will be slow. It filters them, so no zone gets the same alert twice in an hour and no driver who opted out gets a message. It sends them to the company's own dispatch system or driver app. Afterwards, a measure step compares them with control zone-hours. Each model retrains when new data arrives. A weekly training run puts a new model live only if it predicts a later time window better than the old one.

Trip data names no driver, so the driver opt-out needs the company's own driver list.

### Three pipelines per model

Each model runs as three pipelines. Each pipeline is a chain of blocks, and you can swap any block for another that fits.

```mermaid
flowchart LR
  subgraph p0["Experiment"]
    direction LR
    p0b0["Sample"] --> p0b1["Trials under a cap"] --> p0b2["Compare"] --> p0b3["Promote"]
  end
  subgraph p1["Weekly training"]
    direction LR
    p1b0["Target"] --> p1b1["Train"] --> p1b2["Judge on a later window"] --> p1b3["Accept"]
  end
  subgraph p2["Daily scoring"]
    direction LR
    p2b0["Score"] --> p2b1["Filter"] --> p2b2["Select"] --> p2b3["Send"] --> p2b4["Measure"]
  end
```

- **Experiment:** Tries a few settings on a sample, under a cost cap, and keeps the best one.
- **Weekly training:** Retrains the model, and keeps the new one only if it does better on a later time window.
- **Daily scoring:** Scores, filters and picks the targets, sends them, and measures them afterwards.

### Who it is for

- Data teams that own customer, order or payment tables and must show what their work changed.
- Teams that already run on AWS and want the data to stay in their own account.

Not for:

- Dashboards only. CEAP acts; charts are a side effect.
- Real-time streaming. Runs are daily; online scores run in shadow beside them.
- Teams without an AWS account.

### Safe by design

- Runs in your own AWS account. Your data does not leave it. ([source](docs/07-install-on-aws.md))
- Raw personal values (names, phones, citizen ids) stay in a separate store that only the loading job writes and the send step reads. Shared tables hold hashes, and a guard refuses any model call that holds a personal value. ([source](docs/15-company-data.md))
- A person approves the first real run of every program version. ([source](services/internal/act/gap/live.go))
- Budgets cap every action, for example asks per person per day. ([source](services/internal/act/arbiter/budget.go))
- App changes, accepted checks and agent proposals are written to an audit log. ([source](services/internal/platform/store/audit.go))
- Every program keeps a control group that CEAP leaves alone on purpose. ([source](services/internal/act/chooser/holdout.go))
<!-- story:end -->

### Learn from any kind of data (milestone 51, being built)

CEAP is adding text, images and video to what a model can learn from, on SageMaker beside today's Glue path, which
does not change ([spec](.kiro/specs/51-learn-from-any-kind-of-data/requirements.md)). One line per lane:

- Shared parts (built 2026-12-24): a recipe input names its kind; a learner or backend pin the data cannot support is
  refused; candidates are fit, reserved and settled one by one under a stage compute budget the owner sets, then judged
  in one step; a model version records how it was made.
- Recipe check (built 2026-12-25): a recipe that saves also passes every check its runs make, so a run is never
  refused later for a block version that was never stored, a data version that is not its table's current one, a
  missing time column, a column its table lacks or holds the wrong type for, or a missing required setting; a stored recipe that cannot run says why in its checks, and an S3
  access denial reads as an access problem with the data named; only words CEAP wrote reach the owner, and any
  other job error, of any shape, reads as an unexpected error of its step with the raw text kept in the logs; every
  API reply, block outputs included, passes through the same read rule.
- Input kinds and object sets (built 2026-12-25): the profile tags each column `tabular`, `text`, `image` or `video`
  from its values and, for S3 objects, from their first bytes, and names the event-time column when one has 20 days;
  a folder of images or clips loads in place as a table, from a listing, a manifest or video segment rows, with sizes,
  durations, skipped objects and a data version.
- Embeddings (built 2026-12-25): text, images and video become 1024-number embeddings, each value once by its
  content hash; a personal value in a text is masked first and the rest embedded; each column gets groups, languages
  and an `embedding_share` drift item.
- SageMaker training (built 2026-12-25 on dev): XGBoost on a whole train window of any size, binary or multi-class,
  and a fine-tune of a cached text base, in a private network with no internet, one role per family, the quota
  checked before any spend and one slot per job.
  The export a SageMaker run trains on takes every classify label, a column or an event label; it leaves out a
  feature that reads a leakage column or a column of the label condition, or that has one value; it writes each row
  once; and a run with no feature from the data (only the calendar of its time) fails before training, with the reason.
- Backend rule, split and judge step (built 2026-12-25): one rule reads only the purpose, the input kinds, the label's
  number of values and the sizes, and picks today's Glue flow or the candidates; data with no event time splits by a
  seeded hash of each object; one judge step judges every candidate with today's gate code on the same test rows,
  folds small classes of a multi-class label into `other`, fails a media model whose label sits in the file's own
  columns, and keeps a more complex candidate only when it is clearly better; every version gets a card. A test set
  of any size is judged in Spark, so the judge's driver memory does not grow with the rows.
- Serving SageMaker versions (built 2026-12-25, checked on dev): a version trained on SageMaker scores in batch in
  the score block (trees in the job, a network on CPU Batch Transform). Per event it builds the row from the same
  features, codes, clock, history and calibrator. A feature only batch can build, such as an order's place in its
  customer's history, is read from that scored row's own stored features. An event names its scored row by an
  `entityKey` field or by the data's own key columns (for example `invoice`), and gets that row's batch score; an
  event that names no scored row is refused in words. A network gets an endpoint that follows the live version
  blue/green or rolling, rolls back on its alarms and reserves its hours at the gate. When no live model needs it,
  the endpoint, its configs, models, alarms and scaling are deleted. The 15-minute check also deletes every config,
  model and alarm with this stage's name prefix (`ceap-<stage>-`) that is tagged with a recipe that has no live
  model, whatever the rest of its name; a tagged resource without the prefix is left alone. The same check writes
  back any champion read copy a failed write left wrong. An event is refused when the endpoint or serving file holds another version than
  the live one.
- Registry and health (built 2026-12-25): SageMaker model packages follow CEAP's live model and a console change is set back; a data version lists its models; recipe models get health records, with embedding drift for text, images and video; the model page reads a version's card first.
- Customer SageMaker apps (built 2026-12-25, checked on dev): your own SageMaker training image runs
  as a candidate with network isolation and a role of its own per install, and your own endpoint can fill the score
  block after a contract call and the holdout test ([App Store](docs/08-app-store.md#sagemaker-apps-milestone-51)).
- Recipes CEAP proposes (built 2026-12-25): every understood family gets recipe version 1 for each model its reading
  supports, filed hourly and the moment it is understood, never live until a person approves it; a family left with no
  recipe shows on its Quality page.
- Self-checks: planned.
- Web pages (built 2026-12-25): Columns and checks names the columns read as text, images or video; the recipe page says
  which learners ran, on which trainer and split, how each did against the baseline and which won; Settings > Compute
  shows the owner's compute budget and the quotas CEAP needs; the model page draws a confusion table, images with heat
  maps and video clips with the frames that drove each score.
- Proofs: planned.

### Try it

- Explore the GUI with demo data on your laptop, no AWS needed: `make web-demo`.
- Install it in your own AWS account: [install guide](docs/07-install-on-aws.md).
- Set up a dev stage with the `admin` / `admin` sign-in:
  [new account and timeline](docs/16-new-account-and-timeline.md).
- Build and test it: [develop](docs/18-develop.md).

### Architecture

People and agents reach one Go service layer on Lambda. Data flows into
Iceberg tables through gated Glue jobs, and Athena answers the reads.
Nothing runs all the time, so an idle stage costs close to nothing.

```mermaid
flowchart LR
  people["GUI, CLI<br/>and AI agents"] --> api["API and MCP<br/>Go on Lambda"]
  api --> state["DynamoDB<br/>state"]
  api --> flows["Step Functions<br/>and EventBridge"]
  flows --> glue["Glue jobs<br/>checks, cube, models"]
  glue --> lake["S3 Tables<br/>Iceberg"]
  api --> athena["Athena"] --> lake
  api --> bedrock["Bedrock<br/>proposals and words"]
```

More, with the drawn pictures: [CEAP in depth](docs/17-ceap-in-depth.md#architecture-pictures) and the
[high-level design](docs/02-hld.md).

### Docs

- [CEAP in depth](docs/17-ceap-in-depth.md): the longer sections that were
  on this page: the problem, how it works, the data home, models, Ask CEAP,
  the first programs, measured results, use case packs, the code map,
  architecture and tech stack.
- [Specs](.kiro/specs): one folder per milestone; spec 50 is
  [model pipelines that pick targets](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md),
  and spec 51, being built, is
  [learn from any kind of data](.kiro/specs/51-learn-from-any-kind-of-data/requirements.md)
  (text, images and video on Glue and SageMaker).
- [Implementation plan](docs/04-implementation-plan.md): every milestone,
  its effort and its state.
- [Why CEAP](docs/11-why-ceap.md) and [CEAP for a retail bank](docs/14-for-banks.md).
- [How CEAP learns](docs/13-how-ceap-learns.md): the learning terms and
  the model lifecycle.
- [Vision](docs/01-vision.md), [high-level design](docs/02-hld.md) and
  [entities](docs/05-entities.md).
- [Install on AWS](docs/07-install-on-aws.md),
  [new account and timeline](docs/16-new-account-and-timeline.md) and
  [develop](docs/18-develop.md).
- [Safety and personal data](docs/15-company-data.md),
  [reliability and AI actions](docs/09-reliability-and-ai.md) and
  [scale and availability](docs/10-scale-and-availability.md).
- [GUI guide](docs/06-gui-guide.md), [customer journey](docs/03-customer-journey.md),
  [App Store](docs/08-app-store.md), [real data](docs/12-real-data.md) and
  [measured results](docs/proof/2026-12-13.md) and
  [SageMaker phase 0](docs/proof/51-phase0.md).
