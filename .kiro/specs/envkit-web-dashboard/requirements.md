# Requirements Document

## Introduction

envkit currently manages developer tools from a `packages.yaml` manifest through a CLI and terminal TUI. This feature adds a desktop application: a Wails v2 app whose Go backend embeds the envkit library directly and whose frontend is a Svelte 5 single-page application rendered in the desktop window. Users can view and filter their manifest, inspect installed status, run install/upgrade/uninstall with live streamed progress, preview runs in dry-run mode, edit the manifest, and review doctor checks without leaving the app. The interface follows the provided precision-dark engineering design system implemented as plain CSS custom properties — no Tailwind, no UI component library — with placeholder content to be replaced by real product copy later.

## Glossary

- **envkit**: the Go manifest engine and CLI in this repository.
- **Manifest**: the `packages.yaml` file declaring the install path and packages.
- **Package**: one tool entry in the manifest (name, provider, version, tags, dependencies, commands).
- **Provider**: a package-manager backend (`brew`, `github`, `go`, …) registered in `envkit/providers`.
- **Status**: whether a package's executable is currently installed on the host.
- **Binding**: a Go method on the Wails application object exposed to the frontend through generated bindings.
- **Event**: a message pushed from the backend to the frontend over the Wails runtime event bus, used for job progress.
- **Job**: a backend record of one dispatched mutating action with lifecycle `queued → running → succeeded | failed`, streamed progress lines, and per-package results.
- **Design system**: the supplied precision-dark styleguide: near-black ground, 1px grid background with radial fade, lime accent (#c8f53c), cyan/amber/red signal colours, Geist and Geist Mono typography, and restrained motion.
- **Desktop app**: the Wails binary produced from `cmd/envkit-desktop` together with the SPA in `desktop/frontend`.
- **Dry-run**: a mode in which the envkit manager logs the commands it would run without executing mutations.

## Requirements

### Requirement 1: Package Listing

**User Story:** As a developer managing my environment, I want to open the desktop app and see every package declared in my manifest together with its installed status, so that I can assess my environment at a glance.

#### Acceptance Criteria

1.1 WHEN the user opens the desktop app's dashboard view, THE desktop app SHALL render one row per package declared in the loaded manifest, displaying label, provider, version, and tags, together with an installed-status indicator derived from the envkit engine.

1.2 WHEN the user opens a package's detail view, THE desktop app SHALL display that package's full manifest fields (dependencies, commands, URL, notes) together with its detected installed version and executable path.

### Requirement 2: Search and Filtering

**User Story:** As a developer with a large manifest, I want to search and filter packages by text, provider, tags, and missing status, so that I can quickly find the packages I care about.

#### Acceptance Criteria

2.1 WHEN the user enters a search query into the dashboard filter bar, THE desktop app SHALL display only the packages whose manifest fields match the query, applying the same matching semantics as the envkit library search helpers.

2.2 WHEN the user selects a provider or tags filter or enables the missing-only toggle, THE desktop app SHALL restrict the displayed packages to those matching the selected provider, declaring any selected tag, or not currently installed, respectively.

2.3 WHEN the user clears all filters, THE desktop app SHALL display every package declared in the manifest.

### Requirement 3: Package Actions with Live Progress

**User Story:** As a developer using the desktop app instead of the terminal, I want to trigger install, upgrade, and uninstall for a filtered or selected set of packages and watch progress stream live, so that I can manage my environment from the app.

#### Acceptance Criteria

3.1 WHEN the user dispatches an install, upgrade, or uninstall action from the dashboard, THE backend SHALL create a job executing that action through the envkit engine on a background goroutine and return the job identifier to the frontend.

3.2 WHILE a dispatched job is running, THE desktop app SHALL display the job's streamed progress lines and state until the job reaches a terminal state, receiving updates through runtime events rather than polling.

3.3 WHEN a dispatched job finishes with per-package failures, THE desktop app SHALL display each failed package label together with its leaf error message.

### Requirement 4: Dry-Run Preview

**User Story:** As a developer cautious about bulk changes, I want to preview the commands an action would run before executing it, so that I can verify intent before anything changes.

#### Acceptance Criteria

4.1 WHERE the dry-run toggle is enabled on a dispatched action, THE backend SHALL execute the action through the envkit manager's dry-run mode and record the commands it would run without performing any host mutations.

4.2 WHERE the dry-run toggle is enabled, THE desktop app SHALL render the previewed commands reported by the resulting job instead of invoking live installation.

### Requirement 5: Manifest Editing

**User Story:** As a manifest maintainer, I want to add, edit, and remove packages from the desktop app, so that I can keep `packages.yaml` current without hand-editing YAML.

#### Acceptance Criteria

5.1 WHEN the user submits the add-package form, THE backend SHALL persist the package to the manifest through the envkit AST-preserving add helper and reject duplicates with a typed error the frontend surfaces.

5.2 WHEN the user edits a package through the dashboard or deletes it from the package detail view, THE backend SHALL persist the change through the envkit upsert and remove helpers respectively.

5.3 WHEN any dashboard-initiated manifest edit completes, THE manifest file SHALL retain its existing comments and the formatting of all untouched entries.

### Requirement 6: Doctor Report

**User Story:** As a developer troubleshooting my environment, I want a doctor view in the desktop app, so that I can see validation errors, unavailable provider CLIs, missing binaries, and untrusted brew taps in one place.

#### Acceptance Criteria

6.1 WHEN the user opens the doctor view, THE desktop app SHALL request a doctor snapshot from the backend and render manifest validation errors, provider CLI availability, missing binaries, and untrusted brew taps in labeled sections.

6.2 WHEN the doctor snapshot reports no issues, THE desktop app SHALL render an explicit healthy state for each labeled section.

### Requirement 7: Error Surfacing

**User Story:** As an app user, I want clear feedback whenever a backend call fails, so that I am never left wondering whether an action succeeded.

#### Acceptance Criteria

7.1 WHEN any frontend backend call fails or returns a typed binding error, THE desktop app SHALL display the error's message in an inline error banner styled with the design system's red signal colour and leave the view in a consistent state.

7.2 WHEN the backend cannot locate a readable manifest at startup, THE desktop app SHALL render a guidance state listing the resolved search paths instead of an empty shell.

### Requirement 8: Desktop Shell

**User Story:** As a developer running the app on my machine, I want a native-feeling desktop window whose backend runs the manifest engine in-process, so that one binary gives me the full experience with no local servers or sockets.

#### Acceptance Criteria

8.1 WHEN the user launches the desktop app binary, THE desktop app SHALL open a window rendering the Svelte SPA against the design system's near-black background colour without an intermediate white flash, sized within the configured minimum and default dimensions.

8.2 WHEN the desktop app runs a release build, THE desktop app SHALL serve the SPA's built assets from embedded resources without any network listener.

8.3 WHEN the user closes the desktop app window, THE desktop app SHALL terminate any running job gracefully and exit without orphaned processes.

### Requirement 9: Design System Fidelity

**User Story:** As a user of an engineering tool, I want the app to follow the provided precision-dark design system exactly, so that it feels calm, exact, and technical.

#### Acceptance Criteria

9.1 THE desktop app SHALL define the styleguide's colour tokens as CSS custom properties on `:root` verbatim (backgrounds, surfaces, borders, text tiers, lime accent and its hover/text-on-accent values, focus ring, and the cyan, amber, and red signal colours) with `color-scheme: dark`, and SHALL apply Geist and Geist Mono typography per the styleguide's per-element rules.

9.2 THE desktop app SHALL reserve the lime accent for primary actions, active states, and key numbers, SHALL render logs and status with the cyan, amber, and red signal colours only, and SHALL lay out the shell with the design system's 1px grid background fading radially from the top plus a soft lime-to-cyan radial glow behind the dashboard overview.

9.3 WHEN any interactive element receives keyboard focus, THE desktop app SHALL show a visible 2px lime focus outline with a 2px offset, maintain at least 44px hit targets, and keep body copy contrast at or above 4.5:1.

9.4 WHERE the operating system reports a reduced-motion preference, THE desktop app SHALL show reveal-animated content immediately without transitions, and otherwise SHALL apply the staggered reveal behaviour defined by the design system.

9.5 WHEN user-facing copy is still placeholder content, THE desktop app SHALL source every label, heading, and description from a single content module so that a later product-copy replacement touches only that module.
