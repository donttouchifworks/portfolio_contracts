#!/usr/bin/env bash
# Prints the next version of a cluster: next-version.sh <cluster> <patch|minor|major>.
# The base is the cluster's last stable tag (<cluster>/vX.Y.Z); with no tag yet it is v0.0.0.
set -euo pipefail

cluster=$1
level=$2

last=$(git tag --list "$cluster/v*" --sort=-v:refname | grep -v -- '-' | head -n1 || true)
last=${last#"$cluster/"}
IFS=. read -r major minor patch <<<"${last:-v0.0.0}"
major=${major#v}

case "$level" in
  major) echo "v$((major + 1)).0.0" ;;
  minor) echo "v$major.$((minor + 1)).0" ;;
  patch) echo "v$major.$minor.$((patch + 1))" ;;
  *) echo "unknown level: $level (want patch, minor or major)" >&2; exit 1 ;;
esac