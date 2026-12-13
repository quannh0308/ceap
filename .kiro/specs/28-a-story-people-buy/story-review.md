# Story review

Date: 2026-12-13. Scope: the README story block and "Try it", the signed-out
page (`web/src/pages/Welcome.tsx` over `web/src/content/story.yaml`) and
`docs/11-for-banks.md`.

## How the review was run

The spec asks for a separate reviewer agent with no project context. The
worker that built this milestone could not start one: the host refused a
nested agent ("capability disabled"). So the builder ran the two tests
itself as a written checklist, reading only the files above in the order a
visitor meets them. This is weaker than a no-context reviewer: the builder
knows the product. A fresh-reader pass is still owed.

## Five-second test

| Surface | What a reader learns in five seconds |
|---|---|
| README, first 3 lines | It finds wrong or missing customer data, takes the cheapest fix and proves it with a control group, in your own AWS account. |
| Signed-out page, first screen | The same headline, "In your own AWS account.", and two buttons: Sign in, Try the demo. |

## First-run task test

| Question | Found? | Where | Effort |
|---|---|---|---|
| Try it without AWS | Yes | README "Try it"; welcome page line under the buttons | quick |
| Install in my account | Yes | README "Try it" links the install guide | quick |
| What the payments pack needs | Yes | Pack card "Needs" line | quick |
| What it will not do | Yes | Pack card last line; "Not for" list | quick |
| Proof and its source | Yes | "Measured on real runs", each line with a Source link | quick |
| Bank-like example | Partly | The demo tour; `docs/11-for-banks.md` | had to hunt before this review |

## Findings and fixes

| Finding | Fix |
|---|---|
| The README did not say the demo has a bank walkthrough. | "Try it" now names the five-step retail bank tour. |
| The bank doc quoted only the online smoke test; the demo replays a batch run that held nothing. A reader of both would see a mismatch. | `docs/11-for-banks.md` now states the recorded batch run: 59 payments found, none held (no score at or above 0.8), no outcomes yet. |
| "Try the demo" leaves the site for the README. | Kept: the deployed build ships no demo data (task 3). |
| The status block under "Try it" speaks in milestone numbers. | Not changed: it sits after the story block and is for engineers. |
| The headline is 25 words. | Not changed: it is the ratified headline promise. |
