# Workflow reliability testing · baseline and design decisions

## Evidence reviewed

The public v0.1.0 tag points to 5e51536. The checksum-verified macOS
arm64 archive ran the reservation fixture. The counter changed to −1
at 25 virtual ms and −2 at 145 ms. The engine succeeded at 160 ms.
The merged baseline (d2ee958) replayed that export and reported a
duplicate with receipts 1 and 2. Four browser checks passed across
desktop and narrow Chromium. Go integration tests exercise SQLite,
lease fencing, late workers, expiry ties and a killed subprocess.

Public main (aaaa1b8) added workspace-free recording comparison.
The separate local branch (68b6673) already had policy checks, bounded
seeded campaigns with witness reduction, stricter store validation and
browser witness links. Both are included in the release branch.
Before this upgrade the trace lacked distinct operation-start evidence.
There was no pinned business report, named qualification matrix with
per-case expectations, or installation-free recorded investigation.

## Product workflows studied

These observations use official walkthroughs and actual interface
screenshots. No hosted accounts or live cluster experiments were used.

| Reference and observed workflow | Application here and remaining gap |
| --- | --- |
| [Temporal walkthrough](https://learn.temporal.io/getting_started/typescript/hello_world_in_typescript/) and [failure screenshot](https://learn.temporal.io/assets/images/timeline_failed-37c1d81d52b050211926a13c64d9e6af.png). The failed activity remains visible alongside workflow context, a pending retry notice and a link to details. [Activities](https://docs.temporal.io/activities) should tolerate retries. [SDK tests](https://docs.temporal.io/develop/java/best-practices/testing-suite) can skip time. | Make retry eligibility and lease expiry explicit, link attempts to effects and keep virtual time separate. Lab replay executes the whole synthetic fixture again. It cannot replay Temporal histories, recover live work or reproduce external activity implementations. |
| [Step Functions execution details](https://docs.aws.amazon.com/step-functions/latest/dg/concepts-view-execution-details.html) and [state table screenshot](https://docs.aws.amazon.com/images/step-functions/latest/dg/images/sm-table-view-timeline-color-codes.png). Selection follows a step between graph and table. Rows pair state and resource with duration. Retry details narrow the event history. [TestState](https://docs.aws.amazon.com/step-functions/latest/dg/test-state-isolation.html) can exercise error handling with mocks. | Use linked rows, evidence, changed settings and a bounded CLI test with explicit expectations. A state graph adds little for sequential steps. The lab has no managed integrations, Map state or redrive. |
| [Chaos Mesh lifecycle](https://chaos-mesh.org/docs/run-a-chaos-experiment/) and [pause screenshot](https://chaos-mesh.org/assets/images/pause-14bca7ea6399b3947f9f30df8fff72c6.png). Named experiments expose type, scheduling, status and actions. [Workflows](https://chaos-mesh.org/docs/next/create-chaos-mesh-workflow/) can combine serial and parallel injections. | Select a named fault profile and explicit attempt. Retain a reproducible definition. There is no meaningful pause for an instant virtual run. Live Kubernetes disruption, schedulers and network access are excluded. |
| [Gosim](https://github.com/jellevandenhooff/gosim) simulates machines, networks and filesystems for Go programs. [Go synctest](https://pkg.go.dev/testing/synctest) provides isolated concurrent tests with fake time. | Use repeated deterministic schedules and independent tests for small state spaces. The scheduler controls modeled jobs only. Host OS scheduling, storage failures and arbitrary application code remain outside its model. |

## Release implications

Treat workflow status, business assertions and experiment qualification
as independent observations. Compare supplied evidence without claiming
verification. Exercise actual process death separately. Start onboarding
with one reproducible example and make the same checks callable in CI.
A passing matrix covers only its configured cases. Synthetic target
behavior cannot establish the guarantees of a production service.
