# CEAP: a generic solicitation platform on AWS

**Status:** draft for review, 2026-12-09.

**Recommendation:** Build CEAP as a generic solicitation platform. One
primitive, the **ask**, covers every case: a request to a person to supply
something that is missing. Each use case is one YAML program spec on one
shared flow. The platform runs on AWS, deploys with one `cdk deploy`, and
measures every program against a holdout.

## 1. What is the problem?

Products ask people for things all the time: a review after delivery, a
survey answer after a support ticket, "was this you?" after a risky payment,
a fix from the owner of a broken table. Three things usually go wrong:

- **Each program is built on its own.** A new ask means a new pipeline, so
  the rules for eligibility, cooldowns and channels are copied each time.
- **Nobody arbitrates.** Five programs can ask the same person on the same
  day, and nobody decides which ask matters most.
- **Nobody measures the answer.** Teams count sends and opens. They rarely
  check whether the answer filled the gap, compared with people not asked.

## 2. What is the solution?

One flow with seven steps (figure 1). A program spec fills in each step.

![One ask flow, many programs](figures/fig1_flow.png)

1. **Candidates.** A Glue job finds who could be asked, and why, from the
   lake (for example, orders delivered yesterday).
2. **Eligibility.** Opt-outs, cooldowns and program rules remove people.
3. **Rank.** Score = value of the answer x chance that the person answers.
   It starts as a rule and becomes a trained model when the model wins.
4. **Arbitrate.** One step for all programs. It caps the asks per person per
   day and picks the highest-value asks first.
5. **Send.** Email, push, webhook, or a tool on another MCP server.
6. **Capture.** Answers come back as events and are joined to their ask.
7. **Measure.** A random holdout per program gives the lift.

**First programs, on free public data:**

| Program | Data | Who is asked | Success metric |
|---|---|---|---|
| Review request | [Olist e-commerce](https://www.kaggle.com/datasets/olistbr/brazilian-ecommerce), 100K orders with reviews | buyer | answers per 1,000 asks |
| Fraud check | [PaySim](https://www.kaggle.com/datasets/ealaxi/paysim1), synthetic mobile money | account holder | loss vs holdout |
| Data fix (later) | [NYC taxi trips](https://www.nyc.gov/site/tlc/about/tlc-trip-record-data.page), monthly Parquet | table owner | time to fix |

**Where AI helps.** A trained model ranks asks. An LLM (Bedrock) drafts a
program spec from a plain-words goal and drafts the question wording. Code
decides who is asked, when, and how often. The LLM never sees full tables.

**Model training is generic.** Any program can declare a model. A weekly
workflow trains it and promotes it only when it beats the current one.
Details are in doc 02, high-level design.

## 3. What are the alternatives?

Effort is focused build days with AI help, review time included.

| | A. Generic solicitation platform (preferred) | B. One pipeline per use case | C. Data-quality gap tool | D. MCP server only |
|---|---|---|---|---|
| What it is | one ask flow, YAML programs, arbitration, holdout | a separate pipeline for each program | find data gaps, file issues | agent tools over a lake |
| Useful for | any product that asks people for things | one team, one use case | data engineers | agent users |
| Portfolio signal | high: data, ML, API, MCP, GUI, experiments | low: a common pattern | medium | medium, narrow demo |
| Market | arbitration and measured lift are rare | crowded | crowded | medium |
| Effort | 25-34 days | 15-20 days | 10-14 days | 6-9 days |
| Main risk | scope grows | no new idea | looks like a clone | no visual demo |

**Recommendation:** A. It is the only option with a new story (one flow,
arbitration across programs, measured lift).

## 4. What are the trade-offs?

- **Generic flow vs sharp demo.** Gate A in the plan makes the review
  program run end to end before a second program starts.
- **Simulated holdout.** Every Olist buyer was surveyed, so there is no real
  holdout. A response model learned from the data replays answers. The
  README says so.
- **Three languages.** Go, Python and TypeScript cost more setup than one.
  Each is forced by its job: Glue runs Python, CDK and React are best in
  TypeScript, and Go gives small, fast Lambdas.
- **AWS only.** No local-first copy, so there is less double work. Unit
  tests still run offline on synthetic fixtures.

## 5. Open decisions

1. **Option A?** Yes or no.
2. **Name.** Decided: `ceap`.
3. **Rust.** Keep it as a stretch goal for the online fraud scorer, or drop it.
