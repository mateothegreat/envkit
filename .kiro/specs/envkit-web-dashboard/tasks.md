# Implementation Plan

## Overview

Build the envkit web dashboard in two new trees: `cmd/envkit-web` (Go HTTP API embedding the envkit library) and `web/` (SvelteKit 2 + Svelte 5 + TypeScript + Tailwind CSS v4 + shadcn-svelte default theme). The plan scaffolds both processes first, then implements API read paths, manifest CRUD, action jobs, doctor, then the dashboard UI against those endpoints, and finishes with property, component, and smoke tests. No existing Go CLI or library code is modified except where a shared helper must move to be importable.

## Tasks

- [ ] 1. Scaffold the SvelteKit dashboard in `web/`
  - [ ] 1.1 Create the SvelteKit 2 (Svelte 5, TypeScript) project in `web/`, add Tailwind CSS v4 with the `@tailwindcss/vite` plugin, run `shadcn-svelte init` with the default New York neutral theme, and add the Button, Badge, Card, Table, Input, Select, Tabs, Dialog, Sheet, Sonner, and Toggle components. _Requirements: 9.1_
  - [ ] 1.2 Theme store: implement `web/src/lib/state/theme.svelte.ts` persisting `'light' | 'dark'` under the `envkit-theme` localStorage key, toggle the `dark` class on `<html>`, and default to dark; mount the toggle in the root layout. _Requirements: 9.1, 9.2_
  - [ ] 1.3 Add `web/src/hooks.server.ts` proxying `/api/*` to `PRIVATE_API_BASE` in dev and the layout-level Sonner toaster. _Requirements: 7.1, 8.3_

- [ ] 2. Stand up the Go API server in `cmd/envkit-web/`
  - [ ] 2.1 Implement manifest discovery (CLI order: `--config`, `ENVKIT_PATH`, upward `.envkit/packages.yaml`, `~/.envkit/packages.yaml`, `~/.config/envkit/packages.yaml`, `./packages.yaml`) plus `GET /api/health` returning liveness and the resolved manifest path. _Requirements: 8.1_
  - [ ] 2.2 Implement `Server` wiring, `--listen` flag defaulting to `127.0.0.1:7788`, and `--static` serving a built frontend directory at the root path beside `/api`. _Requirements: 8.1, 8.2_
  - [ ] 2.3 Implement the JSON error envelope `{"error": {"message", "code"}}`, panic-recovery middleware, and recursive leaf-error flattening of joined multi-errors shared with the CLI. _Requirements: 7.1_

- [ ] 3. Package read endpoints
  - [ ] 3.1 Implement `GET /api/packages` and `GET /api/packages/:label` returning `PackageDTO` enriched by `Manager.Status`/`Inspect` (installed flag, installed version, path). _Requirements: 1.1, 1.2_
  - [ ] 3.2 Implement server-side filter params (`q`, `provider`, `tags`, `missing`) delegated to `envkit.SearchPackages` and `envkit.FilterByTags`, with `httptest` coverage. _Requirements: 2.1, 2.2, 2.3_
  - [ ] 3.3 Write property test P1 (Listing completeness: every manifest package appears exactly once with label/provider/tags present) using `pgregory.net/rapid` with ≥100 iterations. _Requirements: 1.1, 1.2_
  - [ ] 3.4 Write property test P2 (Filter parity and idempotence: filtering matches library helpers, double application is stable, results are subsets) with ≥100 iterations. _Requirements: 2.1, 2.2, 2.3_

- [ ] 4. Manifest CRUD endpoints
  - [ ] 4.1 Implement `POST /api/packages` (409 on duplicate), `PUT /api/packages/:label`, and `DELETE /api/packages/:label` (404 when absent) wrapping `envkit.AddPackage`, `UpsertPackage`, and `RemovePackage`. _Requirements: 5.1, 5.2_
  - [ ] 4.2 Write property test P3 (Manifest edit round-trip: add/upsert/remove sequences keep the re-loaded package set exact, upserts idempotent, absent removal errors, comments and untouched formatting preserved) with ≥100 iterations against temp manifests. _Requirements: 5.1, 5.2, 5.3_

- [ ] 5. Action jobs
  - [ ] 5.1 Implement the job registry (`create`, `get`, terminal-state locking) and the `Job` JSON model with captured progress lines and per-package results. _Requirements: 3.1_
  - [ ] 5.2 Implement `POST /api/actions/install|upgrade|uninstall` resolving selection (`SelectWithDeps`, tags, provider, missing-only, explicit labels) and executing via `envkit.Manager` on a goroutine with `Progress`/`Log` captured into the job. _Requirements: 3.1, 3.2_
  - [ ] 5.3 Implement `GET /api/jobs/:id` polling (unknown IDs treated as expired, not errors) and honor per-request `dryRun` plus the process-level `--dry-run` flag on `Manager.DryRun`. _Requirements: 3.2, 4.1_
  - [ ] 5.4 Write property test P4 (Dry-run performs no mutations: recording fake `Runner` sees zero mutation-class commands, queries still run, job reaches terminal `succeeded` with preview lines) with ≥100 iterations. _Requirements: 4.1_
  - [ ] 5.5 Write property test P5 (Job state machine totality: starts `queued`, reaches exactly one terminal state, never leaves it) with ≥100 iterations. _Requirements: 3.1, 3.2_

- [ ] 6. Doctor endpoint
  - [ ] 6.1 Implement `GET /api/doctor` returning validation errors, provider CLI availability, missing binaries, and untrusted brew taps by reusing the CLI doctor's checks, with `httptest` coverage of each category and the empty/healthy case. _Requirements: 6.1, 6.2_

- [ ] 7. Dashboard UI
  - [ ] 7.1 Implement the app shell: sidebar navigation (Dashboard, Jobs, Doctor), header, and the API client (`listPackages`, `upsertPackage`, `dispatchAction`, `pollJob`, typed DTOs) that throws parsed `ApiError`s. _Requirements: 7.1_
  - [ ] 7.2 Implement the dashboard page: shadcn Table rendering one row per package with label, provider, version, tags badges, and installed-status indicator, loading from `/api/packages`. _Requirements: 1.1_
  - [ ] 7.3 Implement the filter bar (search input, provider Select, tags input, missing-only Toggle) driving the pure `applyFilters` function, with a clear-all action restoring the full list. _Requirements: 2.1, 2.2, 2.3_
  - [ ] 7.4 Implement the package detail route `packages/[label]` showing manifest fields plus installed version and path, with edit and delete actions. _Requirements: 1.2, 5.2_
  - [ ] 7.5 Implement the action toolbar (install/upgrade/uninstall with dry-run toggle) and job polling store rendering captured lines live, per-package failures with leaf error messages, and a jobs history page. _Requirements: 3.1, 3.2, 3.3, 4.2_
  - [ ] 7.6 Implement the package form dialog (add and edit modes posting the expected DTO) surfacing 409 duplicate errors inline. _Requirements: 5.1, 5.2_
  - [ ] 7.7 Implement the doctor page rendering labeled sections for each `DoctorDTO` category, including the all-healthy state. _Requirements: 6.1, 6.2_
  - [ ] 7.8 Wrap every client call in error handling that raises a Sonner toast with the envelope message on failure. _Requirements: 7.1_

- [ ] 8. Frontend tests
  - [ ] 8.1 Write Vitest unit tests for `applyFilters` (query, provider, tags, missing, clear-all) and theme persistence (default dark, toggle round-trip). _Requirements: 2.1, 2.2, 2.3, 9.1, 9.2_
  - [ ] 8.2 Write Vitest tests for the API client's error-envelope parsing and the job polling store's terminal-state transitions against a stubbed fetch. _Requirements: 3.2, 3.3, 7.1_
  - [ ] 8.3 Write Testing Library example tests: dashboard renders fixture rows and filters them, package form submits the expected DTO, job card shows terminal failure text, doctor page lists each category and the healthy state, and failed fetches show a toast. _Requirements: 1.1, 5.1, 6.1, 6.2, 7.1_

- [ ] 9. Integration and smoke
  - [ ] 9.1 Verify the dev proxy end-to-end: run `envkit-web` and `web` dev server together, confirm `/api/packages` flows through the proxy. _Requirements: 8.3_
  - [ ] 9.2 Build `web/build`, serve it via `envkit-web --static web/build`, and smoke-test `/api/health`, a package list render, and one dry-run action round-trip on a fixture manifest. _Requirements: 8.2, 4.1, 4.2_
  - [ ] 9.3 Add makefile targets (`web-dev`, `web-build`, `web-serve`, `web-test`) and a Go test invocation covering `cmd/envkit-web`; run `go test -race ./cmd/envkit-web/...` and `go vet ./...` as the final checkpoint. _Requirements: 8.1_

- [ ] 10. Optional UX polish
  - [ ]* 10.1 Add a cmdk-style command palette for jumping to packages and dispatching actions. _Requirements: 2.1_
  - [ ]* 10.2 Add multi-select checkboxes on the table for dispatching actions against an explicit label set. _Requirements: 3.1_

## Notes

- All frontend work happens in `web/` and all API work in `cmd/envkit-web/`; existing CLI behavior stays untouched unless a doctor or error-flattening helper must move into a shared package, in which case CLI tests keep passing.
- Property tests P1–P5 map one-to-one to the five Correctness Properties in the design document and run with at least 100 generated iterations each, using a fake `Runner` and overridden `LookPath` so no host mutations occur during tests.
- Property tests map one-to-one to design Properties 1–5 and validate the requirement IDs cited on each task.
- The default theme decision comes from the user's choice of shadcn-svelte defaults after the referenced styleguide was not found in the workspace.


## Task Dependency Graph

```json
{
  "waves": [
    { "id": 0, "tasks": ["1.1", "1.2", "1.3", "2.1", "2.2", "2.3"] },
    { "id": 1, "tasks": ["3.1", "3.2", "4.1", "5.1", "6.1"] },
    { "id": 2, "tasks": ["3.3", "3.4", "4.2", "5.2", "7.1", "7.2"] },
    { "id": 3, "tasks": ["5.3", "5.4", "5.5", "7.3", "7.4", "7.5"] },
    { "id": 4, "tasks": ["7.6", "7.7", "7.8", "8.1", "8.2"] },
    { "id": 5, "tasks": ["8.3", "9.1", "9.2", "9.3", "10.1", "10.2"] }
  ]
}
```
