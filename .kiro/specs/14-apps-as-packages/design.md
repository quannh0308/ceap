# Design Document: Apps as packages

## Overview

This milestone adds the app model of `docs/08-app-store.md` (option A) with
no app code yet. A new Go package `internal/platform/app` parses and validates
manifests, loads the catalog from the embedded `apps/` folder, and exposes
the catalog's templates as an `fs.FS` that `program.DraftProgram` already
accepts. The app registry is two new DynamoDB item types. Four REST routes
read the catalog and install or uninstall declarative apps.

## Architecture

```mermaid
flowchart LR
  REPO[apps/ folder] --> EMB[apps module embed.FS]
  EMB --> CAT[internal/platform/app LoadCatalog]
  CAT --> TPL[catalog TemplateFS]
  TPL --> DRAFT[program.DraftProgram]
  USER[GUI CLI] --> API[HTTP API /apps]
  API --> H[internal/platform/api app handlers]
  H --> CAT
  H --> REG[internal/platform/store Apps]
  REG --> DDB[(state table APP# INSTALL#)]
```

## Components and Interfaces

### `apps/` (new Go module `github.com/quannh0308/ceap/apps`)

```text
apps/embed.go
apps/<id>/app.yaml
apps/<id>/template/program.yaml, gaps.sql, features.sql, templates/
```

```go
//go:embed */app.yaml */template/program.yaml */template/*.sql */template/templates/*
var Catalog embed.FS
```

The `programs/` module is removed; `services/go.mod` replaces
`github.com/quannh0308/ceap/apps => ../apps`.

### Manifest

```yaml
app: catalog-fill
version: 1.0.0
publisher: ceap
summary: Find products without a description and fill them from data you already have.
contract: 1
provides:
  templates:
    - name: catalog-fill
      dir: template
```

### `services/internal/platform/app`

```go
type Manifest struct {
    App, Version, Publisher, Summary string
    Contract    int
    Provides    Provides
    Config      []ConfigKey
    Permissions []Permission
}

func ParseManifest(raw []byte) (Manifest, []program.Problem)
func ValidateManifest(m Manifest, files fs.FS) []program.Problem
func LoadCatalog(files fs.FS) (Catalog, error)
func (c Catalog) Apps() []Entry
func (c Catalog) FindApp(id string) (Entry, bool)
func (c Catalog) TemplateFS() fs.FS
func (m Manifest) Runtime() string
```

`Runtime` returns `declarative` when no channel or method is listed, else
the runtime of the first channel or method. `TemplateFS` maps
`<template>/<file>` to `<app>/<dir>/<file>`, so `DraftProgram` reads
`catalog-fill/program.yaml` as before. `ParseManifest` uses a YAML decoder
with known fields only. A template is valid when its `program.yaml` parses
and its gaps file exists.

### `services/internal/platform/store` (apps)

```go
type Apps struct{ client AppAPI; table, stage string }

func (s *Apps) RecordAppVersion(ctx context.Context, m AppVersion) (int, error)
func (s *Apps) PutInstall(ctx context.Context, in Install) error
func (s *Apps) DeleteInstall(ctx context.Context, appID string) error
func (s *Apps) ListInstalls(ctx context.Context) ([]Install, error)
```

`RecordAppVersion` reads the latest `VERSION#` item and writes `n + 1` only
when the hash differs. `PutInstall` uses `attribute_not_exists(pk)`;
`DeleteInstall` uses `attribute_exists(pk)`.

### New REST routes

```text
GET    /apps                -> 200 { "items": [ AppSummary ] }
GET    /apps/{id}           -> 200 AppDetail | 404
POST   /apps/{id}/install   -> 200 AppInstall | 400 | 401 | 404 | 409
DELETE /apps/{id}/install   -> 204 | 401 | 404
```

```json
{ "id": "catalog-fill", "version": "1.0.0", "publisher": "ceap",
  "summary": "...", "runtime": "declarative",
  "provides": { "templates": ["catalog-fill"] },
  "installed": { "version": "1.0.0", "registryVersion": 1,
                 "installedBy": "sub", "installedAt": "2026-12-11T10:00:00Z" } }
```

`installed` is absent when the app is not installed. Install and uninstall
need a signed-in person (`installedBy` is the person's subject); the
approver check comes with code apps in milestone 15.

### `infra`

`ceap-<stage>-control` adds the four routes to the API route list behind the
JWT authorizer. The API Lambda gains `dynamodb:DeleteItem` on the state
table, limited by `dynamodb:LeadingKeys` to `INSTALL#<stage>`.

## Data Models

### DynamoDB

| Item | pk | sk | Fields |
|---|---|---|---|
| App version | `APP#<id>` | `VERSION#<n>` | version, hash, manifestYaml, recordedAt |
| App install | `INSTALL#<stage>` | `APP#<id>` | appId, registryVersion, version, installedBy, installedAt |

## Correctness Properties

1. For any valid manifest, parse after marshal returns the same manifest.
   (Requirements 1.1)
2. For any set of manifests with a duplicate id, `LoadCatalog` fails.
   (Requirements 2.2)
3. For any template name, `TemplateFS` returns the same bytes as the file in
   the app folder. (Requirements 3.2)
4. For any sequence of recordings, version numbers only grow and a new one
   appears only when the hash changes. (Requirements 4.1)

## Error Handling

| Condition | Behaviour | Status |
|---|---|---|
| Invalid manifest in the catalog | Lambda fails to start, test fails in CI | none |
| Unknown app id | no change | 404 `not_found` |
| App already installed | no change | 409 `app_installed` |
| Lambda or external runtime | no change | 400 `runtime_not_supported` |
| Caller not a signed-in person | no change | 401 `unauthorized` |

## Testing Strategy

- **Go unit:** manifest rules as table tests, catalog load on the committed
  folder and on bad test folders, `TemplateFS`, the store with a fake
  DynamoDB, the handlers with a fake registry.
- **Go property (`rapid`):** manifest round trip; version recording.
- **Regression:** the existing draft tests run against the catalog.
- **CDK assertions:** the four routes with the JWT authorizer.
- **Smoke:** `services/smoke/apps_test.go` lists and reads apps on dev.
