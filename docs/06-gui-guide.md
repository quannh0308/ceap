# GUI guide

The CEAP GUI shows what CEAP did for your data and what needs you. You can
try it on your laptop with no AWS account: `make web-demo` serves it on
http://127.0.0.1:5173 with a mock API over the committed fixtures. Every
demo screen shows a "Demo data" badge in the top bar. `make web-screenshots`
takes the pictures below from that demo.

The demo offers a five-step **retail bank tour** in a card at the bottom
right: About this data, Data health, the fraud-check program, its runs and
the result. Its data is one real fraud-check run on the PaySim fixture,
recorded on dev with `make demo-record`. Next, Back and End tour work from
the keyboard. Settings > About shows how far the tour got, counted in this
browser only and never sent anywhere.

![The retail bank tour, last step](images/gui/bank-tour.png)

## Find your way

The navigation has six places: **Home**, **Data**, **Models**,
**Programs**, **Reports** and **Apps**. On a wide screen they are a rail on
the left; on a phone the bottom bar shows Home, Data, Models, Programs and
**More** (Reports, Apps, Settings). A place shows a red badge only when
something needs a person: Programs counts runs waiting for approval and
open agent proposals. The gear in the top bar opens **Settings**. **Go to**
in the top bar (press `/` or Ctrl+K, or the search button on a phone) finds
a dataset, model or program by name. Every page
below the top level has a back link to its list, so you always know where
you are. The words follow one table: a program is the thing you set up, a
practice run changes nothing, a real run acts on your records, and the
control group is the share of records CEAP leaves alone to measure the
effect (the other docs call it the holdout). A chance is a predicted
probability for one record, and the simple rule is the rule baseline a
model must beat. [How CEAP learns](13-how-ceap-learns.md) defines these
terms. Lists hide test datasets and programs whose id starts with `smoke_`
or `smoke-`; tick "Show test data" to see them.

**The unit picker** (milestone 41e) sits next to CEAP in the top bar and
shows the unit you work in, for example "Example Group › Retail ›
Customer care". Press it to open a list of the units you reach, with a
filter box; on a phone it opens as a sheet from the bottom of the screen.
"All of Retail" picks Retail and every unit below it. The pick filters
Home, Data, Models, Reports and Programs, and stays in the address as
`?unit=u_care`, so a link opens the same view. The menu links keep it.
Each object page names its owning unit, for example
"Owned by Example Group › Retail › Customer care": under the title of a
program, model, memo or report, and at the foot of a data home, which
also names its steward or says "No steward named yet". An object that no
unit below the root owns says "No owner set." instead of the root unit's
name.

## Welcome (signed out)

Before you sign in, the deployed site shows what CEAP does: a data
platform that understands your company's data, finds its issues and
proposes business actions, each proved against a control group. A short animation plays once over
two loops on the Olist tables; loop 2 uses replayed versions with a
planted shift. Loop 1, new data: explore, insights,
then a fork: fix the data, or run a pipeline that keeps going (a weekly
review campaign, status columns, a health check on each new version, a
Monday relearn). A return arrow shows that this pipeline feeds loop 2. Loop 2, a
model in use: watch each new version, find the gap, then adapt or
rebuild. Each step shows one measured number from
[Real data](12-real-data.md). Each step is a button that jumps to it, a
Pause button stops the animation, and with reduced motion it shows the
last step at once. Below it,
three measured results are drawn as bars, dots and a timeline with their
sources, the use case packs are tabs, and the safe-by-design facts link
to their code. "Sign in" opens
the sign-in page; on the dev stage a user and password form below it takes
the short admin login, its "Sign in with password" button is the main one,
and the hosted page's button reads "Sign in with email" (since fix round AY) (see [Install on AWS](07-install-on-aws.md)); "Try the demo" opens the README's instructions for the
laptop demo, because the deployed site carries no demo data. The words
come from `web/src/content/story.yaml`, the same file as the README's
first section. This picture is from the dev stage.

![Welcome](images/gui/welcome.png)

## Apps by question

The Apps page opens on "By question": one section per use case pack, with
its question, the data it needs and what CEAP will not do. "Know your best
and most at-risk customers" is marked coming soon and has no apps. "All
apps" lists every app as before.

## Home

You do: open the GUI and sign in. You see: one sentence on what CEAP does,
a "Needs you" list of the things only a person can do (columns to confirm,
runs to approve, actions to connect), one card per program with its status,
the records it acted on in the last 7 days and its latest result in plain
words, and when results update next. A program that has not run yet says
"Not run yet" and offers "Start a practice run". "New program" sits next to
"Your programs". With no program yet, Home offers "Set up your first
program".

![Home](images/gui/home.png)

![Home on a phone](images/gui/home-phone.png)

**View as Leader** starts with a card for the picked unit (milestone 41e):
its datasets, rows, models in attention and memos waiting, then one row
per child unit with the same numbers and the spend this month. Each
number adds up the unit and every unit below it, and opens its source:
a formula such as "Orders and delivery 245,042 + Customer care 198,665 =
443,707". A unit name picks that unit. A team with no unit below it
shows one row, its own.


## Data

You do: open Data and pick a dataset, or press "Add data". Add data has
three tabs: Upload (a file of any size; over 1 GB it goes up in parts), From S3 (a bucket and prefix) and
From a URL (one https file). For S3 and URL, you register the source, press
"Check access" and, for a company bucket, paste the policy CEAP shows. Then
"List and estimate" shows the files, the bytes and the cost, and "Start the
copy" moves the data inside AWS and loads it. You see:
the datasets grouped by family. A family is a main table and the tables
linked to it, for example "Olist orders full (5 tables)". Datasets with no
link sit under "Other data". Each row shows its rows, its stored size once
CEAP has measured it, its status and when it changed, largest first within
its group. **What CEAP found** gives every table its own line: its top story
line, or what one row is and the table it links to ("One row is one
district; it links to Fin client by district id"). A table CEAP's copy rule
found to be a copy of another says so first ("A copy of NYC yellow"); since
fix round AY the rule also marks an exact copy of an older table, with the same
rows and the same values in every column, whether or not it has a time column. A
line quotes a stored story only when it was told under the current story
rules, so a count an older rule got wrong is never shown. Story counts
say what they cover: places are counted exactly from the rows, and a
measure that only some places report names them ("across the 13,891
stations that report the daily max temperature"); a story from a table
with one place names it ("at station USW00094728"), and the brief names
the table its findings come from. Since fix round AZ every table whose own
cube is built tells its own story, not only the table the family's story
reads: NOAA 2023's every-station year gets its own line beside Central
Park's century, and a bank's loans get theirs beside its transactions. Test
programs a build made are never named. When a finding grows by more than half since the
previous version, Home lists it under "Needs you".

![Data](images/gui/data.png)

### A data home

A dataset opens as the home of its family. A menu on the left leads to
**Pipeline**, **Proposals**, **Brief**, **Summary**, **Products**, **Customers**, **Quality**, **Actions** and
**What CEAP learned**, then
a **Details** group with **Tables and links**, **Columns and checks** and
**Columns CEAP adds**. Products, Customers, Quality and Actions show a
count; What CEAP learned shows how many models are in use. The Pipeline
badge names only steps a person must move ("Needs you: Confirm meaning");
a step CEAP starts itself and has not run yet is CEAP's own work and shows
no badge. Under 900 px wide, the menu becomes a picker at the top of the
page. Each page has its own address, so you can share a link to it.

- **Ask CEAP in your own words** sits in the Summary's "What your data
  can answer" card, or as one line when the card has no answers. Type a
  question and press Ask. The answer card reads in this order: "CEAP
  read this as: ...", the answer, a strength chip, the data version and
  date, the cost, "N small groups hidden", "Asked before on <date>"
  when the answer is reused, any limits, the SQL in a fold, and **Run
  again**. A question about the data itself, such as "which city is
  this?", gets a plain answer with the line it quotes under it and a
  link to the CEAP page that shows that line, such as the brief. A question that could mean two things shows up to 3
  readings to pick from. A slow question says it is running and fills
  in by itself. A caller with read rights only gets earlier answers.
- **CEAP's brief** opens the Summary: what CEAP analysed, 3 things it
  learnt, what runs on its own and 3 suggested actions. **Customer view**
  is the owner's view; **Engineer view** adds what CEAP built and what it
  costs a day. The opening counts first the table that holds most of the
  rows, and says when the findings come from another table ("Findings are
  from its 466,034 observations only"). When an outcome is partly added to
  the data, such as fraud rows marked added in an origin column, the
  opening says so and each learnt line drawn from it says so in its fold. A
  lookup table reads as a lookup, with no kind of business and no dates.
  Data of a few days reads by its days ("over 3 days, 9 to 11 Nov 2008"),
  and an hour-of-day pattern needs 14 days of data, a weekday one 8 weeks.
  A learnt line gives at most 5 quantities; a longer one keeps what fits
  and leaves the rest to its fold. Each item has a **More**
  fold that shows "CEAP read this as: ...". A practice from the
  industry shows its state (for example "In force · Not yours", with
  the full words in its tooltip) and source. When CEAP does not recognise the kind of data,
  the brief says so and offers **Pick a kind**. The menu item **Brief**
  becomes **Your notes**.
- **Summary** leads with **What CEAP understood**, drawn by the default
  `drawings` app in the README card style: lanes for your data, what
  CEAP read, what it can predict and what it proposes. Cards only link;
  the state, numbers and buttons stay in the Summary's own cards. A card
  marked AI is a meaning a person has not confirmed; a dashed card is
  proposed. With the app turned off in Apps, the same content shows as
  plain lists. Three cards a line from 790 px of panel width, two from
  508 px, else one.
- **Pipeline** leads with **Flows CEAP runs**: one row per flow, such
  as "When new data lands", "Check models on each new version", "Every
  Monday: relearn" and each campaign. A row gives the triggers, the
  last run with its time and result, the typical time, the next run and
  the cost per run and per month, then the steps left to right with a
  state: Done, Running, Failed with the reason and next action, Waiting
  for you with a link, Not started or Skipped in a dry run. The page
  reads the flows again every 15 seconds while one runs. At most 3
  proposed flows follow, dashed, each with the decision it waits for.
  An admin sees a **Customer view / Engineer view** switch: the engineer
  view shows AWS icons, resource and state names and an **Open in AWS
  console** link. The menu count names each step that waits for you
  once.
- **A recipe flow** (learn, pick targets, try a change, answer each
  event) opens with its verdict and next step, for example "Practice
  run of 24 Dec 2026: worse than the baseline. Don't send yet", then
  the model it runs on with a link. A **diagram** follows, drawn from
  the newest run record. In the Customer view it shows the business
  stages in order with what each did: "Score: 17,472 scored", "Choose:
  15,190 kept, 140 picked", "Send and measure: 280 on the list,
  Practice: nothing sent, Worse than baseline: 10.7%". It names no AWS
  service, and a stage opens the card that explains it. In the Engineer
  view the diagram is an AWS architecture diagram with the official AWS
  Architecture Icons. The AWS Step Functions state machine is a group
  box with its real name and the steps in order. On the left is what
  ran each step: one AWS Lambda function that runs several steps is
  drawn once, with an arrow to each step, and an AWS Glue job by its
  job name. The train step is drawn on the backend that trained the
  newest run's model when that model's record names it, for example an
  Amazon SageMaker AI training job, and on the job that ran the step
  only when no record says (since fix round AZ). A run that kept no
  model, such as one where no candidate passed, is drawn on the
  backend its train step's record says its candidates ran on, with
  their training job when there was one; candidates on two backends
  name none. On the Recipes list, a classify recipe on people reads
  "Predict who" and any other, such as one on the rows of a table,
  "Predict which". CEAP's own check of
  the engineer view flags a train step drawn on another engine than
  the one its newest run trained on. On the right is every AWS resource the steps' own calls
  read or wrote, such as Amazon S3 buckets, Amazon Athena tables and
  Amazon DynamoDB tables. A step or resource that no run record names
  is dashed and marked "proposed". A step opens its row in the table
  under the diagram. "The diagram in words" gives the same content as
  text. On a phone the stage diagram stacks, and the architecture
  diagram scrolls sideways inside its own box. Under the diagram stay
  the count funnel, the stage cards with honest ticks (Send reads done
  only when a list left CEAP, Accept only when a model went live), the
  past runs and, in the Engineer view, the table of what ran each step
  with its rows, time, cost, outputs, run record and console link.

  ![A recipe flow in the Customer view](images/gui/pipeline-customer.png)

  ![The same flow in the Engineer view](images/gui/pipeline-engineer.png)

  ![The Engineer view on a phone](images/gui/pipeline-engineer-phone.png)

  Below, **How CEAP read your data** folds the loop 1 cards
  (problem framing, ingest and parse, EDA, clean and resolve, insights,
  label and features, baseline vs model, decision policy). The old
  Model health loop is now the steps of the two model flows. Each
  card says what CEAP did, with up to 3 live counts, and what to do next.
  Its left edge and its label show the run state: green Done, amber Needs
  attention, red Failed or Blocked, grey Not run. Click a number to open
  its **Source**: the SQL with the snapshots it read and **Run again**, the
  job and its run, or the formula with links to its inputs. **What CEAP
  can do** lists how much of each step CEAP has built. The lineage strip
  follows the first champion from its source tables to its features, the
  model and the actions that use it. On a phone the cards stack in one
  column.
- **Make a memo** on a proposal or on a row of Models writes a one-page
  decision memo (Reports > Memos): problem, evidence, proposal, expected
  outcome, risks and the ask. Every number is a button that opens its
  source. Under the title it names the data period and what "open" means.
  The expected outcome is a range, a 95% predictive interval; when the
  rate behind it has a known limit it leads with "likely too high", gives
  the count "if the rate holds" and a cautious case beside it.
  **Share** logs a share, **Approve** or **Reject** records the decision
  (the memo then shows who decided, when and on which version),
  **Refresh** makes a new version and lists the numbers that changed, and
  **Export PDF** prints one page. Each step lands in the audit trail.
- **Pin to report** sits in every Source panel and under each pinned
  chart. A report (Reports) is a list of blocks you can reorder, edit or
  remove; a number you type is marked "typed, not pinned", also in
  print. Export PDF prints each block with a footer: the pin, the data
  versions and the run time. Delete takes a report off the list.
- **Models** is the model portfolio: one row per model of every kind. Each
  row says what the model predicts and for whom, its kind, a chip for how it
  does against the simple baseline it must beat (Beats its baseline, Not
  clearly better, Loses to its baseline, No baseline, Not trained yet) and
  the measure sentence that backs it, for example "It ranks 58 of 100 pairs
  the right way round; the simple rule ranks 51", then what decides, what is
  at stake, its health and what uses it. A summary line counts the models by
  verdict. Sort by most at stake (the default, grouped by owning unit with
  the at stake per week of each unit), by verdict with losses first, by
  health with attention first, by name or by data. Models of hidden or test
  recipes fold away under "Test and hidden models", each with why. A model
  that a recipe's flows trained but no one accepted yet is listed as "Not
  live". A live recipe that has trained no model yet is listed as "Not
  trained yet" with why, for example its newest learn run's own error, so the
  summary line counts it (since fix round AY). Every row says which model its
  numbers come from ("These numbers are from model 1, the model CEAP learned
  on its own for this data"); when a recipe trains the same model, the row
  adds what that recipe trained since and its numbers, which are the numbers
  the recipe page shows, and a recipe whose newest learn run failed says why.
  The model name opens **Models > model page**; the health chip opens
  the model health page.
- **Model page** (`/models/<ref>`, since fix round AX) answers for any model
  kind, from recorded training, gate and run outputs only: what it predicts
  and for whom; how good it is against its baseline in plain words, with
  bars for the model and the baseline; the chart for its kind (gains, ROC
  and precision from one recorded curve for a yes or no model, the backtest
  of what happened against the forecast, its range and the baseline for a
  forecast, group sizes and what sets each group apart for a group model;
  since milestone 51, a confusion table of actual class against the class
  it named for a model with more than two classes, up to six scored images
  with a heat map of the parts that drove each score (a switch hides the
  heat map), and up to six scored video clips with the frames that drove
  each score and their share of it; a model that records a second chart
  shows it in the same card, and a chart with no recorded points says
  "Not recorded" instead of drawing an empty chart);
  what drives it; examples as counts per score group, never who; its
  versions as a timeline with why each was promoted or refused, and a
  compare view of any two; its health with the last training and scoring
  runs, their time and cost; where it came from (data versions, split, job,
  code); and where it is used. A block with no record is not drawn and is
  named under "Not recorded for this model" with why. The model kind field
  drives which chart shows, so a new kind fills the same page. CEAP checks
  every model page and row itself (see the Quality page).
- **Model health** (Models > model, or Model health on a model card in What
  CEAP learned) leads with a verdict, then the five loop 2 steps as cards,
  then Data drift per feature (a bar per feature, sorted, with a thin line
  at 0.1, a thick line at 0.2 and a tick for what noise alone gives),
  Prediction drift (reference against today per bin), Training-serving skew
  (known at training), Labels (newest label, how many wait, concept drift)
  and Champion vs challenger with 95% intervals. A replayed or planted data
  version says so in a banner. A model with no check yet says "Not
  monitored yet: the first check runs on the next data version". A model
  whose newest version failed its label checks says so first, with the fix.
  Cards 3 and 4 open the two pages below; the Gate card opens the bar and
  the champion vs challenger table, which shows each challenger's top-10%
  gain next to its AUC. The challenger is named, for example "the previous
  champion".
- **Where the error comes from** (Models > model > Gap analysis) leads with
  the slice that holds the most error beyond its base rate, then the
  confirmed slices (at most 5) with examples, excess log loss and its
  interval, AUC, calibration gap, error share and row share, then the top 5
  features by drift impact. Each number opens its source. When no slice is
  confirmed it says "No slice holds more error than its base rate explains".
- **Remedies** (Models > model > Remedy ladder) leads with the next step,
  then the mode switch (Off, Propose, Auto), the six rungs with whether each
  applies on this path, its trigger, its gate result, who runs it and its
  cost against its cap, then Roll back and what ran. A rung whose gate
  passed and waits for you has a Run or Accept button.
- The **Models** page shows the same next step under each health badge.
  What CEAP learned, Models and Pipeline use one in-use state per model:
  in use, champion used by a test only, the rule in use, or not in use.
- **Audit trail** (Reports > Open the audit trail, or `/audit`) lists who
  decided what, with the numbers shown at that time, and what happened
  after. Rows copied from older histories say "from before the audit trail".
  Since milestone 41e each row names its unit: the unit that owned the
  object when the decision was made. The trail shows the subtree of the
  picked unit; a person who does not reach the whole organization sees
  only the units they reach. Reports lists memos by unit, with how many
  wait for a decision in each.
- **Proposals** shows one card per goal. A badge says where the goal came
  from: **From your brief**, **Found in the data** or **Brief and data**.
  Each card says what CEAP saw (with numbers), what it would do (links to
  the actions, with the cadence your limits set), who ranks the records
  (a learned model or the simple rule), the outcome and whether CEAP can
  learn it, the risks, at most 3 questions only you can answer, your
  limits (**Applied**, **Cannot apply yet** or **Does not apply here**) and
  what CEAP assumes. Risks and What CEAP assumes start folded; What CEAP
  saw starts folded on a phone. A campaign that cannot contact anyone yet
  says "Runs as a test: no one is contacted until a contact column exists". One line above the buttons says what **Accept** starts
  (for example "Accept starts: Review campaign, weekly, 135 people, as a
  test: no one is contacted until a contact column exists"), and Accept
  asks you to confirm. When nothing serves the goal, Accept is off and the
  line says why. **Edit** appears only for a campaign and greys out a
  cadence that breaks your limit. **Reject** closes the proposal. A
  statement the data contradicts shows once, in a banner at the top, and
  each proposal that relies on it has a tag. The decision history names
  the actions it started. Without a brief the page
  says that CEAP works from the data alone. The menu count shows the open
  proposals.
- **Brief** is a text box of up to 4,000 characters for what the data
  means, what you want and what CEAP must not do. **Save and check**
  stores a new version. CEAP then lists each statement it took, quoted,
  with **Confirmed**, **Contradicted** or **Cannot check** (a limit shows
  **Applied** or **Cannot apply yet**, the same words as Proposals), what
  the data says and its numbers. **How CEAP checked** shows the pinned SQL. A
  contradicted statement does not change how CEAP reads the data.
- **Summary** answers three questions on one screen. The title and one
  sentence say what the data is: the family total of rows, which is the
  sum of its tables, the date range of their time columns and the largest
  table ("1,079,680 rows in 8 tables, Jan 1993 to Dec 1998. Most are
  transactions (1,056,320 in fin_trans)"). Up to 4 numbers follow, such as
  rows, products, people and the share of values filled. **What the data
  says** opens the page: one line names the shape ("Trip data: one row
  per taxi ride, with start time (tpep_pickup_datetime), place
  (pu_location_id) and fare (fare_amount)"), then up to 6 numbered
  statements, most important first. Each has one number, what it is out
  of, a small chart over months, hours or places, and **SQL and cube
  rows**, the query over the cube that gives the number. A rate such as
  fare per mile is a ratio of sums and says so; rides read "matched
  rides, not demand" and speeds "taxi trip speed, not road speed". No
  statement names a cause. One line under the list says how many rows the
  clean rules leave out, per year. When the cube step did not run or
  failed, the card says "Story not built: <reason>" with **Build
  again**, which builds the cube of the same version once. Log data that
  repeats one window says so ("The data repeats: 9 copies of one
  10.6-day window") and shows no trend. One line says how
  long the first load took, for how many rows, at what cost, and the
  estimate for load and profile; a second line gives the latest version.
  The fold **How long each step took** lists the import, load, profile,
  checks, anomaly scan and mining with their time, rows, cost and
  estimate, then the waiting and start-up time. A step that is running,
  failed, skipped, waited for a free Glue slot or ran twice says so.
  Versions loaded before CEAP kept these times say "times are not
  recorded". One line names the
  top proposal with its state, its first action and its expected result,
  and links to all proposals. **What stands out** shows the top 3 facts
  CEAP mined, with fraud and other flag facts first. An outlier, such as
  a trip distance of 134,619,063 miles, never stands out: it is a data
  error and shows on Quality. **What your data can
  answer** shows each outcome template of the active packs as **Can
  learn**, **Needs more data** or **Cannot test fairly**, with the reason
  and the next step (for PaySim: "57 of 5,000 transactions are fraud
  (1.1%)" and a link to install the Fraud check app). When the data looks
  like a bank's, **How CEAP reads this data** suggests the bank pack with
  its reason ("11 of 11 columns match the bank pack") and a button to
  confirm it. Products and Customers leave the menu, and **See products**
  leaves the Summary, when no table has a product or a person column. Then three cards:
  **What it contains** lists one row per table: its name, its row noun and
  its rows ("fin_trans, transactions, 1,056,320"), and up to 2 facts CEAP
  found. A family holds up to 20 linked tables; tables left out above 20
  are named. Every table of a family opens the same family. **Data
  quality** shows the share of values filled and up to 5 issues, each
  with its table and denominator ("782,812 of 1,056,320 transactions in
  fin_trans (74.1%)") and who can fix it: the data owner, customers or
  CEAP. A share under 0.1% reads "under 0.1%". **Suggested actions** shows the top 3
  actions, each with a start button and, once CEAP has learned it, the
  outcomes it expects, for example "About 42 reviews expected".
- **Products** lists every product: units sold, orders, buyers, revenue,
  reviews, score, buyers with no review and photos. Chips filter by No
  review, Low score, Few photos or Incomplete, with a count on each. You
  can sort, search by product or category, and page through the list.
  Tick products and press **Start campaign for selected** to ask their
  buyers. Once CEAP has learned which orders get a 1 or 2 star review, a
  **Bad review risk** column shows a rate per product. A champion model
  sets a chance. The rule sets the bad-review rate of similar reviewed
  orders (rule band), not a calibrated chance. Hover the column to see
  which one. High starts at 25% and Medium at 12%; both are chosen
  defaults. Without a score the column is hidden. When no table lists products on order lines, the page says so
  and shows no list.
- **Customers** shows counts and shares only, never a personal value:
  people, repeat buyers, people active in the last 90 and 180 days, the
  most orders by one person, the top region and how many people can be
  contacted. **Value segments** splits people into the RFM segments
  Champions, Loyal, New, At risk and Dormant, each with a start button.
- **Quality** lists the data issues with who can fix them, then the checks.
  The share of values filled counts every column the source collects, and
  any column empty on more than 5% of its rows is an issue. Empty means null
  or a blank string on every page. Repeats count as an issue only on a
  column that names one row, such as a transaction id; a person, account or
  time column repeats by design. A column whose raw name split into
  fragments reads by its meaning ("drop-off location id"), and a distinct
  count that is an estimate reads "about". The date range leaves out only
  stray dates set apart from the data by a month or more; thin real edge
  days stay in it. **CEAP's own problems**, such as a recipe that cannot
  work, a family CEAP understood but proposed no recipe for, an idea CEAP
  got wrong or a page that was slow 3 times in a week (Home also lists a
  stored read, such as the Models list read, that took longer than its own
  budget of 1.5 s three times in a week),
  sit apart at the end, listed in Engineer view, and never count as data
  issues.
  **Clean rules** lists each rule CEAP stores as data, such as "negative
  fare amount with no reversal code" or "ride over 24 hours", with its
  kind (impossible value, reversal, or left out of the story), its rows
  and share, the months most rows fall in and up to five example rows
  from the version's sample, with personal columns left out. A negative
  fare with a no-charge or dispute code reads as a reversal, not an
  error. **Extreme values** lists the outliers the miner found.
  **Fields that start later** names each column the source did not record
  for a time ("Not recorded by vendor id 2 before Aug 2014: 303,961,915
  empty rows", "Missing from the source files for Aug 2014 to Nov 2014",
  "A charge that starts Jan 2015", "Not set while tenure is 0"). CEAP
  asks nobody to fill the rows these explain, so no data request counts
  them. **Columns and checks** shows the same list under the columns.
- **Actions** lists every action CEAP suggests, ranked by expected outcomes
  when CEAP has learned the outcome, else by the records it reaches. Each card shows who acts (customers, the data owner
  or CEAP), how many records it reaches and its state: Suggested,
  Running, Done or Blocked. **Why** opens a panel with the fact behind
  it, the evidence query and the start button. When CEAP has learned the
  outcome, the panel also shows the expected outcomes (treated records ×
  chance; not the effect of the action, which needs uplift), the chance per
  record (per person for campaigns), what set it (the model, or the
  rule when the rule won) and what moves that chance. Otherwise it says **Ranked by reach
  until CEAP has learned this**.
  Under the actions, **Questions CEAP asked** (46b) opens with **Your
  role**: three roles for the data's shape, such as Operator, Regulator and
  Fleet owner for trips, and the goal they serve. Pick one and CEAP asks
  again for it. Each question card shows its rank, the method (Aggregate,
  Natural experiment or Holdout test), the readiness (Ready, Needs a test,
  Needs enrichment or Cannot answer), the strength of the answer
  (Observed, Estimated from a change or Proven by test), its cost in USD
  and the answer. A natural experiment also shows its noise band and what
  could also explain it; a test shows its unit, size, duration and who can
  run it. **Why rank N** lists the value, confidence and actionability
  with their reasons, and **SQL** the cube queries behind every number.
  **What this data cannot answer** follows, for example "No rider id:
  CEAP cannot follow a rider across trips". A family whose story is not
  built shows the questions of milestone 33 instead.
  A family with an outside model that passed its judge also gets a
  **Model** question (46c): which rows the model ranks highest, its AUC
  against the best one-column rule and what goes with a high score.
  **Outside data CEAP proposes** (46c) lists a source only when a ranked
  question needs it and the source raises that question's readiness. Each
  card shows the source, its license and terms page, the join key, the
  dates it covers, the months it overlaps the data, its size, refresh and
  load cost, and the questions it unlocks, such as "Question 6: Do rides
  and trip speed change on rain and snow days? (Needs enrichment to
  Ready)". **Load** starts it: a table source loads at once, an import
  source shows its copy estimate and **Start the copy**. A loaded source
  reads **Loaded and joined**, and its questions are answered.
  **Business actions** (46d) come first on the Actions page, above **Data
  requests and status columns**. Each card shows its rank, kind and
  strength (or **Effect unknown**), what to do, the goal, where, the
  expected effect, who can do it and the next rung, with **What CEAP saw**
  folded. A guidance card adds the message and schedule, "A test needs new
  data", the power check (**Power check passed** or **refused**, with the
  weeks it would need), the matched pairs, a **Replay, not a test** block
  and **Start the test**. When the goal conflicts with guidance the card
  warns and asks for the goal metric. A started test shows its window and
  "This test cannot report: no new data" until a new version arrives.
  **Who CEAP can ask** says whether the data has a person key and a
  contact column, and what is possible without them. On the Brain page each
  model says what its scores feed, or "No action uses these scores" with
  the reason, its alert count with the budget, and "weak: use for ranking
  only" under AUC 0.65.
  **Does this data need each source?** says, for each known source,
  whether this data needs it and why.
- **What CEAP learned** shows one card per model. Each card shows what
  the model predicts and its top-10% gain over the simple rule: how many
  more outcomes its top 10% holds than the rule's top 10%. It shows what
  moves the model (up or down arrows) and which actions it ranks. Its
  state is **In use**, **Not used**, **Learning**, **Waiting for
  outcomes**, **Failed checks**, **Learned by an app** or **Cannot test
  fairly**. With the bank pack active, the page lists the bank outcome
  templates only, so no review model shows on payments data. A line at
  the bottom links to the program models in Settings. Not used means the model did not meet
  the promotion bar, and the card names the reason. Failed checks means
  the labels failed a label check, so CEAP trained no model and keeps the
  simple rule. Under the state a trust line says whether the labels
  passed all label checks. It also says how far off the chances are after
  calibration (the calibration error), or it names each failed check.
  When the model loses, the card says why in plain words. It also says
  that CEAP uses the rule here, measured on how many records. **How we
  measured** holds the exact numbers and, for a rule, its band rates:
  the outcome rate of each band, measured on the training examples. It
  also shows the 95% intervals of the AUC, the AUC gap over the rule and
  the top-10% gain over the rule, and the **Reliability table on the test
  set, after calibration**: 10 rows of chance, observed rate and examples.
  The **Recipe** fold lists how the model was made: training path, data
  read with versions and snapshot ids, features, label, known selection
  bias, split, base rate, class weighting, hyperparameters, seed, rule
  baseline, promotion bar, calibration and code versions. A model trained
  before milestone 38 shows "Recipe not recorded". **How CEAP
  learns** shows the five steps, Notice, Predict, Decide, Act and Learn,
  with the last time and state of each. **Learn again** retrains the
  models on the latest outcomes and shows progress until it is done.
  When the backend cannot answer yet, the page says it is not ready yet.

How to start an action:

1. **A campaign** asks customers for reviews, questions or photos. Open
   Actions, press Why, pick **How often** (daily or weekly) and press
   **Start daily campaign**. CEAP sets up a scheduled program that holds
   back at least 10% of people to prove it works and asks no one twice
   in 30 days. Your delivery app sends the asks; CEAP picks who. When no
   table has an email or phone column, the campaign shows **Blocked: no
   contact column**. A replay run can still test it.
2. **A data request** asks the data owner to fill a column. Press **Send
   data request**. CEAP sends one request per table with the affected
   columns and the count of records, through the owner channel described
   below.
3. **Status columns** let CEAP write a row for every record. Press **Turn
   on** on the action, or use the switch on **Columns CEAP adds**. That
   page shows the table name, each column with its meaning, the count of
   records per next action and 20 sample rows. CEAP writes the table again
   after each new version and each program run.

Starting an action a second time opens the running one. It does not
create a second program.

### Details

On a confirmed dataset, **Tables and links** also shows **Questions CEAP
asked about this data**. These are up to 8 facts CEAP mined from the
dataset and the tables linked to it. Each shows a question with its
finding, a bar chart when it has one, the SQL behind it and a button for
the next step. "Start a program" opens the new program wizard with the
template or goal filled in. "Propose a check" shows the rule and opens
Columns and checks. "Ask the owner" scrolls to the data request card. The
card names every table and version it read and when CEAP mined
them. CEAP mines once per new version; while it mines again, the card
says so and updates by itself. When the language model worded a question,
the plain wording leads and "Mined as" shows the sentence CEAP built
from the query. A question can also carry a proposed next query ("count
the rows where ..., by ..."); **Run this query** runs it on the pinned
version and shows the counts under the question. "Ask these people for
reviews, in this order" opens the new program wizard at the review step,
with the spec and gap SQL already filled in.

Under the questions, **Tables linked to this data** lists each table in
the group: joined by a program, confirmed by a person, or found by CEAP
with the share of key values that match and how alike the names are.
**Use this link** joins a found table for good and mines again.
**Columns and checks** shows **Roles CEAP tagged** under the meanings form: the
role of each column, how sure CEAP is and whether rules, a Titan
embedding or the language model tagged it. Fix a wrong role in the
meanings form. Since milestone 51, once the profile has read each
column's kind of input, Columns and checks names the columns CEAP reads
as free text, images or video, with why, counts the rest as table values,
and the meanings form gains a **Kind of input** column. A profile that
records no kind says "Kind of input: not recorded" and why. The recipe
page's **How it learns** card names the learners, trainer, split,
result against the baseline and winner of the last train run, or says
the choice is not recorded yet and why. Since fix round AY, a recipe's
state line says "Live, but its newest learn run failed: ..." with the
run's own reason when its newest learn run failed, on any engine, and a
block a failed run never recorded shows that reason on the first block it
did not reach, so no failed run reads as "Ready, Not run yet". Since
milestone 51, a run that was aborted or passed its time limit is
**Stopped**: the first block it did not reach says "This run was stopped
before it finished. The blocks after the last one shown did not run."
(or the time-limit sentence), and its time line reads "Last run 20
minutes ago, stopped 2 minutes ago", from the run's start and end. A state
line that quotes a model names it and its day ("its latest model (model 5,
learned on 25 December 2026) did not pass its check"), and the judge's
line says each condition in plain words with its number in brackets. The
recipe list labels a live model's number "Live model error" only for a
measure where lower is better.

![Questions CEAP asked about this data](images/gui/dataset-questions.png)

**Tables and links** opens with **About this data**:
what one row is, the time span and size, what the data is good for, and
what it needs, the top three gaps with their exact counts (for example
"4,382 product lines have no description"). The counts come from the
checks, never from the language model. **Data health** follows: the three
findings with the most rows, each with its count, share, the check that
found it (built-in, proposed or learned) and the change since the last
version, and a folded bar chart of all findings by rows affected. When a
step did not run (a budget refusal, a timeout, a failure), Data health
lists each step with its reason in place of the findings and says that
nothing here calls the version healthy. On a version over 20 million rows
and 1 GiB, the Columns card says that top values and charts come from the
sample, with its size and error (milestone 43c). The
page fits in two screens at 1280 px: a line at the end links to every
issue on **Quality**, where each finding has its cheapest fix and "Fix it
with a program", and to **Columns and checks**, which holds what the data
is, a chart per column, completeness and sample values (milestone 42). On a
transactions dataset (a person key, a time column and an amount) a
**Customers by value** card follows: a bar chart of customers per tier (top,
at risk, dormant, new, steady or growing), the ready-made programs that act
on a tier with their counts, and the line "CEAP picks the customers; your
campaign tool contacts them". The needs then name those tiers, for example
"251 top customers by amount: reward them with Reward top customers". In
the new program flow, the three customer-value templates show only on such
a dataset, first, with how many customers each would reach. A finding
that fits Explain only has "Mark as expected": it stores an accepted check
that covers the finding, a snackbar confirms it, and the finding shows as
Expected from then on. For an
empty column the reason says how well other rows fill it, measured on a
hidden sample, for example "CEAP can fill about 86% of these from
other rows of the same stock code". At 80% or more the fit is Auto-fill;
below that it is Ask, or Explain only when no one can be asked. When a
default app is turned off, a note at the top says which cards are gone
(the charts and built-in checks for Data insights, the learned scan for
Anomaly watch) and links to the app on the Apps page. Then come
the roles, one chart per column and a sample value for each column, with
personal data hidden. **Columns and checks** shows what each column means
(the record id, the time column, personal data), who proposed it (the
language model, from the column profile and 20 masked sample rows, or
name and type rules, which the page calls "simple rules") and why. While the meaning is not confirmed, the page shows
"Needs your check" and a Confirm button; after that it shows the confirmed
roles and no button. The checks follow in three cards.
**Proposed, to review** holds the checks the language model wrote from
the findings. Each shows its plain words, the rule behind "Show the rule",
and how many rows it matched when CEAP ran it once on the data. CEAP drops
a rule before you see it when it matched no row or every row, or only
restated a column's smallest and largest value. Accept, Edit or Reject each one;
Edit opens the rule and the plain words, and CEAP checks the rule again
before it saves. An accepted check runs with the built-in checks, so
"Invoices starting with C are cancellations" turns the negative quantity
and odd invoice findings into Expected. **Accepted** lists what you
accepted or marked as expected, and **Built-in** the checks that run on
every version. People outside the approvers group see the buttons greyed
out and "Only approvers can review checks."

Once the meaning is confirmed, Tables and links also shows **What your data is
missing**: data the dataset does not have yet, most rows reached first.
Each card says what is missing and why it matters in plain words, where it
comes from (Measured, Required by a template, or Proposed by the language
model), the suggested column and type, the rows it reaches, the templates
it unlocks and its effect ("Measured: 243,007 rows that no program can act
on until Customer ID is filled", or "Not measured"). "Ask the owner for
this data" sends the request through the dataset's owner channel and shows
"Asked, waiting for the owner" and how it went: "Sent by webhook",
"Hand-off file: handoff/needs/..." or "Recorded, send it yourself" when no
channel is set. When the owner answers through the token in the request,
the chip turns to "The owner accepted" or "The owner declined". "Copy request" shows the request text and copies it, ready for the owner's
tracker or email. A proposed need has Accept and Reject instead. When a new
version brings the column, the card shows "Delivered" with the rows now
actionable, the templates now available and a "Set it up" link. Home lists
"N data requests have waited for the data owner for more than 30 days"
under Needs you when a request is still open after 30 days. The story's
"what it needs" ends with the top need, for example "Data to ask for first:
Customer ID is empty on 243,007 rows (22.8%)."

![Dataset](images/gui/dataset.png)

![Dataset on a phone](images/gui/dataset-phone.png)

![Dataset checks](images/gui/dataset-checks.png)

The upload page takes a CSV or Parquet file with one header row. A file
over 1 GB goes up in parts, 4 at a time, with "Part n of m uploaded" and a
"Cancel upload" button that drops the parts. The page says what happens next: CEAP loads the file, reads each column
and suggests what it means, and you confirm those meanings.

![Upload](images/gui/upload.png)

## Programs

You do: open Programs and pick one, or press "New program". You see: one
card per program, titled with its goal in one sentence. A program that has
not run yet offers "Start a practice run", which opens its Runs tab.

![Programs](images/gui/programs.png)

A program page has four tabs. **Overview** answers "did it work?": the
results for a time window you choose, the share of acted-on records that
reached the goal next to the control group, the 95% interval of the
difference, and a summary of the latest real run. When there is not enough
data yet, it says why. A program that hands lists to your campaign tool also
says how many records it handed off and how many the tool reported sent,
skipped or failed; a record with no report after the receipt window shows as
unknown, never as sent.

![Program overview](images/gui/program-overview.png)

A program that combines datasets says so under its title ("uses Orders
combined with Customers and Reviews") and lists them on the Overview: the
main dataset and each joined one with its join name, each linking to its
dataset page. The dataset page shows the other side, "Used by programs",
with each program and whether it reads the dataset as its main dataset or
as a join. A combined program's run also adds a relation finding to the
main dataset's data health, for example "20 orders have no matching row in
m31_customers (matched on customer id)".

**Runs** lists every run with its status and records, and holds the two
buttons: "Practice run" shows what CEAP would do and changes nothing;
"Start a real run" acts on your records after a person approves it. For a
program that hands off a list, a column names the file each real run wrote
in the artifacts bucket and how many records it holds.

![Program runs](images/gui/program-runs.png)

**Setup** shows the saved state of the program: the data and what counts as
missing, each action it may take and whether it is connected, the apps
turned on for this program, the schedule, the budgets and the control
group. The Schedule card says in plain words when the program runs (only
when started, every day, or every week on a day) and when the next run is,
in UTC; the first real run of each version still waits for a person. A
program that hands its list to your campaign tool has a Hand off card: it
names the file each run writes, the fields in each row and the two ways to
send receipts back, and "Download a test batch" saves three made-up rows in
the same format. Its Runs tab adds the file and the receipts per run (for
example "38 sent, 5 skipped, 1 failed, 7 pending"), and the run page repeats
them. Each card
has an Edit button; saving makes a new program version, and runs already
done keep theirs. The program files (YAML and SQL) are folded away at the
end.

![Program setup](images/gui/program-setup.png)

**Candidates** lists every fill method, prompt and model the program could
use, each with its score on the same frozen set of hidden values, and the
champion in use today. A program with a model also shows **Drift**: the newest weekly
check of each model input, its PSI against the training window, and
"Drifted" when it is above 0.2. That limit is a common rule of thumb in
credit scoring, not a value CEAP measured. Before the first check it says when one runs.

## A run

You do: open a run from the Runs tab or from "Open the run". You see: four
numbers with a caption each (missing values found, could act on, acted on,
cost); a program scored online (`rank.serving: online`) adds a fifth,
"Online scoring", the estimated cost a month to score each new record as
it arrives, for as many new records a month as the dataset holds now. Then two bars, each with a caption, show where the records went. The first, "All N
records CEAP could act on", splits into CEAP acts, no action fits and the
control group. The second, "Of the N CEAP acted on", splits into done, over
today's budget, waiting and failed. Each part has its own colour. Then what
it did per action, and example records with what was missing, the action,
and what CEAP would do: the value an Auto-fill writes or the question an Ask
sends ("--" when there is none). A run that
waits for approval shows Approve and Reject; a person who is not an
approver sees the reason instead.

![Run](images/gui/run.png)

## New program

You do: press "New program" and follow six steps: choose data, describe the
goal, check the plan, practice run, connect actions, start. Datasets and
templates are offered as choices, not typed ids. The goal step suggests
example sentences. "Save and leave" keeps the draft.

![New program](images/gui/new-program.png)

![New program on a phone](images/gui/new-program-phone.png)

## Apps

You do: open Apps, open an app, press Install, check the access it asks
for, and confirm. Then turn it on for a program on that program's Setup
tab. You see: one card per app with an icon, its categories, whether it is
installed ("Installed by default" for Data insights and Anomaly watch),
which programs use it and, for apps that run jobs, the cost per run. The app page says what it adds and,
in plain words, what it may access; the install step shows that access
again before anything changes. Secret settings are password fields: CEAP
stores them in the secret store and shows only "set" or "not set" after
that. Uninstall asks first, turns the app off in every program, removes its
data connector schedules and deletes its secret settings. Only people in the
user pool group `approvers` can install, configure, turn on or uninstall
apps; anyone else sees the reason. `make admin` adds a new admin to that
group.

![Apps](images/gui/apps.png)

![An app](images/gui/app.png)

## Settings

**Models** in the menu lists the models CEAP learned from each family's
own outcomes, with their state, and the program models. `/settings/models`
opens it. The program models part lists
each ranking model a program uses, what it does, how much better its
top records are at the same budget than those of the champion model (or
of the simple rule when there is no champion model), and "Not trained
yet." for a
model with no versions. Each model card has the same trust line, 95%
intervals, reliability table and Recipe fold as the cards on What CEAP
learned, and a program page shows the same card for its model. A version
whose labels failed a check shows "Not trusted" with
the check and its detail, for example "negatives check failed (6 in the
train split; 2 in the test set; need 10 in each)". Train now shows only once a program has outcomes
to learn from. **Agent access** explains what an AI agent may do without a
person, lists your agent tokens with what each allows and how many uses are
left, and creates a token for one program with plain choices ("Start a real
run", "Approve a run"). The token is shown once. **Operations agent**
turns the agent on or off (off by default; the approvers group only) and
shows today's spend against the $0.25 daily budget and the share of
proposals accepted in the last 30 days. When the agent is on, each failed
run on Home gets a proposal under it: what happened, why, one suggested
change, Accept (opens the page to make the change) and Dismiss. **Compute**
(milestone 51) shows the stage compute budget the owner set in the stage
settings (`limits.computeUsd`), or says that with none set no SageMaker
training, Bedrock batch or endpoint task starts, and lists each service
quota CEAP needs with what this account has, what CEAP needs and what to
ask for when it is short. CEAP never asks for a quota by itself. **About** shows the stage,
the version, the API status and **What CEAP can do**: each step of both
loops with Built, Partly built or Not built yet, and what is planned.

**Reports** says that memos and reports come next (milestone 40d).

**Organization** (milestone 41a) has two tabs. **Tree** shows the units
you reach, each with its kind (a free label such as team or region), its
member count and your role. Units above your reach show as names only,
with "Above your reach: name only", and sibling teams are not shown.
Since milestone 41e each unit in reach also shows its datasets, rows,
models and spend this month; each number adds up the unit and every unit
below it and opens its source. An
admin adds a unit below a unit they administer, with any kind. A line at
the bottom says what the access checks do now: Off, Log (CEAP records what
it would refuse and refuses nothing) or On. In Log and On the same line
counts the calls that On would have refused in the last 7 days and names
the operations refused most often (milestone 41b2). **Members** lists the roles on
the picked unit and the roles held above it as "from <unit>". An admin of
the unit adds a person with a role, changes a role in its row and removes
it. A change holds on the person's next request, within 60 seconds.

Since milestone 41d Organization has three more tabs. **Limits** shows,
for the picked unit, the AI budget and the Data jobs budget (Glue jobs,
copies and large queries): the limit, which unit sets it, the spend this
month, the amount held for running jobs and the limit of the unit above.
A dataset's Overview has a **Data job cost** fold since milestone 43b:
each step of the version with what its gate held before it started and
what it spent, and the unit, limit, spend and estimate of a job the
budget stopped. It also shows the contact rules that
hold there and where each comes from. An admin of the unit saves new
values; a value above the unit above is refused with that unit's limit.
**Ownership** lists the datasets owned by the unit and the units below
it, with owning unit, steward, grants and how data requests are
delivered ("webhook, set before units" for a channel kept from before
units). An admin moves a dataset to another unit they administer, or
names a steward among the people with a role there. **Sharing** lists the
grants the unit gave and the grants it and the units above it received,
with level and expiry; a grant that ends within 7 days shows its date
with "within 7 days". An admin gives a grant for 90 days, read or use,
and removes one. **Programs > Requests** (the Requests button on
Programs) lists the open data requests on datasets you approve or
steward, with Accept and Decline, and the grant notices of units you
administer.

Since milestone 41b2 every list shows only what you reach: datasets,
programs, models, memos, reports, proposals and search hits. A dataset that
your unit reads through a grant shows "Your unit reads this table through
a grant, so which columns hold personal data is not shown" above its
columns. A lineage strip leaves out source tables of another unit and says
"2 sources in another unit". A memo number whose pin reads a dataset you
may not read shows its value with "(source in another unit)" and no
source button.

The gear in the top bar opens Settings with **Agent access**,
**Operations agent**, **Organization**, **Compute** and **About**.

![Models](images/gui/models.png)

![Agent access](images/gui/agents.png)

![Organization](images/gui/organization.png)

![About](images/gui/about.png)

## Deploy and use it for real

Follow [Install on AWS](07-install-on-aws.md): `make deploy
STAGE=dev` deploys the `ceap-<stage>-web` stack with the other stacks, and
its `WebUrl` output is the GUI address.
