# Bugs found in milestone 27

| Bug | Page | Cause | Fix | Test |
|---|---|---|---|---|
| "Show more" shows the same cut text as before | Dataset Overview, "Why CEAP read it this way" | The proposer cut each schema reason at 200 characters before storing it, so the full text never reached the API | Store reasons up to 2,000 characters (`maxReasonLength` in `services/internal/llm/bedrock.go`) | `TestLabelSchemaKeepsALongReasonInFull` |
| The run page test expected "2 days ago" and failed one day later | Run page (test only) | The demo run's date is fixed, but the test compared it with today's clock | Accept "yesterday" or any "N days ago" | `RunPage.test.tsx` 'a finished real run is titled with its goal' |
| A personal-data column would show its chart | Dataset Overview, column charts | `MaskProfile` cleared values and top values but not the new charts | Mask the charts too | `ColumnChart` shows "Personal data: values are not shown"; `MaskProfile` clears `Charts` |
| The proposer's summary sentence never showed on dev | Dataset Overview, "What this data is" | The DynamoDB schema item had no `summary` field, so the sentence was dropped on write | Store `summary`, `about`, `goodFor` and `rowNoun` with the schema | `TestPutSchemaThenGetVersionRoundTrips` |
| Sentences on dev read "243,007 product line on an invoices" | Dataset Overview, findings and story | `plural` added an "s" at the end of the whole row noun | Pluralize the head noun before "on", "of", "in", "for" or "per" | `TestPluralTurnsTheHeadNoun` |

## Sweep

`web/e2e/demo.sweep.spec.ts` visits every page in demo mode at 320, 390,
840 and 1280 px in light and dark mode. It fails on a console error, a
failed request, a 404 outside the expected ones (model, readout, install),
text cut off without an ellipsis or title, a colour-contrast issue (axe, at
1280 px), and an internal link that lands on Home. Its first run found no
other bug: the only hits were the `visually-hidden` table captions (meant
to be off screen, now skipped) and the expected 404s.
