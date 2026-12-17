# CEAP: close data gaps with the cheapest action that works

**Status:** draft for review, 2026-12-09.

**Recommendation:** Build CEAP (Customer Engagement and Action Platform) as a
gap-to-action platform on AWS. CEAP finds gaps in your data and closes each
one with the cheapest action that works: fill it, fetch it, fix it, hold it,
route it, or ask the right person. Every use case is one YAML program on one
shared flow, and every program is measured against a holdout (control
group): people CEAP leaves alone on purpose.

## 1. What is the problem?

Data has gaps all the time: a product with no description, an order with no
rating, a payment nobody has confirmed, a partition that never arrived.
Teams close them in ad hoc ways, and three things go wrong:

- **One fix per team.** One team writes an imputation script, another sends
  emails, a third pages an owner. Nothing decides which action fits which gap.
- **People are asked too often.** Asking is the most expensive action, yet it
  is often the default, and several programs can ask the same person on the
  same day.
- **Nobody measures the result.** Teams count sends and fills. They rarely
  check whether the gap really closed, or whether an auto-filled value was
  right.

## 2. What is the solution?

One flow with seven steps (figure 1). A program spec fills in each step.

<picture><source media="(max-width: 700px)" srcset="figures/flow-narrow.svg"><img src="figures/flow.svg" alt="The flow: find a gap, pick the cheapest action that closes it"></picture>

1. **Find gaps.** A Glue job finds what is missing or wrong, and where.
2. **Eligibility.** Opt-outs, cooldowns and program rules remove gaps that
   must not be acted on.
3. **Choose action.** For each gap, pick the action with the best expected
   value minus cost, given its confidence.
4. **Arbitrate.** One step for all programs. It enforces budgets: asks per
   person per day, spend on paid APIs, and concurrent job reruns.
5. **Execute.** One executor per action kind.
6. **Capture.** Answers, filled values and job results come back as events.
7. **Measure.** Did the gap close, and was the filled value right? A holdout
   per program, and masked known values for auto-fill accuracy.

**Six action kinds:**

| Kind | What it does | Example | Main cost |
|---|---|---|---|
| Ask | request the missing thing from a person | ask a buyer for a rating | the person's attention |
| Auto-fill | derive it from data you already have | copy a description from another row with the same stock code | wrong values |
| Enrich | fetch it from an outside source | geocode an address | API spend |
| Fix | repair the process that made the gap | rerun a failed job | compute, load |
| Hold | stop harm while the gap is open | hold a risky payment | friction for good users |
| Route | send it to a human work queue | open an issue for the table owner | team time |

**First programs, on free public data:**

| Program | Data | Actions | Success metric |
|---|---|---|---|
| Catalog fill | [UCI Online Retail II](https://archive.ics.uci.edu/dataset/502/online+retail+ii) | auto-fill, else ask the owner | accuracy on masked rows |
| Review request | [Olist e-commerce](https://www.kaggle.com/datasets/olistbr/brazilian-ecommerce) | ask | answers per 1,000 asks |
| Fraud check | [PaySim](https://www.kaggle.com/datasets/ealaxi/paysim1) | hold, then ask | loss vs holdout |
| Data fix (later) | [NYC taxi trips](https://www.nyc.gov/site/tlc/about/tlc-trip-record-data.page) | fix, else route | time to fix |

**Build order:** Ask and Auto-fill first, because the choice between them is
the core demo. Hold comes with the fraud program, Fix and Route with the
data fix program, and Enrich last.

**Where AI helps.** Models score each option with a predicted
probability (chance), for example that a person answers or that a payment
is fraud. Each filled value carries a confidence. An LLM (Bedrock) drafts
program specs and question wording, and can auto-fill from text. Code
decides which action runs, and when. The LLM never sees full tables.

**Model training is generic.** Any program can declare a model. A weekly
workflow trains it and promotes it only when it beats the champion model
(the version in use) at the same budget. Details are in doc 02, high-level design, and the terms in doc 13, how
CEAP learns.

## 3. What are the alternatives?

Effort is focused build days with AI help, review time included.

| | A. Gap-to-action platform (preferred) | B. Solicitation only | C. One pipeline per use case | D. Data-quality gap tool |
|---|---|---|---|---|
| What it is | six action kinds, chosen per gap, with budgets and holdout | the same flow with Ask as the only action | a separate pipeline for each program | find gaps, file issues |
| Useful for | any team whose data has gaps | products that ask people for things | one team, one use case | data engineers |
| Portfolio signal | high: data, ML, decisions, API, MCP, experiments | high, narrower | low: a common pattern | medium |
| Market | choosing the action per gap is rare | arbitration and measured uplift are rare | crowded | crowded |
| Effort | 26-35 days | 25-34 days | 15-20 days | 10-14 days |
| Main risk | scope grows | always asks, even when a fill would do | no new idea | looks like a clone |

**Recommendation:** A. It costs about one extra day over B, because the
other action kinds come later, and it answers the question B cannot: should
we ask at all?

## 4. What are the trade-offs?

- **Six kinds vs a sharp demo.** All six are in the model, but only Ask and
  Auto-fill are built before Gate A.
- **Auto-fill can be wrong.** Each filled value carries a confidence and a
  source. Values below the program's threshold go to Ask or Route instead.
- **Simulated holdout.** Every Olist buyer was surveyed, so there is no real
  holdout. A response model learned from the data replays answers. The
  README says so.
- **Three languages.** Each is forced by its job: Glue runs Python, CDK and
  React are best in TypeScript, and Go gives small, fast Lambdas.

## 5. Open decisions

1. **Option A?** Yes or no.
2. **Rust.** Keep it as a stretch goal for the online fraud scorer, or drop it.
3. **Enrich source.** Decided in milestone 22: the reference text is a
   dataset's own text columns, indexed by the `rag-enrich` app's index
   connector. Files must first be uploaded as a CSV dataset. The first
   source is the UCI Online Retail II descriptions.

## CEAP asks the questions

The main purpose of CEAP is to understand data well enough to ask the
right questions itself, then answer them. It reads a dataset and the
tables linked to it, mines them for notable facts (one value that holds
most rows, a few sellers that hold most sales, dates in the wrong order,
scores that move with delivery time, rows far from the rest) and asks
about the strongest ones with the real names and numbers of that data.
On the Olist tables it asks why 1-star reviews come with deliveries 21.3
days after purchase against 10.7 days for 5-star ones; on payments it
asks why fraud is 2.5x higher for one transfer type. Every number comes
from SQL that reads one pinned version of each table; a language model
may word the question, never count.
