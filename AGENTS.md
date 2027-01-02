# Maize

Help the operator keep a known bootable kernel while trying a new one.

- Start in `internal/app` for commands. Follow evidence from
  `internal/hardware` into `internal/recommend` and `internal/review`.
  Keep reusable device and storage discovery in Gentooling.
- Explain each recommendation with its source. Distinguish observed
  hardware, the running kernel, the selected kernel tree, and the intended
  boot target. A disconnected device may still matter.
- Trace boot dependencies from the root filesystem through storage
  mappings and drivers. Check whether a required module and its firmware
  will be available early enough for the chosen initramfs.
- Test boot changes with disposable trees or guests. Preserve fallback
  entries. Identify the tested firmware, bootloader, root filesystem,
  and initramfs generator when reporting a boot result.
- Keep CLI explanations, JSON, and the optional TUI consistent. Check
  `schemas/`, `completions/maize.bash`, and the man and Info pages under
  `docs/` when a command changes.

## Testing standard

- Add or update tests for every behavior change. For a bug, reproduce it
  with a failing regression test before the fix when practical. Check that
  it fails for the reported reason, then rerun the same test after the fix.
- Test observable results and side effects. Derive expectations from an
  independent example, specification, or invariant. Include a success,
  a meaningful boundary, and a failure where relevant.
- Choose coverage by risk. Use focused unit tests for rules and integration
  tests at the boundaries they cross. For critical guards, try removing or
  inverting the guard in a disposable copy and confirm a test catches it.
  Preserve a minimal reproducer for any property or fuzz failure.
- Never weaken assertions, regenerate expectations blindly, or hide skipped
  or failing checks. Report commands run, passes, failures, blocked checks,
  and material gaps. For docs-only changes, validate affected examples,
  paths, and references. No new behavior tests are needed.

## Choose checks for the change

- **Recommendations.** Pair fixtures differing in one fact, such as a
  missing firmware file or a built-in driver changed to a module. Check
  the recommendation, supporting evidence, and remaining uncertainty.
  Cover hardware absent from the running host but needed at boot.
- **Publishing boot files.** In a disposable tree, interrupt staging or
  replacement. Compare the known-good kernel, initramfs, loader entries,
  and default selection before and after. Confirm no entry points at an
  incomplete image and a retry creates no duplicate entries.
- **Commands.** Exercise command dispatch, failure status, and diagnostics.
  Validate emitted JSON against the matching version in `schemas/`.
  Exercise the same decision in the TUI, including cancellation.
- **Boot claims.** Follow `docs/rehearsal.md` for the affected path.
  Require the Maize handoff followed by the guest health marker. Test a
  negative case such as a missing loader or a missing early driver. Report
  a locked guest separately from a successful boot. Distinguish VM and
  physical hardware results.

Run `make check` for Go, race, TUI, completion, and documentation checks.
It uses mandoc and makeinfo. Build both variants with `make build tui`.
