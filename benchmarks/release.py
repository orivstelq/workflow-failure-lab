"""Measure end-to-end native process latency and per-child peak RSS."""
import argparse
import json
import math
import os
import platform
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path


def measure(argv):
    with tempfile.TemporaryFile() as out:
        start = time.perf_counter_ns()
        with subprocess.Popen(argv, stdout=out) as child:
            _, status, usage = os.wait4(child.pid, 0)
            child.returncode = os.waitstatus_to_exitcode(status)
            if child.returncode:
                raise RuntimeError(f"Command failed with {child.returncode}")
        elapsed = (time.perf_counter_ns() - start) / 1e6
        out.seek(0)
        data = json.load(out)
    return elapsed, usage.ru_maxrss / (1048576 if sys.platform == "darwin" else 1024), data


def series(argv, n, field, expected):
    elapsed, memory = [], []
    for index in range(n + 1):
        ms, rss, result = measure(argv)
        if result[field] != expected:
            raise RuntimeError("Unexpected result")
        if index:
            elapsed.append(ms)
            memory.append(rss)
    return dict(medianMs=round(statistics.median(elapsed), 3),
                p95Ms=round(sorted(elapsed)[math.ceil(.95 * n) - 1], 3),
                peakMiB=round(max(memory), 2))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("binary", type=Path)
    parser.add_argument("--samples", type=int, default=30)
    args = parser.parse_args()
    binary, n = args.binary.resolve(), args.samples
    report = dict(host=platform.platform(), samples=n, version=measure([binary,"version"])[2], workflows=[])
    with tempfile.TemporaryDirectory() as temp:
        root = Path(temp)
        example = measure([binary, "example"])[2]
        for count in (1, 24):
            scenario = dict(example, name=f"Bench {count}", profiles=[], activeProfile="",
                            steps=[dict(example["steps"][0], id=f"op{i}", policy="idempotent") for i in range(count)])
            path = root / "scenario.json"
            path.write_text(json.dumps(scenario))
            stats = series([binary,"check",path], n, "verdict", "passed")
            workspace = root / "store"
            run = measure([binary,"run","--workspace",workspace,path])[2]
            data = subprocess.check_output([binary,"inspect","--workspace",workspace,"--recording",run["id"]])
            rec = root / "recording.json"
            rec.write_bytes(data)
            events = len(json.loads(data)["events"])
            report["workflows"].append(dict(steps=count, virtualMs=run["outcome"]["timeMs"], events=events,
                                            recordingBytes=len(data), check=stats,
                                            endToEndEventsPerSecond=round(events * 1000 / stats["medianMs"]),
                                            replay=series([binary,"replay",rec], n, "verified", True)))
        suite = root / "suite.json"
        suite.write_bytes(subprocess.check_output([binary,"example","--suite"]))
        report["qualification"] = series([binary,"qualify",suite], n, "passed", True)
    print(json.dumps(report, indent=2))


if __name__ == "__main__":
    main()
