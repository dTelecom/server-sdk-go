#!/usr/bin/env bash
set -euo pipefail

# Build from a downstream module. Go only honors replacements in its main module.
root=$(cd "$(dirname "$0")/.." && pwd -P)
checks=$root
sdk=github.com/dtelecom/server-sdk-go
version=${2-}
profile=${3-default}
case "$profile" in
  dtelecom|default) ;;
  *) echo "Invalid protocol profile" >&2; exit 1 ;;
esac
if [[ -n "$version" && ! "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?$ ]]; then
  echo 'Expected a version tag e.g. v1.3.1' >&2
  exit 1
fi
mkdir "${1:?usage: prepare-consumer.sh NEW_DIRECTORY [VERSION_TAG] [default|dtelecom]}"
cd -P "$1"
export GOWORK=off
printf 'module example.com/sdk-consumer\n' >go.mod
[[ "$(go env GOMOD)" == "$(pwd -P)/go.mod" ]] || exit 1
go mod edit -go="$(go env GOVERSION | sed 's/^go//')"
if [[ "$profile" == dtelecom ]]; then
  go mod edit -replace github.com/livekit/protocol@v1.5.4=github.com/dTelecom/protocol@v1.0.22
fi
if [[ -z "$version" ]]; then
  go mod edit -require "$sdk@v0.0.0" -replace "$sdk=$root"
else
  go mod edit -require "$sdk@$version"
  go mod download "$sdk"
  # Use the fixture shipped with this version, including during daily release checks.
  root=$(go list -m -f '{{.Dir}}' "$sdk")
fi
# The live test is build-tagged. Keep both SDK imports in the normal build
# so govulncheck can load the consumer's module without integration tags.
cat > consumer.go <<'EOF'
package cloud

import (
	_ "github.com/dtelecom/server-sdk-go"
	_ "github.com/dtelecom/server-sdk-go/cloud"
)
EOF
cp "$root/cloud/integration_test.go" consumer_test.go
mkdir .github
cp -R "$checks/.github/protocol" .github/
go mod tidy
if [[ -n "$version" ]]; then
  selected=$(go list -m -f '{{if not .Replace}}{{.Version}}{{end}}' "$sdk")
  if [[ "$selected" != "$version" ]]; then
    echo "Expected the published SDK $version, got $selected" >&2
    exit 1
  fi
fi
"$checks/scripts/check-protocol.sh" "$profile"
# Previous releases do not ship the command. Always exercise it for the checkout.
if [[ -z "$version" || -f "$root/cmd/check-protocol/main.go" ]]; then
  if [[ "$profile" == dtelecom ]]; then
    go run -mod=readonly "$sdk/cmd/check-protocol"
  else
    if output=$(go run -mod=readonly "$sdk/cmd/check-protocol" 2>&1); then
      echo "Unexpected success for incompatible default installation" >&2
      exit 1
    fi
    grep -Fq 'linked github.com/livekit/protocol v1.5.4' <<<"$output" || { echo "$output" >&2; exit 1; }
    echo "Verified rejection of incompatible default installation"
  fi
fi
go test -mod=readonly -count=1 "$sdk" "$sdk/cloud"
go build -mod=readonly -o room-management "$sdk/examples/room-management"
go test -mod=readonly -tags integration -c -o live-room.test .
