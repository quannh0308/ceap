# Requirements Document

## Introduction

After this milestone, a person with no engineering background can open the
GUI, see in one screen what CEAP fixed and whether it worked, and set up a
new program without reading an id or a config key. The design follows
Material Design 3: color roles, a type scale, elevation, a navigation rail
on wide screens and a navigation bar on phones, full-screen steps for
setup, and dialogs for risky actions.

The findings that drive this milestone are in `ux-review.md` in this
folder. Out of scope: new action kinds, a second language, user roles
beyond the `approvers` group, and changes to how programs run.

## Glossary

- **Plain label:** the words the GUI shows for an engine term, from one
  table in `web/src/lib/words.ts` (for example `dry_run` -> "Practice
  run", `holdout` -> "Control group").
- **Funnel:** the counts of one run from rows to gaps to eligible gaps to
  acted and held back, each step a subset of the one before.
- **Attention item:** something that needs a person: a failed run, a run
  waiting for approval, a dataset waiting for confirmation, a disabled
  action connection or an app that failed to install.

## Requirements

### Requirement 1: One navigation and a home that answers "is it working?"

**User Story:** As a business user, I want to open CEAP and see what it
did for me and what needs me, so that I don't walk the setup stages every
day.

#### Acceptance Criteria

1. THE System SHALL show one primary navigation with four destinations:
   Home, Data, Programs and Apps. On screens 840 px and wider it is a
   navigation rail; below 840 px it is a bottom navigation bar.
2. THE System SHALL move Models and Agent access to a Settings page
   reached from the top app bar, not from the primary navigation.
3. THE System SHALL remove the 8-stage list from every page. The stages
   appear only inside the new program flow (Requirement 4) and as a setup
   checklist on a program that is not live yet.
4. WHEN a person has at least one program, THE Home page SHALL show, in
   this order: attention items; one card per program with its goal
   sentence, a status chip, records fixed in the last 7 days and the
   latest result sentence; and the next scheduled run.
5. WHEN a person has no program, THE Home page SHALL show one product
   sentence and three steps (add data, describe a goal, preview) with one
   primary button.
6. THE System SHALL show the build version and stage only on Settings.

### Requirement 2: Plain words, formatted values

**User Story:** As a business user, I want every label in my own words,
so that I trust what I read.

#### Acceptance Criteria

1. THE System SHALL show every engine term through a plain label from one
   table, and SHALL fall back to sentence case with spaces for an unknown
   term (`exclude:not_delivered` -> "Not delivered").
2. THE System SHALL call a program a "program" everywhere and its goal
   sentence its "goal"; it SHALL NOT use "YAML", "gap query", "AUC",
   "champion" or a config key as visible text.
3. THE System SHALL format counts with thousands separators, percentages
   with at most one decimal, money with its currency symbol, and times as
   relative text ("2 hours ago") with the local date and time on hover and
   focus.
4. THE System SHALL show a long id (run, subject, version hash) shortened
   to 8 characters with a copy button, never as a page title.
5. THE System SHALL show dataset and program names as they are, in a
   readable style, next to their plain description.

### Requirement 3: A program page with one story

**User Story:** As a business user, I want one page per program that tells
me what it does, how it is going and what to change, so that I don't jump
between five pages.

#### Acceptance Criteria

1. THE System SHALL add `/programs/:id` with tabs Overview, Runs, Setup
   and, when the program has a ranking model, Model. The old preview,
   actions and results routes SHALL redirect to the matching tab.
2. THE Overview tab SHALL lead with one result sentence (for example
   "Asked customers got an answer 56 points more often than the control
   group (51 to 61 points)."), a treated-versus-control bar chart with the
   confidence interval, and the funnel of the latest real run.
3. WHEN the readout has too few outcomes, THE Overview tab SHALL say why
   and what happens next ("Outcomes arrive after the run's wait time; the
   first result shows after N outcomes") instead of showing 0%.
4. THE Overview tab SHALL default its result window to the run days of
   the program's real runs, and SHALL offer a window picker.
5. THE Runs tab SHALL list runs as rows of type (Practice or Real), status
   chip, started time and the funnel totals, and open a run page.
6. THE Setup tab SHALL show the saved state of every connection, app,
   budget and control group setting before any field can be edited, with
   one Edit action per section and one Save per open section.
7. THE System SHALL move "Start a real run" to the Runs tab and ask for
   confirmation in a dialog that states what will happen and how many
   records it will touch.

### Requirement 4: Set up a program as one guided flow

**User Story:** As a new user, I want a guided flow from data to first
run, so that I can't get lost between stages.

#### Acceptance Criteria

1. THE System SHALL add a full-screen flow `/programs/new` with the steps
   Choose data, Describe the goal, Check the plan, Practice run, Connect
   actions and Start, with a progress indicator, Back and Next, and a way
   to leave and come back later.
2. THE Choose data step SHALL offer a picker of datasets with rows and
   status, and an upload option; no step SHALL ask for an id as free text.
3. THE Describe the goal step SHALL offer a multi-line field with three
   example goals as chips, and the installed apps' templates as cards.
4. THE Check the plan step SHALL show the drafted program in plain words
   (what counts as missing, which actions may run, budgets, control group)
   and offer the raw files only behind a "Show the files" disclosure.
5. THE Practice run step SHALL show the funnel and example records, and
   say "Nothing was changed".
6. WHEN a person is not an approver, THE flow SHALL say who can start the
   first real run instead of showing a disabled button.

### Requirement 5: Runs people can check

**User Story:** As a business user, I want to see what a run did to my
records, so that I can trust it.

#### Acceptance Criteria

1. THE run page SHALL be titled with the program goal and "Practice run"
   or "Real run" and its relative time, and SHALL show an approve action
   only when the run waits for approval.
2. THE run page SHALL show the funnel as a horizontal flow whose steps add
   up exactly; any remainder SHALL be a named step from the run data (for
   example "Over today's budget").
3. THE run page SHALL list example records with a readable key, what was
   missing, the action as a chip, and for Auto-fill the filled value and
   for Ask the question text when the run data holds them.
4. THE run page SHALL keep the stat cards with captions.

### Requirement 6: Data people can see

**User Story:** As a business user, I want to see my data and what CEAP
thinks each column means, so that I can confirm it.

#### Acceptance Criteria

1. THE Data page SHALL list datasets as a table (cards below 600 px) with
   name, rows, status chip, last updated and the programs that use it.
2. THE dataset page SHALL show tabs Overview (rows, last updated, sample
   values per column from the profile) and Columns (a table of column,
   meaning, role chip and example value).
3. WHEN the meaning is not confirmed, THE dataset page SHALL show the
   proposal with editable roles and a Confirm button; WHEN it is
   confirmed, it SHALL show a "Confirmed" banner with an Edit action.
4. THE dataset page SHALL show the full language model explanation behind
   a "Show more" control.
5. THE upload flow SHALL say which formats and sizes work and what happens
   after the upload.

### Requirement 7: Apps, models and agent access in plain words

**User Story:** As a business user, I want the App Store, models and
agent access to explain themselves, so that I can decide without help.

#### Acceptance Criteria

1. THE Apps page SHALL show each app as a card with an icon, a plain
   summary, a category chip (Templates, Ask people, Data connector,
   Actions), the install state, and the programs that use its templates.
2. THE Models section SHALL explain a model in one sentence and show its
   improvement over the simple rule in plain words, and SHALL hide Train
   now when the model has no labelled outcomes to train on, saying why.
3. THE Agent access section SHALL explain what an agent token allows,
   list the existing tokens from `GET /tokens` with expiry and uses left,
   offer the program as a picker and the permissions as plain choices.

### Requirement 8: Material 3 look, any screen, any person

**User Story:** As any user, I want the GUI to look current and work on
my phone and with a keyboard or screen reader.

#### Acceptance Criteria

1. THE System SHALL define Material 3 color roles (primary, secondary,
   tertiary, error, surface and surface containers, outline, on-colors)
   for a light and a dark scheme from one seed color, the M3 type scale
   and the M3 elevation and shape tokens, as CSS custom properties.
2. THE System SHALL follow the system light or dark setting.
3. THE System SHALL NOT scroll sideways at any width from 320 px; wide
   tables SHALL scroll inside their own container with a visible edge
   shadow, or turn into cards below 600 px.
4. THE System SHALL meet WCAG 2.2 AA contrast, show a visible focus ring,
   give every icon button an accessible name, and respect reduced motion.
5. THE System SHALL show loading as skeletons, empty states with one
   sentence and one action, and errors in plain words with a retry.
6. THE System SHALL confirm a save or a started run with a snackbar.

### Requirement 9: Backend facts the pages need

**User Story:** As the GUI, I want the facts the pages show, so that
every number is real.

#### Acceptance Criteria

1. THE System SHALL add `updatedAt` to `DatasetSummary`.
2. THE System SHALL add the missing funnel step to the run preview, so
   that eligible gaps equal the sum of the proposed actions, the control
   group and the named remainder.
3. THE System SHALL find and fix why `GET /programs/{id}/readout` returns
   no outcomes for catalog-fill-full in every window although its real
   run 01M9GBAWN9CTKF57DP3KYS14YA succeeded, or SHALL record the cause
   and show it on the Overview tab.
4. THE System SHALL add `GET /programs/{id}/actions` returning the saved
   connection state without secret values.

### Requirement 10: Quality

**User Story:** As the owner, I want the redesign to keep the test bar.

#### Acceptance Criteria

1. THE System SHALL keep web line coverage at or above 80% and add tests
   for the word table, formatters, navigation, every new page and the
   new program flow.
2. THE System SHALL update the demo mode, the Playwright walk, the
   screenshots and `docs/06-gui-guide.md`.
3. THE System SHALL pass an automated accessibility check (axe) on every
   page in demo mode with no serious or critical issue.
