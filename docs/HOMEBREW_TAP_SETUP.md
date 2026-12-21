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

1. Run `make release-prepare` on a release branch to bump the version.
2. Run `make release-checksums release-sbom release-formula` with an empty or dedicated `DIST_DIR`.
3. Commit the version and generated formula and merge them through a pull request.
4. Publish the four archives, `checksums.txt` and `sbom.cdx.json` on the public tap repository under `ticket-v<VERSION>`.
5. Run `make homebrew` with the same `DIST_DIR` to publish the formula with the checksums of those archives.

## Install

```sh
brew install simonski/tap/ticket
tk version
```

If Homebrew asks for trust, run `brew trust --formula simonski/tap/ticket` before installing.
