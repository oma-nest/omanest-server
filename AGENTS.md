# omanest-server — contributor instructions

Build the self-hosted parent dashboard and device API here. Read `README.md` and the shared policy fixture in `oma-nest/omanest` first.

- Use Go, SQLite, embedded browser assets and Docker Compose. Keep development ports bound to loopback. Never mount the host Docker socket or include private signing keys in the Hub.
- Authenticate the parent separately from devices. Scope reads and acknowledgements to the authenticated device, not a supplied ID. Make enrollment one-time and expiring. Do not log or commit keys, invitations, sessions, databases or household data.
- Write a failing test first. Run `gofmt`, `go test ./...`, `go vet ./...` and `docker compose config -q` when the corresponding files exist. Use an isolated volume for restart tests. Verify sibling isolation and stale revisions before claiming sync works.

## Working agreement

- Use a separate branch and open a pull request for every change, including documentation. Never commit or push directly to `main` or `master`. Leave merging to the maintainer.

- Inspect status and existing changes before editing. Preserve unrelated work. Keep each change small, with tests and documentation appropriate to the feature.
- Never use real child information in tests, issues, public commits or screenshots. No keylogging, screenshots of child activity or collection of full browsing histories.
- Distinguish planned behavior from verified functionality. Report the commands run, what passed and anything not checked. Keep the project MIT licensed.
