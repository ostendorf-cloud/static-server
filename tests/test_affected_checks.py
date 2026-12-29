# SPDX-License-Identifier: Apache-2.0
"""Tests of scripts/affected_checks.py."""

import contextlib
import io
import json
import os
import re
import subprocess
import sys
import tempfile
import unittest
import unittest.mock
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import affected_checks  # noqa: E402

CHECKS = {
    "always": ["Taskfile.yaml"],
    "lint": ["**/*.py"],
    "docs": ["docs/**"],
    "site": ["**", "!docs/**", "!*.md"],
}


class Glob(unittest.TestCase):
    def test_a_double_star_crosses_directories(self):
        self.assertTrue(affected_checks.matches("a/b/c.py", ["**/*.py"]))
        self.assertTrue(affected_checks.matches("c.py", ["**/*.py"]))

    def test_a_single_star_stays_in_one_directory(self):
        self.assertTrue(affected_checks.matches("docs/a.md", ["docs/*.md"]))
        self.assertFalse(affected_checks.matches("docs/x/a.md", ["docs/*.md"]))

    def test_a_negative_glob_takes_a_file_out(self):
        self.assertFalse(affected_checks.matches("docs/a.md", ["**", "!docs/**"]))
        self.assertTrue(affected_checks.matches("src/a.go", ["**", "!docs/**"]))

    def test_a_dot_is_not_a_wildcard(self):
        self.assertFalse(affected_checks.matches("aXpy", ["a.py"]))


class Affected(unittest.TestCase):
    def test_no_changed_list_means_every_check(self):
        self.assertEqual(affected_checks.affected(CHECKS, None), ["docs", "lint", "site"])

    def test_only_the_matching_checks(self):
        self.assertEqual(affected_checks.affected(CHECKS, ["scripts/a.py"]), ["lint", "site"])
        self.assertEqual(affected_checks.affected(CHECKS, ["docs/a.md"]), ["docs"])

    def test_an_always_path_means_every_check(self):
        self.assertEqual(
            affected_checks.affected(CHECKS, ["Taskfile.yaml"]), ["docs", "lint", "site"]
        )

    def test_no_changed_file_means_no_check(self):
        self.assertEqual(affected_checks.affected(CHECKS, []), [])


class Main(unittest.TestCase):
    def write_map(self, root: Path, name: str, data: object) -> None:
        directory = root / ".github"
        directory.mkdir(exist_ok=True)
        (directory / name).write_text(json.dumps(data), encoding="utf-8")

    def test_map_files_are_merged(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_map(root, "affected-checks.json", {"a": ["x"]})
            self.write_map(root, "affected-checks.extra.json", {"a": ["y"], "b": ["z"]})
            merged = affected_checks.load_map(root)
            self.assertEqual(sorted(merged["a"]), ["x", "y"])
            self.assertEqual(merged["b"], ["z"])

    def test_a_broken_map_is_an_error(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_map(root, "affected-checks.json", ["x"])
            with self.assertRaises(affected_checks.MapError):
                affected_checks.load_map(root)

    def test_a_push_runs_every_check_and_writes_the_output(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_map(root, "affected-checks.json", {"b": ["x"], "a": ["y"]})
            output = root / "output"
            out = io.StringIO()
            with (
                contextlib.redirect_stdout(out),
                unittest.mock.patch.dict(os.environ, {"GITHUB_OUTPUT": str(output)}),
            ):
                code = affected_checks.main(["--event", "push"], root)
            self.assertEqual(code, 0)
            self.assertEqual(json.loads(out.getvalue()), ["a", "b"])
            self.assertEqual(output.read_text(encoding="utf-8"), 'checks=["a", "b"]\n')

    def test_a_pull_request_reads_the_changed_files_from_git(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_map(root, "affected-checks.json", {"py": ["**/*.py"], "md": ["**/*.md"]})
            git = ["git", "-c", "user.name=a", "-c", "user.email=a@example.com"]
            for command in (
                ["init", "-b", "main"],
                ["add", "-A"],
                ["-c", "commit.gpgsign=false", "commit", "-m", "base"],
            ):
                subprocess.run([*git, *command], cwd=root, check=True, capture_output=True)
            (root / "a.py").write_text("x = 1\n", encoding="utf-8")
            for command in (
                ["add", "-A"],
                ["-c", "commit.gpgsign=false", "commit", "-m", "change"],
            ):
                subprocess.run([*git, *command], cwd=root, check=True, capture_output=True)
            out = io.StringIO()
            with contextlib.redirect_stdout(out):
                code = affected_checks.main(["--base", "HEAD~1", "--head", "HEAD"], root)
            self.assertEqual(code, 0)
            self.assertEqual(json.loads(out.getvalue()), ["py"])

    def test_a_moved_file_counts_with_its_old_path(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "old").mkdir()
            (root / "new").mkdir()
            (root / "old" / "a.py").write_text("x = 1\n", encoding="utf-8")
            git = ["git", "-c", "user.name=a", "-c", "user.email=a@example.com"]
            git += ["-c", "commit.gpgsign=false"]
            for command in (
                ["init", "-b", "main"],
                ["add", "-A"],
                ["commit", "-m", "base"],
                ["mv", "old/a.py", "new/a.py"],
                ["commit", "-m", "move"],
            ):
                subprocess.run([*git, *command], cwd=root, check=True, capture_output=True)
            changed = affected_checks.changed_files(root, "HEAD~1", "HEAD")
            self.assertEqual(sorted(changed or []), ["new/a.py", "old/a.py"])

    def test_only_the_release_pull_request_of_this_repository_runs_every_check(self):
        cases = (
            # head branch, head repository, repository, every check
            ("release-me/main", "o/r", "o/r", True),
            ("release-me/main", "fork/r", "o/r", False),
            ("release-me/main", "", "o/r", False),
            ("release-me/main", "", "", False),
            ("release-me/other", "o/r", "o/r", False),
            ("feat/x", "o/r", "o/r", False),
        )
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_map(root, "affected-checks.json", {"a": ["a"], "b": ["b"]})
            for head_ref, head_repository, repository, every in cases:
                with (
                    self.subTest(ref=head_ref, head=head_repository, repository=repository),
                    # git cannot say here, so the changed files come from a fake.
                    unittest.mock.patch.object(
                        affected_checks, "changed_files", return_value=["a"]
                    ),
                    contextlib.redirect_stdout(io.StringIO()) as out,
                    contextlib.redirect_stderr(io.StringIO()),
                ):
                    code = affected_checks.main(
                        [
                            "--base",
                            "abc",
                            "--repository",
                            repository,
                            f"--head-ref={head_ref}",
                            f"--head-repository={head_repository}",
                        ],
                        root,
                    )
                    self.assertEqual(code, 0)
                    self.assertEqual(json.loads(out.getvalue()), ["a", "b"] if every else ["a"])

    def test_wrong_usage_is_two(self):
        with contextlib.redirect_stderr(io.StringIO()):
            self.assertEqual(affected_checks.main(["--nope"]), 2)


class Repository(unittest.TestCase):
    """The map, the workflow and the Go code of this repository."""

    MACOS = ("go-test-macos", "smoke-macos")
    # Every Go test that opens files by a path from the root of the repository. go list does not
    # know these files. The value names samples of what the test reads.
    READ_BY_PATH = {
        "internal/activation/docs_test.go": (
            "build/systemd/static-server.service",
            "build/systemd/static-server.socket",
            "docs/02.guides/8.run-as-a-systemd-service.md",
            "docs/de/02.guides/8.run-as-a-systemd-service.md",
        ),
        "internal/cli/examples_test.go": (
            "build/examples/site/static-server.yaml",
            "build/examples/spa/static-server.yaml",
        ),
        "internal/flags/flags_test.go": (
            "docs/04.reference/1.settings.md",
            "docs/de/04.reference/1.settings.md",
        ),
        "internal/manifest/docs_test.go": ("docs/02.guides/8.run-as-a-systemd-service.md",),
        # Reads every Go file.
        "internal/serve/outbound_test.go": ("cmd/static-server/main.go",),
        # Builds ./cmd/static-server, which the comparison with go list covers.
        "internal/smoke/smoke_test.go": (),
        # Linux only.
        "internal/smoke/systemd_linux_test.go": (),
    }

    @classmethod
    def setUpClass(cls):
        cls.checks = affected_checks.load_map(ROOT)
        result = subprocess.run(
            ["git", "ls-files", "-z"], cwd=ROOT, check=True, capture_output=True, text=True
        )
        cls.tracked = [path for path in result.stdout.split("\0") if path]
        text = (ROOT / ".github" / "workflows" / "check.yaml").read_text(encoding="utf-8")
        # The lines of every job. The standard library has no YAML.
        cls.jobs = {}
        lines = []
        for line in text.split("\njobs:\n", 1)[1].splitlines():
            header = re.match(r"  ([\w-]+):\s*$", line)
            if header:
                lines = cls.jobs.setdefault(header.group(1), [])
            else:
                lines.append(line)

    def missed(self, check, files):
        return [path for path in files if not affected_checks.matches(path, self.checks[check])]

    def built(self, *arguments):
        """The tracked files in the directories of the packages go list names for macOS."""
        result = subprocess.run(
            ["go", "list", "-e", "-deps", "-test", "-json=Dir", *arguments],
            cwd=ROOT,
            env={**os.environ, "GOOS": "darwin", "GOPROXY": "off"},
            check=True,
            capture_output=True,
            text=True,
        )
        decoder, text, folders = json.JSONDecoder(), result.stdout.strip(), set()
        while text:
            package, end = decoder.raw_decode(text)
            text = text[end:].lstrip()
            directory = Path(package.get("Dir") or os.devnull)
            if directory.is_relative_to(ROOT):
                folders.add(directory.relative_to(ROOT).as_posix())
        # The package in the root has only its Go files. The other files there are not its own.
        return [
            path
            for path in self.tracked
            if Path(path).parent.as_posix() in folders and ("/" in path or path.endswith(".go"))
        ]

    def test_the_map_names_the_macos_jobs_and_only_they_have_the_condition(self):
        names = sorted(name for name in self.checks if name != affected_checks.ALWAYS)
        self.assertEqual(names, sorted(self.MACOS))
        macos = [n for n, lines in self.jobs.items() if "    runs-on: macos-latest" in lines]
        self.assertEqual(sorted(macos), names)
        for name, lines in self.jobs.items():
            keys = [line for line in lines if re.match(r"    (needs|if):", line)]
            with self.subTest(job=name):
                if name in names:
                    condition = (
                        "    if: ${{ !cancelled() && (needs.affected.result != 'success' || "
                        f"contains(fromJSON(needs.affected.outputs.checks), '{name}')) }}}}"
                    )
                    self.assertEqual(keys, ["    needs: affected", condition])
                else:
                    self.assertNotIn("affected", " ".join(keys))

    def test_the_job_affected_passes_the_branch_of_the_pull_request(self):
        # Without it the release pull request would skip checks, seen only at a release.
        lines = [line.strip() for line in self.jobs["affected"]]
        for argument, variable, value in (
            ("--head-ref", "HEAD_REF", "ref"),
            ("--head-repository", "HEAD_REPOSITORY", "repo.full_name"),
        ):
            with self.subTest(argument=argument):
                self.assertIn(f'{argument}="${variable}"', " ".join(lines))
                expression = f"${{{{ github.event.pull_request.head.{value} }}}}"
                self.assertIn(f"{variable}: {expression}", lines)

    def test_every_glob_matches_a_file(self):
        for name, patterns in self.checks.items():
            for pattern in patterns:
                with self.subTest(check=name, glob=pattern):
                    regex = affected_checks.glob_regex(pattern.removeprefix("!"))
                    self.assertTrue(any(regex.match(path) for path in self.tracked))

    def test_what_the_macos_checks_build_affects_them(self):
        builds = {
            "go-test-macos": ("go_mod_test.go", ["./..."]),
            "smoke-macos": (
                "internal/smoke/smoke_test.go",
                ["-tags", "smoke", "./internal/smoke", "./cmd/static-server"],
            ),
        }
        for check, (sample, arguments) in builds.items():
            with self.subTest(check=check):
                files = self.built(*arguments)
                self.assertIn("internal/serve/server.go", files)
                self.assertIn(sample, files)
                self.assertEqual(self.missed(check, files), [])

    def test_what_go_tests_read_by_path_affects_go_test_macos(self):
        climbs = re.compile(r'filepath\.Join\("\.\.", "\.\."')
        readers = [
            path
            for path in self.tracked
            if path.endswith("_test.go")
            and climbs.search((ROOT / path).read_text(encoding="utf-8"))
        ]
        self.assertEqual(readers, sorted(self.READ_BY_PATH))
        for reader, files in self.READ_BY_PATH.items():
            with self.subTest(test=reader):
                self.assertLessEqual(set(files), set(self.tracked))
                self.assertEqual(self.missed("go-test-macos", files), [])

    def test_samples(self):
        samples = {
            "README.md": [],
            "apps/landing/package.json": [],
            "charts/static-server/values.yaml": [],
            "docs/04.reference/1.settings.md": ["go-test-macos"],
            "internal/serve/server.go": ["go-test-macos", "smoke-macos"],
            "go.mod": ["go-test-macos", "smoke-macos"],
            "Taskfile.yaml": ["go-test-macos", "smoke-macos"],
            "mise.lock": ["go-test-macos", "smoke-macos"],
        }
        for path, expected in samples.items():
            with self.subTest(path=path):
                self.assertIn(path, self.tracked)
                self.assertEqual(affected_checks.affected(self.checks, [path]), expected)


if __name__ == "__main__":
    unittest.main()
