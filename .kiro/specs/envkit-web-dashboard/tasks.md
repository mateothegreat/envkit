# Implementation Plan

## Overview

Build the envkit desktop dashboard as a Wails v2 application in two new trees: `cmd/envkit-desktop` (Go backend embedding the envkit library, Wails window, bindings, job/event plumbing) and `desktop/frontend` (Svelte 5 + TypeScript SPA styled with the provided precision-dark design system as plain CSS custom properties in `src/app.css`, with all copy centralized in `src/content.ts`). The plan scaffolds the desktop shell and token layer first, then implements read bindings, manifest CRUD, action jobs with event streaming, doctor, then the SPA views against those bindings, and finishes with property, component, and build smoke tests. No existing Go CLI or library code changes except moving a shared doctor/untrusted-tap helper into an importable package. No Tailwind, no UI library, no extra frontend dependencies beyond the Svelte/Vite/Vitest toolchain.

## Tasks

- [ ] 1. Scaffold the Wails desktop shell
  - [ ] 1.1 Add `wails.json`, `cmd/envkit-desktop/main.go` with window configuration (1280x820 default, 960x640 minimum, `BackgroundColour` #07080a, title from content module) and embedded release assets pointing at `desktop/frontend/dist`, verified by a successful `wails dev` boot. _Requirements: 8.1, 8.2_
  - [ ] 1.2 Implement the `App` struct with manifest discovery (CLI order: `--config`, `ENVKIT_PATH`, upward `.envkit/packages.yaml`, `~/.envkit/packages.yaml`, `~/.config/envkit/packages.yaml`, `./packages.yaml`), provider registry injection, and the `AppStatus()` binding returning the resolved manifest path and counts, with unit tests against temp manifests. _Requirements: 8.1_
  - [ ] 1.3 Implement typed binding errors (codes: duplicate, not-found, invalid-input, engine) with recursive leaf flattening of joined multi-errors shared with the CLI, plus graceful job cancellation and clean process exit on window close. _Requirements: 7.1, 8.3_

- [ ] 2. Scaffold the Svelte SPA and design system token layer
  - [ ] 2.1 Create the Vite + Svelte 5 + TypeScript SPA under `desktop/frontend/`, wire `index.html` with Google Fonts preconnect and Geist/Geist Mono (`display=swap`), and import `src/app.css` from `App.svelte`. _Requirements: 9.1_
  - [ ] 2.2 Implement `src/app.css` with every styleguide token verbatim on `:root` (backgrounds, surfaces, borders, text tiers, lime accent values, focus ring, cyan/amber/red signals, `color-scheme: dark`), Geist/Geist Mono per-element typography rules, button styling (44px minimum, 8px radius, lime primary with glow, surface secondary, 0.97 active scale), tile/bento recipe, log-level colours, command-row styling, and `:focus-visible` 2px lime outline with 2px offset. _Requirements: 9.1, 9.2, 9.3_
  - [ ] 2.3 Implement shell components: header bar, nav with `aria-label`, main landmark, status footer, decorative grid background layer (1px lines fading radially from the top) and lime-to-cyan radial glow behind the overview area, both `aria-hidden` and non-interactive; implement `src/content.ts` holding all placeholder copy behind typed exports. _Requirements: 9.2, 9.5_
  - [ ] 2.4 Implement the scroll-reveal Svelte 5 action (`data-reveal`, `--i` stagger capped at 8, IntersectionObserver rootMargin `0px 0px -10% 0px`, unobserve after reveal, gated on a `js` class) and a `prefers-reduced-motion` branch that shows content immediately without transitions. _Requirements: 9.4_

- [ ] 3. Package read bindings
  - [ ] 3.1 Implement `ListPackages(Filter)` and `GetPackage(label)` returning `PackageDTO` enriched by `Manager.Status`/`Inspect` (installed flag, installed version, path), with unit tests over fixture manifests. _Requirements: 1.1, 1.2_
  - [ ] 3.2 Implement filter resolution (`q`, `provider`, `tags`, `missing`) delegated to `envkit.SearchPackages` and `envkit.FilterByTags`, with unit coverage of each parameter and the empty-filter-all path. _Requirements: 2.1, 2.2, 2.3_
  - [ ] 3.3 Write property test P1 (Listing completeness: every manifest package appears exactly once with label/provider/tags present) using `pgregory.net/rapid` with ≥100 iterations. _Requirements: 1.1, 1.2_
  - [ ] 3.4 Write property test P2 (Filter parity and idempotence: filtering matches library helpers, double application is stable, results are subsets) with ≥100 iterations. _Requirements: 2.1, 2.2, 2.3_

- [ ] 4. Manifest CRUD bindings
  - [ ] 4.1 Implement `AddPackage`, `UpsertPackage`, and `RemovePackage` bindings wrapping `envkit.AddPackage`, `envkit.UpsertPackage`, and `envkit.RemovePackage`, returning typed duplicate and not-found errors. _Requirements: 5.1, 5.2_
  - [ ] 4.2 Write property test P3 (Manifest edit round-trip: add/upsert/remove sequences keep the re-loaded package set exact, upserts idempotent, absent removal errors, comments and untouched formatting preserved) with ≥100 iterations against temp manifests. _Requirements: 5.1, 5.2, 5.3_

- [ ] 5. Action jobs with event streaming
  - [ ] 5.1 Implement the job registry (`create`, `get`, terminal-state locking, expired-ID handling) and the `Job` model carrying progress lines and per-package results, with an injectable `emit` seam. _Requirements: 3.1_
  - [ ] 5.2 Implement `Dispatch(ActionRequest)` resolving selection (`SelectWithDeps`, tags, provider, missing-only, explicit labels) and executing via `envkit.Manager` on a goroutine whose `Progress`/`Log` writers append to the job and emit `job:<id>` events through the Wails runtime (coalesced bursts). _Requirements: 3.1, 3.2_
  - [ ] 5.3 Implement `GetJob(id)` plus per-request `dryRun` and process-level dry-run default routed through `Manager.DryRun`. _Requirements: 3.2, 4.1_
  - [ ] 5.4 Write property test P4 (Dry-run performs no mutations: recording fake `Runner` sees zero mutation-class commands, queries still run, job reaches terminal `succeeded` with preview lines emitted) with ≥100 iterations. _Requirements: 4.1_
  - [ ] 5.5 Write property test P5 (Job state machine totality: starts `queued`, reaches exactly one terminal state, never leaves it, and every non-terminal observation is paired with at least one emitted event) with ≥100 iterations. _Requirements: 3.1, 3.2_

- [ ] 6. Doctor binding
  - [ ] 6.1 Implement `Doctor()` returning validation errors, provider CLI availability, missing binaries, and untrusted brew taps by reusing the CLI doctor's checks (moving the untrusted-tap helper into a shared package if needed, keeping CLI tests green), with unit tests for each category and the empty/healthy case. _Requirements: 6.1, 6.2_

- [ ] 7. SPA views and state
  - [ ] 7.1 Implement `lib/bindings.ts` typed wrappers over the Wails bindings plus `onJobEvent` subscription helpers, and `lib/types.ts` mirroring `PackageDTO`, `JobDTO`, `DoctorDTO`, `Filter`, and `BindingError`. _Requirements: 7.1_
  - [ ] 7.2 Implement the packages state store using Svelte 5 runes and the pure `applyFilters(pkgs, filter)` function covering query, provider, tags, missing, and clear-all. _Requirements: 2.1, 2.2, 2.3_
  - [ ] 7.3 Implement the dashboard overview using the bento tile recipe (mono uppercase label rows with glowing lime status dots for Active/Live, stat tile with big number/unit/delta, timing waterfall tile, sparkline SVG tile, streaming log tile colour-coded by level). _Requirements: 9.2_
  - [ ] 7.4 Implement the package table and filter bar (search input, provider select, tags input, missing-only toggle) rendering one row per package with label, provider, version, tags badges, and installed-status indicator. _Requirements: 1.1_
  - [ ] 7.5 Implement the package detail view showing full manifest fields plus installed version and path, with edit and delete actions calling the CRUD bindings. _Requirements: 1.2, 5.2_
  - [ ] 7.6 Implement the action toolbar (install/upgrade/uninstall with dry-run toggle), the jobs state store subscribing to `job:<id>` events, and the job panel rendering streamed lines, terminal state, and per-package failures with leaf error messages; render dry-run preview lines instead of live install output when the toggle is on. _Requirements: 3.1, 3.2, 3.3, 4.2_
  - [ ] 7.7 Implement the package form (add and edit modes) posting the expected DTO through bindings and surfacing typed duplicate errors inline. _Requirements: 5.1, 5.2_
  - [ ] 7.8 Implement the doctor view rendering labeled collapsible sections via native `details/summary` with the rotating plus icon, including the all-healthy state. _Requirements: 6.1, 6.2_
  - [ ] 7.9 Wrap every binding call in error handling that raises the inline red error banner with the typed message, and render the manifest-not-found guidance state listing resolved search paths. _Requirements: 7.1, 7.2_

- [ ] 8. Frontend tests
  - [ ] 8.1 Write Vitest unit tests for `applyFilters` (query, provider, tags, missing, clear-all), `content.ts` key completeness, and binding error parsing. _Requirements: 2.1, 2.2, 2.3, 7.1, 9.5_
  - [ ] 8.2 Write Vitest tests for the jobs store event-subscription lifecycle and terminal-state handling against a stubbed `EventsOn`/`EventsEmit` pair. _Requirements: 3.2, 3.3_
  - [ ] 8.3 Write Testing Library example tests: shell renders landmarks and mono labels, package table renders fixture rows and filters them, package form submits the expected DTO, job panel shows streamed lines and terminal failure text, doctor view lists each category and the healthy state, and failed binding calls show the error banner. _Requirements: 1.1, 5.1, 6.1, 6.2, 7.1_

- [ ] 9. Integration and smoke
  - [ ] 9.1 Verify `wails dev` end-to-end: bindings load, list/filter calls succeed, and job events reach the SPA console. _Requirements: 8.1, 8.2_
  - [ ] 9.2 Run `wails build`, launch the binary, and smoke-test window paint against the near-black background, `AppStatus()` output, and one dry-run dispatch returning preview lines without host mutations on a fixture manifest. _Requirements: 8.1, 8.2, 4.1, 4.2_
  - [ ] 9.3 Add makefile targets (`desktop-dev`, `desktop-build`, `desktop-test`) and run `go test -race ./cmd/envkit-desktop/...`, `go vet ./...`, and the frontend Vitest suite as the final checkpoint. _Requirements: 8.3_

- [ ] 10. Optional polish
  - [ ] 10.1 Add multi-select checkboxes on the package table for dispatching actions against an explicit label set. _Requirements: 3.1_
  - [ ] 10.2 Add keyboard shortcuts (focus filter bar, dispatch dry-run) with visible focus rings. _Requirements: 9.3_

## Notes

- All backend work happens in `cmd/envkit-desktop` and all frontend work in `desktop/frontend`; existing CLI behavior stays untouched unless the doctor/untrusted-tap helper must move into a shared package, in which case CLI tests keep passing.
- Property tests P1–P5 map one-to-one to the five Correctness Properties in the design document, run with at least 100 generated iterations each, and use a fake `Runner` plus overridden `LookPath` so no host mutations occur during tests; the event `emit` seam is stubbed for stream assertions.
- The design system is implemented exactly as the supplied styleguide dictates: plain CSS custom properties on `:root`, Geist/Geist Mono, lime accent reserved for primary actions/active states/key numbers, cyan/amber/red for logs and status only, focus-visible rings, reduced-motion support, and no additional libraries.
- All user-facing copy currently lives in `desktop/frontend/src/content.ts` as placeholders; replacing it with the real product content the user will supply later touches only that module.

## Task Dependency Graph

```json
{
  "waves": [
    { "id": 0, "tasks": ["1.1", "1.2", "1.3", "2.1", "2.2", "2.3", "2.4"] },
    { "id": 1, "tasks": ["3.1", "3.2", "4.1", "5.1", "6.1", "7.1"] },
    { "id": 2, "tasks": ["3.3", "3.4", "4.2", "5.2", "5.3", "7.2", "7.3"] },
    { "id": 3, "tasks": ["5.4", "5.5", "7.4", "7.5", "7.6", "7.7"] },
    { "id": 4, "tasks": ["7.8", "7.9", "8.1", "8.2"] },
    { "id": 5, "tasks": ["8.3", "9.1", "9.2", "9.3", "10.1", "10.2"] }
  ]
}
```
