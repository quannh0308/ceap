# Company data: packs and personal data

This doc covers how CEAP reads company data that is not a shop. Milestone 39a adds role packs and personal data handling. Milestones 39b and 39c add their own sections later.

## Role packs (built in milestone 39a)

A **role pack** (pack) is a versioned file of column meanings for one domain. Each **pack role** names a column meaning, such as `balance`, and maps it to one role kind, such as `amount`. Packs live in `packs/<name>/pack.yaml` and are embedded in the services with `go:embed` (`packs/embed.go`).

- CEAP ships four packs: `general@1.0.0`, `shop@1.0.0`, `bank@1.0.0` and, since milestone 39c2, `telco@1.0.0`. Milestone 44b adds `bank@1.1.0` (card roles: `card`, `card_index`, `merchant_id`, `mcc`, `use_chip`, `merchant_city`, and a card payment table) and `shop@1.1.0` (its flag role no longer names fraud). Suggestion reads the newest version of each pack; a choice that names an older version still resolves.
- Since milestone 44b a family with no confirmed pack list reads `general` and the pack its data suggests (`packs.Choose`), never `shop` by default. Olist and Online Retail still get `shop` through the suggestion, and `services/internal/understand/home/packs_test.go` checks Olist against a stored copy.
- The role kinds are `text`, `amount`, `time`, `category`, `person`, `item`, `score`, `status`, `flag`, `key`, `other` and `entity`. Bank accounts, cards and loans have the kind `entity`, so product readers skip them. The telco pack adds `duration` and `count`; column tags carry them as `other` (`packs.ReadKind`), so no shop or bank reader changes.
- A column tag keeps its role kind in `Role` and gains `Pack`, `PackRole` and `Reason` when a domain pack matched it.
- `packs.Suggest` suggests a pack when at least 30% of the columns match it and its share is at least 0.15 above the next pack. A two-value column whose name matches one of the pack's flag roles counts 3 (44b), so `is_fraud` counts for bank and never for shop. On the repo's datasets it suggests `shop` for Olist and Online Retail and `bank` for PaySim. With no winner the page offers the top two packs with their reasons and the family reads `general`.
- A released pack never changes: a test holds the sha256 of every released file.
- `GET /packs` lists the packs, and the MCP read tool `list_packs` returns the same list. `GET /families/{id}/packs` returns the active packs and the suggestion. `PUT /families/{id}/packs` confirms a pack. The Summary shows a "How CEAP reads this data" card with the suggestion and a confirm button. Confirm stores `PACKS#<family>`, and CEAP mines the roles and questions again with the pack's words.

### Outcome templates

An **outcome template** is a pack's ready label definition, such as "the transaction is fraud". It names the pack roles it needs, its label time and its rule baseline. "What your data can answer" on the Summary shows each template of the active packs in one of three states:

- **Can learn:** every role it needs is there, and a path learns it.
- **Needs more data:** a role or table is missing, and the card names it.
- **Cannot test fairly:** the label cannot be tested without data leakage, and the card says why.

The bank pack brings four templates:

| Template | Label | Label time | Who learns it |
|---|---|---|---|
| fraud | `fraud_flag = 1` on a transaction | the transaction time | the Fraud check app (`fraud-risk` model, milestone 11) |
| dormant account | no transaction in (t, t + 180 days] after a cutoff date t | t + 180 days | planned: the account outcome path, milestone 39b |
| cross-sell | a first card within 365 days after the cutoff date | t + 365 days | planned: milestone 39b |
| loan default | the loan is in default | the end of the data | refused: loan status is read once at the end of the data |

CEAP's own models do not learn fraud; the Fraud check app does. So the fraud template says "Can learn" and links the Fraud check app, and "What CEAP learned" shows it as learned by an app. When the Fraud check app is not installed, the Summary and Actions suggest "Hold risky cash withdrawals: install Fraud check", with the fraud count and the mined fact behind it. Under 500 fraud rows, the suggestion says the sample is small. With the bank pack active, "What CEAP learned" shows the bank templates only, and no review model. Products and Customers show only when a table has an `item` or a `person` column.

The same link holds on Proposals and Brief. A goal on the fraud flag, from the brief or from the data, says "CEAP's own models do not learn fraud; the Fraud check app does, so act on this goal through that app". Its proposal lists the Fraud check action, and its Brief check reads Confirmed with the label counts (57 positives in 5,000 examples on PaySim). `brief.LinkApps` applies this when a brief is read and again when the brief or the proposals are served, so a brief read before the change shows it too. On data with no orders table, no goal text names an order key. "What CEAP learned" shows label counts for an outcome with no trained version, and no recipe or measures.

With the bank pack, Columns and checks tags `step` as the transaction time and fills a column with no note from the pack role, such as "From the bank pack: id of a bank client". Columns CEAP adds lists the status columns in bank words: no segment, and `risk` is the Fraud check app's fraud risk.

### The telco pack (milestone 39c2)

The telco pack names subscribers (`person`), plans and cells (`category`), sessions (`key`), devices (`entity`), call duration (`duration`), data volume (`count`), event type, churn flag and churn date, complaint time and session time. Its tables are subscribers, plans, sessions, cells, network events (a cell and an event type) and complaints. It brings two templates:

| Template | Needs | Label time | State on the IBM churn table | State on the dated fixture |
|---|---|---|---|---|
| churn | a subscriber table with a churn flag, dated by a churn date | cutoff date plus 90 days | Cannot test fairly: "Churn is a snapshot with no date" | Needs more data: learned on subscribers in milestone 39b |
| network complaint | network events with a cell and an event type, and complaints with a cell and a time | error event time plus 7 days | Needs a network event table | Can learn |

- An outcome can name a `dated` role. When the table lacks it, the template is refused with the pack's reason, not marked missing.
- Network events come from the log job: an RFC 5424 line's structured data (`[net cell="C07" event="CALL_DROP"]`) becomes JSON key columns (`j_cell`) and the event type.
- Churn on the dated fixture waits on the 39b entity path, which is not built. 39c2 does not learn it.
- The telco signals (tenure, contract, phone and internet service, streaming) make CEAP suggest the telco pack for the IBM table.

Until a dataset's columns are confirmed, every page that needs a confirmed version says "CEAP has not read this data yet" with one button, "Confirm what each column means first", which opens Columns and checks.

## Personal data (built in milestone 39a)

A **personal column** holds data about a person, such as a name, phone number, citizen id, birth date code, account or card number, email, address or IP address.

### Detection

The ingest job is the only job that reads raw values. It runs the detectors (`jobs/src/ceap_jobs/personal/detect.py`) on up to 10,000 values per column. A value-based kind needs at least 80% of the sampled non-empty values to pass. The Go detectors (`services/internal/ingest/personal`) run the same rules on the shared case file `packs/testdata/personal-cases.json`. Each finding names its kind, its reason and its normaliser, for example `phone@1`. The proposer adds the findings to the schema proposal, and the person confirms or removes each one. Columns and checks shows each finding under the source column name, such as "ho_ten: Personal data, name (100% of 2000 sampled values are words like a person's name). CEAP keeps only a hash." A personal `phone` or `email` column counts as a contact route: Details then says the numbers are kept in the personal store and how many people campaigns can reach.

### Where raw values live

Lake Formation column grants do not protect data in CEAP's setup. Task 0 tested them on dev on 2026-12-15: a grant that excluded `phone` did not stop the worker, agent or reader probe roles from reading `phone`. CEAP sets up the S3 Tables catalog so that IAM decides access (`docs/07-install-on-aws.md`, section 2), so Lake Formation grants have no effect.

So CEAP keeps raw personal values in a separate place:

- **Personal table bucket** `ceap-<stage>-personal`. It is encrypted with the stage key, the same key as the shared lake, because the Glue jobs write every object under that key. IAM, not the key, keeps other roles out. Each dataset with personal columns gets a table `ds_<id>` there with one row per distinct value: column, kind, normaliser, hash and value.
- **Shared lake** `ceap-<stage>-tables`: each personal column is replaced by `<column>__h`, the HMAC-SHA256 (hex) of the normalised value. Equal values give equal hashes, so hashed columns still join.
- **Ingest role** `ceap-<stage>-glue-ingest-<region>`: the only role that writes the personal bucket and reads the hash key `ceap/<stage>/personal-key` in Secrets Manager. The hash key has its own KMS key, and only the ingest role may use it. Every other role, including the shared Glue role, has rights on the shared lake only.
- A hashed value is still personal data (a pseudonym). Anyone who holds the key can guess low-entropy values such as birth dates and phone numbers, so the key grant stays this narrow.
- Rotating the key needs a re-ingest of every dataset.

### Denial test

`services/smoke/personal_test.go` asks IAM (`SimulatePrincipalPolicy`) whether each deployed role may call `s3tables:GetTableData`, `glue:GetTable` and `secretsmanager:GetSecretValue` on the personal bucket. On dev (account 945304529654) on 2026-12-15, before the contact change, the worker, agent, api, mcp, proposer, arbiter, executor, shared Glue, anomaly and scorer roles all got `implicitDeny` for all three actions, and the ingest role got `allowed` for all three. After the contact change the executor gets `allowed` on the table data and the catalog, and `implicitDeny` on the key.

### Prompt guard

Every model call goes through `llm.NewGuardedClient`: the proposer, the MCP agent, the MCP drafter, the `rag-enrich` app and the API's own calls (the role tagger, its Titan embeddings, the question wording, the program drafter and milestone 37's brief reader). It checks `Converse` input (system text, messages, tool use and tool results) and `InvokeModel` bodies for emails, phone numbers, card numbers, citizen ids and IBANs. On a hit it refuses the call with `llm.ErrPersonal`, logs `prompt_blocked` with the caller and the kind, and the caller takes its no-model path. When the brief a person typed holds a phone number or another personal value, the brief read fails with "the model input holds personal data". The guard does not find names or bare account numbers in free text.

### Contact values for a send

A campaign needs a real email address or phone number to send. After ingest, the shared lake holds only `email__h` or `phone__h`. A person picks the hashed column as the campaign's contact column. Two roles read it:

- The **arbiter** reads the hash itself. It only needs to know who has a contact and to keep one person key per contact.
- The **executor**, the role that sends, joins the hash to the personal table `personal.ceap.ds_<id>` and reads the raw value at send time. Its IAM rights on the personal bucket are read only (`s3tables:GetTableData`, `glue:GetTable` and `kms:Decrypt` through the key alias). It cannot read the hash key.

The worker, agent, API, MCP, proposer, arbiter, Glue, anomaly and scorer roles still have no right on the personal bucket. The denial test checks this per role.

### Proof on dev (2026-12-15)

All numbers are from dev account 945304529654, read between 18:20Z and 19:00Z.

- **PaySim fixture** (`paysim`, 5,000 rows): CEAP suggested the bank pack ("11 of 11 columns match the bank pack"), and it was confirmed with `PUT /families/paysim/packs`. The first mined fact is the fraud rate for `CASH_OUT`, now worded "cash withdrawal": 2.83% against 1.14% over all rows. "What your data can answer" shows fraud as Can learn ("57 of 5,000 transactions are fraud (1.1%)"), dormant account as Cannot test fairly ("each account has 1 transaction"), and cross-sell and loan default as needing a card table and a loan table. The first action is "Hold risky cash withdrawals: install Fraud check", with the small-sample risk. "What CEAP learned" lists the 4 bank templates and no review model. Products and Customers are hidden.
- **Synthetic bank fixture** (`bank_clients`, 2,000 clients): the ingest found all 5 personal columns with the right kind: `ho_ten` name, `so_dien_thoai` phone, `cccd` citizen id, `birth_number` birth date code and `dia_chi` address. `client_id` and `branch` were not flagged. The shared table holds only `__h` columns. The personal table holds 2,000 phones, 2,000 citizen ids, 1,948 birth date codes, 1,431 names and 1,106 addresses (distinct values). Joining the 2,000 shared rows to the personal table on the phone hash, as the send step does, gives back 2,000 raw phones.
- **Denial test:** passed. 9 roles got `implicitDeny` on all three actions. The ingest role got `allowed` on all three. The executor got `allowed` on the table data and the catalog, and `implicitDeny` on the hash key.
- **Guard test:** passed in `make check` (34 seeded values, 6 caller input shapes, zero hits).

### Rules

In Vietnam, the Personal Data Protection Law (Law 91/2025/QH15) and Decree 356/2025/ND-CP are in force since 1 January 2026. They replaced Decree 13/2023/ND-CP, which set the rules from July 2023. CEAP hashes and separates raw columns by default so that a company's own teams can decide what to allow. This doc gives no legal advice.

## Organizations and teams (built in milestone 41a)

**Verdict:** on dev the move put every one of the 29 objects into the root
unit and gave each of the 3 pool users a role. It added 38 records and
changed or removed none. A second run wrote 0 records.

CEAP keeps one tree of units per deployment. The root is the organization.
A person has one role per unit: viewer, analyst, scientist, approver or
admin. A role on a unit holds on its whole subtree, and the highest role on
the path wins. Units above a person's reach show as names only. Sibling
teams do not show.

**The move to a root unit.** `make org-move STAGE=<stage> DRY=1` prints:

- the owner items it would write, per kind;
- the future admins (the `approvers` group) and scientists (every other
  user);
- the rights a scientist loses: `decideProposal`, `decideDataProposal` and
  `startDatasetAction` for actions other than data requests;
- each dataset whose data owner channel differs from the root unit's.

Without `DRY=1` it writes the root unit, one owner item per object, and
one person and one role per pool user, each only when absent. It then
checks that every object has an owner item and every pool user a role. Only
then does it write the organization and set the access switch to `log`.
People on a program's run approver list get no extra role.

**Proof on dev (account 945304529654, 2026-12-16):**

| Step | Result |
|---|---|
| Dry run | 8 datasets, 3 programs, 7 models, 1 memo, 10 reports: 29 owner items; 2 admins, 1 scientist; 0 datasets with another channel |
| Move on a copy of the state table | wrote 1 unit, 29 owners, 3 people, 3 roles, 1 organization, 1 switch |
| Move on the state table | the same counts; the table went from 2,291 to 2,329 items; 0 items changed, 0 removed |
| Second run | wrote 0 of each |
| Units through the API | Example Group with Retail (Orders and delivery, Customer care) and Payments (Fraud); Fraud moved below Payments in one transaction (200) |
| Rules | a second "Customer care" below Retail: 409 `name_taken`; remove Retail with 2 units below: 409 `unit_not_empty`; move Retail below itself: 400 |
| Roles | a scientist adding a unit: 403 "needs administer on Retail"; a role given at 01:30:20 held 1 s later; removed, it was refused at once |

Access checks stay in `log` in 41a. No handler reads the switch yet; the
guard of milestone 41b1 does.

## One guard for every caller (built in milestone 41b1)

**Verdict:** on dev every caller that acts for a person now passes one
generated guard, and the stage runs in mode `on` since 2026-12-16 03:22Z.
A scientist of one team was refused through the web API, the MCP tools,
the scorer and the ops agent. The two root admins got no refusal over 302
calls in mode `log` and 302 in mode `on`.

**How it decides.** Each of the 106 operations in `api/openapi.yaml`
declares a right and an object. The guard reads the person from `sub`,
then answers 404 when the object is outside the person's reach, 403
("needs approve on Customer care") inside it, and 409 `id_taken` when a
create names an id another team owns. A new object goes to the picked unit
(`unit` in the body, or the person's only unit). A program's input datasets
need `use`. The run approval rule allows `approve` on the program's unit,
or a listed approver with `build`. The ops agent is a viewer of the root.

**What dev showed (mode `on`, test user an admin of Customer care only).**

| Caller | Call | Answer |
|---|---|---|
| Web API | `GET /datasets/paysim/brain` | 404 `not_found` |
| Web API | `PUT /agent` | 403 needs administer on Example Group |
| Web API | `POST /datasets` with id `paysim` | 409 `id_taken` |
| Web API | `GET /pins/<derived pin>` | 403 needs read on Example Group |
| Web API | `POST /tokens` for `olist-review-request` | 404 `not_found` |
| MCP | `data_brain` on `paysim` | tool error, status 404 |
| Scorer | `POST /programs/olist-review-request/check` | 404 `not_found` |
| Ops agent | `get_run` on an unknown run | 404, logged `access_denied`, person `agent` |

**Before `on`.** In mode `log` the shadow refusal log showed one wrong
refusal of the root admins: a pin that reads no dataset (a `derived` pin)
was refused. Such a pin now needs the right on the root unit.

**To roll back.** An admin of the root sets the mode to `log` or `off` in
Settings > Organization, or `PUT /org/enforce`. It holds within 60 seconds.

## Reach inside lists, mining and responses (built in milestone 41b2)

**Verdict:** on dev (mode `on`) a scientist of Orders and delivery gets
404 on the PaySim dataset of Fraud, its personal findings, its data home,
brain and questions. The scientist's lists and search hold nothing outside
reach, and mining PaySim for Fraud read no Olist table.

**How it filters.** The guard puts the person's reach on each call. Every
catalog read takes it, and lists take `unit` to keep one subtree. Work the
system does for a family (mining, link discovery, the data home, the
brain) uses the reach of the unit that owns the family's main dataset. A
dataset of another unit joins only through a `use` grant, and on a hashed
key (`__h`) only with `joinHashed`. Through a grant, a dataset comes back
without its personal column findings and with `personalHidden`.

**What dev showed (2026-12-16, 04:28Z to 04:35Z).** Setup: `paysim` moved
to Fraud; the test user got scientist on Orders and delivery. Every other
object stays on the root unit.

| Call | Orders scientist | Root admin |
|---|---|---|
| `GET /datasets/paysim`, `/insights`, `/brain`, `/home`, `/questions` | 404 | 200 |
| `GET /models/repurchase@olist_orders_full/health`, `GET /memos/<memo>` (root objects) | 404 | 200 |
| `GET /datasets`, `/programs`, `/models`, `/memos`, `/proposals`, `/search?q=pay` | 0 items | 8, 3, 5, 1, 1, 1 items |
| `GET /datasets?unit=u_fraud` | 404 | `paysim` only |
| `GET /alarms`, `GET /agent` | 403 needs read on Example Group | 200 (`/alarms` 500, a known IAM gap) |

With a 1-hour `read` grant on `paysim` to Orders and delivery, the
scientist saw `paysim` in `GET /datasets`. `getDatasetInsights` came back
with `personalData` empty and `personalHidden: true`; the admin still saw
`name_orig` and `name_dest`. A write (`PUT /datasets/paysim/brief`) gave
403 "needs build on Fraud". The grant was deleted after the check.

Mining `paysim` for Fraud logged 10 `access_denied` lines for person
`unit:u_fraud` (7 datasets, 3 programs), and its reads are `paysim` only.

**The 7-day count.** A log metric filter counts `access_denied_shadow` per
operation (`ceap-dev/access`, `ShadowRefusals`). Dev runs in `on`, so two
probe lines were written to the API log; Settings > Organization then
showed "would have refused 2 calls".

**Not checked live.** Dev holds no PaySim model version and no PaySim memo,
so their 404 rests on unit tests (`services/internal/platform/access`). The
`joinHashed` rule, lineage counts and memo "source in another unit" are
unit-tested only.

## Jobs and personal data by unit (built in milestone 41c)

**Verdict:** on dev each reader of raw personal values now reads only the
personal table of the one dataset it works on, and IAM refuses every other
table even when the reader's own code asks for it. Every job start also
carries the unit that owns its object (`--unit`).

**How it works.** The role `ceap-<stage>-personal-read` reads one table:
`ds_${aws:PrincipalTag/dataset}`. Only the executor and the probe job may
assume it, and only with the one session tag `dataset`. Trusted code sets
the tag from the state table, never from a job argument. The executor no
longer holds any right on the personal bucket. To send an ask on a hashed
contact column, it reads the hashes from the shared lake with its own role.
Then it assumes the read role for that dataset and reads the raw values in
the Athena workgroup `ceap-<stage>-personal`. The results go to
`athena-personal/<dataset>/`, which only a session with that tag can read.
A Glue Spark job takes the same session from a run secret
(`ceap/<stage>/personal-run/<id>`) and uses it on one catalog only: the
Iceberg REST catalog of the personal bucket. The shared lake keeps the job
role. The job deletes the run secret at its end, and each start deletes
run secrets older than 2 hours.

**The gate (task 41c.0).** Glue 5.0 (Spark 3.5, Iceberg 1.7) takes static
session credentials on one catalog with these properties:
`type=rest`, `uri=https://s3tables.<region>.amazonaws.com/iceberg`,
`warehouse=<personal bucket ARN>`, `rest.sigv4-enabled=true`,
`rest.signing-name=s3tables`, `rest.signing-region=<region>`,
`rest.access-key-id`, `rest.secret-access-key`, `rest.session-token`,
`io-impl=org.apache.iceberg.aws.s3.S3FileIO`, `client.region`, and
`s3.access-key-id`, `s3.secret-access-key`, `s3.session-token`.

**What dev showed.** The probe job `ceap-dev-personal-probe` ran 4 times
on 2026-12-16 with tag `bank_clients`. The other table was the empty
fixture `ds_gate_other`.

| Read | Answer |
|---|---|
| Spark, `ds_bank_clients`, session credentials | allowed, 8,485 rows |
| Spark, `ds_gate_other`, session credentials | Forbidden: no `s3tables:GetTableMetadataLocation` |
| Spark, `ds_olist_customers` in the shared lake, job role | allowed, 99,441 rows |
| Spark, `ds_bank_clients`, job role | not found |
| Athena, `ds_bank_clients`, session credentials | allowed, 8,485 rows |
| Athena, `ds_gate_other`, session credentials | `TABLE_NOT_FOUND` |
| Olist self-match sample (806,302 pairs) | 8.4-11.9 s, far below the 1 h session limit |

`SimulatePrincipalPolicy` on dev:

| Role | Action and context | Decision |
|---|---|---|
| `ceap-dev-personal-read` | `GetTableData`, tag `paysim`, table `ds_paysim` | allowed |
| `ceap-dev-personal-read` | `GetTableData`, tag `paysim`, table `ds_olist_customers` | implicitDeny |
| `ceap-dev-personal-read` | `PutTableData`, `DeleteTable` | implicitDeny |
| `ceap-dev-personal-read` | `s3:GetObject` on `athena-personal/bank_clients/`, tag `paysim` | implicitDeny |
| `ceap-dev-executor-us-east-1` | `GetTableData` on the personal bucket | implicitDeny |
| `ceap-dev-executor-us-east-1` | `sts:AssumeRole`, `sts:TagSession` on the read role | allowed |
| API, Glue, ingest, worker and agent roles | `sts:AssumeRole` on the read role | implicitDeny |
| `ceap-dev-glue-ingest-us-east-1` | `PutTableData`, `GetTableData` | allowed (its 39a rights) |

**Programs read across units only by grant (task 41c.3).** Saving a
program, a manual run, a preview and a scheduled run each check the
program's datasets. A dataset of another unit needs a `use` grant. A gap
SQL that joins on a `__h` column also needs `joinHashed` on that grant.
The run check uses the reach of the program's owning unit, because a
grant can expire after the save. One organization keeps the 39a hash key
(`hashKey: default`, which is `ceap/<stage>/personal-key`).

**Limits.**

- The 39b match job does not exist yet. The probe job stands in for it,
  and the API has no start step that writes a run secret yet.
- A session of one dataset could call `GetQueryResults` on another
  dataset's query in the personal workgroup if it knew the query id. The
  role cannot list query ids.
- Milestone 41d closed the last gap: the daily score job runs once per
  ranked program with its unit, and fix jobs carry `--unit`.

## Ownership, sharing, data requests and limits (built in milestone 41d)

The proof ran on dev on 2026-12-16, on the example tree of milestone 41a:
Example Group, Retail (Orders and delivery, Customer care) and Payments
(Fraud). The guard is in mode `on`.

| Requirement | What was done on dev | Answer |
|---|---|---|
| 8.4 move | the root admin moves `olist_order_reviews` from Example Group to Customer care | 200, owning unit Customer care |
| 8.4 both units | the Customer care admin moves it to Retail | 403 "needs administer on Retail" |
| 8.1 steward | the Customer care admin names a person with a role there; a person with none | 200; 400 "must hold a role on Customer care" |
| 9.4 old body | `PUT /datasets/{id}/owner` with a channel | 400 "is set on the unit now" |
| 9.3 unit channel | a hand-off channel on Retail; a request on `olist_order_reviews` | delivered as the hand-off file `handoff/needs/olist_order_reviews/...` |
| 9.1, 9.2 inbox | a request sent while the dataset sat in Example Group, then the move | the Customer care admin sees it after the move |
| 9.5 answer | the steward accepts it | the request status is `accepted`, and the audit trail names who answered |
| 8.5 grant | `paysim` (Fraud) to Orders and delivery, no level | 200, `read`, 90 days |
| 8.7 | a `build` grant | 400 "a grant never gives build, approve or administer" |
| 8.6 sweep | a grant ending in 3 days and one ending in 2 minutes | notices for both units' admins; the expired one deleted with an audit entry |
| 10.4 | a Fraud Glue limit of 1 USD under a Payments limit of 0.50 USD | 400 "must not be above the limit of Payments, 0.50 USD" |
| 10.2, 10.3, 10.5 | the checks of `paysim` with Payments at 0.50 USD | the checks job held 0.44 USD; the anomaly job was stopped with 409 "the Glue budget of Payments is reached" |
| 10.3 end | the checks run (84 DPU seconds) and two score runs (165 and 275) ended | each reservation closed; spent 0.0103, 0.0202 and 0.0336 USD, the Glue price of the DPU seconds |
| 10.6 | Retail 4 asks per person in 30 days and quiet 21 to 7 UTC; Customer care 5, and a shorter quiet window | both refused; Customer care 2 accepted, quiet hours from Retail |
| scores | the daily score event | one run per ranked program, each with `--unit` and `--reservation` |

Evidence lives outside the repository with the run notes. The proof
limits were removed afterwards.


## Unit picker, rollups and audit by unit (built in milestone 41e)

The proof ran on dev on 2026-12-16, on the same example tree, in mode
`on`. Most objects still belong to the root unit; `olist_order_reviews`
belongs to Customer care and `paysim` to Fraud. The test user is admin of
Customer care and scientist of Orders and delivery.

| Requirement | What was done on dev | Answer |
|---|---|---|
| 11.1 picker | `GET /me/units` as the test user | Customer care and Orders and delivery in reach; Example Group and Retail as names only |
| 11.2 filter | `GET /datasets?unit=u_retail` as the root admin; `?unit=u_fraud` as the test user | `olist_order_reviews` only; 404 |
| 11.3 owner | `GET /objects/dataset/olist_order_reviews/owner` | "Example Group > Retail > Customer care", steward `scientist@example.com` |
| 11.4 phone | the picker at 390 px in dark mode | a sheet from the bottom of the screen; no page scrolls sideways |
| 12.2, 13.3 rollups | `GET /org/tree` as the root admin, in 1.6 s | 8 datasets and 453,707 rows on Example Group; each unit equals its own part plus its child units |
| 13.4 pins | the derived pin of the rows of Example Group | "... + Payments 5,000 + Retail 99,224 = 453,707"; its inputs are the pins of Payments and Retail |
| 13.1, 13.2 groups | `GET /models?groupBy=unit`, `GET /memos?groupBy=unit` | one group per owning unit, with at stake per week (a derived pin) and the memos waiting |
| 14.2 backfill | `make audit-index STAGE=dev`, twice | 90 index items, then 0; the 92 `AUDIT#dev` items had the same hash before and after |
| 14.1 new entry | the test user makes and deletes a report in Customer care | the delete entry names Customer care; its index item came in the same transaction |
| 14.3 org change | a role given and removed on Customer care | two entries of Customer care |
| 14.2 read | `GET /audit?unit=u_retail` as the root admin; `GET /audit` as the test user | Customer care entries only; only the units in reach |
| IAM | `SimulatePrincipalPolicy` on the API role for `AUDITIDX#u_customer_care` | `UpdateItem` and `DeleteItem` explicitDeny, `PutItem` allowed |

Two of the 92 `AUDIT#dev` items are short items from before the audit
trail (sort key `AT#`). The trail does not list them, so they got no
index item. Evidence lives outside the repository with the run notes.

## Log files (milestone 39c1)

A log line holds personal values in its variable parts. The log job masks
them with typed tokens before any grouping and writes each `<IP>` and
`<EMAIL>` parameter as its 39a hash (`ip` and `email` normalisers), so 39b can
join on hashed IP addresses. Ingest then skips personal detection on
`param_1` to `param_8` and `param_types`; it still runs on `host`, the JSON
key columns and `extra`. The masks do not catch a plain word such as a user
name, so a template can hold one ("Accepted password for alice"). No line,
parameter or template goes to a model in 39c1; an event type is the template
text cut to 80 characters. On HDFS v1 the 11,175,629 rows hold no personal
column finding and every IP parameter is a 64-character hash.

