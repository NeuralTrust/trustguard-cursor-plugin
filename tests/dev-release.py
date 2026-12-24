"""Exercise the release planners and shipped Cursor files in a disposable repo."""

import hashlib
import json
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path


class DevReleaseTest(unittest.TestCase):
    def command(self, *args):
        return subprocess.check_output(args, cwd=self.root, text=True).strip()

    def dev(self, *args):
        return self.command(sys.executable, "-B", "scripts/dev-release.py", *args)

    def stable(self, *args):
        return self.command(sys.executable, "scripts/release.py", *args)

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        for folder in (".cursor-plugin", "trustguard", "scripts"):
            shutil.copytree(folder, self.root / folder)
        shutil.copy("LICENSE", self.root)
        (self.root / "cli").mkdir()
        shutil.copy("cli/main.go", self.root / "cli")
        self.command("git", "init", "-q")
        self.command("git", "config", "user.name", "test")
        self.command("git", "config", "user.email", "test@example.invalid")
        self.command("git", "config", "commit.gpgsign", "false")
        self.command("git", "config", "tag.gpgsign", "false")
        self.stable("set-version", "1.2.3")
        self.command("git", "add", ".")
        self.command("git", "commit", "-qm", "stable")

    def test_planners(self):
        # Skip a release PR merge before and after the stable job tags it.
        self.assertEqual(self.dev("plan", "push"), "")
        self.assertEqual(self.dev("plan", "workflow_dispatch"), "")
        self.command("git", "tag", "v1.2.3")
        self.assertEqual(self.dev("plan", "push"), "")
        self.assertEqual(self.dev("plan", "workflow_dispatch"), "1.2.4-dev.1")
        self.command("git", "commit", "--allow-empty", "-qm", "feature")
        self.assertEqual(self.dev("plan", "push"), "1.2.4-dev.1")
        for suffix in ("1.2.4-dev.2", "1.2.4-dev.10", "1.2.4-dev.invalid", "1.2.3-dev.99"):
            self.command("git", "tag", "v" + suffix)
        self.assertEqual(self.dev("plan", "push"), "1.2.4-dev.11")
        self.assertEqual(self.stable("plan"), "mode=prepare\nversion=1.2.4")

    def test_package(self):
        version = "1.2.4-dev.11"
        prefix = f"trustguard-cursor_{version}_"
        dist = self.root / "dist"
        dist.mkdir()
        # Stand in for build-dist.sh without cross-compiling in every PR.
        with (dist / "SHA256SUMS").open("w") as sums:
            for platform in ("darwin", "linux", "windows"):
                for arch in ("amd64", "arm64"):
                    name = prefix + platform + "_" + arch + (".exe" if platform == "windows" else "")
                    data = name.encode()
                    (dist / name).write_bytes(data)
                    print(hashlib.sha256(data).hexdigest(), name, sep="  ", file=sums)
        self.dev("prepare", version)
        self.stable("pin", version)
        self.command("git", "commit", "-qam", "candidate")
        (self.root / "trustguard/local-only").touch()
        self.dev("package")
        checksums = (dist / "SHA256SUMS").read_text().splitlines()
        self.assertEqual(len(checksums), 8)
        for line in checksums:
            digest, name = line.split()
            self.assertEqual(hashlib.sha256((dist / name).read_bytes()).hexdigest(), digest)
        self.assertEqual(json.loads((dist / (prefix + "build.json")).read_text()), {
            "version": version,
            "source": self.command("git", "rev-parse", "HEAD^"),
            "commit": self.command("git", "rev-parse", "HEAD"),
        })
        with tarfile.open(dist / (prefix + "plugin.tar.gz")) as archive:
            files = {f.name: archive.extractfile(f).read() for f in archive if f.isfile()}
            executable = {f.name for f in archive if f.mode & 0o100}
        tracked = self.command("git", "ls-files", ".cursor-plugin/marketplace.json", "trustguard", "LICENSE")
        self.assertEqual(files, {p: (self.root / p).read_bytes() for p in tracked.splitlines()})
        self.assertEqual(json.loads(files[".cursor-plugin/marketplace.json"])["name"], "neuraltrust-dev")
        manifest = json.loads(files["trustguard/.cursor-plugin/plugin.json"])
        self.assertEqual(manifest["version"], version)
        self.assertEqual(manifest["name"], "trustguard")
        self.assertEqual(manifest["displayName"], "NeuralTrust (DEV)")
        self.assertEqual(manifest["mcpServers"], "mcp.json")
        self.assertIn("TrustGate", json.loads(files["trustguard/mcp.json"])["mcpServers"])
        self.assertIn("trustguard/skills/setup-trustguard/SKILL.md", files)
        hooks = json.loads(files["trustguard/hooks/hooks.json"])["hooks"]
        self.assertEqual(set(hooks), {
            "beforeSubmitPrompt", "preToolUse", "beforeMCPExecution", "postToolUse", "postToolUseFailure",
        })
        self.assertIn("--paired-mcp", hooks["preToolUse"][0]["command"])
        for (hook,) in hooks.values():
            # Cursor runs this file directly and keeps its mode when it installs the plugin.
            self.assertIn("trustguard/" + hook["command"].split()[0].removeprefix("./"), executable)


if __name__ == "__main__":
    unittest.main()
