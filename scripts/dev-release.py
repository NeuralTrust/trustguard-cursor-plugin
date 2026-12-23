"""Plan a Cursor Dev build and package the plugin from its release commit."""

import argparse
import hashlib
import json
import re
import subprocess
from pathlib import Path

import release


MARKETPLACE = Path(".cursor-plugin/marketplace.json")
DEV_VERSION = re.compile(r"[0-9]+\.[0-9]+\.[0-9]+-dev\.[0-9]+")


def git(*args: str) -> str:
    return subprocess.check_output(["git", *args], text=True).strip()


def plan(manual: bool) -> None:
    # The stable workflow may already have tagged the release by the time we run.
    tags_at_head = git("tag", "--points-at", "HEAD").splitlines()
    if not manual and any(re.fullmatch(r"v\d+\.\d+\.\d+", tag) for tag in tags_at_head):
        return
    stable = subprocess.check_output(["python3", "scripts/release.py", "plan"], text=True)
    fields = dict(line.split("=", 1) for line in stable.splitlines())
    if fields["mode"] == "publish":
        return
    base = fields["version"]
    if fields["mode"] != "prepare" or not re.fullmatch(r"\d+\.\d+\.\d+", base):
        raise SystemExit("unexpected stable release plan")
    prefix = f"v{base}-dev."
    tags = git("tag", "--list", prefix + "*").splitlines()
    numbers = [int(tag[len(prefix):]) for tag in tags if tag[len(prefix):].isdigit()]
    print(f"{base}-dev.{max(numbers, default=0) + 1}")


def prepare(version: str) -> None:
    if not DEV_VERSION.fullmatch(version):
        raise SystemExit("expected a Dev version")
    release.set_version(version)
    # Keep the canonical plugin name and repository for TrustSensor discovery.
    for path, key, value in [
        (MARKETPLACE, "name", "neuraltrust-dev"),
        (release.PLUGIN_JSON, "displayName", "NeuralTrust (DEV)"),
    ]:
        data = json.loads(path.read_text())
        data[key] = value
        path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n")


def package() -> None:
    version = json.loads(release.PLUGIN_JSON.read_text())["version"]
    if not DEV_VERSION.fullmatch(version):
        raise SystemExit("expected a Dev version")
    release.verify(version)
    # Archive only committed files. A local checkout may contain additional
    # tools or configuration that must never travel with the plugin.
    git("diff", "--quiet", "HEAD", "--", str(MARKETPLACE), "trustguard", "cli", "LICENSE")
    dist = Path("dist")
    archive = dist / f"trustguard-cursor_{version}_plugin.tar.gz"
    git("archive", "--format=tar.gz", "-o", str(archive), "HEAD", "--", str(MARKETPLACE), "trustguard", "LICENSE")
    build = dist / f"trustguard-cursor_{version}_build.json"
    provenance = {"version": version, "source": git("rev-parse", "HEAD^"), "commit": git("rev-parse", "HEAD")}
    build.write_text(json.dumps(provenance, indent=2) + "\n")
    with (dist / "SHA256SUMS").open("a") as sums:
        for path in (archive, build):
            print(hashlib.sha256(path.read_bytes()).hexdigest(), path.name, sep="  ", file=sums)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("plan").add_argument("event", choices=["push", "workflow_dispatch"])
    commands.add_parser("prepare").add_argument("version")
    commands.add_parser("package")
    args = parser.parse_args()
    if args.command == "plan":
        plan(args.event == "workflow_dispatch")
    elif args.command == "prepare":
        prepare(args.version)
    else:
        package()
