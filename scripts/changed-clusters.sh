#!/usr/bin/env bash
# Prints the contract clusters touched since <base> (a commit), one per line.
# Proto changes name their own clusters; a change to anything that shapes every package
# (buf config, Go dependencies, the release tool, the npm package build) touches all clusters.
set -euo pipefail

readonly PROTO_ROOT=proto/portfolio
readonly SHARED='^(buf\.yaml|buf\.lock|buf\.gen\.yaml|go\.mod|go\.sum|tools/release/|npm/|scripts/npm-package\.sh)'

changed=$(git diff --name-only "$1" HEAD)
if grep -qE "$SHARED" <<<"$changed"; then
  ls "$PROTO_ROOT"
else
  sed -nE "s#^$PROTO_ROOT/([^/]+)/.*#\1#p" <<<"$changed" | sort -u
fi