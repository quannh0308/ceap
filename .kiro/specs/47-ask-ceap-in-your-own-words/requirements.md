# Requirements Document

## Introduction

Milestone 47, **Ask CEAP in your own words**, lets a person or an agent
ask a free-text question about a dataset family, for example "How many
rides did Manhattan lose from 2015 to 2016?" or "Which telco cells have
the most dropped calls at night?". CEAP answers with a number, its
strength label, the SQL that made it, the data date and one line that
says how CEAP read the question.

The owner's idea: once CEAP understands a company's data, keep that
understanding in an Amazon Bedrock knowledge base and serve free-text
requests from it. The owner's rule: "the knowledge base holds only
CEAP's understanding, never raw rows".

Today a person can only read what CEAP chose to show:

- the data story and the ranked questions of spec 46
  (`GET /datasets/{id}/questions`, `api/openapi.yaml:784`);
- a drill on one of those questions
  (`/datasets/{id}/questions/{n}/drill`, `api/openapi.yaml:844`), which
  takes a question number from 0 to 7 of a stored list;
- 31 MCP tools, none of which takes a free-text question
  (`x-mcp-tool` in `api/openapi.yaml`).

A question outside the ranked list has no path. An agent must chain
several tools and guess.

Milestone 47 adds one path. The knowledge base finds what CEAP
understood. The language model picks a typed query plan and writes the
words of the answer. Code checks the plan, renders and runs the SQL,
computes every number and writes every number phrase.

Spec only. Milestone 47 depends on 41c (units and reach), 43b (the cost
check and the heavy query runner), 44b (column roles), 46a (the cube
and clean rules), 46b (the question engine and the strength labels),
46c (outside sources) and 45.11 (the reader of what CEAP understood).
The build starts after milestone 45.

## Glossary

- **Knowledge base**: one Amazon Bedrock knowledge base per stage,
  `ceap-<stage>-understanding`, on one Amazon S3 Vectors index.
- **Knowledge entry**: one short text about one thing CEAP understood,
  with metadata: unit, family, dataset, the datasets it read, data
  version, kind and the date it was written.
- **Entry kind**: one of `column`, `key`, `personal_flag`, `story`,
  `finding`, `not_collected`, `question`, `answer`, `proposal`,
  `outside_source`, `model`.
- **Free ask**: one free-text request from a person or an agent, scoped
  to a family. In code: `askceap.FreeAsk`.
- **Query plan**: a typed JSON object that the model returns for a free
  ask. Code renders it into one SELECT.
- **Cube measure**: a measure that a query plan may read from a cube
  table: `rows`, `clean_rows`, `sum:<m>`, `mean:<m>`, `share:<a>/<b>`
  or `quantile:<m>:<q>`.
- **Lookup join**: one named join of a 46c outside source onto the
  cube: `zones`, `weather` or `holidays`.
- **SQL check**: the code that refuses a query plan unless it keeps
  every rule in Requirement 4, The model picks the plan, code checks it.
- **Canonical plan**: a query plan in normal form: names resolved,
  literals typed, lists sorted.
- **Reuse key**: the canonical plan, the data version, the cube build
  time (`CubeAt`), the clean-rule hash, the plan format version and the
  fingerprint of the joined sources (`cube.Fingerprint`).
- **Reuse**: answering a free ask with an earlier answer of the same
  reuse key, without a new Athena run.
- **Read-as line**: the line that code renders from the canonical plan,
  for example "CEAP read this as: rides picked up in Manhattan, 2015
  and 2016, by year".
- **Strength label**: *observed*, *estimated from a change* or *proven
  by test*, as spec 46 defines them.
- **Confident wrong answer**: an answer that CEAP gives with a number
  and no warning, and whose number is off from the true value by more
  than 1% (or more than 0.5 percentage points for a share), or whose
  read-as line names a different question.
- **Reach**: what a caller may read, from spec 41c
  (`services/internal/platform/access/reach.go`).

## Requirement 1: The knowledge base holds understanding only

**User story:** As a data owner, I want the knowledge base to hold what
CEAP learned about my data and nothing from the rows, so that no
personal value leaves the tables.

1. CEAP SHALL write knowledge entries of these kinds only: column
   meanings and roles, keys and links, personal-data flags, each
   family's story, quality findings and "not collected" notes, questions
   asked with their answers, strength labels and SQL, proposals and
   their state, outside sources with their licenses, and model cards.
2. An entry SHALL hold aggregates and metadata only. It SHALL NOT hold a
   raw row, a key value or a value of a personal column.
3. The `story` and `finding` builders SHALL drop the example rows of a
   clean rule (`Examples`, `cube/rules.go:88-90`) and every other value
   that comes from one row.
4. An entry SHALL NOT hold a number from a group with fewer than 20
   rows (the minimum cell size of spec 46).
5. An entry that names values of a column (for example the top payment
   types) SHALL name only values of a column outside
   `cube.HiddenColumns` that each hold at least 20 rows.
6. Every entry text SHALL pass the personal-value finder
   (`personal.FindInText`, `services/internal/ingest/personal/text.go`)
   before it is written. A refused entry SHALL be dropped and logged by
   kind and dataset, with no text.
7. Each entry SHALL carry as metadata: `unit`, `family`, `dataset`,
   `read` (every dataset whose data the entry's numbers came from),
   `version`, `kind`, `written_at` and, for answers, `strength`.
8. An answer entry SHALL store the read-as line, never the asker's free
   text.
9. CEAP SHALL NOT write decision entries. The audit trail keeps its own
   read rule (`Reach.Units`), which dataset reach does not match.

## Requirement 2: Entries follow the understanding

**User story:** As a data owner, I want the knowledge base to match what
CEAP understands now, so that an answer never mixes versions.

1. WHEN question mining ends for a dataset version (the `MineQuestions`
   handler returns), THEN CEAP SHALL start the refresh of that version.
2. A refresh SHALL build entries from records CEAP has already stored
   only: the family record, the profile, the roles, the stored story,
   the stored questions, the checks, the outside sources, the proposals
   and the model cards. A refresh SHALL NOT run Athena and SHALL NOT
   build a story or questions.
3. WHEN CEAP stores a story or a set of questions after the refresh
   (they are built on first read), THEN CEAP SHALL write those entries
   within 5 minutes.
4. WHEN a person confirms or edits a column meaning or a reading, or
   accepts or rejects a proposal, THEN CEAP SHALL write that entry
   within 5 minutes.
5. CEAP SHALL delete the version-bound entries of a version within 1
   hour after a newer version of the same dataset has its entries.
6. Answer and proposal entries SHALL stay after a new version, tagged
   with the version they were made on, so that CEAP can say "answered
   on version 8".
7. WHEN a dataset is deleted, THEN CEAP SHALL delete all its entries
   and its stored answers within 1 hour.
8. CEAP SHALL keep, per dataset and version, an index of the document
   ids it wrote, and SHALL delete from that index.
9. A refresh of one dataset version SHALL cost at most 0.25 USD and
   SHALL run under the 43b cost check.

## Requirement 3: Retrieval respects team boundaries

**User story:** As a member of one team, I want answers only from data
my team may read, so that another team's data stays private.

1. Before retrieval, CEAP SHALL build the list of datasets the caller
   may read: `access.Keep` with the `read` right over the family's
   datasets and its joined sources.
2. Every retrieval SHALL filter on `dataset IN <that list>`. `unit`
   SHALL be an information key only.
3. After retrieval, CEAP SHALL drop every entry whose `read` list holds
   a dataset outside the caller's list, before the model sees it.
4. A free ask about a family outside the caller's reach SHALL get the
   same answer as a free ask about a family that does not exist: "CEAP
   has no data that answers this for you."
5. A family that joins a dataset of another unit SHALL name that dataset
   only when the caller can read it. Otherwise the answer SHALL say "a
   joined dataset", the phrase of spec 45, Requirement 12.6.
6. The SQL check SHALL call `Reach.Decide` with the `read` right on the
   dataset of every table a plan reads, because the path guard for
   `family:` checks only the main dataset (`access/rules.go:57-58`).
7. A plan that joins on a hashed key of another unit's dataset SHALL
   also pass `Reach.Linkable`.
8. WHEN CEAP reuses or returns a stored answer, THEN it SHALL check
   again that the caller can read every dataset in the answer's `read`
   list.

## Requirement 4: The model picks the plan, code checks it

**User story:** As a data owner, I want every number to come from SQL
that I can read and run again, so that I can trust it.

1. For each free ask, the model SHALL return one of: the id of a spec
   46 question, a query plan, "cannot answer" with a reason, or up to 3
   readings to pick from.
2. WHEN the model returns a spec 46 question id, THEN CEAP SHALL reuse
   the stored 46 answer of that id on the current version, with its
   strength label. It SHALL NOT run a 46 template with new slots.
3. A cube plan SHALL name:
   - `table`: the cube table `ds_<dataset>__cube` of a family dataset;
   - `grain`: one grain of that dataset's shape (for trips: `base`,
     `month`, `hour_day`, `place_band`, `day`, `place_day`). The grain
     is required;
   - `measures`: cube measures only;
   - `groups` and `filters` on the grain's own columns, or on `year`
     cut from `month` or `day`, or on one column of the lookup join;
   - at most one lookup join;
   - `order` and `limit`.
4. Code SHALL set the data version. The model SHALL NOT set it. Code
   SHALL never group or filter by `_part`; the parts of an append
   dataset add up in every measure.
5. Cube measures SHALL render as the cube builder does
   (`cube/query.go:35-44`): `rows` as `sum("rows")`, `sum:<m>` as
   `sum(element_at(sums, '<m>'))`, `mean:<m>` as the sum over the
   count, `share:<a>/<b>` as two sums in code. `quantile:<m>:<q>` SHALL
   come from merged digests in Go, only on a grain that keeps digests.
6. A base-table plan SHALL read one base table of a family dataset, and
   MAY use `count`, `sum`, `avg`, `min`, `max` and
   `approx_percentile`. A cube plan SHALL NOT use them.
7. The SQL check SHALL refuse a plan that:
   - reads a table not named in this requirement;
   - names any column in `cube.HiddenColumns` (`cube/plan.go:97-123`),
     a column with role `key` or `personal`, or a `__h` hash;
   - on a base table, groups by a column with more than 1,000 values,
     or by a time column not cut to the hour or the day;
   - on a base table, filters a number column with more than 1,000
     values by anything but a range;
   - names a column that the table does not hold;
   - has no limit, or a limit above 100.
8. CEAP SHALL match a text filter value against the column's known
   values (or the lookup table's values) with case folded. WHEN no
   value matches, THEN CEAP SHALL reply `clarify` with the nearest 3
   known values.
9. CEAP SHALL inline the family's clean rules (spec 46a) as `WHERE`
   predicates in every rendered SQL that reads a base table. Cube
   measures already count clean values only. The answer SHALL show the
   rules in its SQL.
10. Every rendered SQL, grouped or not, SHALL hold the small-group rule:
    `HAVING sum("rows") >= 20` on a cube table, `HAVING COUNT(*) >= 20`
    on a base table. CEAP SHALL also drop result groups under 20 rows
    in code before the model sees them.
11. A total or a share in an answer SHALL come from its own SQL, never
    from a sum of the groups the answer shows. WHEN groups were hidden
    by the small-group rule, THEN the answer SHALL say "N small groups
    hidden".
12. This requirement is a scoped exception to spec 46, Requirement 5.5
    ("The language model SHALL NOT write SQL, filters or groups"). The
    exception holds only for free asks, only for typed query plans, and
    only under the checks above. Spec 46 records the same exception.

## Requirement 5: Code writes every number

**User story:** As a data owner, I want the numbers in an answer to be
written by code, so that a model cannot change a sign or put a number
in the wrong sentence.

1. Code SHALL put into the answer's `Numbers`, by name: every result
   value, every plan literal (such as the years 2015 and 2016), and
   every difference and percentage change that code computes.
2. Code SHALL write every number phrase, for example "8,412,300 fewer
   rides (-6.1%)", with its sign word and its unit.
3. The model SHALL write only the words around the number phrases. Its
   text SHALL name each number phrase by a placeholder. The grounding
   check SHALL refuse any digit in the model's text.
4. Code SHALL render the read-as line from the canonical plan and SHALL
   show it above the answer text.
5. An answer SHALL show every unit in words from the column's role, for
   example "dollars" or "minutes".

## Requirement 6: Cost and run time

**User story:** As a data owner, I want every free ask to stay inside my
team's budget, so that a question never surprises me with a bill.

1. CEAP SHALL add a budget kind `athena` to the 43b limits
   (`services/internal/platform/org/limits.go`).
2. A cube plan SHALL run in the default workgroup. Before the run, CEAP
   SHALL reserve a fixed 0.01 USD with `Limiter.CheckStart` under the
   `athena` kind. The default workgroup's 1 GB cut bounds the run at
   about 0.005 USD.
3. A base-table plan SHALL run through the heavy query runner
   (`services/cmd/heavyquery`). It SHALL reserve the estimate of the
   bytes of the table version (`estimate.Athena`) under the `athena`
   kind. A plan whose estimate is over 1 USD SHALL be refused with its
   estimate.
4. CEAP SHALL settle each reservation from the run's
   `DataScannedInBytes`.
5. CEAP SHALL charge the owning unit of the family's dataset, as the
   discovery probes do (`probeGate`, `api/family_main.go:64`).
6. Each model call SHALL run under the `ai` kind (`CheckStart`, then
   `AddSpend`).
7. A free ask SHALL answer in under 20 seconds at p95 on cube plans of
   the proof families. WHEN a run is not done in 20 seconds, or reads a
   base table, THEN CEAP SHALL return `state: running` with an ask id.
8. CEAP SHALL serve `GET /families/{id}/asks/{askId}` to read a running
   or finished free ask.

## Requirement 7: The answer shows its evidence

**User story:** As a data owner, I want each answer to show its number,
strength, SQL and date, so that I can check it.

1. Each answer SHALL show: the read-as line, the number phrases in
   their text, the strength label, the SQL as run, the data version and
   its date, and the cost of the run.
2. A free-text answer from new SQL SHALL be *observed*. CEAP SHALL NOT
   label it *estimated from a change* or *proven by test*.
3. WHEN a stored 46 answer covers the free ask, THEN CEAP SHALL reuse it
   with its label and its date.
4. An answer SHALL say "goes with", never "causes", for a correlation.
5. WHEN a free ask asks for a cause or an effect and no stored answer
   covers it, THEN CEAP SHALL answer what the data shows, label it
   *observed*, and offer the matching spec 46 test proposal, for example
   "To know if guidance raises rides, CEAP can run a test."
6. WHEN the data cannot answer the free ask, THEN CEAP SHALL say why,
   from the entries, for example "No rider id: CEAP cannot follow a
   rider."
7. WHEN the free ask could mean two things, THEN CEAP SHALL ask the
   person to pick one of at most 3 readings, each a read-as line.

## Requirement 8: Reuse an earlier answer

**User story:** As a data owner, I want CEAP to reuse an answer it
already has, so that the same question gives the same number at no new
cost.

1. CEAP SHALL reuse an earlier answer only when its reuse key equals the
   new reuse key.
2. A reused answer SHALL say "Asked before on <date>" and SHALL link to
   the first free ask.
3. Text similarity alone SHALL NOT decide reuse. Similar retrieved
   answers SHALL be context for the model only.
4. WHEN an earlier answer has the same canonical plan on an older
   version, THEN CEAP SHALL run the SQL again on the current version and
   SHALL show both numbers with their versions.
5. A change of the cube build, a clean rule, a reading or a joined
   source on the same version SHALL change the reuse key.

## Requirement 9: Limits

1. The knowledge base SHALL hold only CEAP's understanding, never raw
   rows. These are the owner's words: "the knowledge base holds only
   CEAP's understanding, never raw rows".
2. Milestone 47 SHALL NOT send a raw row or a personal value to a
   language model.
3. Milestone 47 SHALL NOT claim a cause from a correlation.
4. Milestone 47 SHALL add no always-on endpoint or cluster. Idle cost
   SHALL be under 1 USD a month for the knowledge base.
5. Milestone 47 SHALL NOT act. A free ask can link to a proposal, never
   start one.

## Requirement 10: One door for people and agents

**User story:** As an agent developer, I want the same free ask through
MCP, so that my agent gets the same answers and checks as a person.

1. CEAP SHALL serve free asks through `POST /families/{id}/asks` in
   `api/openapi.yaml`, with `x-ceap-right: read`, `x-mcp-tool: ask_ceap`
   and `x-mcp-access: read`.
2. A new Athena run SHALL need the `analyse` right on the family's
   dataset, checked in the handler. A caller with `read` only SHALL get
   a reused answer or "Asking anew needs the analyse right."
3. `GET /families/{id}/asks/{askId}` SHALL carry `x-ceap-right: read`,
   `x-mcp-tool: ask_ceap_result` and `x-mcp-access: read`.
4. An MCP call SHALL run with the reach and rights of the person whose
   token the client holds. The MCP server SHALL NOT widen them.
5. CEAP SHALL NOT expose the knowledge base through a separate MCP
   server or a direct Bedrock grant to callers.
6. The Ask box SHALL sit in the Summary page's existing "What your data
   can answer" card (`web/src/pages/data/CanAnswer.tsx`). The answer
   card SHALL show the parts of Requirement 7, The answer shows its
   evidence, with the SQL in a fold and a "Run again" button that posts
   the same canonical plan to the asks route.
7. The answer card SHALL work at 390 px width and by keyboard, and SHALL
   read in order for a screen reader.

## Requirement 11: Tests for wrong but confident answers

**User story:** As the owner, I want proof that CEAP does not give a
wrong number with confidence, so that a person can act on an answer.

1. The repo SHALL hold a development set of at least 120 free asks over
   the six proof families (taxi, telco, card, Fin, PaySim, HDFS logs),
   each with its true answer from reviewed SQL, or the expected reply.
2. After the prompt and the plan schema freeze, the owner's reviewer
   SHALL write a frozen set of at least 60 more free asks. The frozen
   set SHALL NOT be used to tune the prompt.
3. Each free ask SHALL have 3 phrasings. Each phrasing SHALL run 3
   times. One wrong run SHALL count the free ask as failed.
4. The sets SHALL cover each trap at least 8 times: a stale version, a
   question the data cannot answer, a cause asked of a correlation, an
   in-reach family whose nearby entries are out of reach, a joined
   dataset held through a grant, a near-duplicate stored answer with a
   different filter, a planted wrong entry, a changed denominator, a
   unit mix-up, an injected instruction in a column description, an
   ambiguous free ask, a plan with no grain, a sign or direction slip,
   a number in the wrong sentence, a total after small groups are
   hidden, a filter value spelled differently (lower case, a zone name
   for a zone id), nulls in a denominator, a clean rule left out on a
   base table, the parts of an append dataset, and reuse after a
   clean-rule change.
5. The confident wrong rate SHALL be 0 on both sets. Free asks that
   CEAP declines or asks to clarify SHALL count apart and SHALL be at
   most 15% of the free asks that have a true answer.
6. A run on fakes SHALL be part of `make check`. A run against Bedrock
   and Athena on dev SHALL be part of the proof, with its cost.
7. Property tests SHALL show: the model's text holds no digit; every
   number phrase comes from `Numbers`; every SQL that ran came from a
   plan that passed the SQL check; every rendered SQL holds the
   small-group rule and the grain filter; no result group under 20
   rows reached the model; no entry holds a personal value or an
   example row of the test fixtures.
