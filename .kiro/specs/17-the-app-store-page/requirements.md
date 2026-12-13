# Requirements Document

## Introduction

After this milestone, a user can run the whole app lifecycle in the GUI:
browse the catalog, read an app's permissions, install it, set its config
and secrets, enable it for a program, and uninstall it. Agents can read the
catalog through the MCP tools `list_apps` and `explain_app`. Install,
enable and uninstall stay with a person. Out of scope: a public catalog and
app signing.

## Glossary

- **Enable:** connecting an installed app to one program, so that the
  program may use its templates, channels, methods and panels.
- **Approver:** a member of the user pool group `approvers`. Only an
  approver may install, configure, enable, disable or uninstall an app.

## Requirements

### Requirement 1: Browse and read apps

**User Story:** As a customer, I want to browse apps, so that I find one
that fits my use case.

#### Acceptance Criteria

1. THE System SHALL add an `/apps` page that lists the catalog from
   `GET /apps` with summary, runtime and install state.
2. THE System SHALL add an `/apps/:id` page with what the app provides, its
   config keys and its permissions in plain words.

### Requirement 2: Install, configure and uninstall

**User Story:** As an operator, I want to install and configure an app in
the GUI, so that I need no CLI.

#### Acceptance Criteria

1. WHEN an approver clicks Install, THE System SHALL show the permissions
   and install only after the approver confirms.
2. THE System SHALL accept secret config values as write-only and store them
   under `ceap/<stage>/app/<id>/`.
3. WHEN an approver uninstalls an app, THE System SHALL disable it in every
   program and remove its connector schedules first, then remove the
   install.
4. THE System SHALL write every install, enable, disable and uninstall to
   the audit log.

### Requirement 3: Enable per program

**User Story:** As a customer, I want to enable an app for one program, so
that other programs are not affected.

#### Acceptance Criteria

1. THE System SHALL add `PUT /programs/{id}/apps/{appId}` and
   `DELETE /programs/{id}/apps/{appId}`.
2. WHEN a program uses an `app:` reference, THE System SHALL require the
   app to be enabled for that program; WHEN an approver creates a new
   program that uses an installed app, creation SHALL enable it. WHEN a
   draft uses an app template,
   THE System SHALL require the app to be installed.
3. THE System SHALL show enabled apps on the program page and offer only
   templates of installed apps in the goal page.

### Requirement 4: MCP read tools

**User Story:** As an agent user, I want my agent to explain apps, so that
it can suggest one.

#### Acceptance Criteria

1. THE System SHALL add `list_apps` and `explain_app`, mapped to
   `GET /apps` and `GET /apps/{id}`.
2. THE System SHALL not add MCP tools that install, enable or uninstall.

### Requirement 5: Tests and quality gates

**User Story:** As a maintainer, I want the page tested, so that the
milestone keeps the quality bar.

#### Acceptance Criteria

1. THE System SHALL have `vitest` tests with `msw` for each page and form,
   and Go tests for the new routes and tools.
2. THE System SHALL extend the demo mode and the GUI guide with the App
   Store page.
3. THE System SHALL keep line coverage at or above 80% for
   `services/internal`, `jobs/src` and `web/src`.
4. WHEN `make smoke STAGE=dev` runs, THE System SHALL install
   `catalog-fill`, enable it for a program and uninstall it.
