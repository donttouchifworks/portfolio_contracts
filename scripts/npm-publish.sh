#!/usr/bin/env bash
# Publishes the npm type packages of the given releases from the registry checkout in site/:
# npm-publish.sh <dist-tag> <cluster>=<version>...
# Authenticates with npm trusted publishing (OIDC): the job needs `id-token: write` and no npm
# token. Versions already on npm are skipped, so "Re-run failed jobs" finishes what is left.
set -euo pipefail

# Trusted publishing needs at least this npm version.
readonly MIN_NPM_VERSION=11.5.1
readonly SITE=site

tag=$1
shift

npm_version=$(npm --version)
if [[ "$(printf '%s\n' "$MIN_NPM_VERSION" "$npm_version" | sort -V | head -n1)" != "$MIN_NPM_VERSION" ]]; then
  echo "::error::npm $npm_version is too old for trusted publishing (needs $MIN_NPM_VERSION or newer)"
  exit 1
fi

out=$(mktemp -d)
for r in "$@"; do
  cluster=${r%%=*}
  version=${r#*=}
  tarball=$(./scripts/npm-package.sh "$cluster" "$version" "$SITE" "$out")
  id=$(tar -xzOf "$tarball" package/package.json | jq -r '.name + "@" + .version')

  # npm view prints nothing for a version that does not exist (and fails for a new package).
  if [[ -n "$(npm view "$id" version --prefer-online 2>/dev/null || true)" ]]; then
    echo "$id is already on npm"
    continue
  fi
  npm publish "$tarball" --access public --tag "$tag"
  echo "Published $id with dist-tag $tag" | tee -a "${GITHUB_STEP_SUMMARY:-/dev/null}"
done