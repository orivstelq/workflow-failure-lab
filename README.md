# Workflow Failure Lab

Test ordered workflows under deterministic faults. Inspect the worker
lease, target receipt and engine acknowledgment separately, then verify
that the business change happened as intended.

[Interactive recorded demo](https://orivstelq.github.io/workflow-failure-lab/demo/) · [Installation](INSTALL.md) · [Releases](https://github.com/orivstelq/workflow-failure-lab/releases) · [Changes](CHANGELOG.md)

## First experiment

Extract the [archive for your platform](INSTALL.md). In that folder run

```sh
./wflab example --suite > suite.json
./wflab qualify --text suite.json
./wflab serve --port 0
```

The nine cases include a successful workflow that changes stock twice.
In **unprotected**, the first attempt commits −1 at 25 virtual ms. Its
response is lost. The lease expires at 100 ms and the retry starts at
120 ms. At 145 ms the second commit brings the counter to −2. The
workflow succeeds at 160 ms. Two assertions fail exactly as predicted,
so this negative control qualifies. The idempotent variant reuses
the original receipt and leaves stock at −1.

Open the printed URL and choose **Qualification** to inspect the
definitions and results. To explore one run, select **Experiments**,
**Open reservation example**, then **Save & run**. This fixture models
a worker crash at the same commit boundary. Follow receipts 1 and 2
from the violated check. Use **Rerun with edits** to switch the first
step to idempotent and **Compare** the two results.

![The inspector links a worker crash to a committed receipt and the lease expiry.](docs/inspector.png)

[Comparison screenshot](docs/compare.png) · [Qualification screenshot](docs/screenshots/qualification.png) · [Phone layout](docs/screenshots/invariant-review-mobile.png)

## CLI

```sh
./wflab example > scenario.json
./wflab validate scenario.json
./wflab run scenario.json
./wflab list
./wflab inspect --recording RUN_ID > recording.json
./wflab replay recording.json
./wflab import recording.json
./wflab compare LEFT_ID RIGHT_ID
./wflab compare --recordings left.json right.json
```

Substitute the IDs printed by `run` or `list`. Use `list --scenarios`
and `run --saved ID` for saved definitions. `inspect ID` includes run
metadata. Use `--workspace DIR` on workspace commands to isolate data.
Input files accept `-` for stdin. Data commands return JSON on stdout
unless `qualify --text` is selected. Errors go to stderr.

| Exit | Meaning |
| --- | --- |
| 0 | Requested operation succeeded |
| 1 | File, workspace or other operational error |
| 2 | Invalid arguments, input or incompatible recording |
| 3 | A persisted run reached terminal failure |
| 4 | Replay diverged during replay, import or recording check |
| 5 | Violated property or unmet qualification expectation |
| 6 | Inconclusive check or campaign without a proven violation |

## CI and investigation

```sh
./wflab qualify suite.json > report.json
./wflab check --policy examples/policy.json scenario.json
./wflab campaign --seed 42 --trials 12 --shrink 24 --output witness scenario.json
./wflab replay witness/recording.json
```

The example check and campaign intentionally exit 5. Run each command
separately when your shell stops on error. Use a new witness directory.
For CI, start from the [workflow example](examples/reliability.yml)
and [suite definition](examples/qualification.json). Use explicit
expectations for negative controls. Review fixture values before
sharing recordings or campaign bundles.

- [Scenario format, scheduler and fault model](docs/semantics.md)
- [Qualification and CI](docs/qualification.md) · [Business properties](docs/policy.md) · [Seeded campaigns](docs/campaigns.md)
- [Storage, interruption and replay](docs/verification.md) · [Security](SECURITY.md)
- [Measurements](docs/performance.md) · [Scope and comparisons](docs/gap-assessment.md)

## Boundaries

This is a local simulator with a CLI and embedded browser application.
It tests modeled steps against independent SQLite stores. It does not
orchestrate production services, execute user code, access external
targets or resume interrupted work. Its virtual clock does not model
wall-clock latency. Passing tests cover only the supplied cases.

## Development

Use Go 1.27.5 and Node 24 for browser tests. No Docker is needed.

```sh
go mod verify
go mod tidy -diff
go vet ./...
CGO_ENABLED=0 go test -count=1 ./...
CGO_ENABLED=1 go test -race -count=1 ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
CGO_ENABLED=0 go build -trimpath -o dist/wflab ./cmd/wflab
npm ci --ignore-scripts
npm exec -- playwright install chromium
npm test
go run ./scripts/site
```

The static build writes only the public files under
`dist/pages/workflow-failure-lab`. Serve its parent directory to test
the project path. The native archives include licenses, dependency
notices and a CycloneDX inventory. See the [license](LICENSE).
