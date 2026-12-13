# Design Document: A story people buy

## Overview

Words first, then screens. One source file holds the story (`story.yaml`)
so the README section, the signed-out page and the App Store packs cannot
drift apart. A test fails when the README and `story.yaml` disagree.

## Components and Interfaces

### `web/src/content/story.yaml`

```yaml
headline: CEAP finds what is wrong or missing in your customer data, takes the cheapest action that fixes it, and proves the result against a control group.
where: In your own AWS account.
steps:
  - {title: Understand your data, text: A plain story of every table, a chart per column, and what is missing or unusual., image: dataset.png}
  - {title: Act on what is wrong, text: The cheapest action for each problem, within budgets, with an approver for every real run., image: run.png}
  - {title: Prove it worked, text: A control group CEAP leaves alone on purpose shows what the actions changed., image: program-overview.png}
proof:
  - {text: "1,016 of 1,036 product descriptions filled right; control group 0 of 147", source: docs/07-install-on-aws.md#first-results}
  - {text: "Asked customers answered 56 points more often than the control group", source: ...}
  - {text: "1 million rows checked in under 3 minutes for about $0.04", source: ...}
packs: [...]
safe: [...]
```

Proof lines come from the dev API readouts, kept with their date in
`docs/proof/<date>.md`; a test rejects a proof line whose source file does
not exist.

### README

New order: headline and where, three-step table of GUI screenshots, proof lines, who it is for and not for, use
case packs, safe by design, try it (demo, install), then the existing
"How it works" and engineering sections. `web/src/content/story.test.ts`
(run by `make test-web`) compares the README block between `<!-- story:start -->` and
`<!-- story:end -->` markers with `story.yaml`.

### Signed-out page (`web/src/pages/Welcome.tsx`)

Material 3 hero (display-small headline, body-large where line, two
buttons: filled "Try the demo", outlined "Sign in"), three step cards with
screenshots, proof chips with source links, pack cards, safe-by-design
list. "Try the demo" opens the README's "Try it" section: the demo
(`make web-demo`) runs on the visitor's laptop, because `make build-web`
refuses a deployed bundle that holds the demo handlers.

### Use case packs

The `packs` list in `story.yaml` maps packs to app ids, so the API is
unchanged. The App Store groups by pack with the pack's question as the heading, and
keeps a "All apps" tab. The "coming soon" pack has no apps and no install
button.

### Bank walkthrough

Demo handlers gain a `paysim` dataset with its story, findings and a
fraud-check program whose runs come from a real dev run on the fixture
(recorded once with `make demo-record PROGRAM=fraud-check`). A guided tour
(five steps, M3 coach marks, skippable, keyboard reachable) walks About
this data, Data health, the program, the run and the result.

### Docs

`docs/11-for-banks.md` (two pages, WritingHub shape: problem, what CEAP
does, what it needs, what stays in your account, limits, next step).

## Correctness Properties

1. Every proof line has a source that exists in the repo. (Requirement 1.1,
   4.3)
2. The README story block equals the rendered `story.yaml`. (Requirement 1.1)
3. Every "safe by design" fact links to a doc or code path that exists.
   (Requirement 5.2)

## Testing Strategy

- Unit tests for the story loader, the README check script and pack
  grouping; vitest and axe on the welcome page; Playwright at four widths,
  light and dark, including the bank tour.
- Five-second and first-run task tests by a no-context reviewer agent,
  recorded in `story-review.md` with the fixes.
