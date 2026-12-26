# Local performance

Measured on Apple M2, 8 GiB RAM, macOS 27.3 arm64, using the extracted
native archive built from b498794 with Go 1.27.5 and SQLite 3.54.1.
Each series ran once for warm-up, then 30 times sequentially. Latency
is wall time in milliseconds, including process launch, SQLite setup,
execution, JSON output and process exit. The 95th percentile uses
nearest rank. Peak resident memory is the maximum child RSS from
wait4 across the measured samples.

| Workload | Median ms | p95 ms | Peak MiB |
| --- | ---: | ---: | ---: |
| Check 1 step | 10.589 | 12.438 | 12.42 |
| Replay 1 step | 10.265 | 10.654 | 12.52 |
| Check 24 steps | 56.351 | 60.396 | 15.44 |
| Replay 24 steps | 57.748 | 61.870 | 15.88 |
| Qualify 9 cases | 75.097 | 79.632 | 16.95 |

| Steps | Virtual ms | Events | Export bytes | Events/s |
| --- | ---: | ---: | ---: | ---: |
| 1 | 25 | 7 | 1,782 | 661 |
| 24 | 600 | 122 | 31,409 | 2,165 |

Each synthetic increment has a distinct idempotency key and runs for
25 virtual ms. Export bytes include the CLI newline. Event rates divide
engine-stream entries by median end-to-end check latency, excluding
target receipts from the count. Qualification uses the generated
reservation matrix with faults and negative controls. These single-host
numbers do not predict production throughput.

Reproduce from a checkout with
`uv run --no-project python benchmarks/release.py /path/to/wflab --samples 30`.
The separate `benchmarks/measure.py` compares legacy replay using two
installed binaries and supports repeated seeded campaigns.
