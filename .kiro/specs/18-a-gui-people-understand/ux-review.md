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
