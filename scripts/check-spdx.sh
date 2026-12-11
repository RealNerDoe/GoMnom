#!/usr/bin/env bash
# SPDX-License-Identifier: MPL-2.0
#
# Fails if a tracked source file lacks the SPDX license identifier (ADR 0005).
set -euo pipefail
cd "$(dirname "$0")/.."

missing=0
while IFS= read -r f; do
  case "$f" in
    go.mod|go.sum|*.gen.go|seed/*.csv|web/src/api/schema.d.ts|*.json|*.md|*.png|*.svg|*.lock|LICENSE|*/LICENSE|.gitignore|.dockerignore|.editorconfig|.env.example|web/public/robots.txt|.github/dockerhub/short-description.txt|volumes/*) continue ;;
  esac
  if ! head -n 5 "$f" | grep -q 'SPDX-License-Identifier: MPL-2.0'; then
    echo "missing SPDX header: $f"
    missing=1
  fi
done < <(git ls-files --cached --others --exclude-standard)
exit $missing
