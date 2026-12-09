#!/usr/bin/env bash
# Mirrors GitLab to the public GitHub copy after every push to main and every tag
# (job `mirror_github` in .gitlab-ci.yml). GitLab is the source of truth.
#
# The commits are pushed unchanged (same ids), never forced: if someone committed on GitHub
# directly the push is refused and the job fails, so the two never drift apart unnoticed.
# Before pushing, the whole history is scanned and the job fails closed (nothing is pushed)
# if it holds a credential or a private key.
#
# Needs: GITHUB_MIRROR_TOKEN (masked CI variable, a GitHub token with repo scope).
# GITHUB_MIRROR_REPO defaults to lsegroup/lumanet. MIRROR_DRY_RUN=1 scans and checks the push only.
set -euo pipefail

REPO="${GITHUB_MIRROR_REPO:-lsegroup/lumanet}"
DRY_RUN="${MIRROR_DRY_RUN:-0}"
: "${GITHUB_MIRROR_TOKEN:?GITHUB_MIRROR_TOKEN is not set (project CI/CD variables, masked)}"

if [ "$(git rev-parse --is-shallow-repository)" = "true" ]; then
  git fetch -q --unshallow
fi

PATTERNS='ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{15,}|AKIA[0-9A-Z]{16}|xox[bp]-[A-Za-z0-9-]{10,}|-----BEGIN [A-Z ]*PRIVATE KEY-----'
# The output is captured first: with `pipefail`, `grep -q` ending the pipe early would make a match look like "nothing found".
HITS="$(git log -p --all --format= | grep -E -o -e "$PATTERNS" || true)"
if [ -n "$HITS" ]; then
  echo "✗ the history contains something that looks like a credential or private key - NOT pushing"
  printf '%s\n' "$HITS" | sed -E 's/^(.{6}).*/\1…/' | sort | uniq -c
  exit 1
fi
FILES="$(git log --all --name-only --format= | grep -E -i '(^|/)(\.env|id_rsa|id_ed25519)$|\.(pem|p12|pfx|key)$' || true)"
if [ -n "$FILES" ]; then
  echo "✗ the history contains a key or environment file - NOT pushing"
  printf '%s\n' "$FILES" | sort -u
  exit 1
fi
echo "✓ scan passed: $(git rev-list --count HEAD) commits"

AUTH="AUTHORIZATION: basic $(printf 'x-access-token:%s' "$GITHUB_MIRROR_TOKEN" | base64 -w0)"
URL="https://github.com/${REPO}.git"
push() { git -c "http.https://github.com/.extraheader=${AUTH}" push ${MIRROR_DRY_RUN:+--dry-run} "$URL" "$@"; }
[ "$DRY_RUN" = 1 ] || unset MIRROR_DRY_RUN

if [ -n "${CI_COMMIT_TAG:-}" ]; then
  push "refs/tags/${CI_COMMIT_TAG}:refs/tags/${CI_COMMIT_TAG}"
else
  push HEAD:refs/heads/main
fi
if [ "$DRY_RUN" = 1 ]; then echo "✓ dry run finished, nothing was pushed"; else echo "✓ mirrored to https://github.com/${REPO}"; fi
