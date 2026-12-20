#!/usr/bin/env bash
# Builds the npm package of one contract cluster and prints the path of the packed tarball:
# npm-package.sh <cluster> <version> <site> <out-dir>. The package has two entries:
#   "."        TypeScript types of the HTTP API, from <site>/openapi/<cluster>/<version>.json;
#   "./schema" the protobuf-es schema (messages, field options, validation rules),
#              from the buf image <site>/schema/<cluster>/<version>.binpb.
# Both come from what the registry serves, so the package and the registry can never differ.
# Needs the tools in npm/ (`npm ci --prefix npm`) and Go for buf (go tool, pinned in tools/buf.mod).
set -euo pipefail

readonly SCOPE=@lavrentiev
readonly REPOSITORY_URL=git+https://github.com/donttouchifworks/portfolio_contracts.git
readonly TOOLS_BIN=npm/node_modules/.bin
readonly TOOLS_MODULES=npm/node_modules
readonly SCHEMA_TEMPLATE=npm/buf.gen.schema.yaml
readonly BUF=(go tool -modfile=tools/buf.mod buf)

cluster=$1
version=$2
site=$3
out=$4

spec="$site/openapi/$cluster/$version.json"
image="$site/schema/$cluster/$version.binpb"
[[ -f "$spec" ]] || { echo "no spec at $spec" >&2; exit 1; }
[[ -f "$image" ]] || { echo "no schema image at $image" >&2; exit 1; }
[[ -x "$TOOLS_BIN/openapi-typescript" ]] || { echo "tools missing: run npm ci --prefix npm" >&2; exit 1; }

# npm names use hyphens and versions have no "v": content_admin v0.2.0 -> @lavrentiev/content-admin 0.2.0.
name="$SCOPE/${cluster//_/-}"
npm_version=${version#v}

pkg=$(mktemp -d)
trap 'rm -rf "$pkg"' EXIT

"$TOOLS_BIN/openapi-typescript" "$spec" --output "$pkg/index.d.ts" >&2
# The types must compile on their own, without anything from the consumer.
"$TOOLS_BIN/tsc" --noEmit --strict "$pkg/index.d.ts"

# protobuf-es schema of the cluster's own files, plus an index that re-exports them.
"${BUF[@]}" generate "$image" --template "$SCHEMA_TEMPLATE" --output "$pkg"
cluster_dir="schema/portfolio/$cluster"
[[ -d "$pkg/$cluster_dir" ]] || { echo "no generated schema in $cluster_dir" >&2; exit 1; }
for ext in js d.ts; do
  find "$pkg/$cluster_dir" -name "*_pb.$ext" | sort | while read -r file; do
    relative=${file#"$pkg/schema/"}
    echo "export * from \"./${relative%."$ext"}.js\";"
  done > "$pkg/schema/index.$ext"
done
# Generated code needs a runtime at least as new as the generator.
runtime_version=$(jq -r .version "$TOOLS_MODULES/@bufbuild/protoc-gen-es/package.json")

cp LICENSE "$pkg/"
jq -n \
  --arg name "$name" \
  --arg version "$npm_version" \
  --arg description "TypeScript types and protobuf-es schema of the $cluster API $version." \
  --arg repository "$REPOSITORY_URL" \
  --arg runtime "^$runtime_version" \
  '{
    name: $name,
    version: $version,
    description: $description,
    license: "UNLICENSED",
    repository: { type: "git", url: $repository },
    type: "module",
    types: "./index.d.ts",
    exports: {
      ".": { types: "./index.d.ts" },
      "./schema": { types: "./schema/index.d.ts", default: "./schema/index.js" },
      "./schema/*": { types: "./schema/*.d.ts", default: "./schema/*.js" }
    },
    files: ["index.d.ts", "schema"],
    peerDependencies: { "@bufbuild/protobuf": $runtime },
    sideEffects: false
  }' > "$pkg/package.json"

# The schema must compile against the runtime it declares; node_modules is linked only for this
# check (npm pack never packs node_modules).
ln -s "$PWD/$TOOLS_MODULES" "$pkg/node_modules"
"$TOOLS_BIN/tsc" --noEmit --strict --module nodenext --moduleResolution nodenext "$pkg/schema/index.d.ts"
rm "$pkg/node_modules"

mkdir -p "$out"
file=$(npm pack "$pkg" --pack-destination "$out" --json | jq -r '.[0].filename')
echo "$out/$file"