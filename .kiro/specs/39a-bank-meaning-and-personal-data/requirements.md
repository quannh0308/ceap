# Requirements Document

## Introduction

A bank loads a payments table. Today CEAP reads it as a shop. The
Summary says "A dataset: 5,000 rows, in 1 table." The fraud fact sits
in a closed fold at the bottom of Actions. "What CEAP learned" shows
three review models that do not apply to payments. Products and
Customers say "not ready yet". Nothing points at the Fraud check app.

This milestone is the first of three that replace the old milestone 39
spec. It is the smallest slice that works from start to end on bank
data. After it, a bank can:

- see CEAP suggest the bank pack ("8 of 11 columns match"), confirm
  it, and read roles, facts and actions in bank words;
- see the top facts and "What your data can answer" first on the
  Summary;
- see only the outcomes its own data supports, and a refused outcome
  with its reason;
- see which columns hold personal data, confirm them, and know that
  no raw personal value reaches mining or any language model call.

The proof runs on two repo-owned fixtures. The first is the PaySim
shaped fixture that CEAP already loads (`build_paysim_rows` in
`jobs/src/ceap_jobs/data/fixtures.py`, 5,000 rows). The second is a
new synthetic bank fixture with names, phones and citizen ids. Olist
is the regression check.

Milestone 39b adds shared entities across systems, learning on
accounts, and the data map page. Milestone 39c adds logs and the telco
pack.

Out of scope: the telco pack (milestone 39c). Record matching, the data
map page and learning an outcome whose entity is not an order are in
milestone 39b. An "Accounts" page and chart and number formatting are
out too (a separate GUI round).

## Glossary

Use these words exactly, together with the term table in
`docs/13-how-ceap-learns.md` (label, label time, example, test set,
data leakage, rule baseline, holdout, champion model). A column's
meaning is its **column role**, never its label.

- **Role kind:** one of a fixed set of kinds the engine code reads:
  `text`, `amount`, `time`, `category`, `person`, `item`, `score`,
  `status`, `flag`, `key`, `other`, and the new `entity`. An `item` is
  a product. An `entity` is any other thing a table describes, such as
  an account, a card or a loan.
- **Pack role:** a named column meaning in a pack, mapped to one role
  kind. Example: the bank pack's `balance` has the kind `amount`.
- **Role pack (pack):** a versioned file of pack roles, table roles,
  value words and outcome templates for one domain. This milestone
  ships general, shop and bank.
- **Outcome template:** a pack's ready label definition, for example
  "the payment is fraud". It names the roles it needs, its label time
  and its rule baseline.
- **Personal column:** a column that holds personal data, such as a
  name, phone number, citizen id, birth date code, account or card
  number, email, address or IP address.
- **Normaliser:** a versioned function per personal kind that puts a
  value in one form before hashing, for example `+84 912 345 678` and
  `0912345678` both become `84912345678`.
- **Hash:** HMAC-SHA256 of the normalised value with the stage key.
  Equal values give equal codes, so hashed keys still join. A hashed
  value is still personal data (a pseudonym).
- **Prompt guard (guard):** the check at the Bedrock client that stops
  any model call whose input holds a personal value.

## Requirements

### Requirement 1: Role kinds and packs

1. The column role vocabulary SHALL live in versioned pack files, not
   in code. Each pack role SHALL name its role kind, a plain
   description, name rules and value rules.
2. CEAP SHALL ship three packs: general, shop (today's 9 roles and
   words) and bank (client, account, card, loan, transaction id,
   balance, amount, transaction type, branch, fraud flag).
3. A column tag SHALL keep `role` as its role kind. It SHALL gain the
   optional fields `pack`, `packRole` and `reason`. Every reader that
   reads `role` today SHALL keep working with no change.
4. Bank accounts, cards and loans SHALL have the kind `entity`, never
   `item`, so product readers skip them.
5. A personal column SHALL never be chosen as the person key or the
   item key. It gets the `personal` field (Requirement 5) beside its
   role kind.
6. A pack SHALL bring value words for codes, so facts use plain words
   (for example PaySim `CASH_OUT` reads "cash withdrawal").
7. A released pack version SHALL never change. A change needs a new
   version. A test SHALL fail the build on an unknown kind, a duplicate
   pack role, a regex that does not compile, or an outcome that needs
   an undefined pack role.

### Requirement 2: Suggest and confirm packs

1. Each family SHALL have a list of active packs with versions.
   Families with no list SHALL read general and shop, so nothing they
   show changes.
2. CEAP SHALL suggest a pack when its score is at least 0.3 and at
   least 0.15 above the next pack. It SHALL give the reason ("8 of 11
   columns match the bank pack").
3. On the three loaded datasets the suggestion SHALL be: Olist shop,
   PaySim bank, Online Retail shop. A test SHALL check all three.
4. A person SHALL confirm the suggestion before it is active.
5. Confirming or changing a pack SHALL mark the family's roles and
   mined questions stale, so they are mined again with the new words.
6. With the shop pack active, Olist tags, facts, actions and brain
   outcomes SHALL equal today's. A regression test SHALL prove it.

### Requirement 3: Outcomes the data supports

1. "What CEAP learned" SHALL show the shop outcomes only when the shop
   pack is active. It SHALL show a pack's outcome templates when that
   pack is active.
2. Each outcome template SHALL be shown in one of three states:
   - **can learn:** every role it needs is there, and a path learns it;
   - **missing:** a role is missing, named as milestone 36 does today;
   - **refused:** the label cannot be tested fairly, with the reason.
3. The bank pack SHALL bring four templates:
   - fraud: label `fraud_flag = 1` on a transaction, known at the
     transaction time. It is learned by the existing fraud-check
     program path (`fraud-risk` model, milestone 11), not by the brain.
   - dormant account: features from before a cutoff date t, label "no
     transaction in (t, t + 180 days]", label time t + 180 days.
   - cross-sell: an account gets a first card within 365 days after
     the cutoff date.
   - loan default: refused in this milestone as a snapshot label (loan
     status is read at the end of the data), with the reason.
4. Dormant account and cross-sell SHALL be shown as "learned on
   accounts in milestone 39b" until the account outcome path exists.
   On PaySim, dormant account SHALL be refused because each account has
   one transaction.
5. When the fraud template can learn and the Fraud check app is not
   installed, the Summary and Actions SHALL suggest installing it. The
   suggestion SHALL name the fact behind it ("fraud is 2.5x higher for
   CASH_OUT: hold risky cash withdrawals").

### Requirement 4: The Summary answers first

1. The Summary SHALL show the top 2 or 3 mined facts for every
   dataset, with a link to all questions.
2. A fact that reads a `flag` column with a label (for example
   `is_fraud`) SHALL rank above concentration facts.
3. The Summary SHALL show "What your data can answer": each outcome
   template in its state, with its reason and its next step.
4. One role detector SHALL feed every page. The Products page SHALL
   show only when a table has the `item` kind. The Customers page SHALL
   show only when a table has the `person` kind. A page that cannot
   apply SHALL be hidden, not shown as "not ready yet".

### Requirement 5: Personal data, detected and confirmed

1. CEAP SHALL detect personal columns from names, value patterns and
   pack hints. Kinds: name, phone, citizen id, birth date code, account
   number, card number, email, address, IP address and birth date. Each
   finding SHALL name its kind and its reason.
2. The citizen id check SHALL accept the Vietnamese 12-digit form. The
   birth date code check SHALL accept the 6-digit YYMMDD form with the
   month plus 50 for women, and the 10-digit form with a mod-11 check.
3. A value-based kind SHALL need at least 80% of sampled non-empty
   values to pass.
4. Detected columns SHALL be proposed in the existing schema confirm.
   A person SHALL confirm or remove each one. A removed column stays
   hashed until ingest reads the confirmed schema (task 5.5).

### Requirement 6: Personal data, enforced

1. Each personal kind SHALL have one versioned normaliser, shared by
   ingest and every later reader. CEAP SHALL hash only after it
   normalises. A normaliser change SHALL get a new version and needs a
   re-ingest.
2. The ingest job SHALL detect personal columns itself, before any
   other job reads the data. For each one it SHALL write the raw values
   to the personal bucket and a hashed shadow column `<column>__h` to
   the shared lake, in place of the raw column.
3. Raw personal columns SHALL live in a separate personal table
   bucket. The shared lake SHALL hold only their `__h` hash columns.
   IAM SHALL let only the ingest role (and, from milestone 39b, the
   match job) read the personal bucket. A dev test SHALL ask IAM, for
   each of the worker, agent and reader roles, whether it may read a
   personal table and expect a denial, and expect an allow for the
   ingest role.
4. The stage key SHALL be readable by the ingest role only in this
   milestone. Rotating it SHALL need a re-ingest, and the docs SHALL
   say so.
5. Every Bedrock call SHALL pass the guard: the agent and its tool
   results, the role tagger and its embeddings, the wording calls, the
   drafter, the `rag-enrich` app and milestone 37's claim reader. On a
   hit the guard SHALL refuse the call, record `prompt_blocked` with
   the kind, and the caller SHALL use its no-model path.
6. A test SHALL seed raw personal values from the fixtures, capture
   every model input per caller, and need zero substring hits.
7. The docs SHALL name the current rules first: Vietnam's Personal
   Data Protection Law (Law 91/2025/QH15) and Decree 356/2025/ND-CP,
   in force since 1 January 2026. Decree 13/2023/ND-CP SHALL be named
   as the earlier rule. The docs SHALL say that hashed values are still
   personal data and that CEAP gives no legal advice.

### Requirement 7: Proof

1. The PaySim fixture SHALL get the bank pack suggested and confirmed.
   Its Summary SHALL show the `CASH_OUT` fraud fact first, the fraud
   template as "can learn", the Fraud check suggestion, and dormant
   account as refused with its reason. "What CEAP learned" SHALL show
   no review model.
2. The synthetic bank fixture SHALL have every personal column found
   with the right kind. The dev denial test and the guard test SHALL
   pass on it.
3. Olist SHALL show the same tags, facts, actions and outcomes as
   before.
4. A no-context reviewer SHALL say, in one minute, what the PaySim
   data is and what CEAP proposes first.
5. Every source SHALL be pinned with its license, as
   `docs/12-real-data.md` does for Olist. No downloaded data SHALL be
   in the repository.
