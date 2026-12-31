# Fizzy #245 · Local reporting and time requests

Only `reporting245/*_test.go` runs this single-threaded model. The shared
policy fixture provides context only. Callers simulate identity, capture
reliability and clock trust. **Read helpers partition data by scope.**
Supplying an existing household/device/child scope gives no proof of
authorization. Neither `total` nor `observe` enforces access control.

The model sets no limit on in-memory record count or retention. Expiry hides
requests but leaves their IDs in memory. There is no serialization, persistent
storage, durable replay protection, export, purge, deletion, authenticated
transport, actual grant or ACK. Hub routes, the policy ACK and the existing
backup command are unchanged.

## Tested behavior

- One upload covers a whole half-open interval [start, end) in Unix seconds.
  Both included endpoints must fall on the stated civil date in the fixed
  household IANA zone. Midnight ends the previous day exclusively. Elapsed
  seconds cover whole 23- and 25-hour days in `TestCivilDays`; separate
  intervals within the repeated fall-back hour are not tested.
  Reject future, empty, reversed or straddling ranges. Active seconds must
  lie between zero and elapsed seconds inclusive.
- Each household/device/child/date has independent opaque IDs, positive
  signed 64-bit sequences and totals. Gaps and offline reordering are fine.
  Reuse of either key succeeds only for an identical full row in that bucket.
  Adjacent intervals count separately. Any other overlap rejects the whole
  upload. Totals sum accepted active seconds per bucket. Never present
  per-device totals as a deduplicated cross-device child allowance or as
  enforced remaining time.
- The harness supplies capture reliability and trusted time. Reject uncertain
  or rolled-back capture even on retry. A bad current sample blocks uploads
  and request operations until a trusted sample reaches the last trusted time.
  Never clip or infer missing usage. No real clock verification or durable
  rollback protection is provided.
- A scoped, single-use request ID asks for 1–30 extra minutes. Pending revision
  1 pins the independently held desired revision. One matching parent decision
  advances to revision 2, approve or decline. Both expire exactly one elapsed
  hour after creation. Expiry or a desired revision change blocks observation,
  decisions and ACKs. Observation returns a copy. An exact current decision
  receipt can repeat and changes only the receipt flag. Nothing grants time.

## Proposed lifecycle (unimplemented)

- **Admission and replay.** Bind each ID and its trusted original capture or
  creation time to the authenticated scope and current enrollment epoch.
  Caller assertions alone are insufficient. Before deduplication, including
  after restore, accept only nonfuture events from this epoch within today
  and the previous 29 household dates. Requests expire one elapsed hour
  after original creation. Reject redated or expired requests so replaying
  a purged ID can never start a fresh hour.
- **Bounds.** Allow at most 1,440 interval rows and 100 request IDs per
  scope per original local date. Reject overflow without evicting any
  in-window deduplication data. Keep replay records by ID and date until
  admission closes for that date. Also bound authenticated assignment
  counts and encoded field lengths before deployment. Keep only timing,
  active seconds, request details and required protocol metadata. Exclude
  URLs, browsing history and free text.
- **Rollover.** Purge usage, totals, requests and replay records as dates
  leave the 30-day window. Clock uncertainty or rollback freezes admission
  and purge. Wall-clock retention deadlines cannot be guaranteed until
  trust recovers and overdue purges run.
- **Export and deletion.** Tell children what is collected. Require separate
  parent authorization for scoped export or whole-day deletion. Export only
  daily totals and minimal request outcomes. Delete reports and retry data,
  including queued copies on reconnect. Replace each deleted day with one
  scope/date marker (no payload or IDs, at most 30 per scope). Deny all
  later uploads and requests for that date until it ages out. Report
  deletion neither authorizes nor revokes live desired grants.
- **Backups.** Exclude reports from future backups. Quarantine restores
  until freshness and deletion checks pass. There is no retroactive erasure
  of existing snapshots, offline copies or prior exports.

## Follow-on slices and acceptance gates

These are future steps only. None authorizes production use.

1. Authenticate household and device over authenticated transport. Verify
   the current protected child binding on every operation. Test sibling and
   household isolation and independently authorize each parent decision.
2. Add bounded, versioned ingestion and persistence. Enforce ID and sequence
   uniqueness and interval overlap checks in one transaction. Test overflow,
   concurrent retries, conflicting writes and stale or revoked assignments.
3. Test trusted day boundaries, clock rollback, epoch changes, replay after
   purge, retention, scoped export, deletion and reconnect. Prove backups
   exclude reports and stale restores cannot resurrect deleted data.
4. Define a separate desired-grant protocol. Test expiry, current revisions
   and exact, repeatable receipts. An ACK records receipt only and never
   proves enforcement.
5. Add read-only UI reports. Test authorized visibility, per-device labels
   and the absence of write actions or inferred remaining time.

## Local evidence at d082f57

The focused command exited 1 against the compiling stub (five failing tests,
then six after adding duplicate ACK fences). All six passed after implementation,
after formatting and after final test refinements. Formatting exited 0.

```sh
GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local go test -count=1 ./reporting245
GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local gofmt -w reporting245/model_test.go reporting245/behavior_test.go
```

Filtered regression only. The first command below initially ran without
the GOCACHE assignment and exited 1 during setup (default cache access
denied). A fresh private temporary cache directory resolved it. The commands
below use a portable example instead of the machine-specific receipt path.
Both filtered runs passed both packages. Explicit exclusions
cover all six listener callers and migration, history, legacy restore and
storage tests. **Unfiltered `go test ./...` was not run.** No application
or network services were used for these checks.

The final verbose run piped to `awk` counted **27 skip lines**. These
top-level cases skipped naturally under the test conditions:

- `TestSyntheticPreviewSQLiteSnapshot`
- `TestSyntheticPreviewPrivateStorage`
- `TestSyntheticPreviewStorageOptIn`
- `TestSyntheticPreviewPublicationAndInspection`
- `TestSyntheticPreviewConcurrentPublication`
- `TestSyntheticPreviewQuarantine`

Helper tests and privileged ownership subtests may also skip. Disposable
encrypted storage was opt-in and disabled. Vet, Compose validation and
tracked diff checks exited 0.

```sh
umask 077
reporting_cache=$(mktemp -d "${TMPDIR:-/tmp}/reporting245.XXXXXXXX")
set -o pipefail; GOCACHE="$reporting_cache" env -u OMANEST_CLI_TEST -u OMANEST_239_ENCRYPTED_DISPOSABLE -u OMANEST_239_CRASH_ROOT -u OMANEST_239_CRASH_PHASE GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local go test -count=1 -v -skip '^(TestPairingTLSCertificatePin|TestPairingTLSRequiresTrustAndPin|TestPairingTLSNoRedirect|TestPairingTLSNoFallback|TestPairingTLSStandardCertificateValidation|TestWebsiteModeClientIntegration|TestBindingsMigrationFromPrevious236Copy|TestBindingsMigrationScratchOwnership|TestBindingsMigrationScratch|TestParentClaimPreservesLegacyDatabase|TestParentRestoreRollbackProductionBlocker|TestOpenHubPrivateStorage)$' ./... | grep -E '^(ok|FAIL|--- (SKIP|FAIL))|--- SKIP: TestOpenHub'
set -o pipefail; GOCACHE="$reporting_cache" env -u OMANEST_CLI_TEST -u OMANEST_239_ENCRYPTED_DISPOSABLE -u OMANEST_239_CRASH_ROOT -u OMANEST_239_CRASH_PHASE GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local go test -count=1 -v -skip '^(TestPairingTLSCertificatePin|TestPairingTLSRequiresTrustAndPin|TestPairingTLSNoRedirect|TestPairingTLSNoFallback|TestPairingTLSStandardCertificateValidation|TestWebsiteModeClientIntegration|TestBindingsMigrationFromPrevious236Copy|TestBindingsMigrationScratchOwnership|TestBindingsMigrationScratch|TestParentClaimPreservesLegacyDatabase|TestParentRestoreRollbackProductionBlocker|TestOpenHubPrivateStorage)$' ./... | awk '/--- SKIP:/{n++} /^ok|FAIL/{print} END{print "skips",n}'
GOCACHE="$reporting_cache" GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local go vet ./...
docker compose config -q
git diff --check
```
