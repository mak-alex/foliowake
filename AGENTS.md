# Foliowake

Self-hosted ebook library and reader. Go core, shared web UI, MyGo desktop and Android, CLI/TUI. See [architecture](docs/ARCHITECTURE.md), [UX](docs/UX.md), and the [live roadmap](https://github.com/mak-alex/foliowake/issues/13).

- Work through Issues and focused PRs. Reproduce regressions, review before merge, and update the issue with verified results.
- Keep domain packages independent of UI. Register handlers explicitly at composition boundaries. Keep MyGo for native shells.
- Use `context.Context` for long operations. Bound queues, scans, and retries. Keep network and archive I/O off the UI thread.
- Read device data first, then the home server, then OPDS where applicable. Keep local data visible through network failures. Preserve profile boundaries, legacy data paths, package IDs, and update signatures.
- Preserve user files and unrelated changes. Use synthetic or redistributable fixtures. Keep private libraries, credentials, and raw diagnostics out of commits and releases.
- Use English identifiers and concise Russian code comments. Keep the changelog in Russian and public README updates in English, Russian, and Kazakh.
- Document each change alongside its code. Keep the changelog, guides, and all three README translations current. When a change also affects [FolioInk](https://github.com/mak-alex/folioink), update both projects’ documentation and cross-links together. Clearly distinguish development builds from published releases.
- Test real files and flows, including restart, offline operation, and cancellation where relevant. Report tested and unverified platforms separately.

## Checks

- Core `make test`
- Web/desktop `make test-web`. User flows `make e2e`.
- Android `go -C apps/android test -race ./...`. Use `make android` and an emulator or device for native changes.
- Releases `make release-check`. Build and publish through GitHub Actions. Check the published assets and updater. See [build and packaging](docs/INSTALL.md).
