# Design Document: The App Store page

## Overview

Two GUI pages and a config form sit on the milestone 14-16 routes. Enable
per program is one new DynamoDB item and two routes. The draft path and
program validation start to require an enabled app. Two MCP read tools map
to the existing read routes.

## Architecture

```mermaid
flowchart LR
  USER[browser] --> PAGES[web /apps /apps/:id]
  PAGES --> API[HTTP API /apps /programs/id/apps]
  AGENT[AI agent] --> MCP[list_apps explain_app]
  MCP --> API
  API --> REG[(INSTALL# ENABLE#)]
  API --> SM[(secrets ceap/stage/app/id/)]
  API --> AUD[(audit log)]
```

## Components and Interfaces

### New REST routes

```text
PUT    /apps/{id}/config                 -> 204 | 400 | 403 | 404
GET    /programs/{id}/apps               -> 200
PUT    /programs/{id}/apps/{appId}       -> 204 | 400 | 403 | 404
DELETE /programs/{id}/apps/{appId}       -> 204 | 403 | 404
```

`GET /programs/{id}/apps` lists the enabled apps for the program page.
Every write route, and install and uninstall, needs a person in the user
pool group `approvers` (`make admin` adds new admins to it). Uninstall
disables the app in every program, deletes its connector links and
schedules and its secret config values, then deletes its stack and the
install. A draft from a template of an app that is not installed fails
with 400 `app_not_installed`.

`PUT /apps/{id}/config` takes `{ "values": { "default_channel": "#ops" },
"secrets": { "bot_token": "..." } }` and never returns secret values.

### `web/`

| Path | Main calls |
|---|---|
| `/apps` | `GET /apps` |
| `/apps/:id` | `GET /apps/{id}`, `POST /apps/{id}/install`, `PUT /apps/{id}/config`, `DELETE /apps/{id}/install` |
| `/programs/:id` (extended) | `PUT` and `DELETE /programs/{id}/apps/{appId}` |

### `internal/platform/mcp`

`list_apps` and `explain_app` are generated read tools, like the milestone 9
tools.

## Data Models

| Item | pk | sk | Fields |
|---|---|---|---|
| App enable | `PROGRAM#<id>` | `APP#<appId>` | programId, appId, enabledBy, enabledAt; `gsi1pk = APP#<appId>#PROGRAMS` |
| Install (extended) | `INSTALL#<stage>` | `APP#<appId>` | config (plain values), secretsSet (secret keys with a value) |
| Connector link (extended) | `CONNECTOR#<datasetId>` | `APP#<appId>` | `gsi1pk = APP#<appId>#CONNECTORS` |
| Audit entry | `AUDIT#<stage>` | `AT#<time>#<id>` | actor, action, target |

## Correctness Properties

1. For any uninstall, no program keeps an enable item for that app.
   (Requirements 2.3)
2. For any response, no secret config value appears. (Requirements 2.2)

## Error Handling

| Condition | Behaviour | Status |
|---|---|---|
| Enable an app that is not installed | no change | 400 `app_not_installed` |
| Draft from a template of an app that is not installed | no draft | 400 `app_not_installed` |
| Enable for a program that does not exist | no change | 404 `program_not_found` |
| Program uses an app that is not enabled | program rejected | 400 with path |
| Caller not in the `approvers` group | no change | 403 `not_an_approver` |

## Testing Strategy

- **Web unit:** each page and form with `msw`, including the permissions
  confirm step and write-only secrets.
- **Go unit:** enable routes, config route, audit writes, both MCP tools.
- **End to end:** demo mode Playwright walk of the App Store, and the dev
  smoke install, enable and uninstall.
