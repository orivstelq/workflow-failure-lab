# Workspace and recording verification

Use `wflab list --workspace DIR` or `wflab inspect --workspace DIR RUN_ID` to observe an existing workspace. Both commands and `compare` open files read-only. A missing workspace returns an error. A stopped run that still has status `running` remains available for inspection in that state. Starting `serve` or another writable workspace operation recovers abandoned runs after acquiring their directory locks. An active writer retains its lock and continues uninterrupted. If SQLite needs to roll back a hot journal, read-only inspection can fail until writable recovery completes.

## What each check establishes

| Operation | Evidence examined |
| --- | --- |
| List | Catalog entries or engine summaries, including the run directory ID |
| Inspect a running or incomplete run | Pinned scenario, engine summary and events in one engine transaction, plus receipts available in the target transaction |
| Inspect or export a completed run | Stored recording, pinned scenario, summary, ordered engine events, ordered target receipts and target state |
| Replay a portable recording | A new scratch engine and target run from the supplied scenario. Every recorded event, receipt and the final outcome are compared with the recomputed values. |

The engine and target intentionally commit independently. An active observation can include a target mutation awaiting its engine acknowledgment. A terminal run has stopped writing. Inspection checks its cached recording against the persisted streams and checks attempt counts and the terminal event against the summary. It accounts for each increment and append in receipt order and checks the resulting counter values, record ordinals and bytes, and idempotency key entries in the target database. Export returns the original recording bytes after these checks succeed.

A portable recording carries its input scenario, step definitions, arbitrary JSON payloads and target results. Inspect the contents before sharing. A successful replay establishes that the supplied history agrees with the supplied scenario and scheduler version. Comparison with a digest held separately can establish the identity of a specific recording file. Someone able to replace an entire workspace or supply a different internally consistent recording can change the asserted origin.

## Opening existing databases

New databases carry distinct SQLite application IDs for the catalog, engine and target. Both run databases identify the run, which must match its directory name. Legacy version-one databases are accepted with their original table declarations and remain usable without a rewrite. Legacy targets lack a stored run ID. A terminal inspection can detect differing target evidence across a legacy store pair. Two legacy targets with identical observations and state cannot be distinguished by those contents.

The application rejects unknown schemas, future versions and unexpectedly linked database or journal files. It creates new databases in private workspace directories. Keep a workspace on a trusted local filesystem and use WFLab's normal rollback-journal mode. Read-only inspection rejects WAL-mode database headers because SQLite may need to create or update shared memory when opening them. Whole-machine power failure, network filesystems and deliberate changes by another process outside WFLab's locks require separate validation.

## JSON acceptance

Scenario and recording inputs must contain one valid UTF-8 JSON document. Object members must be unique, including nested input and receipt payloads. Typed field names are case-sensitive. Required recording, outcome, event and receipt fields must be present. Zero-valued evidence fields such as virtual time must be explicit, and the events and receipts must be arrays. Optional event fields, legitimately empty receipt lists, and legacy absent profile and fault lists remain supported. Arbitrary JSON values preserve number tokens, including signed 64-bit counter inputs.

## Portable versions

The 16 MiB recording limit applies before decode. New exports use
schema 2 and `wflab-scheduler-v2`. They contain the typed scenario,
its SHA-256 digest, outcome, ordered events, receipts and assertion
findings. Fields are encoded with Go's JSON encoder, preserving number
tokens and sorting map keys. Schema 1 with `wflab-scheduler-v1` uses
the legacy event vocabulary and has no pinned digest or findings.
Current assertions may be evaluated separately on old recordings.
Unknown combinations are refused. Historical receipts are never
assigned new acknowledgment semantics.

`compare --recordings` reads two supplied histories without replaying
them. It shows changed policies separately from the first behavioral
difference. A receipt is ordered before its first referencing event
at equal time. Replay includes receipt policy and returns the first
difference with recorded and observed values under `left` and `right`.
Import first replays in temporary stores and then executes the verified
fixture under its original scheduler into a fresh local run ID. It
does not continue the old execution. Incomplete runs are inspectable
locally and cannot be exported as completed recordings.
