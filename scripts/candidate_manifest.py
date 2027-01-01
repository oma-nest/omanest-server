"""Describe the two CI-built binaries; this manifest is unsigned build metadata."""

import argparse
import hashlib
import json
import re
from pathlib import Path


def build_manifest(directory, version_info, source_sha, go_version, run_id, run_attempt):
    if not re.fullmatch(r"[0-9a-f]{40}", source_sha):
        raise ValueError("expected a full source SHA")
    if version_info.get("sourceSha") != source_sha:
        raise ValueError("binary version source does not match the checkout")
    version = version_info.get("version", "")
    number = r"(?:0|[1-9][0-9]*)"
    if not re.fullmatch(rf"{number}\.{number}\.{number}-preview", version):
        raise ValueError("expected a server SemVer preview base")
    if not re.fullmatch(r"go[0-9]+\.[0-9]+\.[0-9]+", go_version):
        raise ValueError("expected an exact Go toolchain version")
    for name, value in (("runId", run_id), ("runAttempt", run_attempt)):
        if type(value) is not int or value <= 0:
            raise ValueError(f"expected {name} to be a positive integer")
    binaries = []
    for arch in ("amd64", "arm64"):
        name = f"omanest-server-linux-{arch}"
        path = directory / name
        if path.stat().st_size == 0:
            raise ValueError("empty candidate binary")
        with path.open("rb") as binary:
            digest = hashlib.sha256()
            for chunk in iter(lambda: binary.read(64 * 1024), b""):
                digest.update(chunk)
            checksum = digest.hexdigest()
        binaries.append({"file": name, "os": "linux", "arch": arch, "sha256": checksum})
    return {
        "schemaVersion": 1,
        "component": "omanest-server",
        "signed": False,
        "release": False,
        "version": version,
        "sourceSha": source_sha,
        "goVersion": go_version,
        "runId": run_id,
        "runAttempt": run_attempt,
        "binaries": binaries,
    }


def positive_integer(value):
    number = int(value)
    if number <= 0:
        raise argparse.ArgumentTypeError("expected a positive integer")
    return number


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--directory", type=Path, required=True)
    parser.add_argument("--version-json", required=True)
    parser.add_argument("--source-sha", required=True)
    parser.add_argument("--go-version", required=True)
    parser.add_argument("--run-id", type=positive_integer, required=True)
    parser.add_argument("--run-attempt", type=positive_integer, required=True)
    args = parser.parse_args()
    manifest = build_manifest(
        args.directory, json.loads(args.version_json), args.source_sha, args.go_version,
        args.run_id, args.run_attempt,
    )
    print(json.dumps(manifest, indent=2))


if __name__ == "__main__":
    main()
