# Implementation Plan: Apps as packages

## Overview

Add the manifest model, move the built-in templates into declarative apps
read from the catalog, add the app registry, then the read routes and the
install routes. Each task is one commit with its tests.

## Tasks

- [x] 1. Add the manifest schema and validation
  - [x] 1.1 Add `internal/platform/app` with `Manifest`, `ParseManifest` and
    `ValidateManifest`
  - [x] 1.2 Table tests for every rule and a `rapid` round trip test
  - _Requirements: 1.1, 1.2, 1.3, 1.4, 1.5, 1.6, 1.7, 7.1_

- [x] 2. Move the templates into declarative apps
  - [x] 2.1 Move `programs/<name>/` to `apps/<name>/template/` with an
    `app.yaml` each, and replace the `programs` module with `apps`
  - [x] 2.2 Add `LoadCatalog`, `Catalog.FindApp` and `Catalog.TemplateFS`,
    and pass `TemplateFS` to the draft path in `cmd/api` and `cmd/mcp`
  - [x] 2.3 Point CDK, the Python job tests, the Go smoke tests and the GUI
    demo at the new paths
  - [x] 2.4 Catalog tests on the committed folder and on bad folders
  - _Requirements: 2.1, 2.2, 2.3, 2.4, 3.1, 3.2, 3.3, 3.4_

- [x] 3. Add the app registry
  - [x] 3.1 Add `store.Apps` with `RecordAppVersion`, `PutInstall`,
    `DeleteInstall` and `ListInstalls`
  - [x] 3.2 Store tests with a fake DynamoDB and a `rapid` version test
  - _Requirements: 4.1, 4.2, 4.3_

- [x] 4. Checkpoint: make check green

- [x] 5. Add the read routes
  - [x] 5.1 Add `GET /apps` and `GET /apps/{id}` to `api/openapi.yaml` and
    regenerate
  - [x] 5.2 Add the handlers and the routes in `ceap-<stage>-control`
  - [x] 5.3 Handler tests and CDK assertions
  - _Requirements: 5.1, 5.2, 5.3, 7.2, 7.3_

- [x] 6. Add install and uninstall for declarative apps
  - [x] 6.1 Add `POST /apps/{id}/install` and `DELETE /apps/{id}/install`
    to `api/openapi.yaml` and regenerate
  - [x] 6.2 Add the handlers with the signed-in person check and the
    routes, and `dynamodb:DeleteItem` limited to `INSTALL#<stage>` keys
  - [x] 6.3 Handler tests for 200, 204, 400, 401, 404 and 409, and CDK
    assertions (tasks 5 and 6 shipped in one commit: they share one
    regeneration of the OpenAPI code)
  - _Requirements: 6.1, 6.2, 6.3, 6.4, 6.5, 7.2, 7.3_

- [x] 7. Final checkpoint
  - [x] 7.1 `make check` green with coverage at or above 80%
  - [x] 7.2 Add `services/smoke/apps_test.go` and run it against dev
    (passed on dev after deploying `ceap-dev-control`)
  - [x] 7.3 Self-review against `code-standards.md`
  - _Requirements: 7.4, 7.5_

## Notes

- Option A of `docs/08-app-store.md` is the chosen design.
- The draft path reads templates from the whole catalog, installed or not.
  Milestone 17 limits templates to installed apps when it adds enable per
  program.
- The registry keeps every manifest version so milestone 15 can roll an app
  stack back to the version it recorded.
