#!/usr/bin/env bash
# vm-push.sh — cloud Muse pushes to the PC mirror repo only.
# The PC mirrors to GitHub with the user's own credentials;
# this script never touches GitHub and holds no GitHub secret.
# Usage: vm-push.sh [branch] [--dry-run]   (remote name: pc, override MB_PC_REMOTE)
#
# Pushes the branch AND all tags, then reads the remote back
# (ls-remote) and compares branch + every tag. Root cause of the
# 2026-12-14 lag (PC bare repo stuck at v0.6.1, 14 commits and
# tags to v0.6.3 behind): this script used to push only the
# branch, so tags never reached the PC, and nothing verified
# what actually landed — a "successful" push could silently
# leave the mirror behind. Exit is nonzero unless the read-back
# matches local exactly.
set -euo pipefail
REMOTE="${MB_PC_REMOTE:-pc}"
BRANCH=""
DRY_RUN=0
for arg in "$@"; do
  case "$arg" in
    --dry-run) DRY_RUN=1 ;;
    *) BRANCH="$arg" ;;
  esac
done
BRANCH="${BRANCH:-$(git rev-parse --abbrev-ref HEAD)}"

if ! git remote get-url "$REMOTE" >/dev/null 2>&1; then
  echo "remote '$REMOTE' not configured. See docs/git-sync.md setup step 2." >&2
  exit 1
fi
if [ -n "$(git status --porcelain)" ]; then
  echo "working tree dirty: commit first, sync carries committed state only." >&2
  git status --short >&2
  exit 1
fi

local_fingerprint() {
  git rev-parse "refs/heads/$BRANCH"
  git for-each-ref --format='%(objectname) %(refname)' refs/tags | sort -k2
}
# Remote fingerprint in the same shape; peeled annotated-tag
# lines (^{}) are dropped so they compare to the tag object.
remote_fingerprint() {
  timeout 60 git ls-remote "$REMOTE" "refs/heads/$BRANCH" 'refs/tags/*' \
    | { grep -v '\^{}' || true; } | sort -k2
}

# Pre-push desensitize gate (kept after the in-app GitHub sync
# tool was removed 2026-12-15): scan the exact tree being pushed
# before anything leaves this machine; a hit blocks the push.
"$(dirname "$0")/desensitize-scan.sh" . "$BRANCH"
echo "pushing $BRANCH + tags -> $REMOTE (PC mirror; PC then mirrors to GitHub)"
if [ "$DRY_RUN" = 1 ]; then
  timeout 120 git push --dry-run "$REMOTE" "$BRANCH" 'refs/tags/*:refs/tags/*'
  echo "dry-run only: nothing pushed. Remote currently at:"
  remote_fingerprint || echo "(remote unreachable)"
  echo "local fingerprint that would be pushed:"
  local_fingerprint
  exit 0
fi
timeout 120 git push "$REMOTE" "$BRANCH" 'refs/tags/*:refs/tags/*'

local_fp="$(local_fingerprint)"
remote_fp="$(remote_fingerprint)"
# ls-remote lists "sha<TAB>ref"; local branch line is bare sha.
remote_branch="$(printf '%s\n' "$remote_fp" | awk -v r="refs/heads/$BRANCH" '$2==r{print $1}')"
local_branch="$(printf '%s\n' "$local_fp" | head -1)"
local_tags="$(printf '%s\n' "$local_fp" | tail -n +2)"
remote_tags="$(printf '%s\n' "$remote_fp" | awk '$2 ~ /^refs\/tags\//{print $1" "$2}' | sort -k2)"
if [ "$local_branch" != "$remote_branch" ] || [ "$local_tags" != "$remote_tags" ]; then
  echo "READ-BACK MISMATCH: push reported success but $REMOTE does not match local." >&2
  echo "local branch:  $local_branch" >&2
  echo "remote branch: ${remote_branch:-<missing>}" >&2
  diff <(printf '%s\n' "$local_tags") <(printf '%s\n' "$remote_tags") >&2 || true
  echo "mirror is NOT in sync; do not report synced. Investigate, then re-run." >&2
  exit 1
fi
echo "read-back verified: $REMOTE $BRANCH + $(printf '%s' "$local_tags" | grep -c . || true) tags match local."
echo "done. GitHub mirroring happens on the PC; check there if it lags."
