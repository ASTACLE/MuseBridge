#!/usr/bin/env bash
# install-lefthook.sh — one command to install the pinned
# lefthook and wire this clone's pre-commit hooks.
#   bash scripts/install-lefthook.sh
# Version is pinned (not @latest) so every machine runs the same
# gate; override with LEFTHOOK_VERSION=vX.Y.Z. Requires Go.
# Without lefthook the clone simply has no local pre-commit
# checks — CI still gates; nothing else degrades.
set -euo pipefail
VERSION="${LEFTHOOK_VERSION:-v2.3.2}"
cd "$(git rev-parse --show-toplevel)"

if ! command -v go >/dev/null 2>&1; then
  echo "go not found in PATH; install Go first, then re-run." >&2
  exit 1
fi
echo "installing lefthook $VERSION (pinned)..."
go install "github.com/evilmartians/lefthook/v2@$VERSION"
GOBIN="$(go env GOBIN)"; GOBIN="${GOBIN:-$(go env GOPATH)/bin}"
# A core.hooksPath override (this VM's system git config sets it
# to /dev/null, which silently disables every repo hook — the
# actual reason lefthook "wasn't installed" here) makes
# `lefthook install` fail or wire a directory git never reads.
# Surface it instead of reporting success; opt in to a repo-local
# override with LEFTHOOK_FORCE_HOOKSPATH=1.
hooks_path="$(git config --get core.hooksPath || true)"
if [ -n "$hooks_path" ] && [ "$hooks_path" != ".git/hooks" ]; then
  if [ "${LEFTHOOK_FORCE_HOOKSPATH:-0}" = 1 ]; then
    git config core.hooksPath .git/hooks
    echo "core.hooksPath was '$hooks_path'; set repo-local .git/hooks (LEFTHOOK_FORCE_HOOKSPATH=1)."
  else
    echo "core.hooksPath is '$hooks_path', so git ignores .git/hooks and lefthook cannot wire this clone." >&2
    echo "Re-run with LEFTHOOK_FORCE_HOOKSPATH=1 to set a repo-local core.hooksPath=.git/hooks, or fix the config that sets it." >&2
    exit 1
  fi
fi
"$GOBIN/lefthook" install
"$GOBIN/lefthook" version
hook="$(git rev-parse --git-path hooks/pre-commit)"
if [ ! -f "$hook" ]; then
  echo "lefthook install reported success but $hook is missing; hooks NOT wired." >&2
  exit 1
fi
echo "lefthook $VERSION installed and pre-commit hook wired ($hook)."
echo "Emergency bypass for one commit: LEFTHOOK=0 git commit (CI still gates)."
