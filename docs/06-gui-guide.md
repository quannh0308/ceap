# GUI guide

The CEAP GUI walks the 8 stages of `03-customer-journey.md`. You can try it
on your laptop with no AWS account: `make web-demo` serves it on
http://127.0.0.1:5173 with a mock API over the committed fixtures. Every
demo screen shows a "Demo data" badge in the top bar. The top bar links to
Data, Programs and Agent tokens, and the stepper on the left highlights the
current stage. `make web-screenshots` takes the pictures below from that
demo.

## Stage 1: Deploy

You do: open the GUI and sign in. You see: the stage name, version and
status from `GET /health`.

![Stage 1](images/gui/stage-1.png)

## Stage 2: Connect data

You do: upload a CSV or Parquet file, or pick a dataset. You see: each
dataset with its version, status and row count, and the upload status until
`READY` or `FAILED`.

![Stage 2](images/gui/stage-2.png)

## Stage 3: Confirm meaning

You do: check the proposed entity key, time column and PII columns, and
save the column table. You see: the column profile with PII values hidden,
then `Schema: CONFIRMED`.

![Stage 3](images/gui/stage-3.png)

## Stage 4: Set a goal

You do: pick a template or type a goal, edit the form or the YAML, and
save. You see: the form and YAML side by side, and each validation problem
next to its field.

![Stage 4](images/gui/stage-4.png)

## Stage 5: Preview

You do: click Preview. You see: tiles for gaps found, eligible gaps, the
holdout and the cost, then eligibility removals, the chosen
action per kind, the holdout, budget use, the estimated cost and a warning
for each disabled executor.

![Stage 5](images/gui/stage-5.png)

## Stage 6: Connect actions

You do: fill in the `ask`, `fix` and `route` forms, and change budgets or
the holdout. You see: `enabled` or the reason per executor, `secretSet`
instead of any secret, and the test call result.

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

## Deploy and use it for real

Follow the deploy steps in the [README](../README.md): `make deploy
STAGE=dev` deploys the `ceap-<stage>-web` stack with the other stacks, and
its `WebUrl` output is the GUI address.
