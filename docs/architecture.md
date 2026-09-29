# Architecture sketch

## Data flow

```text
old Kconfig and .config ----------+
target Kconfig -------------------+
hardware and peripheral history --+--> requirements --> resolver
Gentoo and Portage state ---------+                       |
operator profiles ----------------+                       v
                                                   candidate config
                                                          |
                                                   target Kconfig
                                                          |
                                                          v
                                             .config and audit report
```

## Packages

### `internal/domain`

Stable vocabulary shared by the application: capabilities, evidence,
requirements, desired states, confidence, provenance, conflicts, and decisions.
This package must not know how evidence was collected.

### Planned profile integration

Versioned TOML profiles and inheritance are planned. There is currently no
`internal/profile` package or implemented profile loader.

### `internal/gentooling`

Adapts `github.com/airencracken/gentooling` libraries into Maize's domain
vocabulary. Gentooling provides general Gentoo package data extracted from
Arise: installed packages, effective USE flags, Portage profiles, package
configuration, and ebuild/eclass metadata.

The adapter prevents Gentooling's package model from leaking into the Kconfig
resolver and gives Maize stable contract fixtures while the libraries are
extracted. It is intentionally not a cross-distribution package-provider
interface.

This integration is exclusively in-process Go library use. The package may not
execute `arise`, `equery`, `q`, `portageq`, or any other package-query command.
Missing functionality is implemented and exported by Gentooling, normally by
extracting it from Arise, then consumed by Maize. The architecture test for
this package rejects imports of `os/exec`.

### Planned boot integration

Source-tree discovery is implemented in `internal/kernel`. Complete initramfs,
boot, firmware, and out-of-tree module policy remain planned; there is currently
no `internal/gentoo` package.

### `internal/hardware`

Defines current, historical, and operator-declared hardware evidence with
source and observation-time provenance. Collection and persistence remain
separate so fixtures can exercise resolution without access to host hardware.

### `internal/kernel`

Normalizes symbols and typed configuration states, parses `.config` files, and
indexes the explanatory subset of Kconfig definitions: prompts, help, types,
defaults, dependencies, `select`, `imply`, and source locations. It classifies
semantic differences but delegates expression evaluation, visibility, choices,
and final configuration validation to kernel-provided Kconfig tools.

### `internal/resolve`

Combines requirements, reports contradictions, proposes symbol states, and
retains complete provenance. Resolution is deterministic and transactional: an
error cannot return a partial plan.

### `internal/report`

Produces deterministic human-readable output and versioned JSON. JSON schemas
are public compatibility contracts.

### Kernel command execution

`internal/kernel` runs target Kconfig commands in isolated output directories
and captures resulting changes. Generation preserves the input configuration
and writes a distinct output. Kernel compilation and installation remain
planned work.

## Current implementation boundary

Maize now owns normalized kernel symbols and states, hardware inventory values,
provenance, explanations, strict `.config` parsing, Kconfig definition parsing,
and semantic migration classification.

Gentooling remains the sole owner of package-manager truth. Maize consumes its
consistent installed/configuration/selection snapshot, ordered active-profile
graph, effective USE evaluation, and prospective visibility policy. Maize does
not parse `/etc/portage`, profiles, world files, repository keyword policy, or
ebuild policy itself.

The first application pipeline implements `maize inspect`. It collects current
sysfs devices, discovers or accepts a running/source kernel configuration,
translates reviewed installed-package and recorded-USE rules into
capabilities, resolves them, maps them to curated kernel symbols, and emits
deterministic text or versioned JSON. This pipeline is read-only. Hardware is
reported with provenance but is not yet translated into complete Kconfig
requirements. Target-Kconfig validation is implemented for generation and
migration. Normal generation has seven curated package rules mapped to ten
symbols, plus recovered static installed-package kernel policy. Unavailable
installed linux-info policy blocks generation. A satisfying built-in state is
preserved when a recommendation only requires enabled driver support.

### `cmd/maize`

Defines the CLI and maps commands to application use cases. Business logic does
not live in the CLI package.

## Initial domain rules

- A capability is stable operator intent such as `containers`, `root-ext4`, or
  `intel-wifi`, not a Kconfig symbol.
- Gentooling reports package truth; Maize decides what that truth means for a
  kernel configuration.
- Package-manager access is through Gentooling Go APIs only, never subprocess
  output.
- Requirements from multiple sources accumulate rather than overwrite.
- A required and prohibited state for the same capability is a conflict.
- Stronger evidence may determine a recommendation, but it cannot silently
  override an explicit prohibition.
- Output ordering is stable to support review and reproducible tests.
- Failed resolution returns no decisions.

## Testing strategy

- Unit tests cover validation and individual resolution rules.
- Integration tests cover profile-to-requirement-to-plan flows and kernel tool
  execution using fixtures.
- Property tests exercise order independence, idempotence, and determinism.
- Mutation testing is expected for resolver and validation packages.
- Schema-validation tests protect TOML inputs and JSON output contracts.
- API-contract tests protect exported JSON structures and CLI behavior.
- Atomicity tests prove failed runs leave no partial configuration or report.
- Adversarial tests cover cycles, malformed metadata, oversized inputs,
  duplicate evidence, path traversal, hostile package metadata, and command
  argument boundaries.
- Route-existence tests are not applicable unless Maize later exposes a network
  service; the CLI command tree receives the equivalent coverage.
