# Implementation Plan: Bank meaning and personal data

Effort is in focused days, as in `docs/04-implementation-plan.md`.
Total: 7.5-9 days. Groups 0 to 3 touch no milestone 37 file and can start
now. Groups 4 to 6 start after milestone 37 is on `develop`. One risk
could double the total: Lake Formation column grants may not work on
the S3 Tables catalog. Group 0 tested that first. They do not work in
CEAP's IAM access mode, so raw personal values move to a separate
table bucket that IAM lets only the ingest role read (ruling of
2026-12-15).

## Tasks

- [x] 0. Column grant test on dev (0.5 day; starts now)
  - [x] 0.1 One S3 Tables table, one excluded column, one Athena query per role: the excluded column was readable by every role, so the Lake Formation path is dropped
  - [x] 0.2 IAM denial test: worker, agent and reader denied on the personal bucket, ingest allowed; record the result in `docs/15-company-data.md`
  - _Requirements: 6.3_

- [x] 1. Packs and kinds (1.5-2 days; starts now)
  - [x] 1.1 Pack format, `packs.Load`, `packs.Validate`, `go:embed`; general, shop and bank packs; released bytes test
  - [x] 1.2 `Pack`, `PackRole` and `Reason` on `RoleTag`; the `entity` kind; `personal` skipped as person and item key in `rfm.go` and `family.go`
  - [x] 1.3 Words and prompts from the active packs in `roles.go` and `wording.go`; value words
  - [x] 1.4 `PACKS#<family>`, `packs.Suggest` with the 0.15 margin; test on Olist, PaySim and Online Retail
  - [x] 1.5 Shop regression on Olist: tags, family roles, actions and the home equal to a stored copy (facts and brain outcomes: rechecked live in 6.3)
  - [x] 1.6 Flag facts ranked above concentration facts in `PickQuestions`
  - _Requirements: 1.1-1.7, 2.1-2.3, 2.6, 4.2_

- [x] 2. Personal data, detect (1 day; starts now)
  - [x] 2.1 Detectors and normalisers v1 in Go and Python, on one shared case file
  - [x] 2.2 Ingest job findings in `personal_columns`; proposals with kind, reason and normaliser in the schema confirm
  - [x] 2.3 Synthetic bank fixture `jobs/src/ceap_jobs/data/bank.py` and its test
  - _Requirements: 5.1-5.4_

- [x] 3. Personal data, enforce (1.5-2 days; starts now)
  - [x] 3.1 Stage key, ingest role only; raw values to the personal bucket, `__h` shadow columns after normalising
  - [x] 3.2 Personal table bucket and the ingest-only Glue role; `personal-grants.ts` and its test
  - [x] 3.3 `llm.NewGuardedClient`; wire it in the proposer, MCP agent, MCP drafter and `rag-enrich` mains
  - [x] 3.4 Guard test: seeded raw values, a recording fake client per caller, zero hits
  - _Requirements: 6.1-6.6_

- [x] 4. Contract (0.5 day; after milestone 37)
  - [x] 4.1 `GET /packs`, `GET/PUT /families/{id}/packs`; `pack`, `packRole`, `reason`; `personal`; `answers`; MCP `list_packs`; `make generate`
  - _Requirements: 2.4_

- [x] 5. Outcomes, Summary and wiring (1.5-2 days; after milestone 37)
  - [x] 5.1 `brain/plan.go`: shop outcomes only with the shop pack; pack outcomes with `Via` and `Missing`; the brain job skips `via`
  - [x] 5.2 `packs.Outcomes` states for fraud, dormant account, cross-sell and loan default; reasons
  - [x] 5.3 Fraud check suggestion in `home/actions.go`, with the fact and the small-sample risk
  - [x] 5.4 Summary cards "What stands out" and "What your data can answer"; hidden Products and Customers; `Brain.tsx` lists plan outcomes only
  - [x] 5.5 Pack confirm makes tags and questions stale; pack card on the Summary
  - [x] 5.6 Guarded client in `services/cmd/api/main.go`; packs routes and IAM
  - _Requirements: 2.4, 2.5, 3.1-3.5, 4.1, 4.3, 4.4_

- [ ] 6. Proof and docs (1 day; after milestone 37)
  - [x] 6.1 PaySim fixture on dev: bank pack suggested and confirmed, fraud fact first, Fraud check suggestion, dormant refused, no review model
  - [x] 6.2 Bank fixture on dev: every personal column found; the denial test and the guard test pass
  - [x] 6.3 Olist regression on dev
  - [ ] 6.4 No-context review of the PaySim Summary
  - [x] 6.5 Docs 02, 04, 05, 06, 12, new 15, README; sources pinned; the law named as in Requirement 6.7; `make check` green
  - _Requirements: 6.7, 7.1-7.5_
