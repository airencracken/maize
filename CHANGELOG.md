# Changelog

## v0.1.0

This first tagged release makes generation preserve a working configuration and
shows the effective changes against that input. It includes the four previously
local commits for Gentooling 0.10.2 adoption, verbose generation summaries,
progress reporting, and quiet mode, then updates the library to 0.11.1.

- Keeps satisfying built-in drivers rather than downgrading them to modules.
- Blocks generation when an installed linux-info package's kernel policy cannot
  be recovered from the matching repository version.
- Enables boolean package requirements correctly and accepts a module result
  when the requirement permits either enabled state.
- Accepts absent symbols for disabled requirements while rejecting absent
  symbols that must be enabled.
- Rejects output paths that alias the input configuration.
- Prints a concise, explained input-to-result diff; verbose mode shows all
  changes and target Kconfig adjustments.
- Adds release version reporting and corrects documentation of implemented
  functionality and remaining build/boot integration work.
