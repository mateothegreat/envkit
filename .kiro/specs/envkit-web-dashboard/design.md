# Design Document — envkit Desktop Dashboard

## Overview

The envkit desktop dashboard is a native-feeling desktop application for the existing envkit manifest engine. It presents `packages.yaml` contents, live install status, doctor checks, and action progress inside a desktop window. The backend is Go on Wails v2, embedding the envkit library directly (no HTTP layer, no CLI shelling-out). The frontend is a Svelte 5 single-page application (Vite, TypeScript) rendered inside the Wails webview, styled with the provided precision-dark design system implemented as plain CSS custom properties in `app.css` — no Tailwind, no UI component library.

Key decisions:

1. **Wails v2 desktop app, not a web app.** A Go process owns the window and calls the envkit library in-process; the SPA talks to Go through generated Wails bindings (`window.go['app']['App'].*`) instead of HTTP. This keeps the manifest engine, mutation safety, and dry-run logic in one trusted process with no sockets.
2. **Events, not polling.** Mutating actions run as jobs on goroutines; progress lines and per-package results stream to the frontend through the Wails runtime event bus (`EventsEmit("job:<id>", chunk)`), and the frontend subscribes with `EventsOn`. Job state is queryable once for recovery after a window reload.
3. **Manifest edits go through AST-preserving helpers.** Add/edit/remove package bindings wrap `envkit.AddPackage`, `envkit.UpsertPackage`, and `envkit.RemovePackage` so comments and formatting survive.
4. **Design system fidelity over libraries.** The supplied styleguide is implemented as CSS custom properties and small handwritten Svelte components. Tokens live on `:root` in `desktop/frontend/src/app.css`; the lime accent (#c8f53c) is reserved for primary actions, active states, and key numbers; cyan/amber/red appear only in logs and status. The window background is set to `#07080a` at the Wails level so first paint never flashes white.
5. **Content placeholders are explicit.** The styleguide directs that placeholder copy be replaced with real product content later; every user-facing string lives in one `src/content.ts` module so the replacement pass touches a single file.
6. **Dry-run is first-class.** The toolbar's dry-run toggle routes actions through `Manager.DryRun` and the job panel renders the previewed commands.
7. **Landing-page patterns are adapted, not dropped.** The styleguide describes a marketing layout; the desktop app reuses its token set, typography rules, component styling (buttons, pills, mono labels, log lists, tiles), grid background, focus-visible and reduced-motion behaviour, while replacing page sections (hero, FAQ) with dashboard equivalents (overview tiles, doctor report).

## Glossary

- **envkit**: the Go manifest engine and CLI in this repository.
- **Manifest**: the `packages.yaml` file declaring install path and packages.
- **Package**: one tool entry in the manifest (name, provider, version, tags, dependencies, commands).
- **Provider**: a package-manager backend (`brew`, `github`, `go`, …) registered in `envkit/providers`.
- **Status**: whether a package's executable is currently installed, per `Manager.Status`/`Inspect`.
- **Binding**: a Go method on the Wails `App` struct exposed to the frontend through generated bindings.
- **Event**: a message pushed from Go to the SPA over the Wails runtime event bus (used for job progress).
- **Job**: a backend record of one dispatched mutating action with lifecycle `queued → running → succeeded | failed`, streamed progress lines, and per-package results.
- **Design system**: the supplied precision-dark styleguide encoded as CSS custom properties and component rules in this document.
- **Desktop app**: the Wails binary produced from `cmd/envkit-desktop` plus the SPA in `desktop/frontend`.

## Architecture

```mermaid
flowchart TD
  subgraph Window["Wails v2 window (cmd/envkit-desktop)"]
    SPA["Svelte 5 SPA - desktop/frontend"]
    BIND["Wails bindings + event bus"]
    APP["App service (manifest discovery, jobs)"]
    LIB["envkit library - envkit/, envkit/providers"]
  end
  MAN[(packages.yaml)]
  HOST[Host package managers]

  SPA -->|typed method calls| BIND
  BIND --> APP
  APP --> LIB
  APP -->|EventsEmit job progress| SPA
  LIB --> MAN
  LIB --> HOST
```

- `cmd/envkit-desktop/main.go` configures the window (`Width: 1280`, `Height: 820`, `MinWidth: 960`, `MinHeight: 640`, dark `BackgroundColour: #07080a`, `Title: envkit`) and runs `wails.Run` with the SPA's built assets embedded for release builds and proxied to the Vite dev server during `wails dev`.
- Manifest discovery follows the CLI order (`--config`, `ENVKIT_PATH`, upward `.envkit/packages.yaml`, `~/.envkit/packages.yaml`, `~/.config/envkit/packages.yaml`, `./packages.yaml`), resolved once at startup and re-resolved on demand when the user reloads the manifest.
- No network listeners are opened anywhere; the app is entirely local.

## Components and Interfaces

### Go backend (`cmd/envkit-desktop`)

```
cmd/envkit-desktop/
  main.go          # window config, wails.Run, asset embed
  app.go           # App struct + manifest discovery + read bindings
  packages.go      # CRUD bindings (Add/Upsert/Remove)
  actions.go       # Dispatch binding + selection resolution
  jobs.go          # job registry, event emission, dry-run handling
  doctor.go        # doctor snapshot binding
  app_test.go      # unit/property tests for bindings (no window required)
desktop/frontend/  # SPA (see below)
wails.json
```

Binding surface (all JSON-serializable; errors returned as Go `error` surface in the frontend as rejected promises carrying a typed `BindingError`):

```go
type App struct {
    cfgPath string
    provs   map[string]envkit.Provider
    jobs    *jobRegistry
    dryRun  bool // process-level default; per-request field overrides
    emit    func(event string, data ...any) // wails runtime EventsEmit, injectable in tests
}

// app.go — read bindings
func (a *App) AppStatus() (StatusDTO, error)          // manifest path, counts, engine version
func (a *App) ListPackages(f Filter) ([]PackageDTO, error)
func (a *App) GetPackage(label string) (PackageDTO, error)

// packages.go — CRUD bindings
func (a *App) AddPackage(p PackageInput) error          // duplicate → typed ErrPackageExists
func (a *App) UpsertPackage(p PackageInput) error
func (a *App) RemovePackage(label string) error          // absent → typed not-found

// actions.go / jobs.go
type ActionRequest struct {
    Kind        string   `json:"kind"`    // "install" | "upgrade" | "uninstall"
    Labels      []string `json:"labels"`
    Tags        []string `json:"tags"`
    Provider    string   `json:"provider"`
    MissingOnly bool     `json:"missingOnly"`
    DryRun      bool     `json:"dryRun"`
}
func (a *App) Dispatch(req ActionRequest) (JobDTO, error)
func (a *App) GetJob(id string) (JobDTO, error) // unknown id → expired marker, not an error

// doctor.go
func (a *App) Doctor() (DoctorDTO, error)
```

Job execution wraps `envkit.Manager` with `Progress` and `Log` writers that append to the job and call `emit("job:"+id, JobDTO)` throttled to coalesce bursts. Selection resolves through `Config.SelectWithDeps`, then `FilterByTags` when tags are present, then provider/missing filtering via `Manager.Status`, then optional explicit labels, mirroring CLI action semantics. Doctor reuses the validation, provider CLI probing (`LookPath`), `Manager.Inspect` missing-binary checks, and the CLI's untrusted-tap detection helper (moved to a shared package if it is not already importable).

### Svelte SPA (`desktop/frontend`)

```
desktop/frontend/
  index.html                 # fonts preconnect + Geist/Geist Mono with display=swap
  src/
    main.ts
    App.svelte               # shell: header bar, nav, main region, status footer
    app.css                  # all design tokens on :root + base styles
    content.ts               # every user-facing string (placeholder until product copy arrives)
    lib/
      bindings.ts            # typed wrappers over window.go bindings + EventsOn helpers
      types.ts               # PackageDTO, JobDTO, DoctorDTO, Filter, BindingError
      state/
        packages.svelte.ts   # $state store: list, filters, derived filtered view
        jobs.svelte.ts       # $state store: active job, event subscription, terminal handling
      components/
        shell/header.svelte
        shell/nav.svelte
        shell/grid-background.svelte   # 1px grid + radial fade + lime/cyan hero glow
        ui/button.svelte               # primary lime / secondary surface variants
        ui/status-dot.svelte           # glowing lime dot for Active/Live
        ui/mono-label.svelte           # Geist Mono uppercase eyebrow
        packages/package-table.svelte
        packages/filter-bar.svelte
        packages/package-detail.svelte
        packages/package-form.svelte
        jobs/job-panel.svelte          # streaming lines, per-package failures
        doctor/doctor-report.svelte
        dashboard/overview.svelte      # bento-style tiles: stats, timing waterfall, log feed
```

Low-level TypeScript interfaces:

```ts
export interface PackageDTO {
  label: string; name: string; provider: string;
  executable?: string; version: string; tags: string[];
  dependencies: string[]; commands: string[];
  installed: boolean; installedVersion?: string; path?: string;
  url?: string; notes?: string;
}
export interface JobDTO {
  id: string; kind: 'install' | 'upgrade' | 'uninstall';
  state: 'queued' | 'running' | 'succeeded' | 'failed';
  dryRun: boolean; lines: string[];
  results: { label: string; ok: boolean; error?: string }[];
}
export interface DoctorDTO {
  validationErrors: string[];
  providers: { name: string; available: boolean }[];
  missingBinaries: string[];
  untrustedTaps: string[];
}
export interface BindingError { message: string; code: string }

// bindings.ts
export const listPackages: (f: Filter) => Promise<PackageDTO[]>
export const dispatchAction: (req: ActionRequest) => Promise<JobDTO>
export const getJob: (id: string) => Promise<JobDTO>
export function onJobEvent(id: string, cb: (j: JobDTO) => void): () => void
```

Package state uses a pure `applyFilters(pkgs: PackageDTO[], f: Filter): PackageDTO[]` function (kept out of components so it is unit-testable and mirrors `envkit.FilterByTags`/`SearchPackages` semantics).

### Design system implementation (`app.css`)

Implemented exactly as the styleguide specifies, as plain CSS with custom properties and no libraries:

- `:root` carries every token verbatim: backgrounds (`--color-bg #07080a`, `--color-bg-surface #0d0f12`, `--color-bg-sunken #121519`), borders (`#1c2026`, `#262b33`), text (`#eceef1`, `#8b929c`, `#5a616b`), accent (`--color-accent-solid #c8f53c`, hover `#b6e02e`, `--color-text-on-accent #0a0c06`, focus ring lime) and signal colours cyan `#5ad1ff`, amber `#f5c451`, red `#ff5d5d`; `color-scheme: dark`.
- Typography: Geist (300–700) for text, Geist Mono for labels, commands, code, timestamps and uppercase eyebrows, loaded from Google Fonts with preconnect and `display=swap`, `-webkit-font-smoothing: antialiased`. Dashboard headings use the section-heading scale; stat numbers use display-scale numerals in Geist Mono where the styleguide calls for mono numbers.
- Background: a fixed, non-interactive grid layer of 1px lines behind the layout fading radially from the top, plus one soft lime-to-cyan radial glow behind the dashboard's overview area. Decorative layers carry `aria-hidden="true"` and `pointer-events: none`.
- Components: buttons at 44px minimum height, 8px radius, 500 weight at 14px; primary is lime fill with dark text and a soft lime glow shadow, secondary is `bg-surface` with strong border; `:active` scales to 0.97; hover shifts fill one step. Tiles follow the bento recipe (sunken-to-surface vertical gradient, 1px border, 12px radius, 16–18px padding) with mono uppercase label rows and glowing lime status dots for Active/Live. Log lines are colour-coded by level (cyan info, amber warn, red error) with lime reserved for success. Command rows are mono command left, description right, hairline-separated inside one rounded box. The FAQ accordion pattern from the styleguide is repurposed for collapsible doctor sections using native `details/summary` with the rotating plus icon.
- Behaviour: every interactive element gets a `:focus-visible` outline of 2px lime with 2px offset; scroll-reveal is implemented as a small Svelte 5 action using `IntersectionObserver` (rootMargin `0px 0px -10% 0px`, unobserve after reveal) driven by a `data-reveal` attribute and `--i` stagger (60ms per step, capped at 8), applied only when the document has the `js` class; `prefers-reduced-motion` shows content immediately with no transitions. Motion stays short and restrained: fades, small translates, a 300ms drawer slide for the nav panel.
- Accessibility: semantic landmarks (`header`, `nav` with `aria-label`, `main`, `footer`), one `h1`, sequential headings, decorative SVGs `aria-hidden`, icon-only buttons with `aria-label`, 44px touch targets, body copy contrast ≥ 4.5:1 against the token backgrounds.

## Data Models

- **Wire format**: `PackageDTO` is the canonical package shape across list, detail, and form views; Go JSON tags match the field names exactly. `JobDTO`, `DoctorDTO`, and `Filter` follow the same rule so bindings need no translation layer.
- **Manifest model**: unchanged; the backend never writes YAML directly, only through the AST-preserving helpers.
- **Job model**: in-memory only, reset on app restart; unknown job IDs return an explicit expired state so a reloaded window degrades gracefully.
- **Content model**: `src/content.ts` exports typed constants for every label, heading, and description so swapping placeholder copy for real product content is a single-file change.

## Error Handling

- Binding errors carry a machine-readable code (`duplicate`, `not-found`, `invalid-input`, `engine`) plus a flattened leaf message; joined multi-errors are unwrapped recursively using the same flattening the CLI applies so the UI never renders an `errors.Join` blob.
- The frontend renders failures in an inline error banner styled with the red signal token and the amber token for warnings; failed package actions also surface per-package leaf errors inside the job panel.
- Job goroutines never panic the process: each recovers, marks the job `failed`, and records the stack in its lines.
- Missing or unreadable manifests at startup produce a guidance state in the shell (mono eyebrow plus explanation and the resolved search paths) rather than a blank window.

## Testing Strategy

- **Go backend unit tests** (no window needed): call `App` methods directly against temp manifests, asserting listing/filter parity with the library selection helpers, CRUD comment preservation, doctor snapshot shape, and job dispatch reaching terminal states using a fake `Runner` and overridden `LookPath` (the seams `Manager` exposes). A stub `emit` captures event payloads for stream assertions.
- **Property-based tests** (Go, `pgregory.net/rapid`, ≥100 iterations) encode the Correctness Properties below, including round-trip and dry-run safety properties.
- **Frontend unit tests** (Vitest): `applyFilters` behaviour, `content.ts` completeness (every key resolves), bindings wrapper error parsing, and the jobs store's event-subscription lifecycle against a stubbed `EventsOn`.
- **Component/example tests** (Vitest + Testing Library): shell renders header/nav/landmarks, package table renders fixture rows and filters, package form submits the expected DTO, job panel shows streamed lines and terminal failure state, doctor report lists each category and the healthy state, and focus-visible outlines apply via CSS assertions on the token usage.
- **Smoke**: `wails build` succeeds, the binary launches, `AppStatus()` reports the resolved manifest path, and one dry-run dispatch returns preview lines without host mutations on a fixture manifest.

## Correctness Properties

### Property 1: Listing completeness

For every manifest the backend can load, `ListPackages` returns each declared package exactly once, and every returned entry carries provider, label, and tags fields.

**Validates: Requirements 1.1, 1.2**

### Property 2: Filter parity and idempotence

For arbitrary package sets and filter inputs (`q`, `provider`, `tags`, `missing`), backend filtering returns exactly the packages the library helpers (`envkit.SearchPackages`, `envkit.FilterByTags`) select, applying `applyFilters` twice yields the same set as applying it once, and the result is always a subset of the input.

**Validates: Requirements 2.1, 2.2, 2.3**

### Property 3: Manifest edit round-trip

For arbitrary manifests and add/upsert/remove sequences, re-loading the edited manifest yields exactly the expected package set (upserts are idempotent; removing an absent label errors), and non-semantic content (comments, key order outside edited entries) survives byte-for-byte outside the edited region.

**Validates: Requirements 5.1, 5.2, 5.3**

### Property 4: Dry-run performs no mutations

For arbitrary action requests dispatched with `dryRun: true` and a recording fake `Runner`, no mutation-class command (`install`, `upgrade`, `uninstall` subcommands) executes, while status queries still run, and the job records a terminal `succeeded` state with preview lines emitted to the event stream.

**Validates: Requirements 4.1**

### Property 5: Job state machine totality

For any dispatch, the job's observed state sequence starts at `queued`, reaches exactly one terminal state (`succeeded` or `failed`), never leaves a terminal state, and every non-terminal observation is accompanied by at least one emitted progress event.

**Validates: Requirements 3.1, 3.2**
