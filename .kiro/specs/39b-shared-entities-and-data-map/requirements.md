# Requirements Document

## Introduction

A bank has a core ledger, a card system and a CRM. Each holds the same
clients under its own keys, with its own spelling of names and phones.
Its question is: "Which tables describe the same client, how complete
is each one, and what can the whole set answer?"

This milestone is the second of three that replace the old milestone 39
spec. It builds on milestone 39a (packs, kinds, personal data) and
milestone 37 (brief and proposals). After it, a bank can:

- see CEAP link the same client or account across systems, by key
  overlap or by record matching, with a confidence and a person's
  confirm;
- learn account outcomes (dormant account, cross-sell) on its own
  history;
- open one page, "Your data map", that shows every system, the
  entities they share, how complete each one is, the personal data
  found, and what each table can answer, linked to proposals.

The proof runs on a repo-owned synthetic bank fixture with three
systems, and on Febrl 4 for match precision and recall. Berka is an
optional dev run only.

Out of scope: logs and the telco pack (milestone 39c), an "Accounts"
page, and matching more than two tables in one match.

## Glossary

Use the words of milestone 39a and the term table in
`docs/13-how-ceap-learns.md`.

- **System:** where a dataset comes from: one connector app with one
  host or S3 prefix, or one upload source. A system holds tables.
- **Entity:** a real thing that tables describe: a client, an account,
  a card.
- **Match:** a claim that two keys in two tables name the same entity,
  with a confidence from 0 to 1.
- **Crosswalk:** the table of matched key pairs and their confidences.
- **Pair completeness:** the share of true matching pairs that the
  blocking step keeps as candidates.
- **Cutoff date:** the date t that splits an account's history into
  features (before t) and the label window (after t).

## Requirements

### Requirement 1: Key overlap

1. CEAP SHALL find table pairs from different systems whose key
   columns have the same role kind (`person` or `entity`).
2. A key overlap SHALL count only when both columns are key-typed (role
   kind `key`, `person` or `entity`). Dense integer ranges (for example
   1 to N) SHALL be rejected unless the column names or pack roles
   agree.
3. CEAP SHALL compare normalised values, or hashed values for personal
   keys, with the same normaliser version on both sides. An overlap of
   at least 0.5 of the smaller side SHALL make a key match with
   confidence equal to the overlap.

### Requirement 2: Record matching

1. When no key overlaps, CEAP SHALL try record matching on names,
   birth dates, addresses and phone numbers.
2. The match job SHALL be the only reader of raw personal values in
   this milestone, through its own Lake Formation grant and its own
   grant on the stage key. Its outputs SHALL hold keys and hashed values
   only.
3. Blocking SHALL use two passes, joined by OR: postcode AND a soundex
   prefix of the surname; birth year AND a soundex prefix of the
   surname. Pair completeness SHALL be at least 0.98 on the bank
   fixture and on Febrl 4.
4. Field weights SHALL be fit by EM (Fellegi-Sunter). Below 1,000
   candidate pairs, or when EM does not converge, the job SHALL use
   fixed priors from Febrl 4 and say so.
5. Matches at or above 0.9 SHALL have precision at least 0.95 and
   recall at least 0.90, on Febrl 4 and on the bank fixture.

### Requirement 3: Confirm and join

1. A person SHALL see the method, the counts per confidence band and
   20 sample pairs (keys and hashed values only). The person SHALL
   confirm or reject the match, like the link confirm in milestone 33.
2. A confirmed match SHALL store a crosswalk version-pinned to both
   tables. Only confirmed matches SHALL join, in programs, mining and
   proposals, like a milestone 31 join.
3. A confirmed match SHALL never join a pair below its confirm
   threshold.

### Requirement 4: Account outcomes

1. The brain SHALL learn the bank pack's dormant account and cross-sell
   templates on an account entity, with a cutoff date t.
2. Features SHALL come from before t only. The label window SHALL be
   (t, t + horizon]. The label time SHALL be t + horizon. t SHALL be at
   least the horizon before the data ends.
3. Each outcome SHALL pass milestone 38's label checks and milestone
   37's label query checks (read-only validator, version pin, leak
   check) before it trains. A failed check SHALL show its reason.
4. Each account outcome SHALL become a data-only goal and a proposal
   through milestone 37.

### Requirement 5: Your data map

1. CEAP SHALL show one page with every system, its tables, each
   table's role and pack, and its rows and freshness.
2. The page SHALL show the entities the tables share, through confirmed
   links and matches. For each entity it SHALL show completeness: the
   share of its keys found in each table, and the fill rate of its main
   fields.
3. The page SHALL list the personal data found per table, with kind,
   reason and whether a hash or a column denial protects it.
4. The page SHALL say what each table can answer: the outcome
   templates in their state and the mined questions. Each supported one
   SHALL link to its proposal when one exists.
5. Every number on the page SHALL come from a stored profile, check,
   link, match or rollup, pinned to the versions it read.
6. A new version in one family SHALL rebuild that family's part only.
7. A no-context reviewer SHALL say, in one minute, what data the
   company has and what CEAP proposes first.

### Requirement 6: Proof

1. The bank fixture SHALL load as three systems. CEAP SHALL find the
   client match across them with the Requirement 2.5 numbers.
2. Dormant account and cross-sell SHALL each be learned, or refused
   with a reason, on the bank fixture.
3. Febrl 4 SHALL give the Requirement 2.5 numbers.
4. Berka MAY be loaded on dev only, as counts only, with "no license
   stated" in `docs/12-real-data.md`. It SHALL not be in CI.
5. Every source SHALL be pinned with its license. No downloaded data
   SHALL be in the repository.
