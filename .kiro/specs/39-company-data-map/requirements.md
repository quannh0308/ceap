# Requirements Document

## Introduction

A telco or a bank has many systems: a core ledger, a card system, a
billing system, a CRM, network logs and app logs. Its question is
plain: "We have lots of data, including logs. What does it mean, and
what should we do?"

CEAP can already profile, check, link, mine, segment and learn on any
table. Its words cannot follow. The 9 column roles in
`services/internal/business/roles.go` say item is a "product", score is
"stars" and status is an "order state". The table roles in
`services/internal/home/family.go` are orders, lines, products,
customers and reviews. Logs have no way in at all.

After this milestone a company can:

- bring log files in, grouped into event types;
- turn on a bank or telco pack, so CEAP names roles, tables and
  outcomes in the company's own words;
- link the same customer or account across systems, with a confidence
  score and a person's confirm;
- see which columns hold personal data, and know that CEAP hashes or
  masks them before mining and before any language model call;
- open one page, "Your data map", that shows every system, the
  entities they share, how complete each entity is, the personal data
  found, and what each table can answer, linked to proposals.

The proof runs on public data that needs no login. It uses the Berka
Czech bank data (PKDD'99, 8 linked tables), Loghub system logs and the
IBM telco customer churn table.

Out of scope: Products and Customers pages for bank and telco families
(they stay shop only). Also out of scope: streaming logs, real-time
alerts on log events, and new model families. Milestone 37's brief and proposals are
used as built; this milestone does not change its spec.

## Glossary

Use these words exactly, together with the term table in
`docs/13-how-ceap-learns.md` (holdout, test set, label, rule baseline,
predicted probability, champion model).

- **System:** where a dataset comes from: one connector app with one
  host or S3 prefix, or one upload source. A system holds tables.
- **Log line:** one raw line of a log file.
- **Template:** the fixed text of a log line with its variable parts
  replaced by `<*>`. **Event type:** the name of a template.
- **Event row:** one parsed log line: time, source, event type,
  template id and parsed fields.
- **Role kind:** one of a fixed set of kinds the engine code reads (for
  example `person`, `item`, `amount`, `time`, `duration`).
- **Role:** a named column meaning from a pack, mapped to one role kind
  (for example the bank pack's `balance` has kind `amount`).
- **Role pack (pack):** a versioned file of roles, table roles, value
  words and outcome templates for one domain: general, shop, bank or
  telco.
- **Outcome template:** a pack's ready label definition (for example
  "dormant account") that milestone 37 can turn into a goal.
- **Entity:** a real thing that tables describe: a customer, an
  account, a subscriber, a device.
- **Match:** a claim that two keys in two tables name the same entity,
  with a confidence from 0 to 1.
- **Personal column:** a column that holds personal data. Examples: a
  name, phone number, national id, account or card number, email,
  address, IP address or birth date.
- **Hash:** a keyed one-way code of a value (HMAC-SHA256 with a stage
  key). Equal values give equal codes, so hashed keys still join.
- **Mask:** removing a value from every profile, fact and prompt.

## Requirements

### Requirement 1: Bring logs in

1. CEAP SHALL ship a `log-connector` app of the existing connector kind.
   It SHALL read log files from an S3 prefix the person names at
   install, or from an https URL on the app's network list.
2. The app SHALL read JSON lines, syslog (RFC 3164 and RFC 5424) and
   plain application logs, also inside `.gz`, `.zip` and `.tar.gz`
   files. It SHALL detect the format per file and say which one it
   used.
3. The app SHALL group lines into templates with a template miner
   (Drain). It SHALL mask numbers, IP addresses, hex ids, UUIDs, paths
   and emails before mining, so they never become part of a template.
4. Each template SHALL get a stable id: the same template text gives
   the same id in every run and in both run modes.
5. The app SHALL write event rows through the normal ingest, so
   profiling, schema checks and versions work as for any dataset. The
   column set SHALL stay the same across runs; new JSON keys go into
   one `extra` column.
6. Template grouping accuracy SHALL be at least 0.90 per system on the
   16 Loghub 2,000-line samples, against Loghub's own labelled
   templates. The numbers go in `docs/12-real-data.md`.

### Requirement 2: Batch mode for large logs

1. Some sources are too large for the Lambda run: it cannot read them
   in 10 minutes, or the output passes the 1 GiB upload limit. Then the
   run SHALL hand off to a batch job instead of failing.
2. The batch job SHALL give the same template ids and the same event
   rows as the Lambda run on the same input. A parity test SHALL prove
   it on the Loghub samples.
3. The batch job SHALL write into one staging prefix for its run only,
   and the core SHALL start the normal ingest from there. The app SHALL
   never write anywhere else.
4. Loghub HDFS v1 (11.2 million lines) SHALL reach READY through batch
   mode, with run time and cost recorded.

### Requirement 3: Role packs

1. The role vocabulary SHALL live in versioned pack files, not in code.
   Each role SHALL name its role kind, a plain description, name rules
   and value rules.
2. CEAP SHALL ship four packs:
   - general;
   - shop: today's roles, with the same results on Olist;
   - bank: account, client, transaction, balance, card, loan, branch;
   - telco: subscriber, plan, cell, session, call duration, event
     type, device.
3. Role detection (rules, embeddings, language model), fact mining,
   quality and actions SHALL read the active packs. Engine code SHALL
   read role kinds only, never a pack's role names.
4. Each family SHALL have a list of active packs with versions. Existing
   families SHALL get general and shop, so nothing they show changes.
5. CEAP SHALL suggest packs from the columns it sees, with the reason
   ("12 of 20 columns match the bank pack"). A person SHALL confirm the
   suggestion before it is active.
6. A pack SHALL bring value words for codes (for example Berka's
   `PRIJEM` is "credit"), so facts and questions use plain words.
7. Changing a pack version SHALL make the family's roles and facts
   stale and mine them again, as a new confirmed version does today.

### Requirement 4: Outcome templates from packs

1. A pack MAY bring outcome templates. The bank pack SHALL bring
   fraud, dormant account, cross-sell and loan default. The telco pack
   SHALL bring churn and network complaint.
2. Each template SHALL name the roles it needs. A template whose roles
   are missing SHALL be shown with the missing role, as milestone 36
   shows a missing outcome today.
3. A supported template SHALL become a data-only goal through milestone
   37's goal path. Its label query SHALL pass the read-only validator,
   the version pin and the leak test before the brain learns it.
4. A template whose table has no label time SHALL not be learned. CEAP
   SHALL say why ("churn is a snapshot; a fair test needs a date").

### Requirement 5: Match entities across systems

1. CEAP SHALL find table pairs from different systems that describe
   the same kind of entity (for example two person tables).
2. CEAP SHALL first try key overlap on normalised values. When no key
   overlaps, it SHALL try record matching on names, birth dates,
   addresses and phone numbers. Each pair SHALL get a confidence from
   0 to 1.
3. A person SHALL see the rule, the counts per confidence band and
   sample pairs. The person SHALL confirm or reject the match, like the
   link confirm in milestone 33. Only confirmed matches SHALL join.
4. A confirmed match SHALL store a crosswalk of keys and confidences,
   version-pinned to both tables. It SHALL join in programs, mining and
   proposals like a milestone 31 join.
5. Matching SHALL compare personal values only inside the job. The
   crosswalk and the page SHALL show keys and hashed values only.
6. On the Febrl 4 public test files, matches at or above the confirm
   threshold SHALL have precision at least 0.95 and recall at least
   0.90.

### Requirement 6: Personal data

1. CEAP SHALL detect personal columns from names, value patterns and
   pack hints. Kinds: names, phone numbers, national ids (for example a
   Czech birth number or a Vietnamese 12-digit citizen id), account
   numbers (IBAN check), card numbers (Luhn check), emails, addresses,
   IP addresses and birth dates. Each finding SHALL say its kind and
   its reason.
2. Detected columns SHALL be proposed in the existing schema confirm.
   A person SHALL confirm or remove each one.
3. Before any mining query, a personal column SHALL be read only as its
   hash. Before any language model call, a personal value SHALL never
   be in the prompt. A guard SHALL check every prompt and stop the call
   when it finds one.
4. Raw values SHALL stay in the company's own lake tables, for actions
   that need them (for example a contact column for a campaign).
5. The docs SHALL name data protection rules as a reason. Example:
   Vietnam's Decree 13/2023/ND-CP and the Personal Data Protection Law
   that replaced it. The docs SHALL say that CEAP gives no legal advice.

### Requirement 7: Your data map

1. CEAP SHALL show one page with every system, its tables, each
   table's role and pack, and its rows and freshness.
2. The page SHALL show the entities the tables share, through confirmed
   links and matches. For each entity it SHALL show completeness: the
   share of its keys found in each table, and the fill rate of its main
   fields.
3. The page SHALL list the personal data found per table, with kind,
   reason and whether it is hashed or masked.
4. The page SHALL say what each table can answer: the outcome templates
   and questions it supports, and the missing roles for those it does
   not. Each supported one SHALL link to its proposal when one exists.
5. Every number on the page SHALL come from a stored profile, check,
   link, match or rollup, pinned to the versions it read.
6. A no-context reviewer SHALL say, in one minute, what data the
   company has and what CEAP proposes first.

### Requirement 8: Proof on public data

1. Berka SHALL load as 8 tables in one bank family. The bank pack SHALL
   be suggested and confirmed, and `birth_number` found as a national
   id. Dormant account and loan default SHALL each be learned or
   refused with a reason.
2. Loghub samples and HDFS v1 SHALL load through the log connector,
   with the accuracy and batch numbers in `docs/12-real-data.md`.
3. The IBM telco churn table SHALL load with the telco pack. Its churn
   template SHALL be shown as refused, because the table has no label
   time.
4. Each source SHALL be pinned (commit, archive snapshot or record id,
   sha256) with its license and attribution, as `docs/12-real-data.md`
   does for Olist. No downloaded data SHALL be in the repository.
