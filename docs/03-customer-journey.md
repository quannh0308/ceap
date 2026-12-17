# CEAP: customer onboarding journey

**Status:** draft for review, 2026-12-09. Read doc 01, vision, and doc 02,
high-level design, first.

**Summary:** A new customer reaches a first preview of real gaps in under
30 minutes after deploy, with nothing executed. The first action runs only
after a person approves it. The same 8 stages work from the REST API or an AI
agent, and the GUI covers them on its Home, Data, Programs and Apps pages
(see the [GUI guide](06-gui-guide.md)); some stages always need a person.

<picture><source media="(max-width: 700px)" srcset="figures/journey-narrow.svg"><img src="figures/journey.svg" alt="Onboarding: the same 8 stages from the GUI, the API or an agent"></picture>

## 1. The customer

Mia (invented) runs data for a small online shop. She has a year of order
lines in S3: invoice, stock code, description, quantity, price, customer and
country. About 1 in 50 rows has no product description, and nobody knows
which products need fixing first. She has an AWS account and a sending
domain for email.

**What she wants:** fewer broken product pages, without spamming her catalog
team.

**What she brings:** the AWS account, one dataset, an email domain or a
webhook URL, and 1-2 hours across the first week.

## 2. The journey, stage by stage

Times are targets on the sample data, not measurements.

| # | Stage | What Mia does | What CEAP does | Target time |
|---|---|---|---|---|
| 1 | Deploy | runs `cdk deploy` in her account and creates the admin user | creates the stacks, the lake and an empty program catalog | about 20 min |
| 2 | Connect data | uploads `orders.csv` in the GUI, or links an S3 prefix | stores it as an Iceberg table and profiles every column with Athena | about 2 min |
| 3 | Confirm meaning | checks the column table and fixes anything wrong | proposes the entity key (`stock_code`), the time column (`invoice_date`) and the PII columns (`customer_id`), from the profile and 20 masked rows | about 5 min |
| 3a | First look | reads the dataset page | shows "About this data" (what one row is, what it is good for, the top 3 gaps with counts), the column charts and "Data health": each finding with its fit, for example "CEAP can fill about 86% of these from other rows of the same stock code" | about 2 min after the confirm |
| 4 | Set a goal | picks the Catalog fill template, or types "every product should have a description" | drafts the YAML program, shown as a form and as YAML side by side | about 5 min |
| 5 | Preview | reads the dry run | lists the gaps, the chosen action per gap, the budget use and the cost; nothing runs | about 1 min |
| 6 | Connect actions | verifies her email domain, adds a webhook and names the approvers; budgets and the holdout (control group) come from the program spec in stage 4 | checks each executor with a test call and disables any that fail | about 15 min |
| 7 | Approve | approves the first run | executes the actions within the budgets and logs every one | 1 click |
| 8 | Results | reads the readout | shows closed gaps, auto-fill accuracy on masked rows, and the uplift (treated minus holdout) | hours to days |

**First value before any program:** at stage 3a Mia already sees that
4,382 product lines have no description, that most can be filled from
other rows, and that the negative quantities are cancellations, not errors.
"Fix it with a program" opens stage 4 with the Catalog fill template.

**Time to first value:** stage 5, the preview, about 30 minutes after the
deploy finishes. Mia sees the real size of her gap before anything runs.

**What the preview looks like (invented numbers):**

```text
program catalog-fill v1, dry run on orders (1,067,371 rows)
gaps found                 4,382 rows, 1,454 stock codes
after eligibility          1,201 stock codes (253 discontinued)
chosen action
  auto_fill (>= 0.90)      1,086 stock codes
  ask catalog_owner          115 stock codes, capped at 20 a day
holdout (10%)                120 stock codes, no action
estimated cost             $0.04 compute, 0 paid API calls
```

## 3. After the first week

- **Run on a schedule.** Mia sets the program to run daily. New gaps are
  found incrementally from the newest partitions only.
- **Add a second program.** She adds Review request on her order data. The
  arbiter now shares the people budget across both programs, so no customer
  is asked twice in one day.
- **Automate approval.** Once a program has a good readout, she lets it run
  without approval inside its budgets. Any budget change still needs her.

- **Hand a list to the campaign tool.** At the bank, Mia installs
  `customer-value` and creates "Win back at-risk customers". Each run writes
  one file of customers to her S3 prefix; the bank's campaign tool sends the
  offers and posts a receipt per row. The readout compares the customers who
  were sent an offer with the holdout that got nothing.

## 4. The same journey without the GUI

- **API and CLI.** A developer runs the same 8 stages with REST calls (the
  middle row of the figure) or `ceap` CLI commands, for example from CI
  after each data load.
- **AI agent through MCP.** An agent can explain a dataset, draft a program,
  preview actions and read results. It cannot deploy, connect data, connect
  actions or approve a run. Those stages change what CEAP can do in the
  world, so they need a person, either in the GUI or through a token the
  person grants.

## 5. What can go wrong, and what CEAP does

| Problem | What CEAP does |
|---|---|
| No column is unique enough to be an entity key | asks Mia to pick one, or to combine two columns |
| The LLM gives a column the wrong role | Mia corrects it in stage 3; the correction is kept per dataset version |
| A column looks like personal data | it is masked before any LLM call and hidden in previews |
| The preview shows too many asks | the budget caps them; the rest wait for the next day or fall through to Route |
| Auto-fill confidence is low | the value is not written; the gap falls through to Ask |
| The email domain is not verified | the Ask executor stays off, and the preview says so |
| A webhook fails | the action is retried with backoff, then marked failed in the readout |
| The readout shows no uplift | the program keeps running in preview only until Mia changes it |
| A practice run fails | if Mia turned the operations agent on in Settings, a proposal appears under the item on Home: what happened, why, and one change; Accept opens the page to make it, Dismiss hides it |

## 6. Security and data handling

- CEAP runs in the customer's own AWS account. No data leaves it, except
  calls to Bedrock in the same account and the actions the customer connects.
- Secrets for webhooks and outside tools are kept in AWS Secrets Manager and
  never shown again after entry.
- Every executed action is logged with the program version, the approver
  and the result.
