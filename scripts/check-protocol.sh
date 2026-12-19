#!/usr/bin/env bash
# Run in the main module under test, with the shared wire fixture in .github/protocol.
set -euo pipefail
export GOWORK=off
profile=${1:?expected dtelecom or default}
case "$profile" in
  dtelecom|default) ;;
  *) echo "Invalid protocol profile" >&2; exit 1 ;;
esac
[[ "$(go env GOMOD)" == "$(pwd -P)/go.mod" ]] || exit 1
# A replacement with no source version is too broad. A higher selected version
# silently bypasses the intended version-specific replacement.
go mod edit -json | jq -e --arg profile "$profile" '
  [.Require[]? | select(.Path == "github.com/livekit/protocol") | .Version] == ["v1.5.4"] and
  [.Replace[]? | select(.Old.Path == "github.com/livekit/protocol")] ==
  (if $profile == "default" then [] else [{
    Old:{Path:"github.com/livekit/protocol", Version:"v1.5.4"},
    New:{Path:"github.com/dTelecom/protocol", Version:"v1.0.22"}
  }] end)
' >/dev/null || { echo "Unexpected protocol mapping for $profile" >&2; exit 1; }
go list -mod=readonly -m -json github.com/livekit/protocol | jq -e --arg profile "$profile" '
  .Version == "v1.5.4" and
  (if $profile == "default" then .Replace == null else
    .Replace.Path == "github.com/dTelecom/protocol" and .Replace.Version == "v1.0.22"
  end)
' >/dev/null || { echo "Resolved protocol differs from $profile policy" >&2; exit 1; }
PROTOCOL_PROFILE="$profile" go test -mod=readonly -count=1 -v ./.github/protocol
if [[ "$profile" == default ]]; then
  echo '::warning::Default Go consumers resolve LiveKit v1.5.4. This diagnostic does not establish dTelecom compatibility.'
fi
