# Implementation Plan: Apps as packages

## Overview

Add the manifest model, move the built-in templates into declarative apps
read from the catalog, add the app registry, then the read routes and the
install routes. Each task is one commit with its tests.

## Tasks

- [x] 1. Add the manifest schema and validation
  - [x] 1.1 Add `internal/app` with `Manifest`, `ParseManifest` and
    `ValidateManifest`
  - [x] 1.2 Table tests for every rule and a `rapid` round trip test
  - _Requirements: 1.1, 1.2, 1.3, 1.4, 1.5, 1.6, 1.7, 7.1_

- [ ] 2. Move the templates into declarative apps
  - [ ] 2.1 Move `programs/<name>/` to `apps/<name>/template/` with an
    `app.yaml` each, and replace the `programs` module with `apps`
  - [ ] 2.2 Add `LoadCatalog`, `Catalog.FindApp` and `Catalog.TemplateFS`,
    and pass `TemplateFS` to the draft path in `cmd/api` and `cmd/mcp`
  - [ ] 2.3 Point CDK, the Python job tests, the Go smoke tests and the GUI
    demo at the new paths
  - [ ] 2.4 Catalog tests on the committed folder and on bad folders
  - _Requirements: 2.1, 2.2, 2.3, 2.4, 3.1, 3.2, 3.3, 3.4_

- [ ] 3. Add the app registry
  - [ ] 3.1 Add `store.Apps` with `RecordAppVersion`, `PutInstall`,
    `DeleteInstall` and `ListInstalls`
  - [ ] 3.2 Store tests with a fake DynamoDB and a `rapid` version test
  - _Requirements: 4.1, 4.2, 4.3_

- [ ] 4. Checkpoint: make check green

- [ ] 5. Add the read routes
  - [ ] 5.1 Add `GET /apps` and `GET /apps/{id}` to `api/openapi.yaml` and
    regenerate
  - [ ] 5.2 Add the handlers and the routes in `ceap-<stage>-control`
  - [ ] 5.3 Handler tests and CDK assertions
  - _Requirements: 5.1, 5.2, 5.3, 7.2, 7.3_

- [ ] 6. Add install and uninstall for declarative apps
  - [ ] 6.1 Add `POST /apps/{id}/install` and `DELETE /apps/{id}/install`
    to `api/openapi.yaml` and regenerate
  - [ ] 6.2 Add the handlers with the approver check and the routes
  - [ ] 6.3 Handler tests for 200, 204, 400, 403, 404 and 409, and CDK
    assertions
  - _Requirements: 6.1, 6.2, 6.3, 6.4, 6.5, 7.2, 7.3_

- [ ] 7. Final checkpoint
  - [ ] 7.1 `make check` green with coverage at or above 80%
  - [ ] 7.2 Add `services/smoke/apps_test.go` and run it against dev
  - [ ] 7.3 Self-review against `code-standards.md`
  - _Requirements: 7.4, 7.5_

## Notes

- Option A of `docs/08-app-store.md` is the chosen design.
- The draft path reads templates from the whole catalog, installed or not.
  Milestone 17 limits templates to installed apps when it adds enable per
  program.
- The registry keeps every manifest version so milestone 15 can roll an app
  stack back to the version it recorded.
