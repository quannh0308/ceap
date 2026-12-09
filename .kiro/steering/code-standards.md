# Code standards

Fast build, high quality. Tools enforce the rules, so no rule depends on a
reviewer remembering it.

## Shape

- **At most 4 levels of nesting** in any function. Use early returns and
  small helpers instead of deeper blocks.
- **Functions stay short:** about 40 lines at most.
- **Few layers:** no pass-through wrappers. At most one level of private
  helper under a public function.
- **Names:** every function that does work is a verb (`loadProgram`,
  `chooseAction`, `maskColumns`). Types and plain accessors are nouns.
- **Errors:** Go wraps with context (`fmt.Errorf("load program %s: %w", id, err)`);
  no panics outside `main`. Python raises specific exceptions.
- **No globals with state.** Pass clients in; build them in `cmd` or the job
  entry point.

## Comments

- **No comments by default.** The name and the test explain the code.
- Allowed: a short doc comment on an exported type when its role is not
  obvious from the name, a `TODO(#issue)` line, and lint or build pragmas.
- Not allowed: comments that restate code, commented-out code, banners.

## Tests

- **Every task ships with its tests in the same commit.** No task is done
  with untested code.
- Unit tests for each function with logic. Table tests in Go.
- Property tests for invariants: budgets never exceed caps, the holdout
  share stays within tolerance, masking never leaks a PII value, a rerun of
  the same day gives the same gaps.
- AWS calls sit behind small interfaces; unit tests use fakes, never real
  AWS.
- CDK stacks have assertion tests for every resource that matters and pass
  `cdk-nag`.
- **Coverage floor:** 80% lines for `services/internal` and `jobs/src`,
  enforced in CI.
- Each milestone ends with a checkpoint task: `make check` green, and a
  `make smoke` scenario for the milestone when it touches AWS.

## Lint, enforced in `make check`

| Language | Tool and rules |
|---|---|
| Go | `golangci-lint`: `nestif` (min complexity 4), `gocognit` (15), `funlen` (40 lines), `godot` off, `gocritic`, `errorlint`, `revive`; `depguard` for import direction |
| Python | `ruff` with `C901` (max 8), `PLR1702` (max nested blocks 4), `PLR0915`; `mypy --strict` |
| TypeScript | `eslint` with `max-depth: 4`, `max-lines-per-function: 40`, `complexity: 8`; `tsc --noEmit` |

## Workflow

- One task, one commit, pushed to `main` once `make check` is green.
- Commit subject: `<milestone>: <what changed>`, for example
  `M05: add dry-run preview endpoint`.
- One quick self-review per milestone against this file, before the
  checkpoint task is ticked.
