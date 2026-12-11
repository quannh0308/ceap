# UX review of the deployed GUI

Walked on 2026-12-11 on the dev stage, signed in, at 1280 x 800 and at
390 x 844. Reviewer persona: a product designer who knows spreadsheets and
dashboards but not cloud services, data lakes or models. On every page the
reviewer asked three questions: what is this page for, what do I do next,
and do I trust what I see.

## Verdict

The GUI is a faithful map of the engine, not of the user's job. It shows
every stage of the pipeline, but it never answers the first question a
person brings: "is CEAP fixing my data, and is it working?". The run page's
four stat cards with captions are the best part and the pattern to keep.

## Findings by theme

### 1. Two navigations, no home

- A top bar (Data, Programs, Models, App Store, Agent tokens) and an
  8-stage list are shown side by side on every page, including pages that
  belong to no stage (Models, App Store, Agent tokens).
- Clicking "Data" opens a page titled "Stage 2: Connect data". Clicking
  "Set a goal" opens the Programs list. The reader can't tell which
  navigation they are in.
- Home opens on "Stage 1: Deploy" with cards STAGE dev, VERSION 3b80cbb,
  STATUS ok, then lists the 8 stages a second time. Nothing on home changes
  from day to day, and nothing says what CEAP did.
- There is no product sentence anywhere.

### 2. Engineer words on every page

- YAML, gap query, dry_run, live, holdout share 0.1, rank section, lift,
  AUC, champion, `app:<id>/<name>`, `asks_per_person_per_day`,
  `EXCLUDE:DISCONTINUED`, `description_present_and_correct`, Amazon SES.
- Status words in capitals: READY, CONFIRMED, insufficient_data.
- Two names for one thing: "goal" and "program".
- Raw ids as titles and links: 26-character run ids, 32-character subject
  hashes, snake_case dataset and program names, a commit hash as
  "version".
- Numbers without separators (1067371) and ISO times with "Z".

### 3. Results don't answer "did it work?"

- The Results page of catalog-fill-full shows "insufficient_data",
  TREATED RATE 0.0% and HOLDOUT RATE 0.0%, although its real run filled
  1,016 descriptions. The default window is the last 28 days of run days,
  and the API returns no outcomes for any window for this program, while
  review-request returns lift 0.559 for 2026-12-11 to 2027-02-28. The page
  looks like a failure and explains nothing.
- The first block on Results is the run table; the main button is
  "Start a live run", a risky action, on a read page.

### 4. Numbers that don't add up

- Run page: eligible 1,341; asks 178 + auto-fills 1,016 + holdout about
  134 = 1,328. Thirteen gaps have no label.
- Preview: "ASK 542" and "Holdout: about 54". It is not clear whether the
  holdout is inside the 542.
- "asks_per_person_per_day: 542 proposed, cap 1, 1 days needed" reads
  like an overrun and has a grammar error.

### 5. Pages that disagree with their state

- The dataset page says "Fix anything wrong, then confirm", but the schema
  is already CONFIRMED and there is no Fix or Confirm button.
- The run page of a finished real run is titled "Stage 7: Approve" and has
  nothing to approve.
- Connect actions shows empty fields for a program whose asks already go
  to a webhook. Saved state is invisible, so Save feels dangerous.
- "No app is enabled for review-request." next to "Every installed app is
  enabled."
- Every app in the App Store is "Not installed", but three programs made
  from those templates exist.
- Models offers "Train now", which today finds no labels.

### 6. The user never sees the data or the change

- The dataset page shows no rows, no column types and no value examples.
  The language model's explanation is cut off mid-word.
- Sample gaps show subject, field and action, never the value filled or
  the question asked. "none" and "not eligible" look alike.
- No picture of the flow from rows to gaps to actions to results.

### 7. Forms ask for ids instead of offering choices

- "Dataset id" is a free text box on Upload and on Set a goal, although
  the list of datasets is known.
- The goal is a one-line text box for a sentence, with no examples.
- Agent tokens asks for a program id as free text, shows raw permission
  names (`start_run`, `approve_run`), has no explanation and no list of
  existing tokens.
- Upload says nothing about formats, size or what happens next.

### 8. Layout

- The Programs table is wider than its card at 1280 px: VERSION, DATASET,
  LAST RUN and the Preview, Actions and Results buttons are cut off with
  no scroll hint.
- At 390 px the top bar wraps to three lines and the stage list fills the
  first screen; the page scrolls sideways.
- Card titles mix lower case ("ask", "budgets and holdout") and title case.
- The sign-in did not survive a reload (fixed separately on 2026-12-11).

## Status after milestone 18

Checked on 2026-12-11 by a Playwright walk of every page in demo mode at
1280 and 390 px (`web/e2e/demo.walk.spec.ts`), axe on every page, and the
screenshots in `docs/images/gui/`. The signed-in walk of the deployed site
is still to be done by a person.

| Finding | Status | Where |
|---|---|---|
| 1. Top bar and 8-stage list shown side by side | Fixed | One navigation: rail at 840 px and up, bottom bar below (`ui/AppShell`) |
| 1. "Data" opens "Stage 2: Connect data" | Fixed | Page titles match the navigation: Data, Programs, Apps, Settings |
| 1. Home shows stage, version, status and the 8 stages again | Fixed | Home has "Needs you" and program cards; stage and version moved to Settings > About |
| 1. No product sentence | Fixed | Home and the sign-in card |
| 2. Engineer words (YAML, dry_run, live, holdout, lift, AUC, champion, budget keys) | Fixed | Word table in `lib/words`: practice run, real run, control group; YAML folded under "The program files"; app summaries say "control group" (task 14.5) |
| 2. Status words in capitals | Fixed | Chips: Ready, Needs your check, Finished, Live |
| 2. "goal" and "program" for one thing | Fixed | Program everywhere; the goal is the program's title sentence |
| 2. Raw ids as titles and links | Fixed | Readable names and goal titles; run id kept as a secondary copyable line; acronym list in `lib/words` gives "CSV URL connector", "GitHub route" (task 14.5) |
| 2. Numbers without separators, ISO times with Z | Fixed | `lib/format`: 3,000; relative times ("2 days ago") |
| 3. Results look like a failure and explain nothing | Fixed | Program Overview tab: result sentence, acted-on vs control group bars, range, or the reason when data is short; readout cause fixed in task 1.1 (backend) |
| 3. Run table and "Start a live run" first on a read page | Fixed | Run buttons moved to the Runs tab, with one line on practice vs real |
| 4. Run funnel leaves 13 gaps unlabelled | Fixed | "Where the records went" adds up to "Could act on" (290 + 28 + 33 = 351), task 1.3 |
| 4. Unclear whether the holdout is inside the asks | Fixed | Control group is its own segment of the funnel bar |
| 4. "542 proposed, cap 1, 1 days needed" | Fixed | Second bar: Done and "Over today's budget" |
| 5. Dataset page says "Fix and confirm" when already confirmed | Fixed | Chip shows the state; Confirm shows only while it needs a check |
| 5. Finished run titled "Stage 7: Approve" | Fixed | Title "Real run, 2 days ago" with a Finished chip; Approve only while awaiting approval |
| 5. Connect actions hides the saved state | Fixed | Setup tab reads `GET /programs/{id}/actions` and shows "Not connected yet" or the saved target; Edit opens the form |
| 5. "No app is enabled" next to "Every installed app is enabled" | Fixed | Setup tab: "No app is on for this program." and a choice of installed apps |
| 5. Apps "Not installed" although programs use their templates | Fixed | Card says "Not installed. Data fix came from it earlier and still works." |
| 5. Models offers "Train now" with no labels | Fixed | Train now shows only when the program has outcomes |
| 6. Dataset page shows no rows, types or examples | Fixed | Overview tab sample values (personal data hidden); Columns tab |
| 6. Sample gaps never show the value filled or the question asked | Fixed | Run page "Example records" has "What CEAP would do": the Auto-fill value or the Ask question from the preview sample, "--" when absent (task 14.4) |
| 6. "none" and "not eligible" look alike | Fixed | "Left out by a rule" chip |
| 6. No picture of the flow | Fixed | Funnel bars on the run page and the program Overview |
| 7. Dataset id typed as free text | Fixed | New program step 1 offers dataset cards |
| 7. Goal is a one-line box with no examples | Fixed | New program "Describe the goal" step with example sentences |
| 7. Agent tokens: free text, raw permission names, no list | Fixed | Settings > Agent access: program choice, "Start a real run", "Approve a run", token list |
| 7. Upload says nothing about formats or next steps | Fixed | Upload page: CSV or Parquet up to 1 GB, "What happens next" |
| 8. Programs table wider than its card | Fixed | Program cards; Playwright check: no page wider than 320, 390, 840 or 1280 px |
| 8. Top bar wraps at 390 px, page scrolls sideways | Fixed | Bottom navigation bar; same Playwright check |
| 8. Card titles mix lower case and title case | Fixed | Sentence case: "Auto-fill", "Ask", "Budgets and control group" |
| 8. Sign-in does not survive a reload | Fixed | Fixed separately on 2026-12-11 |
| Design review: second funnel bar has no label, two segments share a colour | Fixed | "All N records CEAP could act on" and "Of the N CEAP acted on" headings; one M3 colour role per segment (task 14.1) |
| Design review: "0 records acted on" on programs that never ran | Fixed | "Not run yet" and "Start a practice run" to the Runs tab, on Home and Programs (task 14.2) |
| Design review: Home has no way to start a program | Fixed | Filled "New program" button in the Your programs header (task 14.3) |
| Design review: rail background stops at 844 px on long pages | Fixed | Shell paints the rail strip; Playwright check on the run page (task 14.6) |
