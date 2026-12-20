#!/usr/bin/env bash
# Checks that every <cluster>=<version> argument is served by the registry:
# both Go modules in their version lists, the OpenAPI spec with that version and the schema image.
set -euo pipefail

readonly REGISTRY=${REGISTRY:-https://contracts.lavrentiev.cloud}
readonly RETRIES=10
readonly RETRY_DELAY_SECONDS=6

for r in "$@"; do
  cluster=${r%%=*}
  version=${r#*=}
  for kind in go gateway; do
    list=$(curl -fsS --retry "$RETRIES" --retry-delay "$RETRY_DELAY_SECONDS" --retry-all-errors \
      "$REGISTRY/go/contracts.lavrentiev.cloud/$kind/$cluster/@v/list")
    grep -qx "$version" <<<"$list" \
      || { echo "::error::$kind/$cluster@$version is not in the registry"; exit 1; }
  done
  curl -fsS "$REGISTRY/openapi/$cluster/$version.json" | jq -e --arg v "$version" '.info.version == $v' >/dev/null \
    || { echo "::error::openapi/$cluster/$version.json is missing or has another version"; exit 1; }
  curl -fsS -o /dev/null "$REGISTRY/schema/$cluster/$version.binpb" \
    || { echo "::error::schema/$cluster/$version.binpb is missing"; exit 1; }
  echo "$cluster $version is published"
done