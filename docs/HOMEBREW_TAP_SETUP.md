# Setting up simonski/homebrew-tap

## One-time setup

Create a **public** GitHub repository named exactly `homebrew-tap` under your
account (`github.com/simonski/homebrew-tap`).  Homebrew derives the tap name
from the repo name: `simonski/homebrew-tap` → `brew tap simonski/tap`.

### Repo structure

```
homebrew-tap/
└── Formula/
    └── ticket.rb      ← copied here after each release
```

### Bootstrap

```bash
mkdir homebrew-tap && cd homebrew-tap
git init
mkdir Formula
echo "# simonski/tap" > README.md
git add . && git commit -m "init"
gh repo create simonski/homebrew-tap --public --source=. --push
```

## Publish a release

1. Run `make release-prepare` on a release branch. Merge the version change through a pull request and build from a clean checkout of the resulting `main` commit. Record the full commit and Go toolchain version.
2. Run `make test-all` and `make lint`. Run `govulncheck -test ./...`, `npm audit`, and an ecosystem advisory scan such as `osv-scanner scan source -r .`. Use scanner versions that support the checkout's Go version. Resolve failed or incomplete checks before promoting the release.
3. Run `make release-checksums release-sbom` with a dedicated `DIST_DIR`. Extract the `tk` binary from each of the four archives. Run `govulncheck -mode=binary` and `cyclonedx-gomod bin -std -json` on each binary to scan it and generate its CycloneDX SBOM. Check the archives against `checksums.txt` and keep the original files for publication.
4. Build containers for `linux/amd64` and `linux/arm64` from that same commit. Stage them by commit, scan each exact manifest digest with Trivy, and keep the reports and advisory database timestamps. Attach per-platform SBOM and build provenance attestations. Promote the verified image index by digest to the version tag and `latest`.
5. Publish the four archives, checksums, SBOMs, and a build record with the source commit, toolchain, and artifact digests on the public tap repository under `ticket-v<VERSION>`. Draft the release until the uploaded files can be verified. Generate and publish the tap formula using `make homebrew DIST_DIR=<directory>` with the original archives. Commit the generated formula and the updated default Compose image digest through a separate source pull request so the binaries can come from a clean, stable source commit.
6. Publish `v<VERSION>` in the source repository at the exact build commit. Mark it as the latest source release and link to the matching downloads. Consumers can pin the module with `go get github.com/simonski/ticket/libticket@v<VERSION>`.
7. Deploy the verified container digest or native binary checksum. Record what each environment runs and verify health and authentication after rollout. Keep a known-good, supported artifact and a database backup for rollback.

## Security maintenance

The maintainer checks deployed and supported artifacts daily against the latest available advisory feeds, even between releases. Include the Go module, supported archives, both container architectures, the exact native tailnet binary, and the supported iOS and WebKit baseline. Keep the artifact identifiers, targets, scan times, scanner and advisory database versions, and skipped targets with the release record. Track open findings in a private advisory when disclosure is pending.

Review routine dependency and base image updates weekly. For an urgent advisory, check affected inventory immediately, contain exposure, and prepare a clean, scanned release. Notify operators which artifacts are affected, which version fixes them, and how to verify the update. Close the finding after checking deployed and published artifacts. Review coverage, exceptions, and response times quarterly and after a serious finding. [CVE response targets](../SECURITY.md#triage-apply-and-verify-fixes)

### Compatibility and retirement

Support the current stable server, CLI, and Go module together, plus the current iOS build on its declared minimum iOS version. For a staged server upgrade, test both the installed clients and their replacements against the candidate server before moving traffic. Treat OpenAPI and the credential lifecycle as compatibility contracts. Keep request and response shapes, authorization, session and token expiry and revocation, and the configured HTTPS origin boundary covered by the contract tests. Verify same-origin navigation and browser-owned Google sign-in for iOS on the minimum and current iOS versions before shipping a related change.

Document security guarantee changes and announce the migration deadline. Roll out the new behavior in stages and verify adoption before removing old paths. For an urgent security fix, shorten the migration period when exposure requires it. Give any temporary compatibility exception an owner and expiry. Roll back only to a supported build that preserves the security guarantees and can read the deployed database.

## Install

```sh
brew install simonski/tap/ticket
tk version
```

If Homebrew asks for trust, run `brew trust --formula simonski/tap/ticket` before installing.
