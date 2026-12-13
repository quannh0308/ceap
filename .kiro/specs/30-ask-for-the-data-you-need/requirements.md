# Requirements Document

## Introduction

Milestone 27 tells a data owner what is wrong with the data they have:
empty values, odd codes, unusual rows. It does not tell them what they do
not have. After this milestone, CEAP also says which data is missing
altogether, why it matters in plain words, what it would unlock, and asks
the owner to provide it.

Example on `online_retail_full` (UCI Online Retail II, 1,067,371 rows):

- **No customer contact.** There is a customer id but no email or phone,
  so CEAP cannot ask any customer anything; "Hear from your customers"
  stays locked.
- **The customer id is empty on 243,007 lines (22.8%).** Those orders can
  never be followed up, and customer value cannot be measured for them.
- **No product category.** Catalog checks and "best customers by
  category" are not possible, and descriptions cannot be filled by
  category.
- **No reason on cancellations.** 19,493 cancellation lines say nothing
  about why, so returns cannot be told apart from order mistakes.
- **No cost or margin.** "Top customers" can only be ranked by revenue,
  not by profit.

Out of scope: buying outside data, and changing the customer's source
systems; CEAP asks, the owner decides.

## Glossary

- **Data need:** a column, field or coverage level the dataset lacks,
  with the reason it matters and what it unlocks.
- **Unlock:** something that becomes possible once the need is met: an
  app template, an action kind (Ask needs a contact), a better fill rate,
  or a more accurate result.
- **Data request:** a data need sent to the dataset's owner through a
  channel (Route to their tracker, an Ask by email or Slack, or a
  hand-off file), with its status.

## Requirements

### Requirement 1: Find what is missing, not only what is empty

**User Story:** As a data owner, I want CEAP to tell me which data I do
not collect and should, so that my data can do more.

#### Acceptance Criteria

1. AFTER each schema confirm, THE System SHALL compare the dataset with
   the requirements of every catalog template and action kind (roles and
   columns each one needs, from its manifest) and SHALL list each unmet
   requirement as a data need, with the templates it would unlock.
2. THE System SHALL add a data need when a role column is empty on more
   than 5% of rows (for example the customer id), with the count of rows
   it blocks.
3. THE language model SHALL propose up to 5 domain needs from the
   profile, the story and 20 masked sample rows (for example "a reason
   code on cancellations"); each SHALL wait for a person to accept or
   reject, like proposed checks.
4. EVERY need SHALL say, in plain words, what is missing, why it matters
   and what it unlocks, and SHALL be marked by source: required by a
   template, measured, or proposed.

### Requirement 2: Say how much it matters

**User Story:** As a data owner, I want the needs ranked by what they are
worth, so that I ask my teams for the right thing first.

#### Acceptance Criteria

1. EACH need SHALL show its reach: the rows or subjects it affects and the
   templates it unlocks.
2. WHERE CEAP can measure it, a need SHALL show its effect: for an empty
   role column, the rows that no program can act on; for a feature a
   model would use, the change in the model's offline score when the
   column is dropped from a comparable dataset or from the current model
   (milestone 23 harness), labelled as measured.
3. A need without a measured effect SHALL be labelled "not measured" and
   ranked after measured ones.
4. THE dataset page SHALL list needs ranked by reach and effect, and the
   "About this data" story SHALL name the top need in one sentence.

### Requirement 3: Ask the owner

**User Story:** As a head of data, I want CEAP to send the request to the
team that owns the data, so that it is not lost in a slide deck.

#### Acceptance Criteria

1. A need SHALL offer "Ask the owner for this data", which creates a data
   request through the dataset's owner channel: Route (an issue in the
   owner's tracker, for example with `github-route`), Ask (email or
   Slack), or the hand-off file of milestone 29.
2. THE request SHALL include the need in plain words, the reach, what it
   unlocks, a suggested column name and type, and a link back to the
   dataset page.
3. A data request SHALL have a status (open, accepted, delivered,
   declined) that the owner can set through the existing results route,
   and the dataset page SHALL show it.
4. WHEN a new dataset version has the column, THE need SHALL close as
   delivered automatically and the unlocked templates SHALL be offered.
5. A dataset MAY name its owner channel at confirm time; without one, the
   need shows "Copy request" with the text.

### Requirement 4: Measure the gain

#### Acceptance Criteria

1. WHEN a need closes as delivered, THE dataset page SHALL show what
   changed: rows now actionable, templates now available, and for a model
   need the new offline score.
2. THE Home page SHALL show open data requests older than 30 days as one
   attention item.

### Requirement 5: Quality

#### Acceptance Criteria

1. Coverage SHALL stay at or above 80%; a property test SHALL show that a
   need is never raised for a column the dataset has with less than 5%
   empty.
2. THE dev check on `online_retail_full` SHALL list at least: no customer
   contact (locks Ask), customer id empty on 243,007 lines, and no product
   category (proposed).
