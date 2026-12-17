#!/usr/bin/env bash
set -euo pipefail

# Build from a downstream module. Go only honors replacements in its main module.
root=$(cd "$(dirname "$0")/.." && pwd)
sdk=github.com/dtelecom/server-sdk-go
version=${2-}
if [[ -n "$version" && ! "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?$ ]]; then
  echo 'Expected a version tag e.g. v1.3.1' >&2
  exit 1
fi
mkdir "${1:?usage: prepare-consumer.sh NEW_DIRECTORY [VERSION_TAG]}"
cd "$1"
export GOWORK=off
go mod init example.com/sdk-consumer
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
go mod tidy
if [[ -n "$version" ]]; then
  selected=$(go list -m -f '{{if not .Replace}}{{.Version}}{{end}}' "$sdk")
  if [[ "$selected" != "$version" ]]; then
    echo "Expected the published SDK $version, got $selected" >&2
    exit 1
  fi
fi
go test -mod=readonly -count=1 "$sdk" "$sdk/cloud"
go build -mod=readonly -o room-management "$sdk/examples/room-management"
go test -mod=readonly -tags integration -c -o live-room.test .
protocol_replacement=$(go list -m -f '{{if .Replace}}{{.Replace.Path}}{{end}}' github.com/livekit/protocol)
if [[ -n "$protocol_replacement" ]]; then
  echo 'The downstream consumer unexpectedly replaced github.com/livekit/protocol.' >&2
  exit 1
fi
