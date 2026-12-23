"""Classify complete govulncheck v1.11.0 reports for daily scans and pull requests."""
import csv
import datetime as dt
import json
import os
import re
import subprocess
import sys
from pathlib import Path

SDK = "github.com/dtelecom/server-sdk-go"
PROTOCOL = "github.com/livekit/protocol"
MONGO = "go.mongodb.org/mongo-driver"
REVIEW_BY = dt.date(2027, 1, 22)
# See go-maintenance.md for compatibility decisions and upstream evidence.
WATCH = {
    "github.com/pion/dtls/v2": "v2.2.12",
    "github.com/pion/webrtc/v3": "v3.3.6",
    "github.com/pion/ice/v2": "v2.3.38",
    "github.com/go-jose/go-jose/v3": "v3.0.5",
    MONGO: "v1.17.10",
}


def require(ok, message):
    if not ok:
        raise ValueError(message)


def proxy(path):
    return subprocess.check_output(
        ["curl", "-qfsS", "--retry", "2", "--max-time", "20",
         "https://proxy.golang.org/" + path], text=True)


def check_upstream(rows):
    # govulncheck refreshes each fix and alias. Check same-major parents and
    # backports separately in case a new release precedes a database revision.
    for module, version in WATCH.items():
        current = json.loads(proxy(module + "/@latest"))["Version"]
        require(current == version, f"Review upstream change {module} {current}")
    floors = {}
    for row in rows:
        module, fixed = row["module"], row["fixed"]
        if row["checkout"] == "-":
            continue  # Already fixed on the maintained branch.
        if fixed == "-":
            require(module in WATCH, f"Missing upstream monitor for {module}")
            continue
        version = tuple(map(int, fixed[1:].split("-")[0].split(".")))
        floors[module] = min((version, fixed), floors.get(module, (version, fixed)))
    # Check the earliest applicable fix on each line. A new advisory version
    # or backport changes the reviewed rows and requires separate assessment.
    for module, (_, fixed) in floors.items():
        manifest = proxy(f"{module}/@v/{fixed}.mod")
        require(re.search(r"^module\s+" + re.escape(module) + r"\s", manifest, re.M),
                f"Invalid module manifest for {module}")
        if module == MONGO:
            require(re.search(r"^\s*github.com/klauspost/compress v1\.16\.7\s", manifest, re.M),
                    "Reassess MongoDB's compress dependency")
        else:
            minimum = re.search(r"^go 1\.(\d+)(?:\.\d+)?\s*$", manifest, re.M)
            require(minimum and int(minimum[1]) >= 21,
                    f"Review possible compatible fix {module} {fixed}")


def exposure(text, status):
    # Keep the native report and its exit code. An exit of 3 alone is never
    # evidence of a reviewed match. Compare all three levels with the JSON.
    require(status in (0, 3) and "Scanner: govulncheck@v1.11.0" in text,
            f"Scanner failed or changed (status {status})")
    for package in (SDK, SDK + "/cloud"):
        require(f"\n  {package}\n" in text, f"Missing scanned package {package}")
    if not status and text.rstrip().endswith("No vulnerabilities found.") and "Vulnerability #" not in text:
        return {}
    levels = {}
    sections = re.split(r"^=== (\w+) Results ===$", text, flags=re.M)
    require(sections[1::2] == ["Symbol", "Package", "Module"], "Incomplete scanner sections")
    for level, section in zip(sections[1::2], sections[2::2]):
        for advisory in re.findall(r"^Vulnerability #\d+: (GO-\d+-\d+)$", section, re.M):
            require(advisory not in levels, "Duplicate exposure in govulncheck output")
            levels[advisory] = level.lower()
    count = list(levels.values()).count("symbol")
    require(bool(status) == bool(count) and f"Your code is affected by {count} vulnerabilit" in sections[-1],
            "Incomplete govulncheck summary")
    return levels


def verified_inventory(report, profile, published):
    inventory = {m["Path"]: m for m in json.loads((report / "modules.json").read_text())}
    sdk = inventory[SDK]
    if published:
        require(sdk.get("Version") and "Replace" not in sdk, "Expected a published SDK")
    elif profile == "sdk":
        require(sdk.get("Main"), "Missing checkout")
    else:
        require(sdk["Version"] == "v0.0.0" and sdk["Replace"]["Path"] == os.environ["GITHUB_WORKSPACE"],
                "Expected candidate checkout")

    return inventory


def module_scan(report, profile):
    records = json.loads(subprocess.check_output(["jq", "-s", ".", str(report / "scan.json")]))
    config, = [r["config"] for r in records if "config" in r]
    sbom, = [r["SBOM"] for r in records if "SBOM" in r]
    require(all(len(r) == 1 and set(r) <= {"config", "SBOM", "progress", "osv", "finding"} for r in records),
            "Malformed module scan")
    require(config["scanner_name"] == "govulncheck" and config["scanner_version"] == "v1.11.0"
            and config["scan_level"] == "module" and config["scan_mode"] == "source"
            and config["db"] == "https://vuln.go.dev" and config["db_last_modified"]
            and sbom["modules"] and sbom["roots"] == [SDK if profile == "sdk" else "example.com/sdk-consumer"],
            "Invalid scanner inventory")
    resolved = {(m["path"], m.get("version")) for m in sbom["modules"]}
    metadata = {r["osv"]["id"]: r["osv"] for r in records if "osv" in r}
    return [r["finding"] for r in records if "finding" in r], resolved, metadata


def audit(report, profile, event, status, today):
    require(profile in ("sdk", "consumer", "mapped") and event in ("schedule", "pull_request"),
            "Invalid maintenance profile")
    published = profile != "sdk" and event == "schedule"
    inventory = verified_inventory(report, profile, published)
    findings, resolved, metadata = module_scan(report, profile)
    levels = exposure((report / "symbols.txt").read_text(), status)
    policy = Path(__file__).with_name("go-reviewed.csv")
    with policy.open() as source:
        reviewed = {row["id"]: row for row in csv.DictReader(source)}
    matched = {}
    active = "published" if published else "checkout"
    for finding in findings:
        key = finding["osv"]
        trace, = finding["trace"]
        module, version = trace["module"], trace["version"]
        entry = metadata[key]
        row = reviewed.get(key)
        require(row and row["module"] == module and (module, version) in resolved
                and row[active] == version
                and inventory[module]["Version"] == version and "Replace" not in inventory[module]
                and row["fixed"] == finding.get("fixed_version", "-")
                and row["exposure"] == levels.get(key) and row["modified"] == entry["modified"]
                and row["aliases"] == (" ".join(sorted(entry.get("aliases", []))) or "-"),
                f"Review {key} in {module} {version}, exposure or upstream fix changed")
        matched[key] = row
    require(matched.keys() == levels.keys(), "Module and symbol reports disagree")
    # The proposed record can only narrow the trusted set. Remove resolved
    # entries in the same PR, or a later regression could match them again.
    if event == "pull_request":
        policy = Path(os.environ["GITHUB_WORKSPACE"]) / "scripts" / policy.name
    with policy.open() as source:
        expected = {r["id"] for r in csv.DictReader(source) if r[active] != "-"}
    stale = expected - matched.keys()
    require(not stale, f"Retire resolved reviews {sorted(stale)}")
    if not matched:
        return "No Go findings"
    if published:
        require(inventory[SDK]["Version"] == "v1.3.1", "Review newly published SDK")
    require(today < REVIEW_BY, "Go dependency review expired")
    protocol = inventory[PROTOCOL]
    replacement = protocol.get("Replace", {})
    require(protocol["Version"] == "v1.5.4" and
            (not replacement if profile == "consumer" else
             (replacement.get("Path"), replacement.get("Version")) == ("github.com/dTelecom/protocol", "v1.0.22")),
            "Unreviewed protocol graph")
    for module, version in [("github.com/pion/webrtc/v3", "v3.2.1"), ("github.com/pion/ice/v2", "v2.3.2")]:
        require(inventory[module]["Version"] == version and "Replace" not in inventory[module],
                f"Reassess DTLS path through {module}")
    if event == "schedule":
        check_upstream(matched.values())
    waiting = sum(row["checkout"] == "-" for row in matched.values())
    count = list(levels.values()).count("symbol")
    return (f"{profile} has {count} reachable findings in {len(matched)} reviewed module matches. "
            f"{waiting} fixed on branch pending release. Review by {REVIEW_BY}. Release checks remain strict.")


if __name__ == "__main__":
    try:
        message = audit(Path(sys.argv[1]), sys.argv[2], os.environ["GITHUB_EVENT_NAME"],
                        int(sys.argv[3]), dt.datetime.now(dt.timezone.utc).date())
    except (ValueError, KeyError) as error:
        sys.exit(f"Go maintenance review required — {error}")
    print(("::warning::" if message != "No Go findings" else "") + message)
    with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as summary:
        print(message, file=summary)
        print("\n[Go review and upstream evidence](https://github.com/dTelecom/server-sdk-go/"
              "blob/dtelecom-db/scripts/go-maintenance.md). See symbols.txt in the scan artifact.", file=summary)
