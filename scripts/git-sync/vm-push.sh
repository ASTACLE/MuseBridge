#!/usr/bin/env bash
# vm-push.sh — cloud Muse pushes to the PC mirror repo only.
# The PC mirrors to GitHub with the user's own credentials;
# this script never touches GitHub and holds no GitHub secret.
# Usage: vm-push.sh [branch]   (remote name: pc, override MB_PC_REMOTE)
set -euo pipefail
REMOTE="${MB_PC_REMOTE:-pc}"
BRANCH="${1:-$(git rev-parse --abbrev-ref HEAD)}"

if ! git remote get-url "$REMOTE" >/dev/null 2>&1; then
  echo "remote '$REMOTE' not configured. See docs/GIT-SYNC.md setup step 2." >&2
  exit 1
fi
if [ -n "$(git status --porcelain)" ]; then
  echo "working tree dirty: commit first, sync carries committed state only." >&2
  git status --short >&2
  exit 1
fi
echo "pushing $BRANCH -> $REMOTE (PC mirror; PC then mirrors to GitHub)"
timeout 120 git push "$REMOTE" "$BRANCH"
echo "done. GitHub mirroring happens on the PC; check there if it lags."
