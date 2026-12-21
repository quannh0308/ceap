<img src="web/public/logo.svg" width="72" height="72" alt="CEAP logo: a loop around a data point that leaves as an arrow forward">

# CEAP

<!-- story:start -->
**CEAP reads your data, learns what drives it, picks where to act next, and checks whether it worked. In your own AWS account.**

<!-- brief:start -->
### What CEAP wrote by itself about 962,681,221 taxi rides

CEAP loaded the NYC yellow taxi trips (962,681,221 rides, 2011 to 2016)
on a dev stage and wrote this brief on 21 Dec 2026 at 02:54 UTC, with no
human prompt. Quoted word for word from its Summary page:

> CEAP analysed NYC yellow: 962,681,221 taxi trips, Jan 2011 to Dec 2016, with 2 outside tables: weather and zones. It reads this as city taxi trips (from the time, the place, the amount and the distance), and you as the operator.
>
> No rider id: CEAP cannot follow a rider across trips.
>
> **CEAP learnt**
>
> 1. The improvement surcharge was above 0 on 94.4% of rides in January 2015, compared to 0.0% in the 3 months before. The CEAP cannot separate the start of the improvement surcharge in January 2015 from the change already under way: 11 of the 12 months before moved the same way.
> 2. 1 of 265 zones looks unusual.

<img src="docs/img/nyc-yellow-summary.png" width="800" alt="The NYC yellow Summary page: CEAP's brief with what it analysed, what it learnt, what it built, what runs on its own, what it costs and what it suggests">

How it flows. Dashed boxes are coming in
[spec 50](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md):

```mermaid
flowchart LR
  data["Your data<br/>in your AWS account"] --> understand["Understand<br/>stories, checks, models"]
  understand --> brief["Brief<br/>written by CEAP"]
  brief --> pick["Pick targets<br/>(coming, 50d)"]
  pick --> send["Send<br/>(coming, 50e)"]
  send --> measure["Measure<br/>(coming, 50f)"]
  classDef coming stroke-dasharray: 5 5
  class pick,send,measure coming
```
<!-- brief:end -->

### Example: a taxi company

The taxi company imports its trip data into CEAP, in its own AWS account. CEAP stores the data. It then builds models that forecast demand by zone and hour, and flag zones that act unusually. Another model predicts trip time. *(coming, [task 50c](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))* A daily scoring run picks the zone-hours where demand will be high or trips will be slow. *(coming, [task 50d](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))* It filters them, so no zone gets the same alert twice in an hour and no driver who opted out gets a message. *(coming, [task 50d](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))* It sends them to the company's own dispatch system or driver app. *(coming, [task 50e](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))* Afterwards, a measure step compares them with control zone-hours. *(coming, [task 50f](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))* Each model retrains when new data arrives. A weekly training run puts a new model live only if it predicts a later time window better than the old one. *(coming, [task 50c](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))*

Trip data names no driver, so the driver opt-out needs the company's own driver list.

### Three pipelines per model *(coming, [task 50b](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))*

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

- **Experiment:** Tries a few settings on a sample, under a cost cap, and keeps the best one. *(coming, [task 50g](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))*
- **Weekly training:** Retrains the model, and keeps the new one only if it does better on a later time window. *(coming, [task 50c](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))*
- **Daily scoring:** Scores, filters and picks the targets, sends them, and measures them afterwards. *(coming, [task 50d](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))*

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
  [model pipelines that pick targets](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md).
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
  [measured results](docs/proof/2026-12-13.md).
