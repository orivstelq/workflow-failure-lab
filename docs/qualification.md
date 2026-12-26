# Qualification and CI

Generate a definition with `wflab example --suite > suite.json`.
Run `wflab qualify suite.json` for JSON or add `--text` before the
filename. The [example](../examples/qualification.json) doubles as a
fixture for the CLI and local **Qualification** editor.

A version 1 definition (maximum 256 KiB) has a name, an explicit
`baseline` scenario with no active profile, a `control` expectation
and named `cases` or `matrix` sweeps. The control runs first. Each
case supplies a replacement fault list and `expect`. Optional
`policies` maps step IDs to target policies. Optional `assertions`
replaces the entire business policy for that case.

A sweep expands in the listed order of steps, attempts and fault
kinds. To reach attempt N, earlier attempts receive before-action
failures. A delayed completion uses timeout plus backoff plus 1 ms.
The runner rejects invalid axes, duplicate names and schedules over
32 cases including the control before starting execution. Each case
uses fresh engine and target databases. For seeded search and
reduction use [campaign](campaigns.md).

Every expectation specifies `workflow` and optionally `violations`,
the exact property IDs that must fail. All remaining properties must
pass. An unobserved fault or inconclusive check fails qualification.
A workflow that fails without touching the target can therefore pass
a negative test. To require safe retries in a real regression job,
omit expected violations for the policies under test.

JSON carries a SHA-256 suite ID over the scheduler identifier and
typed definition, plus a digest per expanded scenario. Preserve the
input with the report. Reports include selected schedules, missing
faults, attempts, commits, virtual time, outcome and findings. Event
and receipt references are local to each case. Definition order is
significant. These identifiers are reproducibility aids, not signatures.

Copy [the Actions example](../examples/reliability.yml) into a workflow
and store the suite under `examples/qualification.json`. The example
uses the public Linux binary and verifies its published checksum.
The repository's own CI tests the same suite against the candidate
binary before release.
