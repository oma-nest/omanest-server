# OmaNest Hub

[Full OmaNest plan](PLAN.md) · Release 1 scope, architecture, rollout and acceptance tests.

A local development server for OmaNest, an independent parental control project for Omarchy. Set up profiles, assign multiple children to one computer and test the device protocol. Built with Go, SQLite and embedded browser assets.

**This is a server preview, not a working parental control system.** No Omarchy agent, installer, account mapping or on-device enforcement is included. Acknowledgement is a test client’s report, not proof of enforcement. Use fictional data.

## Start with Docker Compose

From this directory on a host running Linux containers:

```sh
docker compose up -d --build
docker compose exec hub /hub key
```

Open `http://127.0.0.1:8787` on that computer. Paste the parent key into the unlock form, not a URL, issue or chat. If startup is still in progress, wait for `GET /healthz` to return 200. To change the host port, set `OMANEST_PORT` before starting Compose.

1. Add a child. Set a daily allowance in minutes, a desktop layout and explicit app IDs and hostnames. Empty lists mean no entries allowed. These are desired rules only.
2. Add a computer, select one or more profiles and save. A profile edit updates the desired revision of each assigned computer.
3. Use **Create invitation** to pair a local API test client. Refresh to see the last acknowledged revision. Revoke the device to invalidate its token; this cannot recall data already downloaded.
4. Use **Lock** to clear the browser page. The key is kept in page memory, not local storage. Locking does not rotate it.

Stop with `docker compose down`. The named volume preserves the database; do not remove it unless you intend to erase all data. Run one Hub process per database. Protect the volume and all backups: the parent key is stored in the database and anyone with Docker access can retrieve it. Device tokens and invitations are stored as digests.

**Keep this preview on loopback.** It uses HTTP and bearer secrets, without TLS or separate parent accounts. Do not publish the port on your LAN or the internet. Only run it on a trusted development machine, isolated from untrusted containers. Hardened network access and signed installers are future work.

Hub startup secures an owned data directory to `0700` and its database to `0600` before opening SQLite, including existing Docker volumes. New databases are created with mode `0600`. Symlinks, multiply linked files, unowned storage and untrusted writable ancestors are rejected. The sole symlink exception is macOS's root-owned `/var` → `/private/var` system alias under a protected root directory; every canonical storage ancestor is still checked. Existing keys and household state are preserved. Storage initialization requires Linux or macOS filesystem permissions.

## Offline local backup

Stop the Hub before backing up. On a trusted Linux or macOS host with a local filesystem, use the local `hub` binary and the existing data directory:

```sh
mkdir -m 700 "$HOME/omanest-backups"
OMANEST_DATA=/path/to/existing/data hub backup "$HOME/omanest-backups/hub-backup.db"
```

The command uses a SQLite-native snapshot, starts no HTTP server and makes no network requests. It requires an existing Hub database and an existing destination parent directory owned by the current user with mode `0700`, under trusted ancestors. It does not create directories or change their permissions. Use a local filesystem supporting Unix permissions and hard links. On macOS, ACL access grants and unrecognized ACL entries are rejected; deny-only entries with named user/group principals or canonical UUID principals are accepted. The system `/bin/ls` must be available. Unsupported platforms or filesystem operations fail closed. Existing destinations, including symlinks, are never overwritten; choose a new filename each time. A successful backup is a `0600` file; temporary snapshot files are removed on failure.

**The backup is unencrypted and contains the parent key and household data. Protect it as a secret.** Keep it out of repositories, logs, issues and shared or cloud-synced directories. This is a local preview backup command, not a production recovery flow. Restoration is tested using isolated temporary copies; there is no restore CLI, encrypted backup or recovery kit yet. The preview remains loopback-only.

Success requires syncing the snapshot bytes, publishing without overwriting, removing the temporary name and syncing the parent directory. If finalization fails after publication, the command reports failure and retains the destination with uncertain crash durability. Preserve that file and retry with a new destination filename.

## Local API

Use JSON bodies and `Authorization: Bearer <key>` for parent calls. Device calls require the device token instead. Do not log either credential.

| Method and path | Access | Behavior |
| --- | --- | --- |
| `GET /api/state` | Parent | Profiles, assignments, pairing and acknowledgement state |
| `POST /api/profiles` | Parent | `name`, `dailyMinutes` (1–1440), `layout` (`guided` or `standard`), `paused`, `allowedApps` and `allowedHosts` arrays |
| `POST /api/devices` | Parent | `name` and nonempty `profileIds` array |
| `POST /api/invite` | Parent | Send device `id`; returns a single-use `invite` valid for 10 minutes. Replaces prior unused invitation. |
| `POST /api/enroll` | Invitation | Send `invite` without bearer header; receive `deviceId` and `token` once. Treat the invitation like a password. |
| `GET /api/policy` | Device | Current `schemaVersion`, `deviceId`, `revision` and assigned `profiles` only |
| `POST /api/ack` | Device | Send `revision` after applying the policy. On 409 fetch the newest policy. |
| `POST /api/revoke` | Parent | Send device `id` to invalidate its invitation or token |

To edit, include the existing `id` and current `revision` with the full writable fields. A stale edit returns 409. The client should fetch the latest snapshot on reconnect instead of replaying old pause commands. Device revision numbers are independent of profile revision numbers.

## Development

GitHub Actions checks Go formatting, runs race tests and vet on pull requests and branch pushes, and validates Docker Compose and builds the Docker image on Linux.

```sh
go test -race ./...
go vet ./...
docker compose config -q
```

Tests use temporary SQLite databases. The Docker build runs tests and vet before producing a non-root image. See `AGENTS.md` for repository conventions and the [OmaNest project](https://github.com/oma-nest/omanest) for the shared-computer acceptance criteria.

## License

[MIT](LICENSE) © 2026 OmaNest contributors.
