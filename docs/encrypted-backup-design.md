# Encrypted backup and isolated clean-host recovery — #239 design

**Status: test-only synthetic streaming/staging preview; production recovery is
not implemented.** `hub backup <destination>` remains plaintext and unchanged.
The executable work is confined to six new `synthetic_preview*_test.go` files;
it adds no production CLI, source-path input, credential export, recovery kit, listener,
installation or activation path. This document and the project remain MIT
licensed. Mark's narrowly scoped storage approval below does not approve real
household export/restore, merge or deployment.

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
  The synthetic preview pin and fixed framing below are selected; the production
  payload format and operational limits remain open.
- Recovery starts in **isolated, inspect-only** quarantine. A later, separately
  designed step requires explicit **parent re-claim**, new credentials, fresh
  device enrollment, fresh UID approvals and policy review before use.
- Use **no external freshness service in the first version**. Report freshness
  as unverified; do not infer it from timestamps, successful decryption or
  database revisions. There is **no one-click restore/start** path.

**Subsequent explicit approval, 2026-12-31:** Mark approved private SQLite
plaintext staging on an **encrypted disposable local volume FOR SYNTHETIC LOCAL
PREVIEW ONLY**, accepting crash and filesystem-snapshot remnants. This supersedes
the earlier unanswered staging question; elapsed time was never treated as
approval. The approval does **not** authorize real household data, production
export/restore, secure deletion, merge, deployment, or automatic activation.
Plaintext quarantine in this slice uses that same isolated private disposable
volume, only for the fixed fictional round-trip. It is not a general quarantine
host approval. No parent re-claim, re-enrollment, UID approval or policy enforcement
is implemented.

Mark's earlier explicit commit/push/PR approval for #239 permits updating the
existing draft PR #8 with reviewed synthetic-only tests and documentation. The
subsequent staging approval above is limited to synthetic local preview. Neither
approval authorizes merge, deployment, real household data or production
export/restore. Publication, remote readback and CI verification remain pending
until the parent agent actually performs and records them. This documentation
correction is local-only: no commit, push, PR operation or network access.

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

## Executable synthetic preview — deliberately narrow

The entrypoints exist only in Go `_test.go` files on Linux/macOS, and cannot be
linked into the normal Hub executable. Disk tests skip unless the operator sets
`OMANEST_239_ENCRYPTED_DISPOSABLE=1` and an explicit `TMPDIR` on an encrypted,
disposable local volume. This is an **operator attestation**, not encryption or
host-policy detection. Never set it for shared, cloud-synced or real household
storage. The factory itself also rejects missing opt-in or a root outside `TMPDIR`,
including in the crash-test child, before creating files. Memory-only streaming
tests need no disk opt-in. All age identities are
generated ephemerally in memory; none are serialized or intentionally written to
files or logs. Swap and crash-dump exposure remain host-policy limitations.

The fixed factory creates an exclusive fictional SQLite source under a fresh
private test directory, with `fictional-household`, `test-desktop`, `child-a` and
`child-b` IDs derived from the shared fictional fixture. Its deliberately minimal
schema is **not a Hub database**: there is no parent key, session, invitation,
device bearer or UID approval to restore. A committed WAL row and an open,
uncommitted update exercise SQLite-native `VACUUM INTO` through a separate
read-only connection. SQLite temporary storage is configured in memory. The
snapshot lives in private plaintext staging; ordinary test cleanup disposes only
of that test's directory. Process death can leave source, sidecars and staging.

The dependency is pinned to **`filippo.io/age v1.4.0`**, Go requirement 1.25.0,
BSD-3-Clause, with module checksums. Added indirect dependencies are
`filippo.io/hpke v0.4.0` and `golang.org/x/crypto v0.55.0`; the existing SQLite pin
is unchanged. The normal Hub dependency graph does not include age. See the
[upstream release](https://github.com/FiloSottile/age/releases/tag/v1.4.0) and
[versioned API/license](https://pkg.go.dev/filippo.io/age@v1.4.0).
Upstream now recommends post-quantum identities for new systems; its native
X25519 API remains available. This slice uses the explicitly requested X25519
API only for synthetic compatibility/streaming tests, with no claim of production
key suitability or long-term secrecy. Production algorithm review remains open;
there is no silent provider, algorithm or older-version substitution.

The versioned **test frame**, entirely inside one native binary age stream, is:

| Component | Exact contract |
| --- | --- |
| Magic/version | ASCII `OMANEST-SYNTHETIC-ONLY`, NUL, byte `0x01` |
| Length | One unsigned 32-bit big-endian SQLite-byte length |
| Payload | Exactly that many bytes; complete age authentication and EOF required |

There is no JSON manifest, extensible field map, archive, compression, supplied
filename, timestamp, migration or fallback. Unknown versions, extra fields,
repeated frames, trailing plaintext, appended ciphertext/second streams and
inconsistent lengths reject. A future production manifest needs a separate
strict parser and compatibility contract; tests of this fixed frame do not
validate JSON duplicate-field handling.

Plaintext length is 1 byte through **1 MiB**. Encryption counts actual source
bytes, refuses over/under-declaration and limits ciphertext writes to **2 MiB**.
Decryption limits input to **2 MiB plus one rejection sentinel byte**, including
header parsing, validates the declared length before copying, and requires final
EOF. There is no separate 64 KiB age-header limit, recipient-count admission
policy, measured peak-memory budget, or per-operation CPU deadline. Only a concrete
in-memory X25519 identity is supplied to age: no scrypt identity, plugins or key
lookup. The Go test timeout bounds the test process, not a future inspector API.
These small limits do not qualify production-sized databases or hostile hosts.

Encryption streams the staged snapshot into an exclusive `0600` ciphertext file.
After age finalization, file sync and close, a same-directory hard link publishes
`preview.age` without replacing any existing entry. The temporary name is then
removed and the directory synced/closed. No rename-overwrite or copy fallback
exists. Pre-publication errors clean the temporary name or report private
remnants; post-link failures retain the final artifact and report uncertain
durability. Only the local APFS test volume has been exercised here.

Decryption writes only to a fresh private quarantine directory and exclusive
`candidate.sqlite`. Authenticated prefixes may exist before final authentication;
no result is returned until complete authentication, exact framing and EOF.
The candidate is then compared byte-for-byte with the known, locally generated
snapshot. **Imported SQLite is never opened.** The only SQL integrity/state
queries in this preview target the locally generated snapshot, not decrypted
input. A successful result is fixed text:

> synthetic fixture bytes matched; freshness unverified; not authorized for activation

No path, database bytes, key, credential or underlying error text is returned.
Ordinary quarantine cleanup failure clears even that result and reports private
remnants. This proves a synthetic round-trip, **not** a malicious-SQLite validator,
clean-host inspection protocol, provenance, freshness, sync or recovery.

## Production format proposal — not implemented

A future production payload may use bounded authenticated metadata for database
schema, producer, snapshot length/digest, opaque household identity and an
informational capture time. Freeze exact field types, duplicate/unknown-field
rules and version compatibility before implementing it. Production proposals
remain 16 KiB manifest, 64 KiB encryption header, at most four approved recipients,
256 MiB SQLite, 272 MiB ciphertext, a measured 64 MiB memory budget and a 180-second
inspection deadline. **None of these production limits is implemented or approved
by the small test profile.** No compression, custom crypto, arbitrary archives,
external references or automatic format fallback is proposed. Two protected
identity copies do not mean two recipients.

## Production plaintext staging and publication gates

**Production staging remains unapproved.** The synthetic implementation above
uses the newly approved storage boundary only. The following workflow still needs
review for real data, hosts and general quarantine. Age streaming does not remove
plaintext staging, sidecars, swap, crash dumps or snapshots. Do not infer broader
approval or secure erasure from this experiment.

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
boundary are approved; production host/quarantine policy, format and limits remain unresolved. Inspection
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
   separate legacy pre-claim snapshot. The minimal synthetic preview above does not create this authority-bearing
   fixture or execute the clean-host protocol.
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

## Remaining production test matrix — not implemented

The narrow fixed-frame and byte-round-trip tests above do not satisfy the broader
acceptance matrix below. Keep writing failing assertions before new behavior;
record the real RED failure and GREEN result. Never use real credentials or
normal Hub startup to inspect a candidate.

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
| **Host/quarantine policy — synthetic approval only** | Mark accepts private plaintext on an encrypted disposable local volume and crash/snapshot remnants only for synthetic preview. Real data and production staging remain unauthorized. Specify supported hosts/filesystems, encrypted storage verification, sidecars, swap/core dumps, process isolation, bounded hostile-SQLite inspection, quarantine ownership, cleanup and crash recovery. No secure-erasure promise. |
| **Exact format and limits** | Pin age library/version and supported X25519 profile; freeze inner framing, manifest fields/digest, schema compatibility, EOF/trailing-input rules and measured resource limits. All numeric bounds above are proposals, including recipient count; two identity copies do not mean two recipients. The test-only age pin is verified below; a production dependency/security and interoperability review remains open. |
| **Custody operations, rotation and retention** | Name identity custodians, authenticate public recipients, protect and independently check both offline copies, and define rotation/retention and loss/compromise handling. No escrow remains the approved direction. Removing a recipient cannot revoke previously copied ciphertext/plaintext. Identity or source/inspection-host compromise can expose decryptable snapshots; rotating encryption identities does not replace parent/device credentials or signing/TLS trust. |
| **Provenance and parent re-claim** | Determine how the parent independently identifies the intended household/artifact and authorizes new trust. Decryption proves neither publisher identity nor parent authority. Specify the settings import allowlist, exclusion of all old credential/approval state, legacy handling and interruption-safe review/re-claim ordering. Do not add Hub signing keys or silently clear sessions on ordinary CLI open. |
| **Client trust transition and policy review** | Specify new Hub identity/credential establishment, protected parent recovery on each client, fresh enrollment and UID approval, revision/ACK reset semantics and explicit policy review. Old clients must not automatically reconnect using restored trust. Keep Hub-independent client recovery a separate acceptance gate. |
| **Freshness limitation** | No external freshness service for version one. Define the operator acknowledgement that data may be stale or substituted; re-claim creates new authority, not proof of latest data. Direct whole-database rollback remains unprotected. Any later freshness authority needs a separate design and approval. |

Do not implement an encrypted-export/restore CLI or activate a candidate as part
of this continuation. There is no one-click restore/start, even after successful
inspection. A future implementation must satisfy the separate re-claim contract
before any reviewed settings become active under new trust.

## Evidence — pre-publication local validation snapshot

Started from clean existing draft-PR #8 worktree commit `a3e8e2d`. Read contributor
instructions, README, backup/storage code and tests, restore rollback tests,
`go.mod`, and the shared fictional fixture and shared-computer acceptance plan.
The existing rollback expectations remain unchanged: passing still demonstrates
resurrected trust, not rollback protection. The earlier documentation-only
validation at this base is historical and did not exercise this new preview.

### Actual RED → GREEN record

All RED runs compiled successfully and failed behavior assertions before the
corresponding test-only support was added; no missing-symbol/compile failure is
counted as RED.

| Test command selector (`go test ./... -run … -count=1 -timeout=90s`) | Observed RED assertions | GREEN |
| --- | --- | --- |
| `^TestSyntheticPreview(Stream\|Encrypt)` | `not a native age stream`; generic/identity rejections absent; invalid lengths and dishonest source lengths accepted; write failure ignored | Exit 0 after age streaming/framing implementation |
| `^TestSyntheticPreview(SQLite\|Private)` | `synthetic native snapshot failed`; six unsafe-storage cases accepted | Exit 0 after native snapshot/private storage implementation |
| `^TestSyntheticPreviewACL$` | Stage, quarantine and candidate ACL grants accepted | Exit 0 with the shared ACL check |
| `^TestSyntheticPreview(Publication\|Existing\|Concurrent\|Quarantine\|CrashRemnants)` | Missing artifact privacy/outcome; existing destinations accepted; failure outcomes absent; more than one publisher; invalid quarantine accepted; quarantine crash point not reached | Exit 0 after publication/quarantine implementation |
| `^TestSyntheticPreviewPublicationFailures/cipher-write$` | Missing sanitized failure outcome | Exit 0 after write-fault seam; permits the real age header then fails a subsequent write |
| `^TestSyntheticPreviewStorageOptIn$` | `factory bypassed disposable-storage opt-in` for missing attestation, missing `TMPDIR`, and a root outside `TMPDIR` | Exit 0 after factory-level gate; rejection creates no plaintext |

The staged-crash subcase already passed when added, exercising the previously
implemented exclusive factory; it is regression characterization, not a new RED
claim. Mode and ACL failures never repair supplied permissions. Errors are fixed
strings and never wrap the injected sensitive error, identity or SQLite bytes.

The final commands below include the factory opt-in regression. An earlier
filtered race run passed in 193.192 seconds before that final guard; it is not
substituted for validation of the final files. The next ordinary run failed the
positive snapshot assertions because this Go toolchain places `t.TempDir()` under
`GOTMPDIR`, which differed from `TMPDIR` (both were on the encrypted volume).
The strict factory boundary was retained; the preview helper now explicitly
allocates owned random directories under the attested private `TMPDIR`. The full
synthetic selector was rerun after that correction. No containment boundary was
relaxed to obtain a pass.

### Validation commands and scope

Validation uses Go 1.27.5 on Darwin/ARM64. A new AES-256 encrypted disposable APFS
sparse image was created with an ephemeral password passed through stdin, never
saved. The attached image's `image-encrypted` property was verified as true.
`TMPDIR` and `GOTMPDIR` point inside its private directories; all new disk tests
are opted in with `OMANEST_239_ENCRYPTED_DISPOSABLE=1`. Inherited `OMANEST_*`
variables and `GOFLAGS` were removed before setting the opt-in. `GOTOOLCHAIN=local`
and `GOTELEMETRY=off` were used for final test runs. No private paths are recorded
here. Dependencies were fetched and checksums verified; this was not offline
validation or a complete dependency vulnerability audit.

```sh
gofmt -w synthetic_preview*_test.go
go mod tidy
go mod verify
go test ./... -run '^Test(SyntheticPreview.*|Backup.*|ParentRestoreRollbackProductionBlocker|BindingsRestoreRollbackProductionBlocker)$' -count=1 -timeout=180s
go test ./... -skip '^(TestBindingsMigrationFromPrevious236Copy|TestBindingsMigrationScratch)$' -count=1 -timeout=240s
go test -race ./... -skip '^(TestBindingsMigrationFromPrevious236Copy|TestBindingsMigrationScratch)$' -count=1 -timeout=300s
go vet ./...
docker compose config -q
git diff --check
```

The two explicit exclusions create scratch directories under the registered home
rather than `TMPDIR`, outside the encrypted validation volume. The companion CLI
integration test also self-skips because `OMANEST_238_CLIENT_BIN` is unset. These
runs must not be described as an unfiltered full-suite pass. TLS pairing tests
are included; their local test listeners are not a Hub deployment. Existing
backup tests retain sibling isolation and stale/current acknowledgement checks;
passing rollback cases still reproduce the unresolved production blocker.

The synthetic failure tests cover wrong/missing identity, tamper, truncated
header/chunk/final byte, appended byte/second stream, unknown version, extra field
and repeated frame, zero/overflow/over-limit/dishonest lengths, write failure,
private modes/links/ACL grants, existing destinations and competing publishers.
Fault hooks cover partial ciphertext write, file sync/close, link, unlink,
directory sync/close and cleanup. Post-publication failures preserve a complete
artifact; cleanup failure reports owned remnants and yields no accepted result.

Two child processes call `os.Exit(79)` without deferred cleanup: after completed
staging and after a fully authenticated quarantine write before fixture acceptance.
The parent inventories private plaintext remnants and verifies a new factory
refuses the abandoned operation. This is **not** SIGKILL during SQLite I/O, a
power-loss or filesystem-snapshot test, restart of a general inspector, a secure
erasure experiment, or a cross-host recovery exercise. There is no automatic
remnant scanning, credential activation or import. Cleanup applies only to owned
disposable test artifacts. Linux execution, additional filesystems, real ENOSPC,
CPU cancellation, measured peak memory, external age implementations, full hostile
SQLite validation, production key custody and host/swap/core-dump policy remain
unchecked. All production recovery, provenance, freshness and trust-transition
gates stay open.

**Local validation results (pre-publication):** the full synthetic selector passed after the helper correction
(7.847 seconds). The final ordinary package run passed (43.255 seconds), and the
final race package run passed (193.126 seconds), both with exactly the two explicit
exclusions above and the optional companion-client self-skip. The earlier focused
synthetic/backup/rollback run passed (12.390 seconds). `gofmt`, module verification,
`go vet ./...`, `docker compose config -q`, and `git diff --check` passed. Local
Markdown links, table structure, absence of embedded identities/private paths,
and exclusion of age from the normal Hub dependency graph were checked.

The final test volume had no entries remaining in its test/build scratch
directories. It was detached and its owned encrypted image and validation
directory removed with ordinary filesystem cleanup, without claiming secure
erasure. No Docker image build, container start, production volume, real household
or real recovery identity was used. Production Go files (including `backup.go`,
CLI and storage), existing backup/rollback tests and the shared fixture are
unchanged. At this pre-publication local validation snapshot, changes were
uncommitted in the existing #239 worktree based on `a3e8e2d`; no push, PR update,
merge or deployment had occurred. This records the local validation state, not
the eventual publication outcome. Final commit/push to draft PR #8, remote
readback and CI verification remain pending until the parent agent performs and
records them; no publication commit SHA or CI result is claimed here.
