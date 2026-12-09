#!/usr/bin/env bash
# desensitize-scan.sh — scan the tree about to be mirrored for
# secrets. Exit 1 on any hit; mirroring must stop and a human
# looks. Patterns are deliberately broad: a false positive costs
# a minute, a leaked token costs a rotation.
# Usage: desensitize-scan.sh [repo-dir] [ref]
set -uo pipefail
DIR="${1:-.}"
REF="${2:-HEAD}"
PATTERNS='(BEGIN (RSA |EC |OPENSSH )?PRIVATE KEY|ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-[A-Za-z0-9]{20,}|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]{10,}|mb1\.[A-Za-z0-9_-]{20,}|(api[_-]?key|access[_-]?token|client[_-]?secret|password)\s*[:=]\s*["'"'"'][^"'"'"']{8,}["'"'"'])'
hits=$(git -C "$DIR" grep -nIE "$PATTERNS" "$REF" -- . ':(exclude)*.md' 2>/dev/null | head -50)
if [ -n "$hits" ]; then
  echo "DESENSITIZE SCAN HIT — mirror blocked:" >&2
  echo "$hits" >&2
  exit 1
fi
echo "desensitize scan clean ($REF)"
