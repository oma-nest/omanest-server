# Encrypted backup and isolated clean-host recovery — #239 design

**Status: approved direction with open implementation gates; no encrypted backup
or restore implementation.** This document leaves `hub backup <destination>`
plaintext and unchanged. It adds no
CLI, credential export, recovery kit, listener, installation or production
activation path. Mark's approval below selects the recovery direction, not a
production feature or permission to implement the unresolved details. This
document is MIT licensed like the project.

The scope is an encrypted SQLite snapshot and a future, offline, inspect-only
recovery exercise with fictional data. It addresses the recovery targets in
[PLAN §3](../PLAN.md#3-installation-and-enrollment),
[§7](../PLAN.md#7-privacy-security-and-recovery) and
[§8](../PLAN.md#8-delivery-plan-and-acceptance-criteria), without closing those
release gates. It does not change policy schemas, client trust, account binding,
HTTPS onboarding or enforcement.

## Decision record — 2026-12-31

Mark approved the following direction for #239:

- **Recover data, not old trust.** Treat recovered settings as candidates for
  review. Never reactivate the snapshot's parent key, sessions, setup codes,
  invitations, device credentials or UID approvals.
- Use an **offline age X25519 recovery identity**, kept off the Hub, with **two
  separately protected offline copies and no escrow**. The Hub would hold only
  the approved public recipient. Loss of all usable identity copies means loss
  of access to the corresponding encrypted backups; there is no bypass.
- Prefer the maintained **age streaming implementation**, without custom crypto.
  Exact dependency/version, payload format and limits remain undecided.
- Recovery starts in **isolated, inspect-only** quarantine. A later, separately
  designed step requires explicit **parent re-claim**, new credentials, fresh
  device enrollment, fresh UID approvals and policy review before use.
- Use **no external freshness service in the first version**. Report freshness
  as unverified; do not infer it from timestamps, successful decryption or
  database revisions. There is **no one-click restore/start** path.

**Separate unanswered question:** permission to use a plaintext SQLite
`VACUUM INTO` staging file on encrypted local storage **timed out without an
answer**. Timeout is not approval. The decisions above do not authorize staging,
including silently treating encrypted storage as permission to write plaintext.
The staging proposal below is blocked; snapshot extraction and inspection storage
must be settled before an executable recovery slice that requires them is added.
This continuation adds documentation only, with baseline synthetic regression
checks; no real recovery identities, household data or credentials are used.

## Existing behavior and the freshness boundary

[`backup.go`](../backup.go) opens the source read-only and uses SQLite
`VACUUM INTO` to make a consistent **plaintext** snapshot, including committed
WAL state. The snapshot includes the retrievable parent key and household state,
plus `parent_access` data and `uid_approvals` when those tables are present.
Legacy snapshots may lack `parent_access`. Device tokens, invitations and parent
sessions, when present, are represented by stored digests, but restoring those
digests can make bearers retained elsewhere valid again. A backup is therefore
authority-bearing secret material, not just preferences. The current source check verifies a
household row, parent-key length and nonempty state; it is not comprehensive
schema, integrity or freshness validation.

The destination directory must already be owned and mode `0700`, with checked
ancestors and ACLs. A random `0600` temporary snapshot is synced and published
with a hard link that cannot replace an existing entry. Temporary-name removal
and directory sync follow publication. Ordinary error cleanup is attempted;
process death and power loss can leave remnants. A post-publication failure
retains the destination and reports uncertain durability.

| Existing evidence | What a passing test establishes |
| --- | --- |
| [`TestBackupRestoresPopulatedDatabase`](../backup_test.go) | A separate plaintext copy preserves the parent key and household, scopes policy to the enrolled device's assigned profile, rejects stale ACK revision 1 and accepts current revision 2. This is limited test-handler evidence, not clean-host production recovery. |
| `TestBackupSnapshotIncludesCommittedWAL` in the same file | Committed WAL state is included; an uncommitted update is excluded. |
| `TestBackupRefusesExistingDestinations`, `TestBackupConcurrentNoOverwrite` | Existing entries survive and only one concurrent publisher succeeds. |
| [`TestBackupDirectorySync`](../backup_finalize_test.go) | An injected directory-sync failure leaves the published file intact and reports uncertain durability. This does not simulate hardware power loss. |
| [`TestParentRestoreRollbackProductionBlocker`](../parent_restore_test.go) | Restoring a database without `parent_access` revives the legacy HTTP key after claim; snapshots before logout or session replacement revive a still-unexpired session and allow mutation. |
| [`TestBindingsRestoreRollbackProductionBlocker`](../bindings_restore_test.go) | Whole-database rollback revives a revoked approval, replaced UID assignment, old profile/policy revision, or revoked device token together with its old approvals. |

**Authenticated encryption is not freshness.** It can protect confidentiality
and detect unauthorized ciphertext changes under the chosen format. An old,
unchanged ciphertext can still authenticate successfully. Encryption does not
undo the rollback behavior above. A timestamp, checksum, signature, generation
counter or revocation tombstone stored only in the backup rolls back with it.
Session expiry also relies on a trusted clock and does not preserve later logout.
The rollback tests currently pass by demonstrating a vulnerability; do not
reinterpret them as rejection tests or silently change their expectations.

## Threat model and separate trust decisions

The proposed encrypted artifact protects against disclosure from stolen backup
media and detects corruption or tampering with a particular ciphertext. It offers
no publisher authentication or artifact-substitution defense: anyone knowing the
public recipient can create a new valid encrypted artifact without the decryption
identity and substitute it for the original.
It does not protect plaintext on the source or inspection host, a compromised
operator/root account, process memory, swap, crash dumps, filesystem snapshots,
availability, recipient-key loss, or replay of valid older artifacts. File size,
timing and format/header metadata may remain observable. Use opaque filenames;
do not put household names or credential values in metadata or errors.

Decryption capability, parent authority, device authority, publisher provenance
and freshness are separate boundaries. Public-recipient encryption alone does
not authenticate who created a backup: anyone knowing a recipient can encrypt
another payload to it. A checksum inside an encrypted payload detects an
inconsistent payload but is neither a publisher identity nor a freshness anchor.
No decrypted database may acquire authority just because it decrypted or passed
SQLite integrity checks.

The Hub must never contain private package-signing keys or mount the host Docker
socket. A future backup worker should need only an approved public encryption
recipient. Keep the corresponding private recovery identity off the Hub and out
of the artifact, repository, images, logs and test evidence. Do not export raw
parent/device credentials as a separate recovery file. Encrypting a whole
database still includes its existing secrets and digests; redaction would be a
different, separately reviewed settings-export format.

## Proposed format and resource limits

The approved direction is **age streaming with native X25519 recipients**,
through its maintained Go implementation, without custom cryptography. No
package is added or version selected here. Before implementation, review and pin
the exact format and library version, supported platforms, interoperability
vectors and resource behavior. This offline design is not a current
dependency/security audit.

For an initial proposal, use one binary age stream with a small, strictly framed
OmaNest payload inside the encryption. Do not add custom cryptography. Avoid
archives, compression, filenames supplied by the payload, external references,
executable plugins and automatic format fallback. Passphrase encryption and other
recipient modes are outside the approved first-version direction. How to protect
the offline identity copies is still an operational decision; it is distinct
from adding a passphrase mode to the backup format.

The inner payload would contain a fixed magic value, independent backup format
version `1`, bounded manifest length, manifest, and exactly one SQLite snapshot
of the declared length. The manifest would include database schema version,
producer version, snapshot byte length and digest, an opaque household identity,
and capture time marked **informational only**. No external freshness anchor is
selected for the first version. Any future trust-epoch field needs its own reviewed
contract and must not turn a restored counter into proof of freshness.
Backup format, database schema, policy schema and policy/approval
revisions must remain distinct. Define the exact byte framing, manifest field
types and digest algorithm in the implementation contract before accepting files.

All meaningful manifest fields and snapshot bytes must be inside authenticated
encryption. Outer hints and filenames must never select household identity,
authorization or schema migrations. Reject missing/unknown versions, duplicate
manifest fields, unknown critical fields, inconsistent lengths/digests, trailing
payloads and truncated streams; require one fully authenticated stream through
its final marker and EOF. Do not expose or open partial plaintext in SQLite as
successful output. If plaintext quarantine is later authorized, streaming
decryption may write authenticated prefixes only there until the **entire**
artifact passes validation. This is a proposed boundary, not storage approval.

Recommended initial test-profile bounds, subject to owner approval and capacity
tests: 16 KiB manifest, 64 KiB encryption header, at most four approved recipients,
256 MiB SQLite plaintext and 272 MiB total ciphertext, no compression, 64 MiB
process-memory budget and a 180-second inspection deadline. Enforce actual byte
counts before allocation and while streaming, independent of declared lengths;
reject integer overflow and oversized input even when encrypted correctly.
Library buffering/header behavior must be checked against these limits; do not
claim bounded processing merely because encryption is streaming. Support larger
households only through reviewed limits, never an automatic unlimited retry.

Custom AES-GCM would require a reviewed design for nonce uniqueness across files
and retries, key derivation and separation, authenticated header/version binding,
chunk sequence and length binding, final-chunk authentication, rejection of
truncation/reordering/duplication, bounded allocation and failure cleanup. A
single whole-file operation also encourages unbounded memory use. Reusing a
nonce or accepting an authenticated prefix as a complete backup is unsafe.
These are reasons to use a vetted container, not instructions to invent one.

## Blocked plaintext staging and publication proposal

**Not approved and not implemented.** The unanswered encrypted-storage staging
question applies to the following proposed `VACUUM INTO` workflow. These steps
describe what would need review if staging is explicitly accepted. They are not
operator instructions. Age streaming does not itself stream a consistent SQLite
snapshot out of the current backup function or remove plaintext from disk. Do
not substitute an unreviewed snapshot mechanism or assume a memory-only path
meets the proposed size/memory bounds. Inspection quarantine also needs an
explicit plaintext-storage and cleanup contract.

1. Require an explicitly selected existing source and a trusted private staging
   directory. Recommend the existing offline/stopped-Hub workflow initially.
   Use SQLite `VACUUM INTO`, not a raw copy of a live database or its WAL files.
   The native snapshot remains plaintext even if its final destination is
   encrypted. Do not promise streaming directly out of the current backup
   command; its implementation remains unchanged.
2. Create a private per-operation directory (`0700`) and exclusive random staging
   files (`0600`) on an owned local filesystem with supported permission/ACL
   semantics. Validate ancestors and reject symlinks, unowned or multiply linked
   inputs/staging files. Protect pathname traversal against replacement within
   the stated trusted-host boundary; permission bits alone do not stop root or
   another process running as the operator. Do not use shared/cloud-synced
   staging or silently loosen permissions on an existing directory.
3. Validate the snapshot and then stream-encrypt it into a separate exclusive
   ciphertext temporary file in the destination filesystem. Treat SQLite parsing
   as a separate untrusted-input boundary. Finish and close the encryption writer
   successfully before publication, sync the ciphertext file and check close
   errors. Failure before publication must not expose a final artifact; cleanup
   failure must be reported without printing secret contents.
4. Publish through an atomic no-replace operation, such as the existing hard-link
   pattern on a supported local filesystem. An existence check followed by
   ordinary rename is insufficient. Refuse existing files, symlinks (including
   dangling ones), directories and the source path. Concurrent publishers must
   yield exactly one winner; never fall back to an overwrite or cross-filesystem
   copy. Remove the temporary ciphertext name and sync the destination directory.
5. Distinguish **not published**, **published but durability uncertain**, and
   **success with required syncs completed**. After publication, retain the final
   file on directory-open/sync/close or cleanup failure; do not delete the only
   potential backup. A retry needs a new destination. Successful `fsync` calls
   are evidence of requested OS durability, not proof against faulty hardware or
   every filesystem/power-loss scenario. Qualify supported filesystems by tests.

Plaintext cleanup is best effort, not secure erasure. Normal return, cancellation,
disk-full, kill and crash paths must account for SQLite temporary files,
sidecars and both staging names. A crash can leave a complete plaintext database
even when no ciphertext was published. SSD wear leveling, copy-on-write storage,
snapshots and backups can retain deleted bytes. Recommend encrypted local
storage and restricted swap/core dumps, subject to an owner-approved host policy;
these reduce exposure but do not protect a compromised running host. A future
operator cleanup flow must identify only its own abandoned operations, avoid
active jobs and unrelated files, and report leftover sensitive artifacts without
dumping them. Do not automatically scan or delete arbitrary private directories.

## Proposed clean-host protocol: inspection only

This is a future acceptance protocol, **not an implemented restore command or a
test performed by this documentation change**. Its isolation and inspect-only
boundary are approved; its storage, format and limits are unresolved. Inspection
must remain unable to promote a database into service even after those gates
close. Explicit parent re-claim is a separate future operation.

1. Prepare an offline disposable host/VM with pre-provisioned, pinned tools; no
   network interface, production installation, mounted real household volume,
   host Docker socket or real identity. Use a newly allocated private scratch
   directory or isolated disposable volume, never the normal Compose household
   volume. Record only tool versions, test labels and pass/fail outcomes.
2. Generate two fictional profiles and two enrolled synthetic devices, claim a
   synthetic household and approve fictional UIDs. Use ephemeral test identities
   and in-memory credentials with output capture disabled. Produce snapshot A;
   then separately exercise logout, session replacement, approval revocation,
   UID replacement, profile edit and device revocation. Preserve source fixtures
   for comparisons without printing credentials or household records. Include a
   separate legacy pre-claim snapshot. Fixture snapshot creation that requires
   new plaintext staging remains blocked by the unanswered storage decision.
3. Transfer only synthetic encrypted artifacts and the test decryption identity
   via a separately controlled offline channel into the empty inspection
   environment. Verify it has no inherited household or freshness state. Wrong
   or missing identities must fail without prompting a fallback to plaintext.
4. After the quarantine storage contract is approved, decrypt into exclusive
   private quarantine with all limits enforced. Wait for
   complete authentication/EOF; then validate framing, schema, lengths and digest.
   Malicious SQLite inspection is a future implementation gate: use process
   isolation and enforced byte, memory and time limits; open the file read-only,
   disable extension loading and enable the trusted-schema restriction
   (`trusted_schema=OFF`). Install a restrictive SQLite authorizer/query policy
   before any schema-derived queries or integrity checks, accept only the expected
   schema, then check integrity and application invariants. Do not call normal Hub
   startup, which may migrate or initialize state; do not evaluate SQL from metadata
   or run arbitrary views or triggers. Authenticated files are still untrusted
   SQLite input. These protections are not implemented or verified by this design.
5. Compare expected synthetic state, parent-access metadata and per-device
   approval/revision values internally. Emit only a sanitized inspection result:
   format/schema supported, integrity valid/invalid, freshness unverified, and
   **not authorized for activation**. Do not print keys, digests, sessions,
   invitations, UID mappings, database contents or plaintext file bodies. Do not
   mint credentials, enroll a device, ACK, serve HTTP or install the candidate.
6. Restart only the inspection process against that disposable storage and repeat
   the checks; verify that partial files never become accepted candidates. Inject
   interruptions at staging, stream finalization, file sync, publication, unlink
   and directory sync. Inventory and clean only the disposable test artifacts.
   Record remnant/durability outcomes without claiming secure deletion. A real
   crash/power-loss study and a supported-host matrix remain separate work.

Existing handler tests can characterize sibling isolation, stale revisions and
bearer resurrection without activating this clean-host candidate. Do not use a
successful inspection to claim sync, OS account identity, on-device enforcement,
Hub-independent client recovery or safe reconnection. Those PLAN gates remain
open and require separate client/host evidence.

### Required negative cases for a future implementation

| Case | Required outcome |
| --- | --- |
| Missing/wrong identity, malformed header, wrong magic/version, plaintext input | Fail closed; no fallback, final plaintext publication or sensitive error output. |
| Flipped header/payload bytes, truncation at every boundary, missing final tag, reordered/duplicated chunks, appended second stream | Reject as malformed/incomplete/unauthenticated; never accept a prefix. Validate these with the chosen library. |
| Valid encryption around empty, corrupt or foreign SQLite; unsupported schema; invalid household or orphaned approvals | Fail format/schema/integrity/application validation after authentication; never initialize a new household as recovery. |
| Oversized header/manifest/database, dishonest lengths, overflow, excessive recipients or work | Stop within fixed byte/memory/time bounds; retain no accepted candidate. |
| Existing/symlink destination, hostile permissions/ACLs, concurrent publication, full disk, injected sync/close/unlink errors | Preserve source/existing destination; fail or explicitly report publication with uncertain durability; verify remnant handling. |
| Valid snapshot A after later claim/logout/replacement/revocation/policy edit | Decryption may succeed; inspection must label freshness unverified and refuse activation. Reproduce the existing parent and binding rollback cases in separate synthetic handler tests. |
| Wrong household, substituted producer, absent original host, suspect clock | No automatic trust, migration, legacy fallback or activation. The first version has no external freshness service; a counter derived solely from the candidate is not evidence of freshness. |

The last two rows are authorization negatives, not expected decryption failures.
Even the apparently newest snapshot stays inspect-only. A future parent re-claim
would establish new authority independently of the snapshot and import only
explicitly reviewed data; it would not certify that data as the latest state.
It cannot detect arbitrary rollback of the live Hub or preserve later revocations
if an operator bypasses recovery and starts the old database directly. The current
rollback tests therefore remain valid blockers, not tests to invert on paper.

## Planned executable test matrix — not implemented

No new RED/GREEN slice is added in this continuation. The checked-in logic offers
plaintext `backupHub`, normal Hub startup and authorization handlers; it has no
encrypted payload parser, quarantine inspector or data-only import boundary.
Calling `backupHub` for a new slice would require plaintext snapshot files;
opening its result through normal startup preserves old trust. A test-only
function returning "inspect-only" or clearing fixture credentials would test an
invented model, not that missing boundary. No safe, useful behavior failure in
the existing logic can be fixed by minimal test-only support within this scope.

When the relevant contracts are settled, write a failing Go test against the
actual implementation boundary first, record a behavior assertion failure (not
missing symbols or a compile typo), then add minimal support and rerun it. Use
only fictional fixtures and ephemeral test identities, never persisted recovery
identities or production credential restoration. The exact planned cases are:

| Slice / fixture | Required assertions | Gate before execution |
| --- | --- | --- |
| Streaming format, small in-memory synthetic payload | Selected X25519 identity round-trips exact bytes; missing/wrong identity and plaintext input fail; every malformed/truncated/appended-stream case above rejects; no accepted output before final authentication and EOF; no secrets in errors. | Pin age dependency and framing; use library interoperability tests, no custom crypto. |
| Framing and resource boundaries | For each approved byte/count bound test `limit-1`, `limit`, `limit+1`; accept valid in-bound input and reject excess, overflow, duplicate/unknown critical fields and dishonest lengths before unbounded allocation. Enforce measured peak memory and deadline, including reader cancellation. | Freeze field types, digest, lengths, byte/count/time limits and library buffering behavior. |
| Synthetic SQLite inspection | Valid two-profile/two-device candidate yields only supported-format/integrity status, freshness unverified and no activation authority; empty/corrupt/foreign/unsupported schema, views/triggers and orphaned approvals fail without migration or source mutation. No listener, credential minting, enrollment or ACK. | Approve snapshot extraction/quarantine storage and isolated SQLite query policy. |
| Historical candidate A after later changes | Separate cases: pre-claim legacy, logout, session replacement, UID-approval revoke, UID replacement, profile edit, device revoke. A may decrypt but stays inspect-only; no old parent key/session/setup code/invitation/device token or UID approval becomes usable. Missing original host and clock skew do not relax this. | Actual inspector boundary; current rollback tests remain unchanged baseline reproductions. |
| Separate re-claim/import, future synthetic-only tests | Reject absent/aborted parent authorization; reviewed allowlisted data only; generate independent new authority; reject every old credential class, reset approval/enrollment/ACK trust, require fresh enrollment, UID approvals and policy review. Pre-claim legacy input must not enable the legacy HTTP key. Cancellation/restart never promotes a partial import. | Exact parent re-claim authority, import allowlist and atomic state machine; no implementation authorized here. |
| Freshly enrolled synthetic devices after reviewed import | Each bearer reads/ACKs only its own assigned state despite supplied sibling IDs; sibling policy/approvals stay unchanged; stale policy edits and ACK revisions fail; approvals bind only to fresh enrollment and reviewed current revisions. | Separate re-claim/import contract implemented and tested; no sync or enforcement claim before these pass. |
| Publication and restart failures | At snapshot creation, encryption write/finalize/close, file sync, no-replace publication, unlink and directory sync: inject cancellation, disk-full and errors; assert unchanged source/existing destination, no accepted partial candidate, and explicit post-publication uncertainty. Restart only the inspector in an isolated disposable volume; inventory remnants without claiming erasure. | Explicit staging approval, supported filesystems and cleanup/durability contract; never the normal household volume. |

## Remaining implementation gates

The approved direction above is settled; the following details are not. Record
explicit answers and verification before implementing dependent work.

| Open detail | Required decision / verification |
| --- | --- |
| **Plaintext staging — unanswered, not approved** | Is SQLite `VACUUM INTO` staging on encrypted local storage acceptable? Specify allowed hosts/storage, sidecars, swap/core dumps, quarantine, remnant handling and cleanup ownership. An elapsed timeout supplies no answer. |
| **Exact format and limits** | Pin age library/version and supported X25519 profile; freeze inner framing, manifest fields/digest, schema compatibility, EOF/trailing-input rules and measured resource limits. All numeric bounds above are proposals, including recipient count; two identity copies do not mean two recipients. No network/dependency audit was performed here. |
| **Custody operations, rotation and retention** | Name identity custodians, authenticate public recipients, protect and independently check both offline copies, and define rotation/retention and loss/compromise handling. No escrow remains the approved direction. Removing a recipient cannot revoke previously copied ciphertext/plaintext. Identity or source/inspection-host compromise can expose decryptable snapshots; rotating encryption identities does not replace parent/device credentials or signing/TLS trust. |
| **Provenance and parent re-claim** | Determine how the parent independently identifies the intended household/artifact and authorizes new trust. Decryption proves neither publisher identity nor parent authority. Specify the settings import allowlist, exclusion of all old credential/approval state, legacy handling and interruption-safe review/re-claim ordering. Do not add Hub signing keys or silently clear sessions on ordinary CLI open. |
| **Client trust transition and policy review** | Specify new Hub identity/credential establishment, protected parent recovery on each client, fresh enrollment and UID approval, revision/ACK reset semantics and explicit policy review. Old clients must not automatically reconnect using restored trust. Keep Hub-independent client recovery a separate acceptance gate. |
| **Freshness limitation** | No external freshness service for version one. Define the operator acknowledgement that data may be stale or substituted; re-claim creates new authority, not proof of latest data. Direct whole-database rollback remains unprotected. Any later freshness authority needs a separate design and approval. |

Do not implement an encrypted-export/restore CLI or activate a candidate as part
of this continuation. There is no one-click restore/start, even after successful
inspection. A future implementation must satisfy the separate re-claim contract
before any reviewed settings become active under new trust.

## Evidence limits for this artifact

The original proposal used the checked-in backup/restore tests and README at
base `540d9b5`, plus PLAN §§3, 7 and 8. This continuation reviewed those files,
`AGENTS.md`, the local #239 commit `d33c4ba`, and the shared project fixture at
`../omanest/examples/shared-device.json` with `../omanest/docs/shared-computer.md`.
The local PR #8 branch diff against cached `origin/main` contains only README
and this design; remote PR metadata was not queried under the no-network rule.
No policy contract changed. No dependency or external specification was fetched.

Continuation validation on 2026-12-31, using Go 1.27.5 on Darwin/ARM64:

```sh
go test ./... -run 'Test(ParentRestoreRollbackProductionBlocker|BindingsRestoreRollbackProductionBlocker|Backup.*)$' -count=1 -timeout=180s -v
go test ./... -timeout=180s -count=1 -skip '^(TestPairingTLS.*|TestWebsiteModeClientIntegration|TestBindingsMigrationFromPrevious236Copy|TestBindingsMigrationScratch)$'
go vet ./...
docker compose config -q
git diff --check
```

All listed checks passed (exit 0). The focused run passed in 4.131 seconds and
the filtered package run in 27.762 seconds. Go commands ran with `GOPROXY=off`,
`GONOPROXY=none`, `GOSUMDB=off`, `GOTOOLCHAIN=local` and `GOTELEMETRY=off`;
`OMANEST_CLI_TEST`, `OMANEST_238_CLIENT_BIN`, `OMANEST_DATA`,
`OMANEST_236_TEST_BACKUP` and `GOFLAGS` were unset in the validation process.
`TMPDIR`, `GOTMPDIR` and `GOCACHE` pointed into private disposable validation
storage within this worktree, removed after the commands completed. The focused
run passed all seven parent/binding rollback cases and the existing backup tests,
including the existing sibling-policy isolation and stale/current ACK checks.
These unchanged tests create only synthetic plaintext snapshots and credentials
to characterize the current backup; they do not implement or approve staging
for a new encrypted-export/recovery path. No real keys or household data were
read or written. Local document links, table column counts and whitespace were
checked. No Go file changed; `gofmt` is not applicable. There is no new RED/GREEN
claim: the reason for deferring an executable slice and its planned test matrix
are recorded above.

**The package run was filtered, not the full unfiltered suite.** TLS pairing and
client integration tests were excluded because they open network listeners;
historical migration and its scratch-directory integration test were excluded
because they create storage outside this worktree. The scratch ownership unit
test remained enabled. These exclusions preserve this task's no-network and
single-worktree write scope. No Docker build, container start or restart-volume
exercise was performed; Compose validation checks configuration only. No network
access, commit, push or PR operation was performed. Only `README.md` and
`docs/encrypted-backup-design.md` changed on the existing
`feat/encrypted-backup-design-239` branch/worktree; `backup.go`, the CLI and all
tests are unchanged.

Existing passing tests do not validate the proposed encrypted format, staging
cleanup after a crash, clean-host exercise, freshness anchor or activation
protocol. No real household data, key custody exercise, production installation
or recovery is part of this artifact.
