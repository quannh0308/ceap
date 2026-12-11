# Bugs found in milestone 27

| Bug | Page | Cause | Fix | Test |
|---|---|---|---|---|
| "Show more" shows the same cut text as before | Dataset Overview, "Why CEAP read it this way" | The proposer cut each schema reason at 200 characters before storing it, so the full text never reached the API | Store reasons up to 2,000 characters (`maxReasonLength` in `services/internal/llm/bedrock.go`) | `TestLabelSchemaKeepsALongReasonInFull` |

## Sweep

`web/e2e/demo.sweep.spec.ts` visits every page in demo mode at 320, 390,
840 and 1280 px in light and dark mode. It fails on a console error, a
failed request, a 404 outside the expected ones (model, readout, install),
text cut off without an ellipsis or title, a colour-contrast issue (axe, at
1280 px), and an internal link that lands on Home. Its first run found no
other bug: the only hits were the `visually-hidden` table captions (meant
to be off screen, now skipped) and the expected 404s.
