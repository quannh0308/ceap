# Positioning review

Reviewed on 2026-12-13 from the README, the GitHub description and the
signed-out page of the dev site, as a marketer.

## The owner's pitch

"You are head of data in a traditional bank. You have all your customer
information, transactions and logs, but no good understanding of your
customers. CEAP helps you understand your customer data (who the high
payers are, who to incentivise, which transactions are fraud). Then it
suggests actions (build an incentive program, stop fraud transactions).
The process is continuous: more and more applications built in CEAP
improve the customer experience over time."

## Is it true?

| Claim | True today? | Evidence |
|---|---|---|
| Understands your data | Yes, for data quality: what one row is, charts, checks, a learned scan of unusual rows, a plain-words story | milestone 27, `online_retail_full` on dev |
| Finds fraud transactions | Partly: fraud-check holds risky payments and asks the account holder, scored by a model, on the PaySim fixture | milestone 11 |
| Finds high payers and who to incentivise | No: CEAP has no customer segmentation or value tiers | not built |
| Suggests actions | Yes: each finding gets the cheapest fitting action and "Fix it with a program" | milestone 27 |
| Builds incentive programs | No: there is no incentive or offer action kind; Ask is the closest | not built |
| Continuous, grows with apps | Yes: daily runs, retraining, App Store with installable apps | milestones 10, 14-17 |
| Improves customer experience | Not measured: CEAP proves its own actions against a control group, not customer experience in general | milestone 8 |

**Verdict:** the pitch is two-thirds true. Understanding data, suggesting
actions and the continuous loop are real. "High payers" and "incentive
programs" are customer analytics and marketing features CEAP does not
have. Selling them now would be the first broken promise a bank finds.

## Is it meaningful to real customers?

Yes, if the promise is sharpened to what CEAP does better than the
alternatives:

1. **It acts, not only reports.** BI tools and data catalogs show
   problems; CEAP fixes, asks, holds or routes.
2. **It proves the result.** Every program keeps a control group, so the
   head of data can show the board a measured lift (for example 0.98 on
   catalog fill, 0.56 on review requests), not an anecdote.
3. **It is safe for regulated data.** It runs in the customer's own AWS
   account, masks personal data before any model sees it, needs an
   approver for every real run, and keeps an audit log.

A bank buys "fewer fraud losses, proven", "complete customer records,
proven" and "fewer pointless customer contacts, proven". It does not buy
"a gap-to-action platform".

## The sharpened promise

> CEAP finds what is wrong or missing in your customer data, takes the
> cheapest action that fixes it, and proves the result against a control
> group. In your own AWS account.

Three steps: **Understand your data. Act on what is wrong. Prove it
worked.**

## What the README and GUI get wrong today

- The README opens with "Customer Engagement and Action Platform: a
  gap-to-action platform on AWS". The first concrete benefit is in the
  fourth paragraph.
- The first proof (lift 0.981 on 1 million rows) is not in the README at
  all.
- The signed-out page is a "Sign in to CEAP" box. A visitor learns nothing.
- The App Store lists apps by id (catalog-fill, fraud-check), not by the
  business question they answer.
- There is no example in a buyer's own industry; the demo data is a gift
  shop.

## What to say no to

- Do not claim segmentation, lifetime value or incentives until a pack
  builds them (Requirement 3.3 specifies the next one).
- Do not claim real-time: runs are daily; online scoring is milestone 25.
- Do not claim it replaces a fraud system: it holds and confirms payments
  a model flags, with a person in the loop.

## GitHub description and topics (for the owner to set)

- **Description:** Finds what is wrong or missing in your customer data,
  decides the cheapest action that fixes it, and proves the result against
  a control group. In your own AWS account.
- **Topics:** `data-quality`, `customer-data`, `control-group`,
  `holdout-testing`, `aws`, `serverless`, `apache-iceberg`, `step-functions`,
  `go`, `react`

Set them with `gh repo edit --description "..." --add-topic data-quality ...`
or in the repository settings.
