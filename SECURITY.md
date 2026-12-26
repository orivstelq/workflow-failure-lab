# Security policy

Report a suspected security issue privately to the repository owner.
Use GitHub's private vulnerability reporting option if available.
Include version, OS, expected behavior and a minimal synthetic example.
Do not post sensitive evidence, credentials or real databases publicly.
Fixes target the latest stable release.

## Trust boundaries

- The HTTP server listens on IPv4 loopback. It checks the exact Host,
  Origin and cross-site request metadata. JSON writes need the session
  token and same-origin requests. A restrictive content policy and
  no-store responses protect the browser. Never expose it via a proxy.
  A local process can request its own token. Use a trusted single-user
  machine and avoid shared writable directories.
- The scenario language permits bounded local actions only. Identifiers
  do not select files. Import accepts a JSON document, never database
  files, remote URLs or code. Execution, qualification, import and
  replay share four server slots. Use CLI jobs with timeouts for larger
  batches. History grows on disk with every saved run.
- Workspaces require private ownership controls. The app checks file
  type, link count, database role, schema and run identity. SQLite uses
  parameter binding, rollback journals and independent transactions.
  A hostile process with filesystem access is outside this boundary.
- Inputs, results and receipts may include sensitive material. Exports,
  CLI reports and workspaces are unencrypted. Use synthetic data and
  review all files before sharing. Browser errors and local command
  errors can identify fields and paths. No runtime telemetry is required.
- The public demo uses synthetic fixtures only. It makes no calls to
  a local server. Standard hosting access logs are controlled by GitHub.
