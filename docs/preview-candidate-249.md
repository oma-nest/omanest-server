# Fizzy #249: server preview candidates

This local source implementation adds an independent server build identity and a
post-merge candidate workflow. It does not authorize a public release or deployment.

## Version surface

`hub --version` prints exactly one JSON object and a newline:

```json
{"version":"0.1.0-preview","sourceSha":"unknown"}
```

The SemVer preview base is maintained in `version.go`. It does not follow the
client version or version any policy schema, wire envelope, approval snapshot or
edit revision. Ordinary local builds use `unknown` because a checkout can have
local modifications. The candidate build sets `main.buildSourceSHA` with the full
40-character commit SHA using Go linker flags. No timestamp is emitted, so wall
clock time does not enter this metadata. A later preview can change the base
through normal source review; different candidates with the same base are
identified by their full SHA and per-binary checksums. The manifest also records
the workflow run ID and attempt so reruns can be distinguished.

This command runs before any storage initialization or HTTP listener and rejects
extra arguments without opening storage. No authentication, schema, runtime
defaults, dashboard, API response or data migration changes are introduced.

## Candidate workflow boundary

`.github/workflows/preview-candidate.yml` runs only on a `push` to `main`, with a
job guard for `oma-nest/omanest-server`, non-fork repository and non-deletion push.
There is no PR, tag, manual dispatch or reusable-workflow trigger. A merged PR's
main push is the intended trigger; the workflow does not itself enforce repository
merge policy and would also accept a direct upstream main push.

The job uses a GitHub-hosted `ubuntu-24.04` runner, `contents: read`, immutable
action commit pins and checkout with `persist-credentials: false`. Checkout uses
the event's full `github.sha`, not a moving branch ref. Full history makes the
existing pinned historical migration test available. Setup Go reads the exact
patch version from `go.mod` (currently `1.26.12`), disables caching and automatic
toolchain upgrades, then verifies the selected version. It verifies dependencies,
formatting, `go test ./...`, `go test -race ./...`, `go vet ./...` and the Python
standard-library manifest tests. Checkout SHA and cleanliness are checked before
testing and again immediately before building. Module files are read-only.

Both binaries are built from that checkout using `CGO_ENABLED=0`, `GOOS=linux`,
`GOARCH=amd64` or `arm64`, `-trimpath`, and the same injected source SHA. The amd64
binary's `--version` is exercised on the hosted runner and provides the manifest's
version. ARM64 is cross-compiled, not executed by this workflow.

The upload contains only:

- `omanest-server-linux-amd64`
- `omanest-server-linux-arm64`
- `manifest.json`: manifest schema version, component, server version, full source
  SHA, exact Go version, positive JSON integers `runId` and `runAttempt`, and
  each binary's filename, OS, architecture and SHA256.

The manifest helper rejects missing/empty binaries and a version/source mismatch.
It hashes actual bytes in bounded 64 KiB chunks using Python 3.9-compatible
`hashlib.sha256().update()` calls. `build_manifest` requires both `run_id` and
`run_attempt` as positive integers; booleans, nonintegers, zero and negatives are
rejected. The CLI requires explicit `--run-id` and `--run-attempt` arguments,
parses them as positive integers and emits JSON numbers, not strings. The
main-only workflow supplies `--run-id "$GITHUB_RUN_ID"` and
`--run-attempt "$GITHUB_RUN_ATTEMPT"`; neither value is inferred by the helper.
Checksums describe the exact binary bytes, not the artifact ZIP; they are not
signatures or attestations. Downloaded binaries may need their executable bit
restored. Artifact names include source SHA, run ID and run attempt, with seven-day
retention and failure on missing upload files. Only successful checks/builds reach
the upload step. CI artifacts are subject to repository Actions access rules and
must not be treated as confidential distribution.

This workflow builds no Docker image, publishes no image/tag/GitHub Release,
performs no signing or deployment, references no configured secrets, and uses no
Docker socket, signing key, environment or household data. The platform's ordinary
read-only checkout token and artifact service remain necessary to run Actions.
The existing `ci.yml` and Dockerfile are unchanged; existing CI separately includes
Docker validation/build steps. This change makes no production recovery or
enforcement claim and does not resolve any documented restore rollback blocker.

## Historical verification: original implementation pass

The following evidence was recorded by the original implementation pass. Go
tests, race/vet and builds were not rerun by the review-blocker session. The
original lint/guard results are retained here; current Python, lint, formatting
and whitespace checks are recorded separately below.

Historical local checks on 2027-01-01 used this uncommitted worktree on branch
`feat/preview-candidate-version-249`, based on
`2a95eeec9d0f6aea6600b079b1611fd60861c2a5`, on macOS arm64. The coordinating
agent reported reading the shared
`oma-nest/omanest/examples/shared-device.json` fixture; the review-blocker session
did not reread or modify it.
`GOTOOLCHAIN=go1.26.12 go version` confirmed `go1.26.12 darwin/arm64`; no module
version change or fallback toolchain was needed.

Historical test-first evidence:

- `GOTOOLCHAIN=go1.26.12 go test -run '^TestVersionCLI' -count=1 .` first failed:
  `--version` reached storage and the old usage path. Both storage cases and the
  extra-argument case passed after implementation.
- `GOTOOLCHAIN=go1.26.12 go test -run '^TestVersionLinkedSourceSHA$' -count=1 .`
  first failed with `not a directory`; after implementation, the actual linked
  executable printed the exact expected version and synthetic full SHA.
- The original record reported that `python3 -B -m unittest discover -s scripts -p 'test_*.py' -v`
  first failed because `candidate_manifest` did not exist, then passed five tests.
  That record did not establish the interpreter path/version. The five-test green
  claim does **not** hold on Python 3.9.6: the review baseline below reproduced two
  errors from unavailable `hashlib.file_digest`. It reproduced five passes only
  with the default Python 3.15.3. The original tests cover metadata/checksums,
  byte changes, missing/empty binaries and source/version/toolchain validation.

Historical validation commands and results (original implementation pass):

| Command/check | Result |
| --- | --- |
| `GOTOOLCHAIN=go1.26.12 gofmt -w main.go version.go version_test.go`, then `gofmt -l .` | Formatted; no outstanding formatting differences |
| `GOTOOLCHAIN=go1.26.12 go test -run '^TestVersion' -count=1 .` | Passed |
| `GOTOOLCHAIN=go1.26.12 go test -count=1 ./...` | Passed both packages |
| `GOTOOLCHAIN=go1.26.12 go test -race -count=1 -json ./...` | Passed both packages: 404 test/subtest passes, 28 skips, no failures |
| `GOTOOLCHAIN=go1.26.12 go vet ./...` | Passed |
| actionlint v1.7.7 via an isolated local scratch executable, with `-color .github/workflows/preview-candidate.yml` | Passed offline after installing the validator in scratch |
| Ruby YAML parse plus offline assertions | Passed trigger/permissions/pins/upload checks and 120 job-guard contexts |
| `git diff --check` | Passed |

The historical race run's 28 skips were the optional companion-client integration (no
`OMANEST_238_CLIENT_BIN`), two ownership cases requiring chown privileges, and 25
opt-in synthetic backup filesystem cases. No opt-in storage or privilege was
enabled. Existing historical migration, sibling isolation and stale-revision
regression tests passed; this does not add a new synchronization claim.

In the original implementation pass, both Linux architectures also cross-built
locally with the workflow's
`CGO_ENABLED=0 GOOS=linux GOARCH=<arch> go build -trimpath` flags and Go 1.26.12.
These **test-only binaries** inject
`-ldflags '-X main.buildSourceSHA=0123456789abcdef0123456789abcdef01234567'`;
that is a synthetic test value, not the checkout SHA or a merged candidate claim.
A native macOS build executed `--version`; its output was passed to the manifest
CLI against the two Linux files. Independently recomputed hashes matched both
manifest entries, and repeated manifest generation produced identical JSON.
`file` identified static x86-64/AArch64 ELF binaries; `go version -m` confirmed
Go 1.26.12, Linux, each architecture, `CGO_ENABLED=0` and `-trimpath=true`.
The Linux binaries were not executed on macOS. This checks cross-compilation and
manifest logic, not reproducibility across machines or a clean merged build.

The original implementation pass recorded no Docker/Compose command, privileged
test, image build, release, signing or deployment, and no commit, push or PR.
Those statements describe that original pass only.

## Review-blocker verification: current local pass

This Codex CLI session retained `feat/preview-candidate-version-249` and edited
only `scripts/candidate_manifest.py`, `scripts/test_candidate_manifest.py`,
`.github/workflows/preview-candidate.yml` and this document. Existing changes in
`README.md`, `main.go`, `version.go` and `version_test.go` were preserved.
No Go code was changed by this session. All fixtures added here are synthetic.

Interpreter checks in this session (`command -v python3` and each interpreter's
`--version`) established:

| Invocation | Path | Version |
| --- | --- | --- |
| `python3` | `/opt/homebrew/bin/python3` | 3.15.3 |
| `/usr/bin/python3` | `/usr/bin/python3` | 3.9.6 |
| `python3.11` | Locally resolved interpreter (home-local path omitted) | 3.11.15 |

The portable `python3.11` command below represents the home-local interpreter
invoked in this pass, which locally resolved to Python 3.11.15.

Before edits, `/usr/bin/python3 -B -m unittest discover -s scripts -p 'test_*.py' -v`
ran five tests and failed with two `AttributeError` errors in checksum and
missing-binary tests because `hashlib.file_digest` was absent. The exact documented
command `python3 -B -m unittest discover -s scripts -p 'test_*.py' -v` passed all
five on **3.15.3**, not 3.9.6.

Each focused test below was added and executed before its implementation change.
Each step then ran the full suite with
`/usr/bin/python3 -B -m unittest discover -s scripts -p 'test_*.py' -v` before
starting the next behavior. GREEN counts in the table refer to that full suite.

| Cycle and exact RED command | Observed RED | Subsequent GREEN |
| --- | --- | --- |
| 1: `python3 -B -m unittest discover -s scripts -p 'test_*.py' -k test_streams_bytes_without_file_digest -v` | One test errored on missing `hashlib.file_digest`, deliberately removed even on 3.15.3 | Six tests passed on 3.9.6; the same focused command also passed on 3.15.3 |
| 2a: `/usr/bin/python3 -B -m unittest discover -s scripts -p 'test_*.py' -k test_run_ -v` | Two tests: three missing-argument assertion failures and two unsupported-argument errors | Eight tests passed after required arguments and JSON fields were added |
| 2b: `/usr/bin/python3 -B -m unittest discover -s scripts -p 'test_*.py' -k test_run_fields_reject_nonpositive_and_nonintegers -v` | One test with 20 invalid-value subtest failures (`ValueError` not raised) | Nine tests passed after strict positive-integer validation |
| 3a: `/usr/bin/python3 -B -m unittest discover -s scripts -p 'test_*.py' -k test_cli_ -v` | Three tests with 20 failures: unrecognized flags, missing plumbing and incorrect argument errors | Twelve tests passed after CLI parsing and argument plumbing |
| 3b: `/usr/bin/python3 -B -m unittest discover -s scripts -p 'test_*.py' -k test_workflow_passes_run_arguments -v` | One test with two failures for missing workflow arguments | Thirteen tests passed after adding the two quoted arguments |

During cycle 1, the first full 3.9 run after the streaming change exposed a test
cleanup error: `mock.patch.object(create=True)` tried to delete an already removed
attribute. The test was corrected to restore the module dictionary using
`mock.patch.dict`; the full six-test GREEN above followed that correction.
The regression checks both synthetic files across multiple bounded reads, including
the final partial chunk, against independently computed in-memory byte digests.
CLI integration tests invoke `sys.executable` with `-B`, so each interpreter below
also exercises its own CLI subprocesses. They cover valid JSON integers and
checksums, each/both omitted flags, missing values, malformed values and nonpositive
values. Existing binary/source/version/toolchain checks remain covered.

Final commands and results from this review session:

| Command/check | Result |
| --- | --- |
| `python3 -B -m unittest discover -s scripts -p 'test_*.py' -v` | All 13 passed on `/opt/homebrew/bin/python3` 3.15.3 |
| `/usr/bin/python3 -B -m unittest discover -s scripts -p 'test_*.py' -v` | All 13 passed on 3.9.6 |
| `python3.11 -B -m unittest discover -s scripts -p 'test_*.py' -v` | All 13 passed on 3.11.15 |
| Isolated local scratch actionlint executable with `-version` | Existing scratch binary reports v1.7.7; nothing installed |
| Same isolated local scratch actionlint executable with `-color .github/workflows/preview-candidate.yml` | Passed, no diagnostics |
| `gofmt -l .` | No output; no Go files reformatted |
| `git diff --check` | Passed |

The actionlint checks used the scratch executable by its explicit path (omitted
here), not a bare `actionlint` command on `PATH`.

The workflow edit adds only the run ID and run attempt arguments. Trigger, guards,
permissions and action pins remain unchanged. The static argument regression and
local actionlint check do not establish hosted execution.

Go tests, race tests, vet and builds were **not rerun** in this review pass; the
Go/build evidence above remains historical. No Docker/Compose, VM, signing,
release or deployment was run. Hosted CI, hosted Linux tests and artifact upload
remain unrun; no clean merged build is claimed. At the time of this review pass,
the work remained local: no commits, pushes or PRs had been made, and no subagents
were used.
