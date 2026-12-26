# Release verification record

The 1.0.0 branch integrates public main aaaa1b8 and the local campaign
work through 68b6673. The v0.1.0 tag remains at 5e51536. The original
macOS download passed its published checksum. Its synthetic recording
is retained under `internal/lab/testdata` and replayed in tests.

Design revision 1 was approved before interface implementation.
Candidate b498794 passed local macOS arm64 archive installation,
checksum and SBOM checks, CLI exits 0–6, Go vet, module verification,
unit and integration tests, the race detector, govulncheck and npm
audit. Eight Chromium tests passed across desktop and narrow projects,
including axe checks, keyboard operation, live-region markup, 320 px
reflow, project-relative demo navigation and all 14 recorded variants.
Automated checks cannot certify full accessibility.

For final build provenance use the [release checks](https://github.com/orivstelq/workflow-failure-lab/actions/workflows/ci.yml)
on the tagged commit, the [Pages deployment](https://github.com/orivstelq/workflow-failure-lab/actions/workflows/pages.yml)
and the archive's `wflab version`. Publication requires passing native
checks on both platforms and independent verification of the downloads.
The previous release and stopped workspace backups provide rollback.

Final review added rejection of duplicate keys in browser-entered
templates, an exact 64-bit browser round trip and a regression for
expiry by the wrong worker. Ten local browser tests passed after
these changes. [Pull request 2](https://github.com/orivstelq/workflow-failure-lab/pull/2)
records checks for each revision.
