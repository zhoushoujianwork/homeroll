## User-visible change

<!-- What task does this improve? Link the issue and describe how to reproduce with synthetic data. -->

## Compatibility and safety

<!-- Identify affected APIs, persisted formats, privileges and recovery steps. Mark unrelated items N/A. -->
- [ ] Source scans preserve originals. Downloads and writes retain their approval checks.
- [ ] Public examples, logs, screenshots and fixtures contain no real family data or credentials.
- [ ] Updated the relevant guide and docs index for changed behavior.

## Verification

<!-- See CONTRIBUTING.md. List tested revision, OS, commands and outcomes. Identify any skipped checks. -->
- Documentation and links (`make check-docs`)
- Core and external Go consumer, if affected
- Desktop, end-to-end and plugin checks, if affected
- UI changes only: hidden 1040×680 and 880×620 captures on synthetic data
- Remaining limitations, including simulated vs physical verification
