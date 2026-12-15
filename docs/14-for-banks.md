# CEAP for a retail bank

**For:** the head of data at a retail bank.
**Status:** 2026-12-13. Items marked *(coming)* are not built yet.

## The problem

You hold customer, account, payment and log tables. Problems in them stay
in reports: payments nobody has checked, customer records with empty
fields, daily loads that missed a day. Each team writes its own fix, and
nobody can show the board what the fixes changed.

## What CEAP does

**Day 1.** You install CEAP in your own AWS account and point it at a
table, for example a payments table. CEAP writes a plain story of what one
row is, charts every column, runs built-in checks and a learned scan for
unusual rows, and proposes the cheapest fix for each finding.

**Week 1.** You turn a finding into a program. The fraud-check template
holds payments that its model flags and asks the account holder to
confirm them. A practice run shows how many payments it would hold, at
what cost, and changes nothing. An approver starts the first real run.

**Month 1.** Every program keeps a holdout (control group) that CEAP
leaves alone on purpose. The result page compares the two groups, so you
can show a measured change, not an anecdote. A model replaces the simple
rule (the rule baseline) only after it beats the rule at the same budget
on newer data it did not train on.

What runs today was measured on public data, not on a bank's data. On the
PaySim fixture (synthetic mobile money payments) the fraud-check smoke
test held a known fraud and released it on confirm, and a single check
answered within 300 ms at p95 on dev
([milestone 11](../.kiro/specs/11-stop-fraud-while-checking/tasks.md)).
The demo's retail bank tour replays one batch run recorded on dev on
2026-12-13 (`make demo-record`): it found 59 transfers and cash-outs with
no fraud decision on one day of the fixture and held none, because no
payment scored at or above the 0.8 hold threshold. Its result page has no
outcomes yet. Other measured results are in [why CEAP](11-why-ceap.md).

## What it needs

- **Tables:** a payments table with an amount, a time and an account id;
  more tables for more programs.
- **Roles:** an AWS account where you can deploy CDK stacks, and a user
  pool group `approvers` for the people who install apps and accept checks.
- **Approvers:** at least one person who approves each program's first
  real run.
- **A channel:** to ask account holders, a webhook or an email sender you
  verify in Amazon SES.

## What stays in your account

All data, all runs, all models and the language model calls stay in your
AWS account. Personal data is masked before a language model sees a
sample, and a language model sees at most 20 masked sample rows, never a
full table. See [install on AWS](07-install-on-aws.md).

## Honest limits

- CEAP does not score credit or decide loans.
- CEAP does not replace your fraud system. It holds and confirms payments
  that its model flags, with a person in the loop.
- Runs are daily. Online scores run in shadow beside them (milestone 25,
  online scoring).
- CEAP builds value tiers, RFM segments and campaign lists (milestones 29
  and 33). It picks the customers; your campaign tool contacts them.
- The demo has a five-step retail bank tour on synthetic payments; the
  rest of the demo data is a gift shop.

## Next step

Run the demo on your laptop (`make web-demo`), then follow the
[install guide](07-install-on-aws.md) in a sandbox account.
