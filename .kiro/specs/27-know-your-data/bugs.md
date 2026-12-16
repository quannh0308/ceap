# Bugs found in milestone 27

| Bug | Page | Cause | Fix | Test |
|---|---|---|---|---|
| "Show more" shows the same cut text as before | Dataset Overview, "Why CEAP read it this way" | The proposer cut each schema reason at 200 characters before storing it, so the full text never reached the API | Store reasons up to 2,000 characters (`maxReasonLength` in `services/internal/platform/llm/bedrock.go`) | `TestLabelSchemaKeepsALongReasonInFull` |
| The run page test expected "2 days ago" and failed one day later | Run page (test only) | The demo run's date is fixed, but the test compared it with today's clock | Accept "yesterday" or any "N days ago" | `RunPage.test.tsx` 'a finished real run is titled with its goal' |
| A personal-data column would show its chart | Dataset Overview, column charts | `MaskProfile` cleared values and top values but not the new charts | Mask the charts too | `ColumnChart` shows "Personal data: values are not shown"; `MaskProfile` clears `Charts` |
| The proposer's summary sentence never showed on dev | Dataset Overview, "What this data is" | The DynamoDB schema item had no `summary` field, so the sentence was dropped on write | Store `summary`, `about`, `goodFor` and `rowNoun` with the schema | `TestPutSchemaThenGetVersionRoundTrips` |
| Sentences on dev read "243,007 product line on an invoices" | Dataset Overview, findings and story | `plural` added an "s" at the end of the whole row noun | Pluralize the head noun before "on", "of", "in", "for" or "per" | `TestPluralTurnsTheHeadNoun` |
| Home and Programs on dev log CORS errors for every program | Home "Needs you", program Setup | `GET /programs/{id}/actions` is in the REST contract and the GUI calls it, but the HTTP API had only the `PUT` route, so API Gateway answered 404 without CORS headers | Add the `GET` route | `every operation in the REST contract has an API Gateway route` (`infra/test/control-stack.test.ts`) |
| Home on dev shows 503 errors for datasets, insights, runs and readouts | Home, Data, run pages | Home opens one request per dataset and program at once (32 on dev); the dev account allows 10 Lambda runs at a time, so the API Lambda was throttled (66 throttles in 10 minutes) | The GUI keeps at most 4 API requests open and queues the rest | `keeps at most MAX_IN_FLIGHT requests open...` (`web/src/api/client.test.ts`) |
| The data-fix smoke scenarios fail on dev: the taxi load job stops with AccessDenied | Programs, data-fix runs | The Glue role may list the landing bucket only under `uploads/`, and Spark lists `taxi/taxi_trips.csv` before it reads it | Allow `s3:ListBucket` for the taxi landing key too | `the Glue role may list the taxi landing file...` (`infra/test/fix.test.ts`) |
| Program Setup on dev scrolls sideways by 5 px on a phone | Program Setup, Ask card | The saved webhook URL is one long word, so its list item could not wrap at 320 px | List items in `.plain-list` wrap anywhere | `make e2e-dev` (failed at 320 px before, passes after); the demo sweep now also fails on sideways scroll |
| Good for read "(catalog-fill).; Send ..." with a double full stop | Dataset Overview, About this data | Good for points became full sentences, but the card still joined them with "; " and added a "." | Show Good for as a list, like What it needs | `DatasetStory.test.tsx` "the dataset overview opens with the story..." |

## Sweep

`web/e2e/demo.sweep.spec.ts` visits every page in demo mode at 320, 390,
840 and 1280 px in light and dark mode. It fails on a console error, a
failed request, a 404 outside the expected ones (model, readout, install),
text cut off without an ellipsis or title, a colour-contrast issue (axe, at
1280 px), and an internal link that lands on Home. Its first run found no
other bug: the only hits were the `visually-hidden` table captions (meant
to be off screen, now skipped) and the expected 404s.

## Open after the milestone 10-13 smoke reruns (2026-12-13)

| Smoke | Result on dev | Cause | State |
|---|---|---|---|
| Data fix (`SCENARIO=fix`, `SCENARIO=route`) | Fail: `create program: 400 invalid_program: 1 problem` after all 14 taxi days loaded | The smoke never installed the `data-fix` template app, so the program fails the "app is not installed" check (most likely; the client hides the problem text) | The smoke now uploads `fixtures/taxi_trips.csv` to `taxi/taxi_trips.csv` (the load succeeded) and installs `data-fix` before it creates the program; both scenarios still need a rerun (about 20 min each) |
| GUI token test (`make e2e-dev`) | Fail: timeout selecting the program | The Program list hides smoke programs (`preferRealIds`), so `smoke-token-*` cannot be picked; dev has no real program whose ask approvers include the smoke user | Needs a real-named program on dev with the smoke user as an ask approver, then `CEAP_E2E_TOKEN_PROGRAM=<id> make e2e-dev STAGE=dev` |
| Fraud (`TestFraudCheckHoldsAKnownFraudAndReleasesItOnConfirm`) | Fail: `no fraud-risk champion within 25 minutes` | The `ceap-dev-train` run for `fraud-risk` failed at once: `TABLE_OR_VIEW_NOT_FOUND s3tablescatalog.ceap.ds_paysim`. Training reads `--dataset paysim` and `--program fraud-check` (the template ids), but the smoke ingests `smoke_paysim_<stamp>` into program `smoke-fraud-<stamp>`, and dev has no `paysim` dataset | Train from the program the smoke created (or ingest the fixture as `paysim` on dev), then rerun (about 30 min) |
