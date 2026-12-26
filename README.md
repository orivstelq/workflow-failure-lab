# Workflow Failure Lab

Reproduce asynchronous workflow failures in a local SQLite fixture. Check whether a retry committed a side effect twice, follow the receipt and reduce a failing fault schedule for a regression test.

This branch contains the 0.2.0 candidate. Build it with Go 1.27.5 using `go build -trimpath -o ./wflab ./cmd/wflab`. A prebuilt archive for this candidate has not been published.

## Install and start

For the earlier release, download the archive for **macOS arm64** or **Linux amd64** and its `SHA256SUMS` from [v0.1.0](https://github.com/orivstelq/workflow-failure-lab/releases/tag/v0.1.0). In the download directory, verify the matching archive and extract it. Use the Linux filename on Linux.

```sh
archive=wflab_v0.1.0_darwin_arm64.tar.gz
grep -F "  $archive" SHA256SUMS | shasum -a 256 -c -
tar -xzf "$archive"
cd "${archive%.tar.gz}"
./wflab serve
```

Open the exact loopback URL printed by `wflab`. The default is `http://127.0.0.1:8765`. An extracted `wflab` is the complete app and runs offline. If macOS blocks the verified binary because of the download quarantine, remove that attribute from the extracted binary with `xattr -d com.apple.quarantine ./wflab`. The macOS archive is ad hoc signed.

## Create, run, and compare

1. Choose **New scenario** in the blank workspace, or **Import JSON** for a scenario file. Add structured input and ordered steps.
2. Give each mutating step a target policy. To see what happens after a commit, add a named fault profile and set **Crash after target commit** on the first attempt of a step with a retry.
3. Save and run. Select a timeline event to see the lease and any related committed target receipts.
4. Change the target policy and run again. **Compare** shows the changed pinned settings, attempts, mutations, and first trace difference. Use **Verify replay** in the browser, or **Export recording** and run `wflab replay recording.json`.

![A worker crash selected in the Warehouse intake run. The timeline shows a committed stock receipt before the lost acknowledgment, a retry, and a second mutation.](docs/run-detail.png)

![Two saved Warehouse intake runs with different target policies. The run with the idempotent policy has one fewer committed mutation.](docs/compare.png)

![A succeeded Warehouse intake run with a violated invariant. The expanded witness links two committed receipts.](docs/screenshots/invariant-review.png)

## Gate a workflow in CI

```sh
./wflab example > scenario.json
./wflab check --policy examples/policy.json scenario.json
./wflab campaign --seed 42 --trials 12 --shrink 24 --output failing-run scenario.json
./wflab replay failing-run/recording.json
```

The supplied stock reservation fixture exits 5 on both checks. It demonstrates a real double mutation in the local target. In the reduced recording, receipts 1 and 2 share the same operation key. Change the stock step to `idempotent` in a copy of the reduced scenario and run `wflab check` again. Use [the campaign guide](docs/campaigns.md) for search budgets and minimization and [the verification guide](docs/verification.md) for storage boundaries. [The policy reference](docs/policy.md) describes what constitutes evidence for each rule. [The CI example](examples/ci.sh) runs with any locally installed binary and writes a bundle to a new directory.

A decision applies to the checked scenario, properties and observed schedules. Actions operate only on the built-in local targets. Ordered steps can depend on prior acknowledged results. Arbitrary task code, external services, independent DAG branches and automatic compensation are outside the executor.

## Actions and failures

| Action | Value JSON | Result available to later steps |
| --- | --- | --- |
| Append JSON record | Any JSON value | `{"index":1}` with the target's one-based record ordinal |
| Increment counter | Signed 64-bit integer delta | `{"value":3}` with the new counter value |
| Assert target value | Expected counter integer, or `{"count":1}` for the expected number of records | `{"value":1}` with the observed value or count |

Counters and record collections start empty in each run. An absent counter reads as zero. Use a JSON Pointer reference such as `{"$ref":"/input/quantity"}` or `{"$ref":"/steps/reserve-stock/value"}` at any position in a step value. Earlier steps must acknowledge before their results can be used.

Choose one named fault profile per run. A rule identifies a step, attempt, and boundary. The available rules are failure before action, crash after commit, response loss, duplicate delivery, and a completion delayed past timeout and retry eligibility. The retry limit counts additional attempts. Backoff is a fixed virtual delay. A late worker can outlive its lease and hold a worker slot. An exhausted step ends the workflow and leaves subsequent steps unstarted.

An idempotent target scopes its operation keys to the run, defaults the key to the step ID, and returns the committed receipt on repeat delivery with identical action, target, and resolved JSON. A changed payload under an existing key fails. A non-idempotent target records each delivery as a separate mutation. The count in the UI comes from committed receipts.

## Storage and replay

```mermaid
flowchart LR
    UI[Loopback browser] --> Core[Validation and virtual-time scheduler]
    CLI[wflab CLI] --> Core
    Core --> Catalog[workspace.db · saved scenarios]
    Core --> Engine[engine.db · leases, events, recording]
    Core --> Target[effects.db · mutations and receipts]
    Engine --> Export[Portable run recording]
    Export --> Replay[Fresh scratch stores and evidence comparison]
```

Each run gets independent engine and target databases. The engine writes a transition and its event in one transaction. The target writes each mutation and receipt in its own transaction. The scheduler executes one logical step at a time and resolves shared timestamps in expiry, completion, and dispatch order, with insertion order within each phase. An acknowledgment uses the active attempt, token, and unexpired lease. Stale work can still commit a target mutation.

The workspace defaults to the OS user config directory under `wflab`. Use `--workspace DIR` or `WFLAB_WORKSPACE` to choose another directory. On writable startup the app marks abandoned in-flight runs **Incomplete** and keeps the evidence both stores retained. Completed runs have a versioned snapshot and portable recording. Replay uses the pinned scenario in temporary SQLite stores and reports the first evidence difference against the recording.

## Headless example

The optional reservation scenario also ships as `reservation.json`. Open it from **Scenarios** or generate a fresh copy and run it.

```sh
./wflab example > scenario.json
./wflab validate scenario.json
./wflab run scenario.json
./wflab list
./wflab inspect --recording RUN_ID > recording.json
./wflab replay recording.json
./wflab compare LEFT_RUN_ID RIGHT_RUN_ID
```

Use `wflab list --scenarios` to find scenario IDs and `wflab run --saved SCENARIO_ID` to run one. Use `wflab inspect RUN_ID` for readable JSON with the run summary and evidence. Commands that read a JSON file accept `-` for standard input. Data commands emit JSON to stdout and errors to stderr. `wflab version` reports the release commit, Go version, and SQLite version and source ID.

| Exit | Meaning |
| --- | --- |
| 0 | Command succeeded |
| 1 | Operational error, such as an inaccessible file or missing run |
| 2 | Invalid CLI arguments, scenario, or recording |
| 3 | The run finished with a terminal workflow failure. The run summary is still written to stdout. |
| 4 | Replay recomputed different evidence. The JSON result identifies the first mismatch. |
| 5 | A property was violated. The report contains the witness. |
| 6 | At least one checked property lacked sufficient evidence, with no witnessed violation. |

## Compare exported recordings

`wflab compare --recordings LEFT.json RIGHT.json` reads two recordings without opening a workspace or creating SQLite stores. Each input can be up to 16 MiB. Use `-` for either input, at most once. The command validates the recording format, engine, pinned scenario, and terminal status, then compares the supplied evidence. To check whether the scenario reproduces that evidence, run `wflab replay` on each recording separately.

From the repository root with Go 1.27.5 and `jq`, run the synthetic reservation scenario in two temporary workspaces. Change only the stock target's policy for the second run.

```sh
CGO_ENABLED=0 go build -trimpath -o dist/wflab ./cmd/wflab
demo=$(mktemp -d)
./dist/wflab example > "$demo/reservation.json"
jq '.steps[0].policy = "idempotent"' "$demo/reservation.json" > "$demo/idempotent.json"

left=$(./dist/wflab run --workspace "$demo/a" "$demo/reservation.json" | jq -er .id)
right=$(./dist/wflab run --workspace "$demo/b" "$demo/idempotent.json" | jq -er .id)
./dist/wflab inspect --workspace "$demo/a" --recording "$left" > "$demo/left.json"
./dist/wflab inspect --workspace "$demo/b" --recording "$right" > "$demo/right.json"
./dist/wflab compare --recordings "$demo/left.json" "$demo/right.json"
```

Both runs succeed. Each attempts `reserve-stock` twice and `record-notification` once. The left run commits three mutations and the right commits two. The policy change appears in `settings`. The first trace difference is `receipts[1]` at 145 ms, when the left retry decrements stock again to −2 and the right retry reports `receipt_reused`.

`leftOutcome` and `rightOutcome` show the recorded outcomes, including virtual time. A comparison exits 0 even when the evidence differs or a workflow failed. Identical recordings have an empty `settings` array and a null `firstTraceDifference`.

## Build and test

Use Go 1.27.5. The binary embeds its browser assets and pins the CGO-free `modernc.org/sqlite` v1.64.0 driver. Both archives report SQLite 3.54.1 with its upstream source ID. [Go patch release](https://go.dev/doc/devel/release#go1.27.5) · [Driver](https://pkg.go.dev/modernc.org/sqlite@v1.64.0) · [SQLite release](https://sqlite.org/releaselog/3_54_1.html)

```sh
go vet ./...
CGO_ENABLED=0 go test ./...
CGO_ENABLED=1 go test -race ./...
go mod verify
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
CGO_ENABLED=0 go build -trimpath -o dist/wflab ./cmd/wflab
npm ci --ignore-scripts
npm exec -- playwright install chromium
npm test
```

The subprocess persistence test kills a helper after its target transaction commits and before the engine records an acknowledgment. It reopens both databases and observes the committed mutation and receipt, the persisted lease, and the missing acknowledgment. It also exercises startup recovery and incomplete-run inspection.

The virtual-time tests model worker failure, response loss, duplicate delivery, lease expiry, and retries under a deterministic event order. They exercise the same SQLite stores and check which target effects those modeled events commit.

## Reproduce the measurements

Run `python3 benchmarks/measure.py /path/to/v0.1.0/wflab /path/to/candidate/wflab --samples 30 --endurance 180`. It exports recordings from the baseline and alternates which binary replays first. Each timing includes process startup and scratch database creation. The final phase repeatedly runs the shipped faulty fixture and checks the report digest. Use synthetic inputs. Raw exports contain the scenario, payloads and results and should stay private unless reviewed.

## Rollback

Keep a copy of a stopped v0.1.0 workspace before adoption. Open a separate copy with the candidate. For rollback, stop the candidate and use the old executable with the untouched workspace. New v0.2.0 workspace files have role-specific headers. Portable v1 terminal recordings retain their existing schema and can be replayed with either executable.
