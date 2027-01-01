# OmaNest Hub

[Full OmaNest plan](PLAN.md) · Release 1 scope, architecture, rollout and acceptance tests.

A local development server for OmaNest, an independent parental control project for Omarchy. Set up profiles, assign multiple children to one computer and test the device protocol. Built with Go, SQLite and embedded browser assets.

**This is a server preview, not a working parental control system.** No Omarchy agent, installer, authenticated OS account mapping or on-device enforcement is included. Local parent approval of asserted numeric UIDs is available below; it does not authenticate accounts. Acknowledgement is a test client’s report, not proof of enforcement. Use fictional data.

## Start with Docker Compose

From this directory on a host running Linux containers:

```sh
docker compose up -d --build
docker compose exec hub /hub key
```

Open `http://127.0.0.1:8787` on that computer. For an unclaimed preview, paste the parent key into the unlock form, not a URL, issue or chat. After local claim, only a session from `hub login` unlocks the dashboard; see below. If startup is still in progress, wait for `GET /healthz` to return 200. To change the host port, set `OMANEST_PORT` before starting Compose.

1. Add a child. Set a daily allowance in minutes, a desktop layout and explicit app IDs and hostnames. Empty lists mean no entries allowed. These are desired rules only.
2. Add a computer, select one or more profiles and save. A profile edit updates the desired revision of each assigned computer.
3. Use **Create invitation** to pair a local API test client. Refresh to see the last acknowledged revision. Revoke the device to invalidate its token; this cannot recall data already downloaded.
4. Use **Lock** to clear the browser page. The bearer credential is kept in page memory, not local storage. Locking does not revoke it; after claim, use `hub logout` to revoke the session.

Stop with `docker compose down`. The named volume preserves the database; do not remove it unless you intend to erase all data. Run one Hub process per database. Protect the volume and all backups: the parent key is stored in the database and anyone with Docker access can retrieve it. Device tokens and invitations are stored as digests.

**Keep this preview on loopback.** It uses HTTP and bearer secrets, without TLS or separate parent accounts. Do not publish the port on your LAN or the internet. Only run it on a trusted development machine, isolated from untrusted containers. Hardened network access and signed installers are future work.

Hub startup secures an owned data directory to `0700` and its database to `0600` before opening SQLite, including existing Docker volumes. New databases are created with mode `0600`. Symlinks, multiply linked files, unowned storage and untrusted writable ancestors are rejected. The sole symlink exception is macOS's root-owned `/var` → `/private/var` system alias under a protected root directory; every canonical storage ancestor is still checked. Existing keys and household state are preserved. Storage initialization requires Linux or macOS filesystem permissions.

## Local parent claim and sessions (preview)

Claim, login and logout are **CLI-only**, using the trusted operator's access to the private database. `/api/claim`, `/api/login` and `/api/logout` always return 403, including to loopback peers. A host loopback-published Docker port does not make `RemoteAddr` inside the container loopback. Neither `Host` nor forwarding headers establish a local identity. There is no browser setup/login endpoint, proxy trust configuration, password account or TLS in this slice.

With a local binary, point every command at the same data directory:

```sh
export OMANEST_DATA=/path/to/private/data
hub setup-code | hub claim America/New_York
hub key | hub login
```

For an already-running Compose preview, the equivalent commands are:

```sh
docker compose exec -T hub /hub setup-code | docker compose exec -T hub /hub claim America/New_York
docker compose exec -T hub /hub key | docker compose exec -T hub /hub login
```

The first pipeline transfers a setup code directly to claim. The second supplies the preserved parent key to `hub login` via stdin and prints a **secret session token** for the existing dashboard key field or parent API bearer header. Both Compose commands execute inside the private container; the pipe runs on the trusted host (the scratch image has no shell). Use these only on a trusted local terminal, without shell tracing or output capture into logs. CLI commands start no HTTP listener and make no network requests themselves. The Compose examples are instructions, not evidence of a tested Docker deployment.

| Command | Input and behavior |
| --- | --- |
| `hub setup-code` | Prints a random code valid for 10 minutes; replaces any unused code. Refuses an already-claimed household. |
| `hub claim <time-zone>` | Reads the code from stdin through EOF. Atomically consumes it and sets the household time zone once. Accepts a valid IANA name such as `America/New_York` or explicit `UTC`; rejects missing, invalid and machine-dependent `Local`. Prints nothing. |
| `hub login` | After claim, reads the existing parent key from stdin and prints a new eight-hour bearer session. Only one session is active; login replaces the previous one. |
| `hub logout` | Reads the active session from stdin and revokes it. Prints nothing. Wrong, expired or replayed credentials fail. |

Pipe credentials or redirect a private input file into these commands; never put secrets in arguments, environment variables, URLs or shell history. Each input is exactly one credential with an optional line ending. Errors are generic and do not echo inputs. Setup codes and sessions are stored as digests. Session expiry uses the Hub's wall clock, so this preview assumes a trusted host clock.

For logout, keep the **session printed by login**, not the parent key. One way to keep it privately, in a Bash or Zsh terminal with tracing disabled, is:

```sh
set +x
umask 077
session_dir=$(mktemp -d "${TMPDIR:-/tmp}/omanest-session.XXXXXXXX")
hub key | hub login > "$session_dir/bearer"
cat "$session_dir/bearer"
# Paste that output into the dashboard. Later, revoke that same session:
hub logout < "$session_dir/bearer" && rm -f "$session_dir/bearer" && rmdir "$session_dir"
unset session_dir
```

The directory is private and the file is mode `0600`; only its path enters shell history. Do not run this in a recorded/shared terminal or copy its output into logs. For Compose, replace the login pipeline with `docker compose exec -T hub /hub key | docker compose exec -T hub /hub login > "$session_dir/bearer"`, and the logout command with `docker compose exec -T hub /hub logout < "$session_dir/bearer"`. Keep the private file until logout succeeds; deleting it or locking the dashboard does not revoke the bearer. A fresh login replaces any earlier session if that file is lost. These are operator instructions, not evidence of a tested Compose deployment.

The additive `parent_access` table preserves the legacy parent key and the exact household state blob. The HTTP transition is tied to persisted claim state:

- **Unclaimed (`time_zone` empty):** the legacy key still authorizes parent HTTP routes for backwards-compatible preview use. Issuing a setup code does not change this.
- **Successfully claimed (`time_zone` set):** only the current, unexpired session bearer authorizes parent HTTP routes. The old key receives 401 over HTTP, including after restart, session expiry or logout. A dashboard still holding the old key must unlock with a session. There is no fallback to the old network bearer.
- **Trusted local login:** `hub key | hub login` still works through stdin against the private database. Login mints an eight-hour session and replaces the previous session; logout revokes that session. Claim, replacement and revocation survive restart of the current database, but not rollback to an older backup (see the production blocker below).

All parent routes recheck authorization after reading the body and acquiring the handler lock, inside the same SQLite transaction used for household state. Parent `GET /api/state` reads both state and `timeZone` through that transaction and completes it before sending household data. Tests pause GET after its early authorization check, commit claim, logout or session replacement through an independent CLI database connection, then resume: all six cases across DELETE and WAL journal modes return 401 with only an error body. Additional tests verify a shared authorization/state/time-zone snapshot and error-only responses for a busy database or cancellation before the transaction or after its authorization check. In WAL mode, a transition committed after the read snapshot begins can coexist with a successful GET of that already-authorized snapshot; a subsequent request observes the transition.

For parent POST requests, a concurrent CLI claim, logout or session replacement cannot commit and then be followed by a successful mutation authorized from the older database snapshot. SQLite lock, snapshot and commit failures reject the request without saving changes; the server does not retry a stale authorization decision. Enrollment and device acknowledgements also transact their household reads and writes, preventing them from overwriting an independent parent change from a stale snapshot. Their existing request and response formats are unchanged.

Losing a copied key does not require erasing the household: a trusted local operator with access to the existing database can retrieve it with `hub key`. Losing both database access and the key leaves no supported login/recovery path; losing the database without a backup loses household data too. A leaked key remains sensitive: before claim it grants HTTP access, and after claim it remains the CLI login secret. Anyone with access to the private volume, backups or Docker can retrieve it and mint sessions. Logout does not rotate this stored key. Protect those resources; there is no key-rotation command or production recovery mechanism here.

This remains a local preview, not production password authentication or recovery: it relies on trusted local database access, stores a retrievable key, and provides no separate parent password accounts, password reset or recovery kit. Existing households expose an empty `timeZone` in parent `GET /api/state` until claimed. The stored time zone is metadata only: there is no time-zone edit UI, schedule enforcement or device-policy format change. The dashboard's **Lock** button clears page memory; use the CLI to revoke a session.

Keep the existing loopback publication and trusted-container restrictions. HTTP parent API requests still use bearer credentials. This work does not enable LAN access, HTTPS onboarding, recovery kits or production parent accounts; those Stage 1/network gates remain open.

## Local parent-approved UID assignments (#240 preview)

A trusted local operator can approve a complete set of `(device ID, asserted numeric UID, assigned profile ID)` mappings. **The Hub cannot verify that a UID exists, belongs to a non-admin account, or still identifies the same OS account. A UID here is only an asserted numeric value until a protected client authenticates it.** There is no client service integration, OS privilege check, session authentication or enforcement. The sibling client's prospective account-binding types are not constructed from this preview.

All three commands require the existing database, a claimed household (`time_zone` set), and the preserved parent key **only through stdin**. A dashboard session or device token cannot authorize them. Run the local binary on a trusted terminal with shell tracing disabled. The commands open no listener and make no network requests. Use the same `OMANEST_DATA` directory as the Hub. Never put the key in arguments, environment variables, URLs, logs or shell history. Inspection prints household mapping data: keep that output private too.

| Command | Behavior |
| --- | --- |
| `hub bindings-inspect <device-id>` | Prints one JSON snapshot containing only that device's complete current approvals and current revisions. Requires an existing device; also works for a revoked device, returning no current approvals. |
| `hub bindings-approve <device-id> <policy-revision> <expected-approval-revision> <uid> <profile-id> <profile-revision> [<uid> <profile-id> <profile-revision> ...]` | Atomically replaces the device's entire approval set with 1–100 mappings. Omitted mappings are removed. Requires current enrollment, the exact current device policy revision, and each profile's exact current revision and membership in that device's assigned profiles. Prints nothing. |
| `hub bindings-revoke <device-id> <expected-approval-revision>` | Atomically removes all approvals for that device and advances its approval revision. Works even after device revocation or a policy edit. Prints nothing. To remove only one mapping, approve the complete remaining set instead. |

For example, with fictional data and tracing disabled:

```sh
# device_id and profile_id are nonsecret opaque IDs from the parent dashboard/API.
# Replace the example revisions with the currently inspected values.
hub key | hub bindings-inspect "$device_id"
hub key | hub bindings-approve "$device_id" 1 0 1001 "$profile_id" 1
hub key | hub bindings-inspect "$device_id"
hub key | hub bindings-revoke "$device_id" 1
```

Use `policyRevision` and `approvalRevision` from inspection; obtain each profile revision from the existing parent state. Revision `0` means no approval has yet been stored. Commands reject stale input, including a competing parent's approval/revocation, rather than merging or retrying it. UIDs must be canonical decimal integers from `1` through `4294967295`; this is a numeric wire bound, **not** a claim that every value is a valid OS login. Revisions use canonical decimal integers up to `9007199254740991`, with positive policy/profile revisions. Duplicate UIDs or duplicate profile IDs within one device are rejected. Different devices may reuse the same numeric UID or profile. Unknown devices, missing/unassigned profiles, incomplete argument triples, extra arguments and invalid credentials fail without echoing input.

The additive `uid_approvals` table lives in the same protected SQLite database; migration preserves household bytes, the parent key and parent access data. Approvals pin the exact device policy revision, each profile revision, and the current enrollment token digest internally. Every successful edit of that device or any assigned profile invalidates its entire approval set, even a name-only edit. Device revocation invalidates it too; re-enrollment does not reactivate it. Inspect, review and explicitly approve again. Unrelated devices retain their approvals. An invalidated set keeps a revision tombstone and returns `approved: false` with `assignments: []`; stale rows are never presented as usable approvals. SQLite transactions fence independent CLI and HTTP writers and commit invalidation with policy/device changes. Busy databases and stale write snapshots fail without automatic retry; inspect fresh state before retrying manually.

An enrolled device may use **`GET /api/uid-approvals`** with its own device bearer token. It takes no query parameters or device ID and returns the same snapshot shape as local inspection:

```json
{"snapshotVersion":1,"deviceId":"synthetic-device","policyRevision":1,"approvalRevision":1,"approved":true,"assignments":[{"uid":1001,"profileId":"synthetic-profile","profileRevision":1}]}
```

This is the complete set for that authenticated device, not a delta. `policyRevision` is the current device revision; `approvalRevision` changes on approval, explicit revocation, or invalidation of an active set. It is independent of `snapshotVersion` and schema-1 policy revisions. No approval history or sibling device mapping is returned. Parent keys/sessions are rejected here. Non-GET methods return 405; `/api/bindings-approve` and `/api/bindings-revoke` always return 403. No HTTP route accepts assignment input or grants approvals; existing parent policy/device edits can only invalidate them. Authentication, enrollment, claim, policy and approval reads share one SQLite snapshot, completed before response data is emitted. A read overlapping a later committed change can return its already-authorized snapshot; the next request sees the change. `Cache-Control: no-store` does not recall downloaded data.

`TestBindingsGETOverlappingDeviceTransition` characterizes that boundary deterministically in WAL mode: after SQLite has read GET's household row, an independent Hub connection commits device revocation, or revocation followed by re-enrollment with a replacement token, before GET reads approvals. The overlapping GET returns 200 with exactly the old token's complete, previously authorized device snapshot, including its old approval revision. It does not mix in the later tombstone or sibling mappings. A subsequent GET with the old token returns an error-only 401; the replacement token receives 200 with `approved: false`, empty assignments and the invalidation revision. The sibling's exact approval snapshot remains unchanged. This is snapshot consistency, not a guarantee that revocation cancels an already-started read or recalls its response.

`TestBindingsMigrationFromPrevious236Copy` archives the actual #236 source commit `bd5b06e7944572d9e1b501bfbecf6083b5dc4f0a`, generates two fictional enrolled devices and a claimed household using that implementation, closes it and makes an offline backup. The current code opens a separate byte-for-byte copy and must preserve the exact parent key, household bytes and all parent-access values while creating an empty `uid_approvals` table. Local inspection grants neither device approvals; subsequent re-enrollment and device GET still grant none. No database or credentials are checked in. The historical helper runs in an owned random directory under `~/.hermes/cache/scratch` with a 120-second bound. This test requires the pinned Git history and Go; source-only exports (including the Docker build context) and shallow checkouts without that commit explicitly skip it, without fetching anything. Run it from a checkout containing that commit to verify historical migration. The older table-drop simulation has been removed.

**This unsigned HTTP response is not authentic on an untrusted network.** It supplies neither protected client provenance nor durable anti-rollback history. `/api/policy` remains schema 1 without UID mappings. No client transport/service adapter, TLS, account provisioning, admin detection, UID-reuse protection, offline enforcement or durable freshness anchor is implemented. Keep the preview on loopback.

**UNRESOLVED PRODUCTION BLOCKER inherited from #236: whole-database backup restore rolls back assignments, approval revisions and revocations too.** An old backup can restore a replaced UID mapping, a revoked approval, an old policy and a revoked device token together. The tombstone prevents supported edits followed by a household-state-only rollback from resurrecting approvals while the current approval table remains intact; it is not an external freshness anchor. Do not use this preview in production or treat a restored database as honoring later revocations. `TestBindingsRestoreRollbackProductionBlocker` uses actual offline backups and isolated restored copies to demonstrate all four cases. A passing test confirms this vulnerability. No restore fix or fake database-only durable anchor has been added.

## Offline local backup

Stop the Hub before backing up. On a trusted Linux or macOS host with a local filesystem, use the local `hub` binary and the existing data directory:

```sh
mkdir -m 700 "$HOME/omanest-backups"
OMANEST_DATA=/path/to/existing/data hub backup "$HOME/omanest-backups/hub-backup.db"
```

The command uses a SQLite-native snapshot, starts no HTTP server and makes no network requests. It requires an existing Hub database and an existing destination parent directory owned by the current user with mode `0700`, under trusted ancestors. It does not create directories or change their permissions. Use a local filesystem supporting Unix permissions and hard links. On macOS, ACL access grants and unrecognized ACL entries are rejected; deny-only entries with named user/group principals or canonical UUID principals are accepted. The system `/bin/ls` must be available. Unsupported platforms or filesystem operations fail closed. Existing destinations, including symlinks, are never overwritten; choose a new filename each time. A successful backup is a `0600` file; temporary snapshot files are removed on failure.

**The backup is unencrypted and contains the parent key and household data. Protect it as a secret.** Keep it out of repositories, logs, issues and shared or cloud-synced directories. This is a local preview backup command, not a production recovery flow. Restoration is tested using isolated temporary copies; there is no restore CLI, encrypted backup CLI or recovery kit yet. The preview remains loopback-only.

The [encrypted backup and isolated clean-host recovery design](docs/encrypted-backup-design.md)
records Mark's approved direction: recover reviewed data under new trust, use an
offline age X25519 identity with two separately protected offline copies and no
escrow, and keep recovery isolated and inspect-only before explicit parent
re-claim, new credentials, fresh device enrollment, UID approvals and policy
review. There is no external freshness service in version one and no one-click
restore/start. Mark has approved private plaintext SQLite staging on an encrypted
disposable local volume **for synthetic local preview only**, accepting crash and
snapshot remnants. Test-only code now exercises native SQLite staging, bounded
age X25519 streaming, no-clobber publication and exact fictional-byte validation
in private quarantine. It never opens decrypted SQLite or starts the Hub. Real
household data, production export/restore, secure deletion, merge, deployment and
automatic activation remain unauthorized. Production host/quarantine and format
gates remain open. The plaintext backup command is unchanged. Encryption does
not prevent replay of an old valid backup or preserve later revocations.

**UNRESOLVED PRODUCTION BLOCKER — database restore rollback is not protected. Restoring an old database without `parent_access` re-enables the legacy HTTP parent bearer. Restoring a snapshot containing a still-unexpired session can reverse logout or session replacement and make that bearer valid again. Restart persistence is not backup rollback protection. Do not use this preview in production or serve a restored database as though later revocations still apply.**

`TestParentRestoreRollbackProductionBlocker` reproduces all three cases using actual backup files restored into separate temporary directories, preserving the old household bytes. Its passing result confirms the vulnerability, not a security guarantee. A database-only flag or revision rolls back with the backup. Rejecting every database without `parent_access` would also reject legitimate unclaimed legacy households; clearing sessions whenever any CLI opens the database would break the current login/logout flow. The #239 direction now selects data recovery with explicit new trust instead of requiring an external freshness service for the first version. The exact import, re-claim, storage and interruption-handling contracts remain open. Re-claim would not certify that recovered settings are current or protect an operator who starts an old database directly. No freshness anchor, encrypted recovery or restore protection is implemented here; these rollback tests remain unchanged.

Success requires syncing the snapshot bytes, publishing without overwriting, removing the temporary name and syncing the parent directory. If finalization fails after publication, the command reports failure and retains the destination with uncertain crash durability. Preserve that file and retry with a new destination filename.

## Local API

The [local-only v2 trust and pairing contract](docs/local-pairing-v2.md) records
the #237 server tests and their limits. Its in-process TLS fixture does not enable
HTTPS in the Hub or change the loopback HTTP preview or schema-1 policy.

Use JSON bodies and `Authorization: Bearer <credential>` for parent calls: the legacy key only while unclaimed, or a valid unexpired session after claim. The old key cannot authorize any parent HTTP route once claimed. Device calls require the device token instead. Do not log credentials.

| Method and path | Access | Behavior |
| --- | --- | --- |
| `GET /api/state` | Parent | Profiles, assignments, pairing and acknowledgement state, plus `timeZone` (empty until locally claimed) |
| `POST /api/profiles` | Parent | `name`, `dailyMinutes` (1–1440), `layout` (`guided` or `standard`), `paused`, `allowedApps` and `allowedHosts` arrays |
| `POST /api/devices` | Parent | `name` and nonempty `profileIds` array |
| `POST /api/invite` | Parent | Send device `id`; returns a single-use `invite` valid for 10 minutes. Replaces prior unused invitation. |
| `POST /api/enroll` | Invitation | Send `invite` without bearer header; receive `deviceId` and `token` once. Treat the invitation like a password. |
| `GET /api/policy` | Device | Current `schemaVersion`, `deviceId`, `revision` and assigned `profiles` only |
| `GET /api/uid-approvals` | Device, claimed household | Separate read-only UID approval preview for the authenticated device; no query parameters, no schema-1 change, no network authenticity guarantee |
| `POST /api/ack` | Device | Send `revision` after applying the policy. On 409 fetch the newest policy. |
| `POST /api/revoke` | Parent | Send device `id` to invalidate its invitation or token |

To edit, include the existing `id` and current `revision` with the full writable fields. A stale edit returns 409. The client should fetch the latest snapshot on reconnect instead of replaying old pause commands. Device revision numbers are independent of profile revision numbers.

## Fizzy #238: approved-only website-mode wire preview

`GET /api/policy?format=website-mode-v1` uses the same device bearer authentication
and assigned-profile snapshot as plain `/api/policy`. It returns this additive
JSON envelope (the abbreviated policy below is illustrative):

```json
{"wireVersion":1,"websiteMode":"approved-only","policy":{"schemaVersion":1,"deviceId":"synthetic-device","revision":3,"profiles":[]}}
```

The actual `policy` contains the device's complete assigned profiles. `wireVersion`
versions this envelope; `policy.schemaVersion` versions the existing policy shape;
`policy.revision` and each profile's `revision` count edits. None are interchangeable.
The single supported mode, `approved-only`, applies to each profile's existing
`allowedHosts` list. An empty list means no approved host entries. Host entries
are lowercase hostnames, not URLs, wildcards or a blocklist. This preview records
desired rules only. Host/subdomain matching, redirect checks and managed-browser
enforcement are not implemented or verified here.

Compatibility boundary: plain `/api/policy` retains its exact schema-1 field set.
The new envelope is an opt-in, read-only projection; initialization and reads do
not migrate or rewrite household data, revisions, approvals or credentials. Parent
profile edits still accept `allowedHosts`; they reject `websiteMode` as unknown.
Negotiated policy requests with any query other than the exact selector above
return 400, including an extra supplied device ID. Legacy requests without a
`format` selector still ignore supplied IDs and scope policy to the bearer.
Malformed query encoding is rejected. Fetch and ACK identity comes only from the bearer;
ACK retains its existing current-revision-only contract. ACK is not enforcement.

The companion client's opt-in `sync-website-mode` command explicitly requests and validates this envelope, then
stores its unchanged schema-1 `policy` body. Missing/unknown envelope versions,
unsupported modes or a legacy response to the negotiated request are rejected;
there is no automatic downgrade. Existing cached policies remain readable and
are not rewritten merely by opening them. Older clients can still request plain
schema 1. Default client enrollment, `sync`, `watch` and `account-preview` still
use plain schema 1; only `sync-website-mode` requires a Hub supporting the envelope.
The selection is per invocation, not a persisted enrollment setting. No request
to the negotiated endpoint falls back to plain policy on failure.

Blocked-sites mode, schedules and grants remain deferred. A mode that changes the
meaning of existing rules needs a separately versioned policy/cache migration,
explicit legacy-client behavior and signed-contract review. This slice changes no
strict signed verifier, canonical signing fixtures, service probe or account binding.
The shared project fixture and replicated `PLAN.md` are unchanged. Tests cover
serialization, stale edits/ACKs, device and sibling isolation, latest resumed rules
and unchanged household bytes across reads and reopen. No enforcement is claimed.

### Local cross-worktree verification

Build the companion client from the intended worktree, then run the opt-in test:

```sh
# In the companion client worktree:
cargo build -p omanest-cli --locked
# In this Hub worktree, substitute the absolute path to that built binary:
OMANEST_238_CLIENT_BIN=/absolute/path/to/omanest-client-238/target/debug/omanest \
  go test -race ./... -run TestWebsiteMode -count=1 -timeout=90s -v
```

`TestWebsiteModeClientIntegration` starts this worktree's actual Hub handler on
an ephemeral `127.0.0.1` listener with a private disposable SQLite database and
fictional profiles. Each CLI invocation has a ten-second timeout. It verifies
legacy enrollment/default sync, opt-in negotiated requests, two intervening edits
converging to the latest resumed policy, empty approved-host lists, unchanged
sibling profile/device snapshots, unchanged state schema, repeat reads and
revocation cleanup. It records only methods/paths and asserts no ACK or fallback.
It skips unless the binary path is explicitly set. The Rust rejection tests use
separate synthetic HTTP fixtures for malformed envelopes, foreign device IDs,
stale/conflicting revisions and auth/transport errors; those cases do not claim
the real Hub emitted malformed policies.

Local evidence (2026-12-31): the client opt-in test first failed for the missing
method; this integration first failed on the missing CLI command. A serialization
regression test first failed because the partial wrapper changed the unversioned
JSON field order; the original map encoding is now preserved byte-for-byte.
The full Go suite also caught the partial wrapper rejecting legacy supplied-ID
queries; the existing bearer-scoping contract is now preserved. The focused Go
tests and the three client website-mode tests then passed.
These are local HTTP/cache checks, not Docker deployment, restart-volume testing,
authenticated delivery, durable anti-rollback or browser enforcement evidence.

## Development

See [Fizzy #245 local reporting and request model](docs/local-reporting-245.md) for test-only behavior and proposed privacy limits.

`hub --version` prints JSON containing the independent server preview version
(`0.1.0-preview`) and `sourceSha`, then exits without opening storage or a listener.
Ordinary local builds report `"sourceSha":"unknown"`; candidate CI injects the full
checked-out commit. There is no build timestamp. Server versioning is independent
of client versions, policy schemas and policy/profile revisions; the default
runtime and HTTP API are unchanged.

The separate [Fizzy #249 server candidate workflow](docs/preview-candidate-249.md)
is restricted to pushes to this upstream repository's `main`. After Go tests,
race tests and vet, it cross-builds unsigned Linux amd64/arm64 binaries and a JSON
checksum manifest with fixed JSON booleans `signed: false` and `release: false`,
retained as CI artifacts for seven days. This is a preview
candidate build, not a release or deployment. Hosted execution has not yet been
verified for this change.

GitHub Actions checks Go formatting, runs race tests and vet on pull requests and branch pushes, and validates Docker Compose and builds the Docker image on Linux.
A separate read-only job runs the standard-library candidate manifest tests on
Python 3.9 for both pull requests and branch pushes, using SHA-pinned actions.
The manifest helper requires Python 3.9 or newer; its unsigned/nonrelease fields
cannot be overridden through CLI flags or input version metadata.

```sh
python3 -B -m unittest discover -s scripts -p 'test_candidate_manifest.py' -v
go test -race ./...
go vet ./...
docker compose config -q
```

Tests use temporary SQLite databases. The Docker build runs tests and vet before producing a non-root image. See `AGENTS.md` for repository conventions and the [OmaNest project](https://github.com/oma-nest/omanest) for the shared-computer acceptance criteria.

## License

[MIT](LICENSE) © 2026 OmaNest contributors.
