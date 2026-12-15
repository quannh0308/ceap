# Implementation Plan: Your company's data map

Effort is in focused days, as in `docs/04-implementation-plan.md`.
Total: 11-15 days. Start the code after milestone 37 is on `develop`.
Tasks 0, 3 and 6 share files with it (see the design's overlap table).
Two risks could double the total. Batch mode needs a new `glue`
connector runtime in the app core. The shop pack must give exactly
today's tags on Olist.

## Tasks

- [ ] 0. Contract (0.5 day)
  - [ ] 0.1 `GET /datamap`, `GET /packs`, `GET/PUT /families/{id}/packs`, `GET /families/{id}/matches`, `POST /families/{id}/matches/{matchId}/decision`; MCP `data_map`, `list_packs`, `list_matches`
  - [ ] 0.2 Optional `kind`, `pack`, `reason` on column roles; optional `personal` on schema columns
  - [ ] 0.3 Connector reply status `handoff`, connector runtime `glue`, app permission `storage`; `make generate`

- [ ] 1. Log connector, Lambda run (1.5-2 days)
  - [ ] 1.1 Masks in `masks.json`, format detection (JSON lines, RFC 3164, RFC 5424, plain), archives
  - [ ] 1.2 Drain with stable template ids; template store `LOGTPL#`
  - [ ] 1.3 Event rows with a fixed column set and `extra`; upload through the presigned POST
  - [ ] 1.4 `storage` permission: install shows it in plain words; the app role reads only that prefix
  - [ ] 1.5 Grouping accuracy on the 16 Loghub 2k samples, at least 0.90 each
  - _Requirements: 1.1-1.6_

- [ ] 2. Log connector, batch run (1.5-2 days)
  - [ ] 2.1 `handoff` estimate; core marks the run and starts the `glue` connector
  - [ ] 2.2 `logmine` with `drain3`: sample, regex match, re-mine `other` over 5%
  - [ ] 2.3 Staging prefix grant per run; ingest from Parquet; 2-hour run timeout
  - [ ] 2.4 Go and Python parity test on the Loghub samples
  - _Requirements: 2.1-2.4_

- [ ] 3. Role packs and outcome templates (2-3 days)
  - [ ] 3.1 Pack format, `packs.Load`, `packs.Validate`, four packs, `go:embed`
  - [ ] 3.2 Role kinds in tags; readers in `business` and `home` read kinds and pack words; old tags read their role as the kind
  - [ ] 3.3 Shop pack regression: Olist tags, facts and actions equal to today
  - [ ] 3.4 Active packs per family, `packs.Suggest`, confirm makes mining stale
  - [ ] 3.5 `packs.RenderOutcome`; supported templates become milestone 37 candidates; missing roles and missing label time shown
  - _Requirements: 3.1-3.7, 4.1-4.4_

- [ ] 4. Entity matching (1.5-2 days)
  - [ ] 4.1 `match.Plan` over kinds across systems; key overlap on normalised and hashed values
  - [ ] 4.2 Match Glue job: blocking, field comparisons, Fellegi-Sunter by EM, bands
  - [ ] 4.3 Match records, decisions, crosswalk table, `match` join in `LoadGroup`
  - [ ] 4.4 Febrl 4: precision at least 0.95, recall at least 0.90 at 0.9
  - _Requirements: 5.1-5.6_

- [ ] 5. Personal data (1-1.5 days)
  - [ ] 5.1 Detectors per kind in the profile job; proposals with kind and reason in the schema confirm
  - [ ] 5.2 Stage key in Secrets Manager, `__h` shadow columns, `_safe` views; mining and matching read views only
  - [ ] 5.3 `llm.Guard` on every converser; property test with zero leaks
  - _Requirements: 6.1-6.5_

- [ ] 6. Data map (1.5-2 days)
  - [ ] 6.1 `datamap.Build` from stored items, pinned versions, cache and rebuild
  - [ ] 6.2 Routes and IAM; MCP read tools
  - [ ] 6.3 `DataMap.tsx`: verdict line, systems, entities, completeness, personal data, what it can answer, pack and match cards
  - _Requirements: 7.1-7.5_

- [ ] 7. Proof (1.5-2 days)
  - [ ] 7.1 `csv-url-connector` settings `entry`, `delimiter`, `dates`; Berka 8 tables READY in one family
  - [ ] 7.2 Bank pack suggested and confirmed; `birth_number` found; dormant account and loan default learned or refused with a reason
  - [ ] 7.3 Loghub samples and HDFS v1 through the log connector; batch time and cost
  - [ ] 7.4 IBM telco churn with the telco pack; churn refused for lack of a label time
  - [ ] 7.5 No-context review of the data map
  - [ ] 7.6 Docs 02, 04, 05, 06, 08, 12, new 15, README; sources pinned with license and sha256; `make check` green
  - _Requirements: 7.6, 8.1-8.4_
