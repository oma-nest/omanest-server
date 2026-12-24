# OmaNest Hub

The planned self-hosted parent dashboard and device service for OmaNest. **Design stage: no running service or distributable image yet.**

## First milestone

Use the shared-device fixture in the sibling `omanest` repository. Support one enrolled computer with two child assignments and independent screen-time, app and website rules. A profile update must not alter its sibling’s access.

## Proposed design

- Go service, embedded browser dashboard and persistent SQLite storage. Docker Compose on Windows, macOS and Linux. Home network and private VPN first.
- A parent approves a short-lived, single-use invitation. The client generates its own key locally. Authenticate every device and restrict its access to its own assignments.
- Publish versioned desired state over client-initiated HTTPS. Keep commands pending until acknowledged. Never expose a remote shell.
- Store daily totals per device and child. Deduplicate retries. Show last contact instead of implying offline devices have live usage data.
- Package a signed client plus enrollment information. Keep source builds isolated from the Hub, signing credentials and family data.

## First checks

Reject expired and reused invitations. Prevent cross-device reads. Verify an offline pause followed by resume converges to resume after reconnect. Test backup restoration before a household pilot.

## License

[MIT](LICENSE) © 2026 OmaNest contributors.
