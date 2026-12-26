# Choosing a workflow property

A version 1 policy contains 1 to 64 uniquely named properties, evaluated in order. A property ID starts with a letter and can contain letters, numbers, dashes and underscores up to 64 characters. See [the reservation policy](../examples/policy.json). Use a distinct operation key for each independent logical intent.

| Kind | Scope | Observations used |
| --- | --- | --- |
| `at-most-one-commit` | A mutating operation key | Two committed receipts for the key prove a violation. One receipt in a terminal run passes. Zero observed receipts leave the result inconclusive. |
| `ack-has-receipt` | A mutating operation key | Every accepted acknowledgment for this key must refer to an existing receipt with the same action, target and key, committed no later than acknowledgment. A retry can legitimately use a receipt from an earlier delivery. No applicable acknowledgment leaves the result inconclusive. |
| `fenced-acks` | All steps | Each accepted acknowledgment must identify the live step attempt, token and worker and arrive before lease expiry. Two active starts for the same step also violate the property. A rejected stale acknowledgment does not advance the engine. |
| `must-complete` | The entire workflow | A succeeded outcome passes. A failed outcome violates. A running or interrupted workflow is inconclusive. |

The default policy applies the first two checks to each distinct mutating operation key. For an assertion-only workflow it selects completion. Add explicit properties to enforce stricter expectations. A failed workflow can satisfy an effect property. An incomplete workflow can already have conclusive evidence of a duplicate.

`wflab check --recording file.json` first reexecutes the pinned scenario. A divergent recording exits 4 before any property evaluation. The ordinary `check` command runs the scenario in empty scratch stores. CLI checks never import a trial into the workspace.

Report identifiers, keys and fault locations come from your scenario. Compact reports omit target values but still require review before sharing. A retained bundle contains full local fixture data and should be stored privately. A completed bundle contains a SHA-256 manifest. Verify its file digests after moving it. A manifest received with an archive provides no independent authentication.

## Use from another application

Spawn `wflab check --policy policy.json -`, write one scenario as JSON to its standard input and collect stdout and the process status. For example, from Python 3:

```python
import json
import subprocess

def check_workflow(binary, policy_path, scenario):
    result = subprocess.run(
        [binary, "check", "--policy", policy_path, "-"],
        input=json.dumps(scenario), text=True, capture_output=True, timeout=30,
    )
    if result.returncode not in (0, 5, 6):
        raise RuntimeError(result.stderr.strip())
    return result.returncode, json.loads(result.stdout)
```

No daemon, network connection or user workspace is needed. The build embeds the scheduler and the SQLite target. Test reports from these actions cannot establish how an uninstrumented external system behaves.

## Additional business properties

Set the scenario's optional `assertions` object to a policy to pin it
in the recording. In the editor enter just its `properties` array.
A CLI `--policy` replaces the evaluation policy for that command.
Replay always verifies the original recorded policy first.

| Kind | Parameters | Pass condition |
| --- | --- | --- |
| `counter` | `target`, integer `expected` | Latest committed value equals expected, starting at zero |
| `record-count` | `target`, nonnegative `expected` | Number of committed appends equals expected |
| `required` / `forbidden` | `key` | At least one / no committed receipts for this operation |
| `consistent-key` | `key` | Observed commits agree on action, target, policy and payload, with no rejected conflicting reuse |
| `max-attempts` | `step`, `expected` from 0 to 5 | Attempt starts do not exceed the limit |
| `terminal` | `state` | Workflow ended in the named state, `succeeded` or `failed` |

For counters and record counts, optional `afterReceipt` selects the
global one-based commit ordinal, inclusive. Omit it or use zero for
the final state. An unreached checkpoint is inconclusive. Key
consistency without a commit is also inconclusive. A rejected conflict
is evidence of inconsistent intent even though the target protected
its first mutation. Pair consistency with `at-most-one-commit` for a
unique receipt per logical intent.
