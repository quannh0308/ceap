# Why CEAP

**For:** heads of data, data product owners and their teams.
**Status:** updated 2026-12-13. Items marked *(coming)* are milestones
25 and 30, which are being built now; everything else runs today on a
dev stage in AWS.

## The promise

**CEAP finds what is wrong or missing in your customer data, decides the
cheapest action that fixes it, and proves the result against a control
group. In your own AWS account.**

Understand your data. Act on what is wrong. Prove it worked.

## The problem

You already have the data: customers, orders, payments, logs. What you do
not have is a steady way to turn it into action.

- **Problems stay in dashboards.** A report shows 4,382 products without a
  description or 243,007 orders without a customer. Nobody owns the fix.
- **Every team builds its own fix.** One team writes a script, another
  emails people, a third opens tickets. Nobody decides which action fits
  which problem, or how often a customer may be contacted.
- **Nobody can prove it worked.** A campaign "went well". Compared to what?

## What CEAP does

### 1. Understand your data

Point CEAP at a table. Minutes later it tells you, in plain words, what one
row is, what the data is good for and what it needs: "4,382 product lines
have no description; CEAP can fill about 86% of them from other rows." Every
number comes from a check on your data, not from a guess. Charts show every
column; a learned scan flags the rows that look unlike the rest.

CEAP also tells you what your data does not have and should: "there is no
customer email, so CEAP cannot ask any customer anything", "the customer id
is empty on 243,007 lines", "there is no product category". Each need says
what it would unlock. "Ask the owner" sends the request to the team that
owns the data, to their webhook or as a file their tools pick up, or gives
you the text to send yourself. The owner says yes or no with the link in
the request. When a new version brings the column, CEAP says how many rows
are now actionable and which templates you can set up. Home reminds you of
requests that waited more than 30 days.

### 2. Act on what is wrong

For every finding CEAP proposes the cheapest action that fits, and turns it
into a program in one click. A program says which records count as a gap,
which actions may close them, how many per day, and how often one customer
may be contacted.

| Action | What CEAP does | Example |
|---|---|---|
| Auto-fill | fills a value from your own data when it is confident | a product description from another row with the same code |
| Ask | asks the one person who knows | a buyer for a rating, a catalog owner for a description |
| Hold | holds a risky record until someone confirms it | a payment a fraud model flags |
| Fix | reruns the job that broke the data | a daily load that missed a partition |
| Route | sends the problem to its owner | an issue in the owner's tracker |
| Hand off | delivers a list to the system that acts on it | this week's customers to reward, to your email platform |

**CEAP decides; your systems deliver.** CEAP does not replace your email
platform, your CRM or your fraud system. It decides who, why and how many,
within budgets and with an approver for every real run, and hands the list
to the tool you already use. The tool tells CEAP what it sent, by an API
call or a file next to the list. A customer with no receipt counts as
unknown, never as reached, and the holdout is never in the list.

### 3. Prove it worked

Every program leaves a small holdout (control group) alone on purpose. CEAP then
compares the records it acted on with the ones it did not, using your own
later data, not the delivery tool's report.

- **Measured on real runs** ([readouts of 2026-12-13](proof/2026-12-13.md)):
  1,016 of 1,036 product descriptions present and right, against 0 of 147
  in the holdout (UCI Online Retail II, 1,067,371 rows). Asked
  customers answered 61.6% of the time, the holdout 5.7%: 56 points
  more (Olist orders, with the answers replayed from the data, not sent to
  real people).
- **Measured at scale** ([scale and availability](10-scale-and-availability.md)):
  10 million rows were ready in 24 minutes, and a live run over 1 million
  gaps took 3 minutes, for about $0.47 of Glue compute in total. API reads
  at 50 requests per second had a p95 of 131 ms, and 99.92% were answered.
- **Measured on AI actions** ([reliability and AI](09-reliability-and-ai.md)):
  grounded Enrich wrote 195 of 200 hidden descriptions right, against 28.0%
  for copying from a matching row, for $0.0002 a fill. The operations agent
  named the expected cause of 13 of 16 recorded failures, for $0.0058 in
  total. A person accepts or dismisses each of its proposals.
- When a model ranks who to act on first, it replaces the simple rule (the
  rule baseline) only after it beats the rule at the same budget on newer
  data it did not train on. See [how CEAP learns](13-how-ceap-learns.md).

## Three teams, one loop

**A retail bank.** Hold payments a fraud model flags and confirm them with
the account holder, measured against a holdout. Every Monday, the
customers about to leave, handed to the bank's campaign tool as one file,
with the result measured from later data against customers who got nothing.

**An online shop.** Fill missing product descriptions from your own data,
ask the catalog owner only for the rest, and keep the catalog complete as new
products arrive.

**A marketplace.** Ask buyers for a review after delivery, at most once a
day per person, and see which reminders actually bring reviews.

The loop keeps going: every new version of the data is checked again, every
program runs on its schedule, models retrain when they can do better, and the
App Store adds new kinds of checks, actions and connectors without changing
CEAP's core.

## Safe by design

- **Runs in your own AWS account.** Your data never leaves it.
  ([install guide](07-install-on-aws.md))
- **Personal data is masked** before any language model sees a sample.
  ([code](../services/internal/platform/llm/prompt.go))
- **A person approves the first real run** of every program version, and
  only approvers can install apps or accept checks.
  ([code](../services/internal/act/gap/live.go), [App Store](08-app-store.md))
- **Budgets cap every action**: contacts per person per day, API spend per
  day, holds and job reruns. ([code](../services/internal/act/arbiter/budget.go))
- **Changes are audited**: app installs and settings, accepted checks and
  the operations agent's proposals. ([code](../services/internal/platform/store/audit.go))
- **A holdout is always kept**, so every result is compared with
  records CEAP left alone. ([code](../services/internal/act/chooser/holdout.go))

## What CEAP is not

- Not a BI tool: it acts, and dashboards are a side effect.
- Not a campaign or email platform: it decides and hands off.
- Not a credit or lending decision engine.
- Not real-time today: runs are daily. Fraud checks can score one payment
  on request (p95 at most 300 ms on dev,
  [milestone 11](../.kiro/specs/11-stop-fraud-while-checking/tasks.md)); online scoring for any program runs
  in shadow first ([milestone 25, online scoring](09-reliability-and-ai.md)).
- Not a customer segmentation tool: it puts customers in five value tiers
  by fixed rules (milestone 29, lists for your campaigns) and in RFM
  segments (milestone 33, business questions) to build campaign lists. It
  has no model of customer value.

## Try it

- Explore the GUI with demo data, no AWS needed: `make web-demo`.
- Install it in your own account: [install guide](07-install-on-aws.md).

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
