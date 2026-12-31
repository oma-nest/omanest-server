# Local-only trust and pairing contract v2 — server #237

**Status: synthetic server tests and a test-only transport contract.** This
document's version is **2**; it is not policy schema version 2, a new API version,
or a downloadable bundle format. The server executable still serves the existing
loopback HTTP preview. No production handler, listener, Compose setting, database
schema, browser asset or wire schema changes are required by these tests.

The shared `oma-nest/omanest` fixture `examples/shared-device.json` remains the
schema-1 policy reference: a device receives its assigned profiles, which may
include multiple fictional siblings. These tests use generated IDs and fictional
profiles in temporary SQLite databases. They do not demonstrate OS account
identity, client installation, policy enforcement or the shared-computer VM plan.

## v2 trust boundary, before sending an invitation

The local harness supplies all three inputs directly in memory before dialing:

| Input | Contract |
| --- | --- |
| Hub origin | Exactly the fixture's `https://127.0.0.1:<ephemeral-port>` origin. The listener explicitly binds `tcp4` to `127.0.0.1:0`. No DNS discovery or LAN listener. |
| Trust material | An explicit certificate pool containing the harness-generated self-signed certificate. Normal TLS chain, validity and IP-SAN verification remain enabled; system roots are not a fallback. |
| Certificate SHA256 pin | SHA-256 of the complete leaf certificate's DER bytes, compared as 32 bytes. A textual representation would be 64 lowercase hexadecimal characters, not a hash of PEM text, an SPKI pin or the Hub's bearer digest. There is no text-pin parser or bundle loader here. |

The certificate and its private key are ephemeral, synthetic, generated during
each test and held only in memory. The IP SAN is `127.0.0.1`; the certificate's
two-hour validity window is for the fixture only. This is not Hub certificate
issuance or a certificate lifecycle design.

The test client requires TLS 1.2 or later. Standard certificate verification runs
first, then the exact leaf pin is checked in the TLS handshake, before the HTTP
request (including the invitation body) is sent. Matching trust **and** pin allow
enrollment. Wrong pin, empty trust pool, wrong certificate name or expired
certificate fail with zero calls to the counted HTTP handler. Correcting the
test client's trust/pin permits the same, still-unused invitation to succeed.
This is not trust-on-first-use: the harness already knows the expected identity.

No redirect is followed, including 307/308 redirects that could replay a POST.
The harness returns the original redirect response without treating it as an
enrollment success. Redirect tests use a synthetic intermediary; the Hub does
not gain a redirect route. Plain HTTP and other origins are rejected before
transport. The transport's proxy function is nil, and tests set proxy environment
variables and verify that no alternate handler receives a request. There is no
HTTP downgrade, proxy, alternate-origin or default-client fallback after failure.

These rules are implemented only in `pairing_tls_test.go`. A future client must
obtain an independently authenticated origin, trust material and pin before
sending an invitation; this change does not supply that delivery channel. It does
not make invitations entered into the current HTTP preview safe on an untrusted
network, and it does not connect the sibling client to this transport.

## Existing handler behavior, unchanged

| Operation | Verified behavior and limits |
| --- | --- |
| Parent invitation | `POST /api/invite` takes `id` and returns `invite` and integer Unix-second `expires`. Expiry is `floor((now + 10 minutes) in seconds)`, so the effective lifetime may be fractionally shorter than ten minutes. Redemption requires `now.Unix() < expires`; exact expiry is rejected with 401. The host clock is trusted. |
| Replacement | A fresh invitation replaces the previous unused one for that device. The replaced invitation returns 401 without changing household state. A paired device must be revoked before another invitation can be created (409 otherwise). |
| Enrollment | `POST /api/enroll` takes only `invite`; no parent/device bearer is required. Success returns only `deviceId` and a fresh `token`. Sixteen contenders using one invitation against one Hub yield exactly one 200 and fifteen error-only 401 responses; replay is rejected. This tests the supported one-Hub-per-database model, not a multi-process or distributed service. |
| Revoke before enrollment | Parent `POST /api/revoke` removes the outstanding invitation. The old invitation returns 401. A new invitation may subsequently enroll. |
| Revoke after enrollment | Revocation invalidates the token and invitation, clears `paired`, `applied` and `lastAck`, and leaves the sibling device unchanged. The old token cannot read policy or ACK. Re-enrollment uses a fresh token; it does not revive the old bearer. |
| Policy scope | `GET /api/policy` returns the existing four top-level fields: `schemaVersion: 1`, `deviceId`, `revision`, `profiles`. Only profiles assigned to the bearer-authenticated device are returned. Existing query IDs are ignored; they cannot select a sibling. This is characterization, not a new query-validation API. |
| ACK scope and freshness | `POST /api/ack` accepts only `revision` in its JSON body. Query IDs cannot redirect the ACK; JSON `id` or `deviceId` fields return 409. Only the bearer device's exact current revision succeeds. Old, zero and future revisions return 409 without changing household state. Fetch current policy before retrying. ACK is a client report, not proof of enforcement. |
| Parent/device separation | Device tokens and invitations cannot read parent state or authorize parent writes. Neither the legacy parent key nor a claimed parent's session can read policy or ACK. Parent access remains the legacy key while unclaimed and a current session after local claim. A parent bearer alone cannot replace an enrollment invitation. |

Failures checked by the handler tests return only an error and preserve the
household bytes. The two-device tests check both directions of bearer scoping,
then update one profile and verify that the sibling's policy revision and ACK
state remain unchanged. No request or response fields are added.

## Evidence and exact limits

`pairing_test.go` adds six top-level handler tests (ten leaf cases).
`pairing_tls_test.go` adds five top-level TLS tests (ten leaf cases).

The six handler tests passed on the unchanged `b8d57c8` implementation: **initial
GREEN characterization, no invented handler RED and no production fix**.
For the new TLS harness, the test was written before its pinned transport:

```sh
go test -run '^TestPairingTLSCertificatePin$' -count=1 -v ./...
```

That initial run was **RED**: both cases failed with
`test-only pinned transport not implemented`. This was an explicit stub for new
test infrastructure, not a discovered server vulnerability. After implementing
the test-only transport, the matching-pin case and wrong-pin/same-invitation case
were **GREEN**, along with the additional TLS boundary cases:

```sh
go test -run '^TestPairing' -count=1 -v ./...
go test -race ./...
go vet ./...
docker compose config -q
git diff --check
```

The checks establish local handler and transport behavior only. They do not
verify a deployed service, Docker restart, real client or LAN pairing. All
network fixtures are in-process and loopback-only; all SQLite state is temporary.

**Still absent / production blockers:**

- No trusted bundle delivery, authenticated installer/update channel, trust
  bootstrap, certificate rotation or pin replacement protocol.
- No parent phrase approval or human identity confirmation flow.
- No device key generation/provisioning or device certificate issuance; the
  existing device credential remains a bearer token, not mTLS or key possession.
- No active Hub HTTPS listener, production HTTPS configuration, real certificate,
  LAN publication or proxy deployment support.
- No rollback authority, external freshness anchor or recovery design. Whole
  database restores can resurrect earlier invitations, tokens, sessions, policy
  revisions and approvals. TLS does not repair that inherited blocker. The
  existing restore characterization tests remain relevant; this slice adds no
  restore protection.
- No cancellation guarantee for an already-authorized in-flight read, recall of
  downloaded data, client enforcement, or rollback-proof offline policy. A
  locally current ACK is not evidence of any of those properties.

Keep the existing HTTP preview on trusted loopback. This contract is not approval
to deploy it or to treat #237's client/production onboarding work as complete.
