# Requirements Document

## Introduction

After this milestone, CEAP knows what an app is. An app is one folder with a
manifest `app.yaml`. CEAP reads a catalog of apps from the `apps/` folder in
this repository, validates each manifest, records installed apps per stage in
an app registry, and installs or uninstalls declarative apps. The built-in
program templates (`catalog-fill`, `review-request`, `fraud-check`,
`data-fix`) move into declarative apps, and `POST /programs/draft` reads its
templates from the catalog. This proves the app model without new features.
Out of scope: app code (Lambda or external runtimes, milestone 15),
connectors (milestone 16), the App Store page and enabling an app per
program (milestone 17), and a public catalog.

## Glossary

- **App:** a versioned folder under `apps/<id>/` with a manifest `app.yaml`.
- **Manifest:** the YAML file that names an app, its version, what it
  provides, its config keys and its permissions.
- **Catalog:** the set of apps CEAP can install. In this milestone it is the
  `apps/` folder, embedded in the Lambdas at build time.
- **Declarative app:** an app that provides only templates, panels and
  connector schedules, so no app code runs.
- **App registry:** the DynamoDB items that record each app version CEAP has
  seen and each app installed in a stage.

## Requirements

### Requirement 1: Manifest schema and validation

**User Story:** As an app author, I want CEAP to check my manifest, so that
I learn about a mistake before anyone installs the app.

#### Acceptance Criteria

1. THE System SHALL parse `app.yaml` with the fields `app`, `version`,
   `publisher`, `summary`, `contract`, `provides`, `config` and
   `permissions`, and SHALL reject unknown fields.
2. THE System SHALL require `app` to match `^[a-z][a-z0-9-]{2,39}$`,
   `version` to be semantic (`1.2.0`), `summary` to be 1-200 characters and
   `contract` to be `1`.
3. THE System SHALL accept in `provides` the lists `templates`, `channels`,
   `methods`, `connectors`, `models` and `panels`, and SHALL require at least
   one entry in total.
4. THE System SHALL require each channel or method to name one of the six
   action kinds and a runtime `lambda` or `external`.
5. THE System SHALL require each template to name a folder in the app that
   holds a valid program spec and its gap SQL.
6. THE System SHALL require config keys to match `^[a-z][a-z0-9_]{1,39}$`
   and be unique, and network permissions to be host names.
7. WHEN a manifest is invalid, THE System SHALL return every problem with
   its path, in the same shape as program validation problems.

### Requirement 2: Catalog from the repository

**User Story:** As an operator, I want the apps in the repository to be the
catalog, so that only reviewed apps can be installed.

#### Acceptance Criteria

1. THE System SHALL embed `apps/*/app.yaml` and each app's template files in
   the API and MCP Lambdas, the same way `programs/` was embedded.
2. WHEN the catalog loads, THE System SHALL validate every manifest and fail
   the load if any manifest is invalid or two apps share an id.
3. THE System SHALL treat an app whose `provides` holds only templates,
   panels and connector schedules as declarative.
4. THE System SHALL keep a test that loads the committed catalog without
   problems.

### Requirement 3: Built-in templates become declarative apps

**User Story:** As a customer, I want the templates I already use to keep
working, so that the move to apps changes nothing for me.

#### Acceptance Criteria

1. THE System SHALL move `catalog-fill`, `review-request`, `fraud-check` and
   `data-fix` from `programs/<name>/` to `apps/<name>/template/`, each with
   a manifest that provides one template with the same name.
2. WHEN `POST /programs/draft` names a template, THE System SHALL read it
   from the catalog and return the same draft as before the move.
3. WHEN a template is not in the catalog, THE System SHALL return 400 with
   field `template`, as before.
4. THE System SHALL update every reader of the old folder (CDK, Python job
   tests, Go smoke tests, the GUI demo) to the new path.

### Requirement 4: App registry

**User Story:** As an operator, I want CEAP to remember which app versions
exist and which are installed in my stage, so that installs are auditable.

#### Acceptance Criteria

1. THE System SHALL store each seen manifest as `APP#<id>` /
   `VERSION#<n>` with its semantic version, hash and YAML, and SHALL add a
   new `n` only when the hash changes.
2. THE System SHALL store each install as `INSTALL#<stage>` / `APP#<id>`
   with the registry version, the semantic version, who installed it and
   when.
3. THE System SHALL write an install only once per app and stage, with a
   conditional put.

### Requirement 5: Read routes

**User Story:** As a customer, I want to list the apps and read one, so that
I know what each app adds before I install it.

#### Acceptance Criteria

1. WHEN a signed-in user calls `GET /apps`, THE System SHALL return each
   catalog app with id, version, publisher, summary, runtime, the names of
   what it provides, and its install state in the stage.
2. WHEN a user calls `GET /apps/{id}`, THE System SHALL also return the
   config keys (secret or not), the permissions and the templates.
3. WHEN the id is not in the catalog, THE System SHALL return 404.

### Requirement 6: Install and uninstall declarative apps

**User Story:** As an operator, I want to install and uninstall a
declarative app, so that I can try the lifecycle without deploying code.

#### Acceptance Criteria

1. WHEN a signed-in person calls `POST /apps/{id}/install` for a declarative app,
   THE System SHALL record the manifest version and the install, and return
   200 with the install.
2. WHEN the app is already installed, THE System SHALL return 409
   `app_installed`.
3. WHEN the app is not declarative, THE System SHALL return 400
   `runtime_not_supported` until milestone 15.
4. WHEN a signed-in person calls `DELETE /apps/{id}/install`, THE System SHALL
   remove the install and return 204, or 404 when it is not installed.
5. WHEN the caller is not a signed-in person, THE System SHALL return 401.
   Declarative apps run no code, so the approver check for installs arrives
   with code apps in milestone 15.

### Requirement 7: Tests and quality gates

**User Story:** As a maintainer, I want the app model tested, so that the
milestone keeps the quality bar.

#### Acceptance Criteria

1. THE System SHALL have table tests for every manifest rule and a `rapid`
   property test that a valid manifest survives a parse and marshal round
   trip.
2. THE System SHALL have handler tests for every route and status with a
   fake registry, and store tests with a fake DynamoDB client.
3. THE System SHALL have CDK assertion tests for the four new routes and
   keep `cdk-nag` clean.
4. THE System SHALL keep line coverage at or above 80% for
   `services/internal` and `jobs/src`.
5. WHEN `make smoke STAGE=dev` runs, THE System SHALL list the apps on the
   dev stage and read one.
