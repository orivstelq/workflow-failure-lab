# Checking and reducing fixture failures

A campaign runs the local SQLite fixture repeatedly with explicit fault rules. Each trial starts with empty engine and target databases. The lab checks the declared policy on the observed events and committed receipts. This can reveal a duplicate target mutation even if the workflow completed successfully.

```sh
wflab example > reservation.json
wflab campaign --seed 71 --trials 12 --shrink 24 --output reservation-evidence reservation.json
```

The reservation example includes a non-idempotent stock update with a fault after its first commit. The campaign exits 5 when it witnesses a property violation. Open `reservation-evidence/report.json` and read `originalFinding` and `finding` for the original and reduced witnesses. Their event and receipt sequence numbers refer to their respective trials. The bundle's `recording.json` is the final reduced trial. Its indexed events and receipts can be inspected offline.

```sh
wflab replay reservation-evidence/recording.json
wflab check --policy reservation-evidence/policy.json reservation-evidence/minimized.json
```

Replay compares the reproduced recording with the saved evidence. A faithfully reproduced defective workflow can pass replay and still fail its policy check. To test a correction, change the stock update's target policy to `idempotent` in a copy of the minimized scenario, keep its operation key and fault schedule, and run the same policy check on that copy.

## Campaign order and seed

Trial 1 uses no active profile. If a profile was selected, trial 2 executes it exactly as supplied. Remaining trials use the versioned `wflab-faults-v1` generator. Each selects one to four distinct step/attempt pairs, bounded by the number available. Rules come from the built-in before-action, duplicate-delivery, late-completion, post-commit crash and lost-response behaviors. A generated late completion has a delay of the timeout plus backoff plus one virtual millisecond. An assertion can receive only faults allowed by its action. Unrelated inactive profiles are omitted in a generated trial, and a generated schedule is shortened if required by the scenario byte limit.

The unsigned 64-bit seed is emitted as a decimal string in JSON. Reproduction by seed requires the same scenario, policy, scheduler, generator and options. The trial list also records explicit schedules. Retain the reduced scenario and recording to reproduce a particular finding independently of future generator changes.

## Verdicts and budgets

- The runner stops at the first violating trial and selects its first violated property in policy order. A campaign passes when every selected property passed in every executed trial. With no violation and insufficient evidence for any selected property, the result is inconclusive. These verdicts describe the schedules actually exercised.
- Reduction removes contiguous groups of active fault rules, then tries single removals. It preserves the scenario inputs, target policies, workers, retries, step definitions and relative order of retained rules. Every accepted removal must reproduce the selected property ID, kind and logical key in fresh stores. The same failure can move to different receipt and event sequence numbers after a removal.
- `oneMinimal: true` means that deleting any one retained rule lost the selected violation, or that no rules remain. The result is a local minimum for this rule-deletion operation. With insufficient reduction budget, the runner still returns the best confirmed witness and `oneMinimal: false`.
- Choose 1–32 search trials and 0–64 reduction evaluations. A violation adds one separately counted fresh confirmation run. The original and reduced recording must reproduce the same selected property, and the final confirmation compares the entire reduced recording before returning it. Cancellation is checked between bounded fixture runs. Scratch stores are closed and removed on ordinary return.
- A confirmed violation exits 5, insufficient observations exit 6, and a passing campaign exits 0. Full bundles contain scenario input, policy and, for violations, the reduced scenario and recording with target data. The compact trial list includes its declared fault rules, workflow outcome status, virtual finish time and policy verdict.
