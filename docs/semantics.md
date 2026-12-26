# Scenario format and execution semantics

The CLI and loopback API share the Go validator, scheduler and SQLite
stores. The browser edits data. It does not schedule jobs. Use
`wflab example` to generate the reservation scenario.

## Inputs

Use version 1, a name of 1–100 bytes, an input object, 1–8 workers,
1–24 ordered steps, up to 12 named profiles and an active profile name.
An empty active name disables injection. Each profile contains at most
40 rules. The whole scenario fits in 64 KiB, with at most 24 nested
levels of input or value data. Step IDs, targets and optional operation
keys start with an ASCII letter and contain up to 40 ASCII letters,
digits, hyphens or underscores. Step IDs must be unique.

| Step field | Contract |
| --- | --- |
| `id`, `target`, `action` | Identifier, local target and one of the actions below |
| `value` | JSON template, up to 8 KiB after reference resolution |
| `policy`, `operationKey` | `idempotent` or `non-idempotent`. An empty key defaults to the step ID. Assertions are read-only. |
| `durationMs`, `timeoutMs` | Integer virtual action time 0–60000 and lease duration 1–60000 |
| `retryLimit`, `backoffMs` | 0–4 additional attempts, with a fixed wait of 0–60000 virtual ms |

`increment` takes a signed 64-bit integer and returns `{"value":n}`.
Counters begin at zero. Overflow rejects the operation before mutation.
`append` stores a JSON value and returns `{"index":n}` starting at one.
`assert` expects an integer counter value or `{"count":n}` for a
collection, and returns the observed value under `value`. A failed
assertion step follows the normal retry policy. Separate business
[assertions](policy.md) observe evidence without affecting scheduling.

Use a single-member object such as `{"$ref":"/input/quantity"}` or
`{"$ref":"/steps/reserve-stock/value"}` inside a template. Escape
pointer components with `~0` and `~1`. Only earlier acknowledged steps
are accessible. A missing result path fails the attempt.

## State transitions

A run starts with a pinned scenario. One logical step is eligible at
a time. Dispatch chooses the lowest free worker slot. A full pool
queues the pending dispatch. A new attempt receives a monotonically
issued lease token and a deadline. At the same virtual millisecond,
expiry precedes completion, then dispatch. Insertion order breaks ties
within a phase. Zero-duration work can complete at dispatch time.

At completion the worker records operation start and calls the target.
A target commit writes a receipt in the same transaction as the change.
A returned response is separate from the engine acknowledgment. The
engine checks worker ownership, step, attempt, token and a strictly
unexpired lease. Settling the lease and its event share a transaction.
Only an accepted acknowledgment advances execution. A target rejection
aborts the attempt. Expiry times it out. Both paths schedule a retry
after backoff or exhaust the step and prevent downstream dispatch.
The scheduler drains late work before recording the terminal event.
Virtual duration includes that drain. Actual start and finish timestamps
are workspace metadata and do not participate in replay.

## Fault rules

Select one rule per step and attempt. Attempt numbers start at one.

| Kind | Boundary | Effect |
| --- | --- | --- |
| `before_action` | `before_action` | Fail at dispatch without touching the target |
| `during_attempt` | `attempt` | Worker fails halfway through the shorter of duration and timeout, rounded down |
| `crash_after_commit` | `after_commit` | Suppress completion after a successful operation, leaving the lease active |
| `lost_response` | `before_ack` | Drop the response and wait for lease expiry |
| `duplicate_delivery` | `dispatch` | Deliver the same operation twice within one attempt, using the first reply |
| `late_completion` | `before_action` | Override completion time with `delayMs` after dispatch, greater than timeout plus backoff and at most 240000 |

A normal completion at the deadline loses the tie and is cancelled.
A delayed worker keeps its slot after expiry and can commit even
after a retry starts. Its stale acknowledgment cannot advance the
workflow. Post-commit faults require mutating actions. A failed target
operation cannot supply a successful response to drop.

Idempotent deliveries share a run-local operation table. The first
commit pins action, target and resolved JSON. A repeat matches sorted
object keys and exact JSON number tokens, then returns that receipt.
A conflicting input is rejected. Non-idempotent delivery bypasses the
table, even when the key matches. Give independent intents distinct
keys. Deduplication does not extend to another run or external system.

These faults are modeled. The separate process-death test terminates
a helper after its real SQLite commit. See [verification](verification.md).
