# Requirements Document

## Introduction

envkit currently manages developer tools from a `packages.yaml` manifest through a CLI and terminal TUI. This feature adds a browser dashboard: a SvelteKit + Tailwind CSS + shadcn-svelte web application backed by a small Go HTTP API server that embeds the envkit library. Users can view and filter their manifest, inspect installed status, run install/upgrade/uninstall with live progress, preview runs in dry-run mode, edit the manifest, and review doctor checks — all without leaving the browser. Styling uses the shadcn-svelte default theme with dark mode, since no external styleguide exists.

## Glossary

- **envkit**: the Go manifest engine and CLI in this repository.
- **Manifest**: the `packages.yaml` file declaring the install path and packages.
- **Package**: one tool entry in the manifest (name, provider, version, tags, dependencies, commands).
- **Provider**: a package-manager backend (`brew`, `github`, `go`, …) registered in `envkit/providers`.
- **Status**: whether a package's executable is currently installed on the host.
- **Job**: a server-side record of one dispatched mutating action with lifecycle `queued → running → succeeded | failed`, captured progress lines, and per-package results.
- **API server**: the Go binary in `cmd/envkit-web` exposing `/api/*` over HTTP.
- **Dashboard**: the SvelteKit web application in `web/`.
- **Dry-run**: a mode in which the envkit manager logs the commands it would run without executing mutations.

## Requirements

### Requirement 1: Package Listing

**User Story:** As a developer managing my environment, I want to open the dashboard and see every package declared in my manifest together with its installed status, so that I can assess my environment at a glance.

#### Acceptance Criteria

1.1 WHEN the user opens the dashboard page, THE dashboard SHALL render one row per package declared in the loaded manifest, displaying label, provider, version, and tags, together with an installed-status indicator derived from the envkit engine.

1.2 WHEN the user opens a package's detail page, THE dashboard SHALL display that package's full manifest fields (dependencies, commands, URL, notes) together with its detected installed version and executable path.

### Requirement 2: Search and Filtering

**User Story:** As a developer with a large manifest, I want to search and filter packages by text, provider, tags, and missing status, so that I can quickly find the packages I care about.

#### Acceptance Criteria

2.1 WHEN the user enters a search query into the dashboard filter bar, THE dashboard SHALL display only the packages whose manifest fields match the query, applying the same matching semantics as the envkit library search helpers.

2.2 WHEN the user selects a provider or tags filter or enables the missing-only toggle, THE dashboard SHALL restrict the displayed packages to those matching the selected provider, declaring any selected tag, or not currently installed, respectively.

2.3 WHEN the user clears all filters, THE dashboard SHALL display every package declared in the manifest.

### Requirement 3: Package Actions with Live Progress

**User Story:** As a developer using the dashboard instead of the terminal, I want to trigger install, upgrade, and uninstall for a filtered or selected set of packages and watch progress, so that I can manage my environment from the browser.

#### Acceptance Criteria

3.1 WHEN the user dispatches an install, upgrade, or uninstall action from the dashboard, THE API server SHALL create a job executing that action through the envkit engine and return the job identifier to the dashboard.

3.2 WHILE a dispatched job is running, THE dashboard SHALL poll the job endpoint and display its captured progress lines and state until the job reaches a terminal state.

3.3 WHEN a dispatched job finishes with per-package failures, THE dashboard SHALL display each failed package label together with its leaf error message.

### Requirement 4: Dry-Run Preview

**User Story:** As a developer cautious about bulk changes, I want to preview the commands an action would run before executing it, so that I can verify intent before anything changes.

#### Acceptance Criteria

4.1 WHERE the dry-run toggle is enabled on a dispatched action, THE API server SHALL execute the action through the envkit manager's dry-run mode and record the commands it would run without performing any host mutations.

4.2 WHERE the dry-run toggle is enabled, THE dashboard SHALL render the previewed commands reported by the resulting job instead of invoking live installation.

### Requirement 5: Manifest Editing

**User Story:** As a manifest maintainer, I want to add, edit, and remove packages from the dashboard, so that I can keep `packages.yaml` current without hand-editing YAML.

#### Acceptance Criteria

5.1 WHEN the user submits the add-package form, THE API server SHALL persist the package to the manifest through the envkit AST-preserving add helper and reject duplicates with an error response the dashboard surfaces.

5.2 WHEN the user edits a package through the dashboard or deletes it from the package detail view, THE API server SHALL persist the change through the envkit upsert and remove helpers respectively.

5.3 WHEN any dashboard-initiated manifest edit completes, THE manifest file SHALL retain its existing comments and the formatting of all untouched entries.

### Requirement 6: Doctor Report

**User Story:** As a developer troubleshooting my environment, I want a doctor page in the dashboard, so that I can see validation errors, unavailable provider CLIs, missing binaries, and untrusted brew taps in one place.

#### Acceptance Criteria

6.1 WHEN the user opens the doctor page, THE dashboard SHALL request a doctor snapshot from the API server and render manifest validation errors, provider CLI availability, missing binaries, and untrusted brew taps in labeled sections.

6.2 WHEN the doctor snapshot reports no issues, THE dashboard SHALL render an explicit healthy state for each labeled section.

### Requirement 7: Error Surfacing

**User Story:** As a dashboard user, I want clear feedback whenever an API call fails, so that I am never left wondering whether an action succeeded.

#### Acceptance Criteria

7.1 WHEN any dashboard API request fails or returns an error envelope, THE dashboard SHALL display the envelope's error message to the user through a toast notification and leave the page in a consistent state.

### Requirement 8: API Server Binding and Serving

**User Story:** As a developer running the dashboard on my own machine, I want the API server to be safe to start and to serve the built dashboard, so that a single command gives me the full experience without exposing my machine.

#### Acceptance Criteria

8.1 WHEN the API server starts without an explicit listen address, THE API server SHALL bind to the loopback interface on its default port.

8.2 WHERE a static directory of the built dashboard is provided at server startup, THE API server SHALL serve that directory's built output at the root path alongside the `/api` endpoints.

8.3 WHEN the dashboard runs in development mode, THE dashboard SHALL proxy its `/api` requests to the running API server so that the browser talks only to its own origin.

### Requirement 9: Theming

**User Story:** As a developer working in varying lighting conditions, I want light and dark themes in the dashboard, so that it stays readable.

#### Acceptance Criteria

9.1 WHEN the user toggles the theme, THE dashboard SHALL switch between light and dark shadcn-svelte themes immediately and persist the chosen preference across page reloads.

9.2 WHEN the user has no stored theme preference, THE dashboard SHALL apply the dark theme by default.
