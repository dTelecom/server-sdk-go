#!/usr/bin/env bash
set -euo pipefail

# Run in the main module being evaluated. The SDK and its consumers resolve
# github.com/livekit/protocol differently.
out=${1:?usage: check-dependencies.sh OUTPUT_DIRECTORY PACKAGE...}
shift
mkdir -p "$out"
export GOWORK=off
go mod verify
go list -mod=readonly -m -json all | jq -s 'map(del(.Dir, .GoMod, .Replace.Dir, .Replace.GoMod))' > "$out/modules.json"

# The JSON format exits zero even with findings. Keep a machine-readable SBOM
# and a distinct advisory list, then use text mode for the reachability gate.
govulncheck -scan module -format json > "$out/scan.json"
jq -e 'select(.SBOM).SBOM | .modules |= unique_by(.path, .version) | select(.modules | length > 0)' \
  "$out/scan.json" > "$out/sbom.json"
jq -r 'select(.finding).finding.osv' "$out/scan.json" | sort -u > "$out/advisories.txt"
echo "Module advisories: $(wc -l < "$out/advisories.txt")"
if [[ "${RELEASE_CHECK:-true}" == false && "${GITHUB_EVENT_NAME:-}" =~ ^(schedule|pull_request)$ ]]; then
  status=0
  govulncheck -show version,verbose "$@" > "$out/symbols.txt" || status=$?
  # Keep traces in the artifact even if validation fails. Only the pinned
  # scanner's findings code is eligible for maintenance review.
  [[ "$status" == 0 || "$status" == 3 ]] || exit "$status"
  python3 -I "$(dirname "$0")/go_maintenance.py" "$out" "${GO_SCAN_PROFILE:?}" "$status"
  # The scanner includes metadata for unaffected versions too.
  jq -sr '[.[].finding.osv // empty] as $matched |
    .[].osv | select(.id as $id | $matched | index($id)) | .aliases[]?' \
    "$out/scan.json" > "$out/aliases.txt"
  python3 -I "$(dirname "$0")/check_kev.py" < "$out/aliases.txt"
  exit 0
fi
govulncheck -show version,verbose "$@"
if [[ "${RELEASE_CHECK:-false}" == true && -s "$out/advisories.txt" ]]; then
  echo 'Release check failed. Review module advisories before tagging.' >&2
  exit 1
fi
