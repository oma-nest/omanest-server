import hashlib
import json
import subprocess
import sys
import tempfile
import unittest
from contextlib import contextmanager
from pathlib import Path
from unittest import mock

from candidate_manifest import build_manifest


class CandidateManifestTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.directory = Path(self.temp.name)
        self.sha = "0123456789abcdef0123456789abcdef01234567"
        self.version = {"version": "0.1.0-preview", "sourceSha": self.sha}
        for arch in ("amd64", "arm64"):
            (self.directory / f"omanest-server-linux-{arch}").write_bytes(
                f"synthetic {arch} bytes\n".encode()
            )

    def manifest(self):
        return build_manifest(self.directory, self.version, self.sha, "go1.26.12", 12345678901, 2)

    def test_run_fields_are_json_integers(self):
        for run_id, run_attempt in ((1, 1), (12345678901, 2)):
            with self.subTest(run_id=run_id, run_attempt=run_attempt):
                result = build_manifest(
                    self.directory, self.version, self.sha, "go1.26.12", run_id, run_attempt
                )
                result = json.loads(json.dumps(result))
                self.assertEqual(result["runId"], run_id)
                self.assertEqual(result["runAttempt"], run_attempt)
                self.assertIs(type(result["runId"]), int)
                self.assertIs(type(result["runAttempt"]), int)

    def test_run_arguments_are_required(self):
        for arguments, missing in (
            ({}, "run_id.*run_attempt"),
            ({"run_id": 1}, "run_attempt"),
            ({"run_attempt": 1}, "run_id"),
        ):
            with self.subTest(arguments=arguments), self.assertRaisesRegex(TypeError, missing):
                build_manifest(self.directory, self.version, self.sha, "go1.26.12", **arguments)

    def test_run_fields_reject_nonpositive_and_nonintegers(self):
        for field in ("run_id", "run_attempt"):
            for value in (0, -1, True, False, 1.0, 1.5, "1", None, [], {}):
                arguments = {"run_id": 1, "run_attempt": 1}
                arguments[field] = value
                with self.subTest(field=field, value=value), self.assertRaisesRegex(
                    ValueError, "positive integer"
                ):
                    build_manifest(
                        self.directory, self.version, self.sha, "go1.26.12", **arguments
                    )

    def run_cli(self, *run_arguments):
        return subprocess.run(
            [
                sys.executable, "-B", str(Path(__file__).with_name("candidate_manifest.py")),
                "--directory", str(self.directory),
                "--version-json", json.dumps(self.version),
                "--source-sha", self.sha,
                "--go-version", "go1.26.12",
                *run_arguments,
            ],
            capture_output=True, text=True, timeout=10,
        )

    def test_cli_emits_run_integers_and_byte_checksums(self):
        result = self.run_cli("--run-id", "12345678901", "--run-attempt", "2")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stderr, "")
        manifest = json.loads(result.stdout)
        self.assertEqual(manifest, self.manifest())
        self.assertIs(type(manifest["runId"]), int)
        self.assertIs(type(manifest["runAttempt"]), int)

    def test_cli_emits_fixed_nonrelease_booleans(self):
        for supplied in ({}, {"signed": True}, {"release": True},
                         {"signed": True, "release": True}):
            with self.subTest(version_fields=supplied):
                self.version = {"version": "0.1.0-preview", "sourceSha": self.sha, **supplied}
                result = self.run_cli("--run-id", "1", "--run-attempt", "1")
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(result.stderr, "")
                manifest = json.loads(result.stdout)
                for field in ("signed", "release"):
                    with self.subTest(field=field):
                        self.assertIs(manifest.get(field), False)

    def test_cli_rejects_nonrelease_overrides(self):
        for flag in ("--signed", "--release"):
            for arguments in ((flag,), (flag, "true"), (f"{flag}=true",)):
                with self.subTest(arguments=arguments):
                    result = self.run_cli("--run-id", "1", "--run-attempt", "1", *arguments)
                    self.assertEqual(result.returncode, 2, result.stderr)
                    self.assertEqual(result.stdout, "")
                    self.assertIn("unrecognized arguments", result.stderr)
                    self.assertIn(flag, result.stderr)

    def test_helper_rejects_nonrelease_overrides(self):
        for field in ("signed", "release"):
            with self.subTest(field=field), self.assertRaisesRegex(TypeError, field):
                build_manifest(
                    self.directory, self.version, self.sha, "go1.26.12", 1, 1,
                    **{field: True},
                )

    def test_cli_requires_explicit_run_arguments(self):
        for arguments, missing in (
            ((), ("--run-id", "--run-attempt")),
            (("--run-id", "1"), ("--run-attempt",)),
            (("--run-attempt", "1"), ("--run-id",)),
        ):
            with self.subTest(arguments=arguments):
                result = self.run_cli(*arguments)
                self.assertEqual(result.returncode, 2, result.stderr)
                self.assertEqual(result.stdout, "")
                self.assertIn("required", result.stderr)
                for flag in missing:
                    self.assertIn(flag, result.stderr)

    def test_cli_rejects_invalid_run_arguments(self):
        for flag in ("--run-id", "--run-attempt"):
            other = "--run-attempt" if flag == "--run-id" else "--run-id"
            for value in ("0", "-1", "1.0", "1.5", "true", "abc", ""):
                with self.subTest(flag=flag, value=value):
                    result = self.run_cli(other, "1", flag, value)
                    self.assertEqual(result.returncode, 2, result.stderr)
                    self.assertEqual(result.stdout, "")
                    self.assertIn(f"argument {flag}:", result.stderr)
            with self.subTest(flag=flag, missing_value=True):
                result = self.run_cli(other, "1", flag)
                self.assertEqual(result.returncode, 2, result.stderr)
                self.assertEqual(result.stdout, "")
                self.assertIn(f"argument {flag}: expected one argument", result.stderr)

    def test_exact_metadata_and_checksums(self):
        result = self.manifest()
        self.assertEqual(result, {
            "schemaVersion": 1,
            "component": "omanest-server",
            "signed": False,
            "release": False,
            "version": "0.1.0-preview",
            "sourceSha": self.sha,
            "goVersion": "go1.26.12",
            "runId": 12345678901,
            "runAttempt": 2,
            "binaries": [
                {
                    "file": f"omanest-server-linux-{arch}",
                    "os": "linux",
                    "arch": arch,
                    "sha256": hashlib.sha256(f"synthetic {arch} bytes\n".encode()).hexdigest(),
                }
                for arch in ("amd64", "arm64")
            ],
        })
        self.assertEqual(self.manifest(), result)
        (self.directory / "omanest-server-linux-arm64").write_bytes(b"changed")
        self.assertNotEqual(self.manifest()["binaries"][1]["sha256"], result["binaries"][1]["sha256"])

    def test_missing_binary_fails(self):
        (self.directory / "omanest-server-linux-arm64").unlink()
        with self.assertRaises(FileNotFoundError):
            self.manifest()

    def test_streams_bytes_without_file_digest(self):
        payloads = {}
        for arch in ("amd64", "arm64"):
            name = f"omanest-server-linux-{arch}"
            payloads[name] = bytes(range(256)) * 8192 + arch.encode()
            (self.directory / name).write_bytes(payloads[name])
        reads = {name: [] for name in payloads}
        original_open = Path.open

        @contextmanager
        def bounded_open(path, mode):
            self.assertEqual(mode, "rb")
            with original_open(path, mode) as binary:
                def read(size=-1):
                    self.assertGreater(size, 0)
                    self.assertLessEqual(size, 1024 * 1024)
                    chunk = binary.read(size)
                    if chunk:
                        reads[path.name].append(len(chunk))
                    return chunk

                reader = mock.Mock(wraps=binary)
                reader.read.side_effect = read
                yield reader

        # Remove the newer API even when the test interpreter provides it.
        with mock.patch.dict(hashlib.__dict__):
            hashlib.__dict__.pop("file_digest", None)
            with mock.patch.object(Path, "open", bounded_open):
                result = self.manifest()
        for binary in result["binaries"]:
            name = binary["file"]
            self.assertEqual(binary["sha256"], hashlib.sha256(payloads[name]).hexdigest())
            self.assertGreater(len(reads[name]), 1)
            self.assertEqual(sum(reads[name]), len(payloads[name]))

    def test_empty_binary_fails(self):
        (self.directory / "omanest-server-linux-amd64").write_bytes(b"")
        with self.assertRaises(ValueError):
            self.manifest()

    def test_mismatched_or_unknown_source_fails(self):
        for sha in ("unknown", "a" * 40, self.sha[:7]):
            with self.subTest(sha=sha), self.assertRaises(ValueError):
                build_manifest(self.directory, self.version, sha, "go1.26.12", 1, 1)

    def test_only_semver_preview_and_exact_go_version(self):
        for version in ("1.0.0", "0.1-preview", "01.0.0-preview", "0.1.0-preview\n"):
            with self.subTest(version=version), self.assertRaises(ValueError):
                build_manifest(self.directory, {"version": version, "sourceSha": self.sha}, self.sha, "go1.26.12", 1, 1)
        for toolchain in ("go1.26", "devel go1.26", "go1.26.12\n"):
            with self.subTest(toolchain=toolchain), self.assertRaises(ValueError):
                build_manifest(self.directory, self.version, self.sha, toolchain, 1, 1)


class CandidateWorkflowTest(unittest.TestCase):
    def test_pr_ci_runs_manifest_tests(self):
        workflow = (Path(__file__).resolve().parents[1] / ".github/workflows/ci.yml").read_text()
        self.assertIn("\non:\n  pull_request:\n", workflow)
        self.assertIn("\n  candidate-manifest:\n", workflow)
        job = workflow.split("\n  candidate-manifest:\n", 1)[1].split("\n  test:\n", 1)[0]
        self.assertIn("    permissions:\n      contents: read\n", job)
        self.assertNotIn("    if:", job)
        self.assertRegex(job, r"uses: actions/checkout@[0-9a-f]{40}\b")
        self.assertIn("persist-credentials: false", job)
        self.assertRegex(job, r"uses: actions/setup-python@[0-9a-f]{40}\b")
        self.assertIn('python-version: "3.9"', job)
        self.assertIn(
            "run: python -B -m unittest discover -s scripts -p 'test_candidate_manifest.py' -v",
            job,
        )
        self.assertNotIn("secrets.", job)

    def test_workflow_passes_run_arguments(self):
        workflow = (Path(__file__).resolve().parents[1] / ".github/workflows/preview-candidate.yml").read_text()
        invocation = workflow.split("python3 -B scripts/candidate_manifest.py", 1)[1]
        invocation = invocation.split("      - name:", 1)[0]
        for argument in ('--run-id "$GITHUB_RUN_ID"', '--run-attempt "$GITHUB_RUN_ATTEMPT"'):
            with self.subTest(argument=argument):
                self.assertIn(argument, invocation)


if __name__ == "__main__":
    unittest.main()
