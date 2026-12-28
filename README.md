# NeuralTrust plugins for Cursor

Marketplace of [NeuralTrust](https://neuraltrust.ai) plugins for
[Cursor](https://cursor.com).

| Plugin | What it does |
|---|---|
| [`trustguard/`](./trustguard/) | **NeuralTrust** — TrustGuard AI firewall (hooks) **and** TrustGate MCP Gateway (remote MCP tools). One install for security + aggregated tools. |

## Install

- **Enterprise / Teams**: IT deploys the plugin (Team Marketplace or marketplace)
  plus:
  - managed `cursor.json` with the org Cursor collector key (`tgk_…`) for the firewall
  - plugin variables for the MCP URL (and API key if not OAuth)
- **Local / BYO**: clone this repo and add it in Cursor via
  **Customize → Plugins → Add → From Local Repo**, or develop against
  `~/.cursor/plugins/local/trustguard` (`make install-local`).

Full configuration lives in [`trustguard/README.md`](./trustguard/README.md).
When a local headless hook omits the email, the plugin can use the cached
Cursor account for **User** in Activity. This is on by default for eligible
macOS, Windows and Linux installs. See [eligibility and how to opt out](./trustguard/README.md#headless-email-fallback).

## Repository layout

| Path | Role |
|---|---|
| [`trustguard/`](./trustguard/) | Cursor plugin (hooks, MCP, bootstraps, skill, logo) |
| [`cli/`](./cli/) | `trustguard-cursor` binary (Go, stdlib-only) — talks to TrustGuard `/v1/evaluate` |
| [`.github/workflows/`](./.github/workflows/) | CI + the release state machine that pins and publishes the platform binaries |
| [`scripts/`](./scripts/) | Stable and Dev release tooling, cross-compilation and manifest validation |

```bash
make build                 # build ./bin/trustguard-cursor
make test                  # go test -race ./cli/
make test-dev-release      # test both release planners and the packaged plugin in a scratch repo
make install-local         # copy plugin into ~/.cursor/plugins/local (Cursor rejects out-of-tree symlinks)
make validate-marketplace  # AJV-validate manifests against Cursor schemas
```

On Windows and Linux, `make test` uses Node 24 for the SQLite fixtures.
The installed plugin uses Cursor’s bundled runtime on these platforms.

## Branching strategy

Start each change from `main` and open your pull request against `main`.
Do not branch from `dev` or target it with a pull request.

After an eligible merge, the [Dev release workflow](.github/workflows/dev-release.yml)
publishes a signed prerelease and moves `dev` to the verified build's commit.
Use that build for pilot testing. The next update replaces changes made only
on `dev`. To ship a stable release, review and merge a separate release PR.

## Releasing the binary

`main` requires a pull request, so the **Release** workflow never writes to it.
On every push it compares the version pinned in the repo with the `v*` tags and
picks one of two actions:

| State of `main` | Action |
|---|---|
| Pinned version is already tagged | **prepare** — bump the patch, build, pin the new checksums and push the `release/vX.Y.Z` branch |
| Pinned version has no tag | **publish** — rebuild, verify the pins still match, tag and publish the GitHub Release |

GitHub Actions cannot open pull requests in this organization. Use the link
in the **Release** run summary to open a PR from `release/vX.Y.Z` into `main`.
The workflow refreshes that branch as more changes land. Check what changed
since your Dev test, then merge the release PR after approval to publish
the stable build.

Bump the minor or major by hand in `plugin.json` and the workflow pins that
version instead of a patch.

The publish job rebuilds the binaries and fails if any checksum changed
since the release PR. Reproducible builds depend on the exact `GO_VERSION`
pinned in both release workflows. Update them together with the `go`
directive in `go.mod`.

Manual run: **Actions → Release → Run workflow**.

```bash
make dist VERSION=0.2.0   # same cross-compile the workflow runs, into ./dist/
```

## Signed Dev builds

**Dev release** builds `vX.Y.Z-dev.N` for the next stable version on pushes
to `main`. It skips stable release merges and changes confined to Markdown,
`docs/` or `.github/`. Packaged skills under `trustguard/skills/` still trigger
a build, including changes to `SKILL.md`. To rebuild, run **Actions → Dev
release → Run workflow** on `main`. If a stable release is waiting for its
tag, finish that release first.

The workflow builds six platform binaries, pins their checksums in the
bootstraps and packages the matching plugin from the candidate commit.
It signs `SHA256SUMS`, publishes a prerelease with Latest disabled and
compares the uploaded files with the originals before updating `dev`.
Stable release planning ignores Dev tags.

### Verify a pilot build

1. Select the `vX.Y.Z-dev.N` tag pointing at the current `dev` commit.
   A newer prerelease by date may have failed verification or been superseded.
2. Download all release assets into an empty directory. Use an independently
   pinned copy of the [Cursor Dev public key](docs/dev-signing.pub) to verify
   the signature before checking the files.

   ```sh
   openssl dgst -sha256 -verify /path/to/dev-signing.pub -signature SHA256SUMS.sig SHA256SUMS &&
     shasum -a 256 -c SHA256SUMS
   ```

3. Check that `*_build.json` identifies the selected version and commit.
   Its `source` field identifies the original `main` commit. Confirm that
   the verified checksums cover the `*_plugin.tar.gz` archive, build metadata
   and all six binaries.

The archive contains the `neuraltrust-dev` marketplace manifest, license and
complete `trustguard/` plugin, displayed as **NeuralTrust (DEV)**. It keeps
the five hooks, TrustGate MCP variables, setup skill and assets. Enable
only one copy of the plugin. Cursor can load local and marketplace copies
together. The bootstrap prefers an existing `trustguard-cursor` on `PATH`,
so verify the binary version as well as the plugin version.

The release does not configure a collector or change TrustGate authentication.
With broker mode `auto`, TrustSensor can still select the evaluation destination.

### Maintenance and rollback

Restrict the `dev-release` environment to the `main` branch and store the
matching PEM private key as `DEV_SIGNING_KEY` there. For key rotation, pause
the workflow, distribute the replacement public key, update the checked-in
key and environment secret, then run a manual build. Keep the previous
public key for rollback.

If publication fails, rerun from current `main`. Each pushed tag reserves
its number. To roll back, pause updates and pin the plugin and binary
together to a previously verified tag and commit.

## Publishing to the Cursor Marketplace

The repo is a multi-plugin marketplace (`neuraltrust`) with one plugin
(`trustguard` / display name **NeuralTrust**). Submission checklist:

1. `make validate-marketplace` and `make test` pass.
2. A recent GitHub Release exists (created automatically from `main`).
3. Repo is **public**: https://github.com/NeuralTrust/trustguard-cursor-plugin
4. Submit the repository URL at
   [cursor.com/marketplace/publish](https://cursor.com/marketplace/publish).

Cursor reviews every marketplace plugin manually.
