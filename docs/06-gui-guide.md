# GUI guide

The CEAP GUI walks the 8 stages of `03-customer-journey.md`. You can try it
on your laptop with no AWS account: `make web-demo` serves it on
http://127.0.0.1:5173 with a mock API over the committed fixtures. Every
demo screen shows a "Demo data" badge in the top bar. The top bar links to
Data, Programs, Models, App Store and Agent tokens, and the stepper on the left
highlights the current stage. Lists hide datasets and programs whose id
starts with `smoke_` or `smoke-`; tick "Show test data" to see them. `make web-screenshots` takes the pictures below from that
demo.

## Stage 1: Deploy

You do: open the GUI and sign in. You see: the stage name, version and
status from `GET /health`, a checklist of the 8 stages with done or not
done, read from your datasets, programs and runs, and a "Next" card with a
button to the first unfinished stage.

![Stage 1](images/gui/stage-1.png)

## Stage 2: Connect data

You do: upload a CSV or Parquet file, or pick a dataset. You see: each
dataset with its version, status and row count, and the upload status until
`READY` or `FAILED`.

![Stage 2](images/gui/stage-2.png)

## Stage 3: Confirm meaning

You do: check the proposed entity key, time column and PII columns, and
save the column table. Stage 3 in the stepper opens the newest dataset. You
see: the proposed roles and column notes, with who proposed them (the
language model, from the column profile and 20 masked sample rows, or
simple rules), the column profile with PII values hidden, then
`Schema: CONFIRMED`.

![Stage 3](images/gui/stage-3.png)

## Stage 4: Set a goal

You do: pick a template or type a goal, edit the form or the YAML, and
save. The template list holds only templates of installed apps, with a link
to the App Store. You see: a short note on what a goal (a program) is, the goal in one
plain sentence, the form and YAML side by side, and each validation problem
next to its field. The Programs list shows the same sentence for each
program.

![Stage 4](images/gui/stage-4.png)

## Stage 5: Preview

You do: click Preview. A preview is a dry run that changes nothing. You
see: tiles for gaps found, eligible gaps, the holdout and the cost, each
with a one-line caption, then eligibility removals, the chosen action per
kind, budget use, the estimated cost, a "Sample gaps" table (subject,
field, chosen action) and a warning for each disabled executor.

![Stage 5](images/gui/stage-5.png)

## Stage 6: Connect actions

You do: fill in the form of each action kind the program uses, and change
budgets or the holdout. Only those kinds show; `auto_fill` gets a card that
says it needs no connection. Each form has one line of guidance with an
example value. Email asks need an SES-verified sender; a webhook works
without it. You see: `enabled` or the reason per executor, `secretSet`
instead of any secret, and the test call result. The "Apps for this
program" card lists the apps enabled for this program, with a Disable
button each, and enables another installed app. A program may use an
`app:<id>/<name>` channel or method only when that app is enabled here.

![Stage 6](images/gui/stage-6.png)

## Stage 7: Approve

You do: start a live run and approve or reject it. You see: the preview
totals and the run status as a coloured label. A person who is not an approver sees the
reason and disabled buttons.

![Stage 7](images/gui/stage-7.png)

## Stage 8: Results

You do: open the results page. You see: a table of the program's runs, and
the readout with tiles for the treated rate, the holdout rate and the lift
with its 95% interval, with the model, hold and fix sections when present.

![Stage 8](images/gui/stage-8.png)

## Models

You do: open Models in the top bar and press Train now. You see: each
model named in a program's `rank.model`, its champion and latest version
with lift and AUC, "Not trained yet." for a model with no versions, and the
execution id when training starts.

![Models](images/gui/models.png)

## App Store

You do: open App Store in the top bar, open an app, press Install and then
Confirm install, fill in its settings, and enable it for a program on that
program's Connect actions page. Uninstall asks first. You see: one card per
app with its install state, how it runs (no code, its own function, or an
outside service) and what it provides. The app page lists its settings and,
in plain words, what it may access; the install step shows that access
again before anything changes. Secret settings are password fields: CEAP
stores them in the secret store and shows only "set" or "not set" after
that. Uninstall disables the app in every program, removes its data
connector schedules and deletes its secret settings. Only people in the user
pool group `approvers` can install, configure, enable or uninstall apps;
anyone else sees the reason. `make admin` adds a new admin to that group.

![App Store](images/gui/app-store.png)

![Install an app](images/gui/app-install.png)

![Apps for a program](images/gui/program-apps.png)

## Deploy and use it for real

Follow [Install on AWS](07-install-on-aws.md): `make deploy
STAGE=dev` deploys the `ceap-<stage>-web` stack with the other stacks, and
its `WebUrl` output is the GUI address.
