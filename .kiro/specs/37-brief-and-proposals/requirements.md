# Requirements Document

## Introduction

CEAP reads data, understands it, learns from it (milestone 36) and
suggests actions. Today it starts in only one way: from the data alone.
A person who knows the data ("one customer can have several ids", "we
want more reviews on new products, at most one ask a week") has nowhere
to say so, apart from a column meanings form and a one-line program
goal.

After this milestone CEAP takes two kinds of input through one
pipeline:

- **Data only:** CEAP proposes goals itself from what it noticed and
  learned, and states its assumptions.
- **Data and a brief:** a person writes free text with data
  explanations, goals and limits. CEAP turns it into claims, checks each
  claim against the data, and lets it shape the goals, the outcomes it
  learns and the actions it ranks.

Both end in **proposals**: one short page per goal with what CEAP saw,
what it would do, the expected result against the simple rule, the
risks, and at most 3 questions only a person can answer.

## Glossary

- **Brief:** free text from a person about a dataset family.
- **Claim:** one statement taken from a brief: a definition, a goal or
  a limit.
- **Check:** a version-pinned query that confirms, contradicts or cannot
  test a claim.
- **Goal:** a measurable aim with an outcome CEAP can learn.
- **Proposal:** a goal with its evidence, action, expected result, risks
  and open questions.

## Requirements

### Requirement 1: Read a brief

1. A person SHALL be able to give a brief per family as free text up to
   4,000 characters, and change it later. Each version SHALL be kept.
2. CEAP SHALL turn a brief into claims of three kinds (definition, goal,
   limit), each with the sentence it came from. The language model only
   proposes claims; a schema check rejects any claim that names a column
   or table the family does not have.
3. Without a brief CEAP SHALL run in data-only mode and say so.

### Requirement 2: Check every claim against the data

1. Each definition claim SHALL get a check: confirmed, contradicted or
   cannot test, with the numbers. Example: "customer_id is a person"
   is contradicted, 99,441 ids belong to 96,096 people.
2. A confirmed definition SHALL update column roles and meanings. A
   contradicted one SHALL not, and SHALL be shown with the numbers.
3. Goal and limit claims SHALL be checked for feasibility: the outcome
   can be built from the family, and the limit can be enforced by an
   existing setting (cadence, budget, cooldown, holdout, channel).

### Requirement 3: Goals

1. In data-only mode CEAP SHALL propose at most 5 goals from mined facts
   and learned outcomes, ranked by expected value and by whether the
   data can support them, each with its assumptions stated.
2. With a brief, the brief's feasible goals SHALL come first, then at
   most 2 goals CEAP found itself, marked as such.
3. Each claim, goal and number SHALL say whether it came from the data,
   the brief, or both.

### Requirement 4: Learn any goal's outcome

1. A goal's outcome SHALL be written as a label query by the language
   model and accepted only after the read-only validator passes, the
   query is pinned to the family's versions, and the leak test passes.
2. Accepted outcomes SHALL be learned by the milestone 36 brain with
   the same judge against a rule baseline.
3. An outcome that fails a check SHALL be shown with the reason.

### Requirement 5: Proposals

1. Each goal SHALL get a proposal: what CEAP saw (facts with numbers),
   what it would do (actions), the expected result and who decides it
   (model or rule), risks, and at most 3 open questions.
2. Limits from the brief SHALL be applied to the actions.
3. A person SHALL accept, edit or reject a proposal. Accept starts its
   actions; every decision is stored and feeds the learning loop.
4. Every number SHALL come from a stored check, profile, rollup or
   pinned query; the language model only words.

### Requirement 6: Proof

1. On Olist, online retail and PaySim, run data-only and with a brief;
   the brief SHALL change the proposals in the stated direction.
2. A brief with one wrong claim SHALL get that claim contradicted with
   the numbers.
3. A no-context reviewer SHALL say what CEAP proposes and why in one
   minute.
