#!/usr/bin/env bash
# Builds the npm package with the TypeScript types of one contract cluster and prints the
# path of the packed tarball: npm-package.sh <cluster> <version> <site> <out-dir>.
# The types are generated from <site>/openapi/<cluster>/<version>.json, the spec the registry
# serves, so the npm package and the published spec can never differ.
# Needs the tools in npm/: run `npm ci --prefix npm` first.
set -euo pipefail

readonly SCOPE=@lavrentiev
readonly REPOSITORY_URL=git+https://github.com/donttouchifworks/portfolio_contracts.git
readonly TOOLS_BIN=npm/node_modules/.bin

cluster=$1
version=$2
site=$3
out=$4

spec="$site/openapi/$cluster/$version.json"
[[ -f "$spec" ]] || { echo "no spec at $spec" >&2; exit 1; }
[[ -x "$TOOLS_BIN/openapi-typescript" ]] || { echo "tools missing: run npm ci --prefix npm" >&2; exit 1; }

# npm names use hyphens and versions have no "v": content_admin v0.2.0 -> @lavrentiev/content-admin 0.2.0.
name="$SCOPE/${cluster//_/-}"
npm_version=${version#v}

pkg=$(mktemp -d)
trap 'rm -rf "$pkg"' EXIT

"$TOOLS_BIN/openapi-typescript" "$spec" --output "$pkg/index.d.ts" >&2
# The types must compile on their own, without anything from the consumer.
"$TOOLS_BIN/tsc" --noEmit --strict "$pkg/index.d.ts"

cp LICENSE "$pkg/"
jq -n \
  --arg name "$name" \
  --arg version "$npm_version" \
  --arg description "TypeScript types of the $cluster API $version, generated from its OpenAPI spec." \
  --arg repository "$REPOSITORY_URL" \
  '{
    name: $name,
    version: $version,
    description: $description,
    license: "UNLICENSED",
    repository: { type: "git", url: $repository },
    type: "module",
    types: "./index.d.ts",
    exports: { ".": { types: "./index.d.ts" } },
    files: ["index.d.ts"],
    sideEffects: false
  }' > "$pkg/package.json"

mkdir -p "$out"
file=$(npm pack "$pkg" --pack-destination "$out" --json | jq -r '.[0].filename')
echo "$out/$file"