# OmaNest — product and engineering plan

**Release 1 scope · revision 1 · MIT · independent of Omarchy and Omarchy Kids**

OmaNest lets a parent set rules once from a phone or computer. A child signs in to a real Omarchy desktop, sees how much time is left and can ask for more. A shared computer gives each sibling a separate account, files, rules and timer. If the home server goes to sleep, the computer still honors the last rules it received.

**What works now:** the Hub preview runs locally in Docker, stores settings in SQLite and supports profiles, computer assignments, pause and resume, single-use enrollment, policy retrieval, acknowledgement and revocation through a test API. It has been exercised on Linux with a browser and test clients. Its parent key and device bearer tokens are for trusted, loopback-only development over HTTP. Use fictional data.

**What does not work yet:** there is no enforcing Omarchy client, signed installer, client builder, live time accounting, secure LAN deployment or production recovery flow. Saving a rule is not enforcing it. Everything below is a design target or acceptance test unless identified as preview behavior.

## 1. Product decisions

| Decision | Release 1 commitment |
| --- | --- |
| Hosting | One self-hosted Hub. Docker Compose on Windows, macOS and Linux. No required cloud account or subscription. |
| Computers | Personal laptops and shared computers from the start. Install once per machine, not per child. |
| Management | Responsive web dashboard on the home network or through a private VPN. No internet-facing management port by default. |
| Controls | Screen time, application restrictions **and** website restrictions. All three must pass on both types of machine. |
| Experience | Guided and Standard layouts on Omarchy. Changing a layout never grants extra permissions. |
| Distribution | Signed prebuilt client by default, plus a server-side source build option. Rules update without reinstalling. |
| Ownership | Parents control enrollment, policy, records and recovery. Children can see the rules and what is collected. |

### A day on a shared computer

Sam signs in, uses a drawing app and visits a school portal. Sam signs out with 20 minutes left. Alex signs in and can open a game that Sam cannot. Alex's time comes from a separate allowance. When Sam returns that day, the same 20 minutes remain. Pausing Sam must not lock out Alex or the parent.

A second laptop assigned to Sam gets the same profile rules but has a **separate daily budget** in Release 1. Show this per-device scope wherever a parent edits or reads limits. Do not imply that usage is pooled across machines.

## 2. Where the work lives

| Repository | Responsibility |
| --- | --- |
| [omanest](https://github.com/oma-nest/omanest) | Product scope, shared policy examples, versioning decisions, acceptance tests and release notes. |
| [omanest-server](https://github.com/oma-nest/omanest-server) | OmaNest Hub: Go service, embedded web dashboard, SQLite, parent authentication, enrollment, rule distribution, reports and the boundary to an isolated package builder. |
| [omanest-client](https://github.com/oma-nest/omanest-client) | Rust system service, account binding, offline enforcement, unprivileged Qt/Quickshell interface, Omarchy bar integration, packaging and rollback. |

All three repositories carry this full `PLAN.md` so a checkout is useful on its own. Treat the project repository as the reference copy. For a plan change, update the revision and open linked pull requests with identical content in all three repositories. Follow `AGENTS.md`: no direct commits or pushes to `main` or `master`, including documentation changes. Leave merging to the maintainer.

### Target architecture

```text
Parent browser ─── HTTPS ───────────────────────► OmaNest Hub ───► SQLite volume
                                                      ▲   │
                 client-initiated authenticated sync   │   └──► isolated build queue
                                                      │         separate signing step
Omarchy computer ─────────────────────────────────────┘
  ├─ system service: account mapping, policy, timer, protected counters
  └─ child session: Guided or Standard desktop, bar, requests and alerts
```

The parent changes desired state on the Hub. Each client opens its own connection, receives updates over that connection and enforces them locally. Do not require inbound ports, SSH access to a child's computer or a remote command shell. Keep privileges out of the bar and launcher. Closing either must not disable enforcement.

## 3. Installation and enrollment

1. **Start the Hub.** Offer one Compose service with automatic restart and one persistent data volume. Support Docker Desktop with Linux containers on Windows and macOS and Docker Engine with Compose on Linux. Recommend an always-on host. Test x86-64 and ARM64 Hub images separately.
2. **Claim it locally.** Use a single-use setup code to create the parent login, set the household time zone, establish a trusted HTTPS address and save an offline recovery kit. Guide phone users through certificate trust. Keep the current preview bound to loopback until this is ready.
3. **Add profiles and a computer.** Name the computer, select one or more children and assign their rules. Adding a sibling later should not require reinstalling. A parent can revoke a lost computer or replace its enrollment.
4. **Download a bundle.** Include a signed Arch package, Hub address, server fingerprint and short-lived single-use invitation. Never include a parent credential or reusable device secret. Support direct download or transfer by USB. If the invitation expires, issue a new one without rebuilding the package.
5. **Install with parent approval.** Check the OS, architecture, login manager and account isolation first. Verify the package with a trusted signing key, back up affected settings and create or bind one non-admin Linux login per child. Stop safely if a child has administrative access or isolation cannot be established.
6. **Confirm both screens.** Generate the device key on the computer. Compare a pairing phrase and approve on the Hub before issuing a device certificate. Show **Ready** only after verifying the assignments, applying the first policy and testing time, app and site rules for each account.

### Build once, enroll many times

The normal path uses a cached signed package. **Build from source** is a separate opt-in job on the server. Pin a source release and dependencies, compile in an isolated Arch Linux x86-64 environment, run tests and produce a `.pkg.tar.zst` with build metadata and checksums. Require a separate approval and signing step. Do not mount the host Docker socket or expose family data or signing keys to the dashboard or build worker.

Test the x86-64 builder on Apple silicon under emulation. When a build environment is unsupported, offer a compatible signed prebuilt and explain the limitation. Publish a tested matrix of host, client, architecture and upgrade paths. Do not promise arbitrary machines are supported.

## 4. Parent and child experiences

### Parent dashboard

- **Overview:** show each child's assigned computers, last contact, remaining allowance and bedtime. Distinguish recent reports from live information. Surface pending requests and unsynchronized settings.
- **Children:** manage names, avatars, optional age presets, layouts, daily budgets, school-day and weekend schedules, apps and sites. Presets are editable starting points, not automatic permissions.
- **Quick actions:** pause, resume, grant 15 or 30 minutes, or lock until tomorrow. Identify the child, affected computers, expiration and acknowledgement status. Extra minutes do not move bedtime without explicit approval.
- **Computers and downloads:** enroll, inspect mappings, see client versions and health, compare desired and acknowledged revisions, revoke access, download installers and approve upgrades.
- **Requests and reports:** approve or decline time, app or site requests. Show daily and weekly totals without recording browsing history. Give time-limited grants a clear expiry.
- **Settings:** manage parent access, household time zone, backups, restore, retention and recovery. Keep administrative actions separate from normal child sessions.

### Child desktop

| Guided | Standard |
| --- | --- |
| Large launch targets for approved apps and sites, simple navigation and a prominent timer. | Familiar Omarchy workspaces, permitted shortcuts, launcher, themes and a bar timer. |
| Suitable for younger children or someone who prefers fewer choices. | Suitable for children ready for a fuller desktop. Programming tools require an explicit policy decision. |

Both layouts use the same service. Show a countdown, a five-minute warning, a clear reason for a restriction and a way to ask for more time or access. Preserve unsaved work at expiry. A request from the restricted screen must not unlock the desktop. Show when approval is unavailable offline.

## 5. Rules and local enforcement

**Account isolation.** Authenticate each child independently; an avatar picker is not authentication. Bind the device identity and authenticated local user ID to a parent-approved profile. Protect against automatic login into a parent account, unintended admin rights and stale account mappings. Start with sign-out followed by sign-in rather than concurrent child desktops. If a managed login has no valid policy, require parent recovery instead of granting unrestricted access.

**Time.** Count active, unlocked time. Stop charging on idle, lock, sleep or sign-out. Apply the household time zone, allowed windows, daily budget, bedtime, pauses and temporary grants together. Use elapsed time within sessions, persist counters across reboots and test day boundaries, daylight-saving changes and clock rollback. Require trusted time or parent recovery before granting a new allowance when the clock is suspect.

**Apps.** Resolve approved app IDs to supported programs. Hiding an icon is not enforcement. Test direct execution, opening files through handlers and launches from other allowed apps. Do not combine unrestricted shells or interpreters with a claim of strict app-only access. Document unsupported configurations.

**Websites.** Begin with one managed browser. Support approved-only sites and a separate blocked-sites mode. Define hostname, subdomain and redirect behavior explicitly. Test alternate browsers, web views and links from allowed programs. An allowlist is not full content classification. A child's browsing policy must not change a sibling's or parent's browser settings.

## 6. Data and synchronization

Use the [shared-device example](https://github.com/oma-nest/omanest/blob/main/examples/shared-device.json) as the common starting point, not an installable policy. Keep identifiers opaque. Version the wire format separately from a profile edit or a device's desired revision. Document compatibility and migration behavior before changing a contract.

| Record | Essential state |
| --- | --- |
| Household and parent | Time zone, authentication, recovery settings and retention policy. |
| Profile | ID, revision, layout, schedule, allowance, approved apps, website mode and rules, pause and grants. |
| Device and assignment | Device identity, credential status, client version, mappings from local users to profiles, last contact and desired/applied revisions. |
| Usage and request | Child, device, local day, deduplication ID, daily totals, decision and expiry. |

The preview supports parent state and profile/device writes, invitation and revocation, plus device enrollment, policy fetch and acknowledgement. See the [Hub README](https://github.com/oma-nest/omanest-server/blob/b64c3c44be669f498aaacef9c726b9efd1348a29/README.md#local-api) for its routes. Production sync should use authenticated HTTPS with per-device certificates, reconnect with backoff and use a persistent outbound channel or polling. Scope every fetch and acknowledgement to the authenticated device. Use conflict checks on edits and reject stale revisions. Never transmit shell commands.

### What Pause means

| Situation | Parent sees | Computer does |
| --- | --- | --- |
| Connected | Pending until the current revision is acknowledged. | Apply the rule locally, then acknowledge that revision. |
| Device offline | Last known state and a pending change, not a live countdown. | Continue the last verified schedule and remaining allowance. |
| Parent resumes before reconnect | Latest desired state is Resume. | Fetch the newest valid snapshot. Do not replay the obsolete pause. |
| Hub offline | Dashboard and new approvals unavailable. | Keep enforcing cached rules. Allow protected local recovery. |
| Device credential revoked | Access revoked; offline state cannot be recalled. | No further authorized sync. Recovery or fresh enrollment requires the parent. |

Queue usage locally during outages. Retry uploads idempotently to avoid counting the same interval twice. Expire temporary actions, reject stale acknowledgements and update only devices assigned to the changed profile. A reported acknowledgement is not independent evidence of enforcement.

## 7. Privacy, security and recovery

- Keep family records on the Hub and managed devices. Collect only necessary daily totals, requests and device health. Target 30 days of history by default, with export and deletion. Tell children what is collected. Never collect keystrokes, desktop screenshots or full browsing histories.
- Keep credentials, invitations, databases, household data and recovery material out of logs, repositories, images, issues and test evidence. Use synthetic identities and reserved example domains. Protect backups and storage as secrets.
- Separate parent authentication from device credentials. Test invitation expiry, replay, replacement, revocation and device isolation. A device cannot read a sibling machine's policy or perform parent actions.
- Supply an encrypted backup of settings and required keys. Test restoration on a clean host, re-enrollment after loss and recovery with the Hub completely unavailable. Explain which credentials need rotation after a compromise.
- Sign updates, preserve prior settings and support rollback. A parent-only uninstall restores the previous setup without deleting personal files. Never depend on access to the original Hub to recover the computer.
- Scope protection to supported non-admin child accounts. Do not claim resistance to an administrator or someone with physical control of boot media. Never test experimental restrictions on a daily-use computer.

## 8. Delivery plan and acceptance criteria

These are release gates, not a list of completed features. Hub prototyping can run in parallel with client feasibility work.

| Stage | Deliverable | Evidence required to proceed |
| --- | --- | --- |
| 0 · Prove isolation | Disposable Omarchy installation with two child accounts and one protected parent. | Run the [shared-computer test](https://github.com/oma-nest/omanest/blob/main/docs/shared-computer.md). Verify sign-out, alternate login, reboot, clock changes, desktop closure, outage, OS update and offline parent recovery. Stop if isolation or recovery fails. |
| 1 · Hub foundation | Persistent rules, parent access, device enrollment, latest-state sync and separate assignments. | Test stale edits, expired and reused invitations, wrong-device access, pause/resume convergence, persistence and backup restore. Validate authentication and HTTPS before network access. |
| 2 · Client and layouts | System service, protected counters, managed sessions, Guided and Standard UI and the bar. | Closing the UI does not disable restrictions. Changing layouts does not grant access. Verify idle/sleep accounting and a blocked session that preserves work. |
| 3 · Household pilot | One shared computer, one dedicated laptop, a phone and a parent approval flow. | Exercise all three control types on both machines. Change one child's rules over LAN and VPN, verify sibling isolation, request 15 extra minutes and reconcile offline use without double counting. |
| 4 · Distribution | Cross-platform Compose setup, isolated builds, signed bundles and updates. | Install on fresh and existing supported Omarchy systems from each supported host. Test mismatched and expired bundles, upgrades, rollback, restore, offline recovery and clean removal. |
| 5 · Release 1 | Compatibility matrix, parent guide, child-facing privacy notice, troubleshooting guide and release notes. | Record tested versions and sanitized pass/fail evidence for every supported combination. Block release for unresolved isolation, enforcement, recovery or credential leaks. |

## 9. Later work and open questions

After Release 1, consider management without a household VPN, native server installers, additional Linux clients, pooled minutes, advanced content filtering, educational goals, school mode, rewards, and optional Home Assistant or UniFi integrations. For pooled minutes, reserve bounded allowances per machine before going offline so two devices cannot spend the same minutes. Explain that unused reservations may remain unavailable until reconnection.

Before the household pilot, settle the supported Omarchy login and session controls, application enforcement mechanism, managed browser policy, idle threshold and clock recovery behavior. Before distribution, settle certificate onboarding, package-signing custody, key rotation and the supported host/client matrix. Record the tests behind each decision and narrow support rather than silently relaxing a rule.
