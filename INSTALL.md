# Installation and first experiment

Choose the archive matching the machine. The executable includes the
console, SQLite and example generator. No administrator, Go toolchain,
Docker, account or API key is required to run it.

| Platform | Archive |
| --- | --- |
| macOS on Apple silicon | `wflab_v1.0.0_darwin_arm64.tar.gz` |
| Linux on x86-64 | `wflab_v1.0.0_linux_amd64.tar.gz` |

Download your archive and `SHA256SUMS` from the [GitHub release](https://github.com/orivstelq/workflow-failure-lab/releases/tag/v1.0.0).
In an empty download directory, verify before extracting. For macOS use

```sh
archive=wflab_v1.0.0_darwin_arm64.tar.gz
grep -F "  $archive" SHA256SUMS | shasum -a 256 -c - &&
tar -xzf "$archive" && cd "${archive%.tar.gz}" && ./wflab version
```

For Linux use

```sh
archive=wflab_v1.0.0_linux_amd64.tar.gz
grep -F "  $archive" SHA256SUMS | sha256sum -c - &&
tar -xzf "$archive" && cd "${archive%.tar.gz}" && ./wflab version
```

Stop on a checksum error. The checksum verifies the download against
the published manifest. It does not independently authenticate its
publisher. The macOS binary is ad hoc signed, without notarization.
If Gatekeeper blocks it, review the source and checksum before using
the system's per-app approval in Privacy & Security.

Run the suite without creating a workspace.

```sh
./wflab example --suite | ./wflab qualify --text -
./wflab serve --port 0
```

Open the exact URL printed by the server. Select **Experiments**,
**Open reservation example**, then **Save & run**. Inspect the first
receipt. Its worker committed before the crash. After the lease expired,
a retry committed a second stock change. Select **Rerun with edits**,
set the first target policy to **Idempotent**, then **Save copy & run**.
In **Compare**, choose the two runs. The retry now reuses receipt 1.
Verify replay, export either recording or import it from **Recordings**.

## Troubleshooting and rollback

- A port conflict is resolved by using `--port 0`. Use the printed
  IPv4 address. Reload after restarting to get a new browser session.
- Use a current browser supporting JSON source text and raw numeric
  values for exact integer editing. CLI input is also checked by Go.
- A revision conflict means a saved scenario changed. Preserve your
  edits before reopening. Check field paths for invalid identifiers,
  JSON references, retry budgets and unsupported faults.
- Use `--workspace DIR` or `WFLAB_WORKSPACE` for a private local folder.
  The default is the OS user configuration folder under `wflab`.
  Stop writers before backing up the entire folder. A writable open
  can complete SQLite journal recovery and mark abandoned runs incomplete.
  Never replace individual databases or retry interrupted work blindly.
- For rollback keep an untouched pre-upgrade workspace. Stop the new
  executable and use the [previous release](https://github.com/orivstelq/workflow-failure-lab/releases/tag/v0.1.0)
  with that copy. Version 2 recordings require the new executable.
