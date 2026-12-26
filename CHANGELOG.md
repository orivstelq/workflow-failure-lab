# Changelog

## 1.0.0

- Added named qualification suites, bounded matrices, exact expected violations, business checkpoints and reproducible identifiers.
- Added checks for target values, record counts, duplicate mutations, operation intent, required or forbidden commits, attempts and terminal state. Seeded campaigns can reduce a violating schedule.
- Recorded worker operations, response delivery, timeouts and acknowledgments independently. New recordings pin the scenario digest and findings. Legacy v1 exports retain their original replay path.
- Added verified imports, workspace-free comparison, store identity checks, terminal target reconciliation and stricter JSON and HTTP limits.
- Added a lane-based inspector, linked witnesses, policy comparison, qualification editor and a static demo using replay-verified synthetic recordings.
- Added native smoke checks, SBOMs, dependency notices and a CI example.

### Upgrade notes

The scenario schema remains version 1 with optional additions. The new
scheduler and recording schema are version 2. Older binaries cannot
read the new exports. See [installation and rollback](INSTALL.md).
Interrupted runs retain evidence and cannot be resumed.

## 0.1.0

Original local CLI and embedded console, virtual-time scheduling, SQLite
engine and targets, failure profiles, run comparison and portable replay.
See the [published release](https://github.com/orivstelq/workflow-failure-lab/releases/tag/v0.1.0).
