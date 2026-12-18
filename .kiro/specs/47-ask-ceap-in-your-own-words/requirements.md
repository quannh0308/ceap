# Requirements Document

## Introduction

Milestone 47, **Ask CEAP in your own words**, lets a person or an agent
ask a free-text question about a dataset family, for example "How many
rides did Manhattan lose from 2015 to 2016?" or "Which telco cells have
the most dropped calls at night?". CEAP answers with a number, its
strength label, the SQL that made it and the date of the data.

The owner's idea: once CEAP understands a company's data, keep that
understanding in an Amazon Bedrock knowledge base and serve free-text
requests from it.

Today a person can only read what CEAP chose to show:

- the data story and the ranked questions of spec 46
  (`GET /datasets/{id}/questions`, `api/openapi.yaml:784`);
- a drill on one of those questions
  (`/datasets/{id}/questions/{n}/drill`, `api/openapi.yaml:844`);
- 31 MCP tools, none of which takes a free-text question
  (`x-mcp-tool` in `api/openapi.yaml`).

A question outside the ranked list has no path. An agent must chain
several tools and guess.

Milestone 47 adds one path. The knowledge base holds what CEAP
understood, never the rows. Every number in an answer comes from SQL
that Athena ran under the cost check and the leak checks. The language
model finds the right entries, writes the query and phrases the
answer. Code checks the query, renders and runs the SQL, and checks
every number in the text.

Spec only. Milestone 47 depends on 41c (units and reach), 43b (the cost
check), 44b (column roles), 46a (the cube and clean rules) and 46b (the
question engine, `Answer.Numbers` and the strength labels). The build
starts after milestone 45.

## Glossary

- **Knowledge base**: one Amazon Bedrock knowledge base per stage,
  `ceap-<stage>-understanding`, that holds knowledge entries and their
  vectors.
- **Knowledge entry**: one short text about one thing CEAP understood,
  with metadata: unit, family, dataset, data version, kind and the date
  it was written.
- **Entry kind**: one of `column`, `key`, `personal_flag`, `story`,
  `finding`, `not_collected`, `question`, `answer`, `proposal`,
  `decision`, `outside_source`, `model`.
- **Ask**: one free-text request from a person or an agent, scoped to a
  family.
- **Query plan**: the query the model writes for an ask, as a JSON
  object that maps one to one onto a SELECT. Code renders it into SQL.
- **SQL check**: the code that refuses a query plan unless it keeps
  every rule in Requirement 4, The model writes the query, code checks
  it.
- **Canonical plan**: a query plan in normal form: names resolved,
  literals typed, lists sorted. Two asks with the same canonical plan on
  the same data version ask the same thing.
- **Reuse**: answering an ask with an earlier answer of the same
  canonical plan and data version, without a new Athena run.
- **Strength label**: *observed*, *estimated from a change* or *proven
  by test*, as spec 46 defines them.
- **Confident wrong answer**: an answer that CEAP gives with a number
  and no warning, and whose number is off from the true value by more
  than 1% (or more than 0.5 percentage points for a share).
- **Reach**: the datasets a caller may read, from spec 41c
  (`services/internal/platform/access/reach.go`).

## Requirement 1: The knowledge base holds understanding only

**User story:** As a data owner, I want the knowledge base to hold what
CEAP learned about my data and nothing from the rows, so that no
personal value leaves the tables.

1. CEAP SHALL write knowledge entries of these kinds only: column
   meanings and roles, keys and links, personal-data flags, each
   family's story, quality findings and "not collected" notes, questions
   asked with their answers, strength labels and SQL, proposals and
   decisions, outside sources with their licenses, and model cards.
2. An entry SHALL hold aggregates and metadata only. It SHALL NOT hold a
   raw row, a key value or a value of a personal column.
3. An entry SHALL NOT hold a number from a cube cell with fewer than 20
   rows (the minimum cell size of spec 46).
4. An entry that names values of a column (for example the top payment
   types) SHALL name only values of a non-personal, non-key column that
   each hold at least 20 rows.
5. Every entry text SHALL pass the personal-value guard
   (`services/internal/platform/llm/guard.go`) before it is written. A
   refused entry SHALL be dropped and logged by kind and dataset, with
   no text.
6. Each entry SHALL carry as metadata: `unit`, `family`, `dataset`,
   `version`, `kind`, `written_at` and, for answers, `strength`.

## Requirement 2: Entries follow the data version

**User story:** As a data owner, I want the knowledge base to match the
data CEAP holds now, so that an answer never mixes versions.

1. WHEN a dataset version becomes ready (the `dataset-ready` event),
   THEN CEAP SHALL write the entries of that version.
2. WHEN a person confirms or edits a column meaning, accepts or rejects
   a proposal, or records a decision, THEN CEAP SHALL write that entry
   within 5 minutes.
3. CEAP SHALL delete the entries of a version within 1 hour after a
   newer version of the same dataset has its entries.
4. Answer, proposal and decision entries SHALL stay after a new version,
   tagged with the version they were made on, so that CEAP can say
   "answered on version 8".
5. WHEN a dataset is deleted, THEN CEAP SHALL delete all its entries
   within 1 hour.
6. A refresh of one dataset version SHALL cost at most 0.25 USD and
   SHALL run under the 43b cost check.

## Requirement 3: Retrieval respects team boundaries

**User story:** As a member of one team, I want answers only from data
my team may read, so that another team's data stays private.

1. Every retrieval SHALL filter on the entry metadata `unit` and
   `dataset`, built from the caller's reach.
2. After retrieval, the service SHALL drop every entry whose dataset the
   caller cannot read, before the model sees it.
3. An ask about a dataset outside the caller's reach SHALL get the same
   answer as an ask about a dataset that does not exist: "CEAP has no
   data that answers this for you."
4. A family that joins a dataset of another unit SHALL name that dataset
   only when the caller can read it. Otherwise the answer SHALL say "a
   joined dataset".
5. A query plan SHALL read only tables of datasets in the caller's
   reach. The SQL check SHALL refuse any other table.

## Requirement 4: The model writes the query, code checks it

**User story:** As a data owner, I want every number to come from SQL
that I can read and run again, so that I can trust it.

1. For each ask, the model SHALL write one query as a query plan: a
   JSON object that maps one to one onto a SELECT (table, measures
   with their aggregate, groups, filters, order, limit). Code SHALL
   render the plan into SQL with the cube query builder
   (`services/internal/understand/cube/query.go`).
2. WHEN a spec 46 question template fits the ask, THEN the model SHALL
   return the template id and its slots instead of a plan, and CEAP
   SHALL use the template.
3. The SQL check SHALL refuse a plan that:
   - reads a table other than the family's cube tables, the outside
     data joins of spec 46c, or a base table of the family;
   - selects, groups by or filters on a key column or a personal column
     (including its `__h` hash);
   - has a measure that is not an aggregate (`count`, `sum`, `avg`,
     `min`, `max`, `approx_percentile`, or a ratio of two of them);
   - names a column that the table does not hold;
   - has no limit, or a limit above 100.
4. CEAP SHALL inline the family's clean rules (spec 46a) as `WHERE`
   predicates in every rendered SQL that reads a base table, and SHALL
   show them in the SQL the answer carries.
5. CEAP SHALL add `HAVING COUNT(*) >= 20` to each grouped SQL and SHALL
   drop result cells below 20 rows before the model sees them.
6. CEAP SHALL run the rendered SQL in Athena under the 43b cost check,
   with at most 1 USD per ask and the team's monthly limit. A plan over
   the limit SHALL be refused with its estimate.
7. The model SHALL NOT invent a number. Every number in the answer text
   SHALL be in the answer's `Numbers`, filled from the SQL result or
   computed from it in code. The grounding check SHALL refuse any other
   number.
8. This requirement is a scoped exception to spec 46, Requirement 5.5
   ("The language model SHALL NOT write SQL, filters or groups"). The
   exception holds only for asks, and only under the checks above.

## Requirement 5: The answer shows its evidence

**User story:** As a data owner, I want each answer to show its number,
strength, SQL and date, so that I can check it.

1. Each answer SHALL show: the number or numbers, the strength label,
   the SQL as run, the data version and its date, and the cost of the
   run.
2. A free-text answer from new SQL SHALL be *observed*. CEAP SHALL NOT
   label it *estimated from a change* or *proven by test*.
3. WHEN a stored answer with a stronger label covers the ask, THEN CEAP
   SHALL reuse it with its label and its date.
4. An answer SHALL say "goes with", never "causes", for a correlation.
5. WHEN an ask asks for a cause or an effect and no stored answer covers
   it, THEN CEAP SHALL answer what the data shows, label it *observed*,
   and offer the matching spec 46 test proposal, for example "To know if
   guidance raises rides, CEAP can run a test."
6. WHEN the data cannot answer the ask, THEN CEAP SHALL say why, from
   the entries, for example "No rider id: CEAP cannot follow a rider."
7. WHEN the ask could mean two things, THEN CEAP SHALL ask the person to
   pick one of at most 3 readings, each in plain words.

## Requirement 6: Reuse an earlier answer

**User story:** As a data owner, I want CEAP to reuse an answer it
already has, so that the same question gives the same number at no new
cost.

1. CEAP SHALL reuse an earlier answer only when its canonical plan equals
   the new canonical plan and its data version is the current version.
2. A reused answer SHALL say "Asked before on <date>" and SHALL link to
   the first ask.
3. Text similarity alone SHALL NOT decide reuse. Similar retrieved
   answers SHALL be candidates only.
4. WHEN an earlier answer has the same canonical plan on an older
   version, THEN CEAP SHALL run the SQL again on the current version and
   SHALL show both numbers with their versions.

## Requirement 7: One door for people and agents

**User story:** As an agent developer, I want the same ask through MCP,
so that my agent gets the same answers and checks as a person.

1. CEAP SHALL serve asks through `POST /families/{id}/ask` in
   `api/openapi.yaml`, with `x-ceap-right: read`.
2. The operation SHALL carry `x-mcp-tool: ask_ceap`, so the CEAP MCP
   server lists it with no extra code.
3. An MCP call SHALL run with the reach of the person whose token the
   client holds. The MCP server SHALL NOT widen it.
4. CEAP SHALL NOT expose the knowledge base through a separate MCP
   server or a direct Bedrock grant to callers.
5. The Summary page SHALL show an "Ask CEAP" box. The answer card SHALL
   show the parts of Requirement 5, The answer shows its evidence, with
   the SQL in a fold and a "Run again" link to the existing drill.
6. The answer card SHALL work at 390 px width and by keyboard, and SHALL
   read in order for a screen reader.

## Requirement 8: Tests for wrong but confident answers

**User story:** As the owner, I want proof that CEAP does not give a
wrong number with confidence, so that a person can act on an answer.

1. The repo SHALL hold an ask test set of at least 120 asks over the six
   proof families (taxi, telco, card, Fin, PaySim, HDFS logs), each with
   its true answer from reviewed SQL, or the expected refusal.
2. The set SHALL cover each trap at least 8 times: a stale version, a
   question the data cannot answer, a cause asked of a correlation, a
   dataset outside the reach, a near-duplicate stored answer with a
   different filter, a planted wrong entry, a changed denominator, a
   unit mix-up (cents and dollars, minutes and hours), an injected
   instruction in a column description, and an ambiguous ask.
3. The confident wrong rate on the set SHALL be 0. Asks that CEAP
   declines or asks to clarify SHALL count apart and SHALL be at most
   15% of the asks that have a true answer.
4. A run on fakes SHALL be part of `make check`. A run against Bedrock
   and Athena on dev SHALL be part of the proof, with its cost.
5. Property tests SHALL show: every number in an answer text is in
   `Numbers`; every SQL that ran came from a plan that passed the SQL check; no result cell
   under 20 rows reached the model; no entry holds a personal value of
   the test fixtures.

## Requirement 9: Limits

1. Milestone 47 SHALL NOT send a raw row or a personal value to a
   language model.
2. Milestone 47 SHALL NOT claim a cause from a correlation.
3. Milestone 47 SHALL add no always-on endpoint or cluster. Idle cost
   SHALL be under 1 USD a month for the knowledge base.
4. An ask SHALL answer in under 20 seconds at p95 on the proof families,
   or SHALL say it is still running and finish in the background.
5. Milestone 47 SHALL NOT act. An ask can link to a proposal, never
   start one.
