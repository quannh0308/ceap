# Implementation Plan: Shared entities and the data map

Effort is in focused days, as in `docs/04-implementation-plan.md`.
Total: 8-10 days, plus 0.5-1 day for the optional Berka run. Start
after milestones 37 and 39a are on `develop`. One risk could double the
total: EM can be unstable on small blocks, and the fixed priors may not
reach the precision target on the bank fixture.

## Tasks

- [ ] 0. Contract (0.5 day)
  - [ ] 0.1 `GET /datamap`, `GET /families/{id}/matches`, `POST /families/{id}/matches/{matchId}/decision`; MCP `data_map`, `list_matches`; `make generate`

- [ ] 1. Bank fixture with three systems (0.5 day)
  - [ ] 1.1 `bank.py --systems 3`: own keys per system, typos, true pairs written beside the data
  - _Requirements: 6.1_

- [ ] 2. Key overlap (0.5-1 day)
  - [ ] 2.1 `match.Plan` over kinds across systems; key-typed check; dense range rejection
  - [ ] 2.2 Overlap on normalised or hashed values with one normaliser version
  - _Requirements: 1.1-1.3_

- [ ] 3. Record matching (1.5-2 days)
  - [ ] 3.1 Match job grant and key grant; outputs hold keys and hashes only
  - [ ] 3.2 Two blocking passes; pair completeness
  - [ ] 3.3 Comparisons, EM weights, fixed priors fallback, bands
  - [ ] 3.4 Febrl 4 and bank fixture: precision at least 0.95, recall at least 0.90 at 0.9
  - _Requirements: 2.1-2.5_

- [ ] 4. Confirm and join (1 day)
  - [ ] 4.1 Match records, decisions, crosswalk table, `match` join in `LoadGroup` with the threshold filter
  - _Requirements: 3.1-3.3_

- [ ] 5. Account outcomes (1.5-2 days)
  - [ ] 5.1 `Entity` in the brain plan; `brief.CheckLabel` key from the entity table
  - [ ] 5.2 `brain/entities.py`: cutoff dates, features before t, label window, label time
  - [ ] 5.3 Pack templates as `brief.Candidate`; goals and proposals; label checks and reasons
  - _Requirements: 4.1-4.4_

- [ ] 6. Data map (1.5-2 days)
  - [ ] 6.1 `datamap.BuildFamily` from stored items, pinned versions, per-family cache
  - [ ] 6.2 Routes and IAM; MCP read tools
  - [ ] 6.3 `DataMap.tsx`: verdict line, systems, entities, completeness, personal data, what it can answer, match cards
  - _Requirements: 5.1-5.6_

- [ ] 7. Proof and docs (1 day)
  - [ ] 7.1 Bank fixture on dev: matches, completeness, account outcomes
  - [ ] 7.2 No-context review of the data map
  - [ ] 7.3 Docs 02, 05, 06, 12, 15, README; sources pinned; `make check` green
  - _Requirements: 5.7, 6.1-6.3, 6.5_

- [ ] 8. Berka, optional (0.5-1 day, not in the total)
  - [ ] 8.1 `csv-url-connector` settings `entry`, `delimiter`, `dates` with the 19xx century rule
  - [ ] 8.2 Dev load only, counts only; "no license stated" in `docs/12-real-data.md`
  - _Requirements: 6.4_
