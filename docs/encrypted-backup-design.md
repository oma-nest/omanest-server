# Encrypted backup and isolated clean-host recovery — #239 design

**Status: local proposal; no encrypted backup or restore implementation.** This
document leaves `hub backup <destination>` plaintext and unchanged. It adds no
CLI, credential export, recovery kit, listener, installation or production
activation path. Recommendations below require owner decisions; they are not
selected defaults or implemented guarantees. This document is MIT licensed like
the project.

The scope is an encrypted SQLite snapshot and a future, offline, inspect-only
recovery exercise with fictional data. It addresses the recovery targets in
[PLAN §3](../PLAN.md#3-installation-and-enrollment),
[§7](../PLAN.md#7-privacy-security-and-recovery) and
[§8](../PLAN.md#8-delivery-plan-and-acceptance-criteria), without closing those
release gates. It does not change policy schemas, client trust, account binding,
HTTPS onboarding or enforcement.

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

Prefer an established streaming format such as **age**, through its maintained
Go implementation, over a home-grown AES-GCM container. No package is added or
version selected here. Before implementation, review and pin the exact format
and library version, supported platforms, interoperability vectors and resource
behavior. This offline design is not a current dependency/security audit.

For an initial proposal, use one binary age stream with a small, strictly framed
OmaNest payload inside the encryption. Do not add custom cryptography. Avoid
archives, compression, filenames supplied by the payload, external references,
executable plugins and automatic format fallback. Recommend native public-key
recipients for the first supported profile; passphrase modes and their KDF cost
and input handling need a separate owner decision and review.

The inner payload would contain a fixed magic value, independent backup format
version `1`, bounded manifest length, manifest, and exactly one SQLite snapshot
of the declared length. The manifest would include database schema version,
producer version, snapshot byte length and digest, an opaque household identity,
and capture time marked **informational only**. Any future authentication epoch
reference needs an explicitly versioned schema after the anchor design is
approved. Backup format, database schema, policy schema and policy/approval
revisions must remain distinct. Define the exact byte framing, manifest field
types and digest algorithm in the implementation contract before accepting files.

All meaningful manifest fields and snapshot bytes must be inside authenticated
encryption. Outer hints and filenames must never select household identity,
authorization or schema migrations. Reject missing/unknown versions, duplicate
manifest fields, unknown critical fields, inconsistent lengths/digests, trailing
payloads and truncated streams; require one fully authenticated stream through
its final marker and EOF. Do not expose or open partial plaintext in SQLite as
successful output. Streaming decryption may write authenticated prefixes only to
private quarantine until the **entire** artifact passes validation.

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

## Plaintext staging and publication proposal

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
test performed by this documentation change**. It must remain unable to promote
a database into service while the owner gates below are open.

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
   separate legacy pre-claim snapshot.
3. Transfer only synthetic encrypted artifacts and the test decryption identity
   via a separately controlled offline channel into the empty inspection
   environment. Verify it has no inherited household or freshness state. Wrong
   or missing identities must fail without prompting a fallback to plaintext.
4. Decrypt into exclusive private quarantine with all limits enforced. Wait for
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
| Wrong household, substituted producer, missing/mismatched/rolled-back external anchor, suspect clock | No automatic trust, migration, legacy fallback or activation. A new anchor derived solely from the candidate is not evidence of freshness. |

The last two rows are authorization negatives, not expected decryption failures.
Even the apparently newest snapshot stays inspect-only until an approved external
trust/recovery policy can establish its authority. Before future activation work,
write RED tests for those rejection boundaries, sibling isolation, stale ACKs and
crash ordering. No new synthetic test is needed in this documentation change:
the existing rollback tests already demonstrate the absent boundary.

## Owner decision gates — all unresolved

Record an explicit answer, rationale and required verification for each gate in
a follow-up design review. The conservative choices are recommendations, not
authorization to implement them or add a production CLI.

| Gate and precise owner question | Recommended conservative choice |
| --- | --- |
| **Format and limits:** May the first implementation support only a pinned native-recipient age profile and the proposed bounds? Which supported hosts/filesystems and maximum household size are required? | Start with one vetted streaming profile, no plugins/passphrase mode/compression, strict version rejection and measured limits. Review dependency behavior and interoperability before freezing the byte contract. |
| **Custody and loss:** Who holds the recovery identity, how many independent offline copies exist, how are recipients authenticated, and what happens if every copy is lost? | Keep private identities off the Hub; verify the public recipient through a trusted operator channel; keep two separately protected offline copies and rehearse synthetic recovery. Explicitly accept that lost identities can make old backups unrecoverable; add no escrow or bypass implicitly. |
| **Rotation and retention:** Who can add/remove recipients, when must rotation happen, which old identities/backups remain recoverable and for how long? | Require explicit recipient approval and rotation after suspected exposure; make new backups for new recipients and independently verify recovery before retiring old material. Removing a recipient or re-encrypting a file cannot revoke access to previously copied ciphertext/plaintext. Agree retention and deletion limits. |
| **Publisher and device trust:** What authenticates the backup's source/household, and how does a recovered Hub establish new trust with existing clients? | Never equate age decryption with publisher provenance or parent approval. Review an independently provisioned provenance mechanism and client trust transition. Keep any signing identity separate from encryption keys and outside the Hub; do not add signing keys to the backup or builder. No automatic trust-on-first-use from restored bytes. |
| **Durable freshness:** Where do claim status and authentication generation live outside the restorable database, who can update them, and how do they survive complete host loss without rollback? | Require an independently protected freshness authority with serialized claim/session/device/approval transitions, explicit backup exclusion, crash ordering and mismatch rejection. A sibling file on the same rolled-back volume is insufficient. Do not choose hardware, remote service or offline custody without owner approval; if the authority is unavailable, remain inspect-only. |
| **Recovery activation and migration:** If that authority is lost, may the owner deliberately establish a new trust epoch, and exactly which state may be imported? How are legitimate unclaimed legacy households migrated? | Prefer an explicit offline owner-authorized recovery ceremony: import reviewed settings only, replace parent authentication material, invalidate all old sessions/setup codes/invitations/device credentials, require fresh enrollment and UID approval, and review old policy before use. This needs a new design; clearing one session row is insufficient, and rejecting every legacy database breaks legitimate migration. Never mutate credentials merely on ordinary CLI open. |
| **Compromise, staging and operations:** Is plaintext staging on encrypted local storage acceptable, who handles remnants, and which incident requires credential and trust replacement? | Treat source/inspection-host or backup-key compromise as potential exposure of all decryptable snapshots. Distinguish rotating encryption identities from replacing parent/device authentication and signing/TLS trust. Plan both where affected, with offline client recovery independent of the old Hub. Approve a cleanup/retention policy and filesystem crash tests before production use. |

No database-only fix can supply these decisions. Stop at inspection until their
interaction, including recovery without the original host and clients holding
old trust, has been approved and tested.

## Evidence limits for this artifact

This proposal is based on the checked-in backup/restore tests and README at base
`540d9b5`, plus PLAN §§3, 7 and 8. The shared project policy fixture is not present
in this worktree; it was not fetched or read outside the worktree. No policy
contract is changed. No dependency or external specification was fetched.

Local validation on 2026-12-31, using Go 1.27.5 on Darwin/ARM64:

```sh
go test ./... -run 'Test(ParentRestoreRollbackProductionBlocker|BindingsRestoreRollbackProductionBlocker|Backup.*)$' -count=1 -timeout=180s -v
go test ./... -timeout=180s -count=1 -skip '^(TestPairingTLS.*|TestWebsiteModeClientIntegration|TestBindingsMigrationFromPrevious236Copy|TestBindingsMigrationScratch)$'
go vet ./...
docker compose config -q
git diff --check
```

All listed checks passed. Go commands ran with `GOPROXY=off`, `GOSUMDB=off`,
`GOTOOLCHAIN=local` and `GOTELEMETRY=off`; `OMANEST_CLI_TEST` and
`OMANEST_238_CLIENT_BIN` were unset. `TMPDIR`, `GOTMPDIR` and `GOCACHE` pointed into
private disposable validation storage within this worktree. The focused run
passed all seven parent/binding rollback cases and the existing backup tests.
Local document links and whitespace were checked, including the new untracked
document. No Go file changed, so no `gofmt` or new RED test was needed.

**The package run was filtered, not the full unfiltered suite.** TLS pairing and
client integration tests were excluded because they open network listeners;
historical migration and its scratch-directory integration test were excluded
because they create storage outside this worktree. The scratch ownership unit
test remained enabled. These exclusions preserve this task's no-network and
single-worktree constraints. No Docker build, container start or restart-volume
exercise was performed; Compose validation checks configuration only.

Existing passing tests do not validate the proposed encrypted format, staging
cleanup after a crash, clean-host exercise, freshness anchor or activation
protocol. No real household data, key custody exercise, production installation
or recovery is part of this artifact.
