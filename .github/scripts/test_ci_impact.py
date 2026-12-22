"""Exercise the classifier with actual trees and the workflow's real shell step."""
from contextlib import chdir
import hashlib
import io
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import yaml

ROOT = Path(__file__).resolve().parents[2]
FLOW = yaml.safe_load((ROOT / ".github/workflows/ci.yml").read_text())
JOBS = FLOW["jobs"]
STEP = next(s for s in JOBS["go"]["steps"] if s.get("id") == "impact")
HELPER = ".github/scripts/ci_impact.py"
UI = "typescript/game/main.tsx"
ZIP = "deploy/kustomize/optional/dev-browser/release/browser.zip"
OVERLAY = "deploy/kustomize/optional/dev-browser/kustomization.yaml"


def archive(text):
    stream = io.BytesIO()
    with zipfile.ZipFile(stream, "w") as out:
        out.writestr(zipfile.ZipInfo("game/index.html"), text)
    return stream.getvalue()


def overlay(data):
    return (b"configMapGenerator:\n  - name: gb-browser-policy\n    literals:\n"
            b"      - GB_DEV_BROWSER_SHA256=" + hashlib.sha256(data).hexdigest().encode() + b"\n")


class PullRequest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.repo = self.root / "repo"
        self.repo.mkdir()
        self.git("init", "-q")
        self.git("config", "user.email", "fixture@example.invalid")
        self.git("config", "user.name", "fixture")
        self.put(HELPER, (ROOT / HELPER).read_bytes())
        self.put("README.md")
        self.put(UI)
        self.base = self.snapshot()

    def put(self, name, data=b"before\n"):
        path = self.repo / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.repo, text=True).strip()

    def snapshot(self):
        self.git("add", "-A")
        self.git("commit", "--allow-empty", "-qm", "test fixture")
        return self.git("rev-parse", "HEAD")

    def merge(self, head, base=None):
        base = base or self.base
        tree = self.git("rev-parse", head + "^{tree}")
        merge = self.git("commit-tree", tree, "-p", base, "-p", head, "-m", "PR fixture")
        self.git("checkout", "-q", "--detach", merge)
        return base, head, merge

    def step(self, base, head, merge, *, ok=True):
        output = self.root / "output"
        output.write_text("")
        env = dict(os.environ, BASE_SHA=base, HEAD_SHA=head, GITHUB_SHA=merge,
                   GITHUB_OUTPUT=str(output), RUNNER_TEMP=str(self.root))
        run = subprocess.run(["bash", "-eo", "pipefail", "-c", STEP["run"]],
                             cwd=self.repo, env=env, capture_output=True)
        if ok:
            self.assertEqual(run.returncode, 0, run.stderr)
        else:
            self.assertNotEqual(run.returncode, 0)
            self.assertEqual(output.read_text(), "")
        return dict(line.split("=") for line in output.read_text().splitlines())

    def lane(self):
        return self.step(*self.merge(self.snapshot()))

    def test_docs_and_checked_text(self):
        self.put("docs/research/example.md", b"# Study\n")
        self.assertEqual(self.lane(), {"lane": "docs", "browser": "false"})
        self.put("README.md", b"<<<<<<< HEAD\nunresolved\n")
        self.step(*self.merge(self.snapshot()), ok=False)

    def test_binary_and_unterminated_docs_fail_validation(self):
        for content in (b"\x00\n", b"\xff\n", b"no newline", b""):
            with self.subTest(content=content):
                self.put("README.md", content)
                self.step(*self.merge(self.snapshot()), ok=False)

    def test_ui_and_mixed_pr(self):
        self.put(UI, b"changed\n")
        self.assertEqual(self.lane(), {"lane": "browser", "browser": "true"})
        self.put("README.md", b"changed\n")
        self.assertEqual(self.lane(), {"lane": "full", "browser": "true"})

    def pair_base(self):
        old = archive(b"initial UI")
        self.put(ZIP, old)
        self.put(OVERLAY, overlay(old))
        self.put("typescript/tests/browser.test.mjs")
        self.base = self.snapshot()

    def pair(self):
        new = archive(b"updated UI")
        self.put(UI, b"changed UI\n")
        self.put(ZIP, new)
        self.put(OVERLAY, overlay(new))
        return new

    def test_existing_ui_with_derived_pair(self):
        self.pair_base()
        self.pair()
        self.put("typescript/tests/browser.test.mjs", b"changed UI test\n")
        self.assertEqual(self.lane(), {"lane": "browser", "browser": "true"})

    def test_derived_pair_refusals(self):
        self.pair_base()
        for case in ("zip-only", "pin-only", "no-source", "tests-only", "new-source",
                     "wrong-new", "side-edit", "double-pin", "wrong-section", "pin-syntax",
                     "space-edit", "mode", "image-guard", "server-digest", "contract",
                     "mixed", "oversize-zip", "oversize-overlay"):
            with self.subTest(case=case):
                new = self.pair()
                if case in ("zip-only", "pin-only"):
                    self.git("checkout", self.base, "--", OVERLAY if case == "zip-only" else ZIP)
                elif case in ("no-source", "tests-only", "new-source"):
                    self.git("checkout", self.base, "--", UI)
                    if case == "tests-only":
                        self.put("typescript/tests/browser.test.mjs", b"updated test\n")
                    if case == "new-source":
                        self.put("typescript/game/new.tsx")
                elif case == "wrong-new":
                    self.put(OVERLAY, overlay(b"other"))
                elif case in ("side-edit", "double-pin", "wrong-section", "pin-syntax", "space-edit"):
                    inputs = {
                        "side-edit": overlay(new) + b"namespace: other\n",
                        "double-pin": overlay(new) + overlay(new),
                        "wrong-section": overlay(new).replace(b"configMapGenerator:", b"example:"),
                        "pin-syntax": overlay(new).replace(b"      - GB", b"    - GB"),
                        "space-edit": overlay(new) + b"\n",
                    }
                    self.put(OVERLAY, inputs[case])
                elif case == "mode":
                    (self.repo / ZIP).chmod(0o755)
                elif case == "oversize-zip":
                    large = b"x" * (900 * 1024 + 1)
                    self.put(ZIP, large)
                    self.put(OVERLAY, overlay(large))
                elif case == "oversize-overlay":
                    self.put(OVERLAY, overlay(new) + b"x" * 65536)
                else:
                    paths = {"image-guard": "deploy/kustomize/optional/dev-browser/release/image-guard.json",
                             "server-digest": "deploy/kustomize/apps/dev/server/kustomization.yaml",
                             "contract": "typescript/shared/Layout.tsx", "mixed": "README.md"}
                    self.put(paths[case], b"new text\n")
                self.assertEqual(self.lane()["lane"], "full")
                self.git("checkout", "--detach", "-q", self.base)

    def test_both_endpoint_blobs_and_both_diff_ranges_must_qualify(self):
        self.pair_base()
        self.pair()
        good = self.snapshot()
        self.put(OVERLAY, overlay(b"third archive"))
        bad = self.snapshot()
        for author, integrated in ((good, bad), (bad, good)):
            with self.subTest(author=author):
                merge = self.git("commit-tree", integrated + "^{tree}", "-p", self.base,
                                 "-p", author, "-m", "divergent result")
                self.git("checkout", "-q", "--detach", merge)
                self.assertEqual(self.step(self.base, author, merge)["lane"], "full")
        self.git("checkout", "-q", "--detach", self.base)
        self.put(OVERLAY, overlay(b"wrong old digest"))
        self.base = self.snapshot()
        self.pair()
        self.assertEqual(self.lane()["lane"], "full")

    def test_partial_pair_on_only_one_side_is_full(self):
        self.pair_base()
        self.pair()
        head = self.snapshot()
        self.git("checkout", "-q", "--detach", self.base)
        self.put(UI, b"changed UI\n")  # Already on base; only pin + ZIP left.
        base = self.snapshot()
        self.assertEqual(self.step(*self.merge(head, base))["lane"], "full")
        self.git("checkout", "-q", "--detach", self.base)
        self.git("checkout", head, "--", ZIP, OVERLAY)  # Only source left on integration.
        base = self.snapshot()
        self.assertEqual(self.step(*self.merge(head, base))["lane"], "full")

    def test_standalone_pin_or_zip_change_is_full_with_browser(self):
        self.pair_base()
        for path, data in ((OVERLAY, overlay(b"other")), (ZIP, archive(b"other"))):
            with self.subTest(path=path):
                self.put(path, data)
                self.assertEqual(self.lane(), {"lane": "full", "browser": "true"})
                self.git("checkout", "-q", "--detach", self.base)

    def test_noncanonical_but_unchanged_overlay_shape(self):
        for malformed in (lambda text: text.replace(b"configMapGenerator:", b"other:"),
                          lambda text: text + b"# GB_DEV_BROWSER_SHA256=second\n",
                          lambda text: text.replace(b"      - GB_", b"    - GB_"),
                          lambda text: text + b"#" * 65536):
            with self.subTest(shape=malformed):
                self.pair_base()
                self.put(OVERLAY, malformed(overlay(archive(b"initial UI"))))
                self.base = self.snapshot()
                new = self.pair()
                self.put(OVERLAY, malformed(overlay(new)))
                self.assertEqual(self.lane()["lane"], "full")

    def test_sensitive_and_unknown_paths(self):
        paths = [".github/workflows/ci.yml", ".github/scripts/check.py", "test/scripts/growth-gate.sh",
                 "test/knowndefects.yaml", "docs/testing/lint-baseline.txt", "go/go.mod",
                 "go/internal/game/run.go", "api/openapi/gb-v1.yaml", "typescript/shared/contract.d.ts",
                 "typescript/package-lock.json", "typescript/tests/fixtures/https-edge.go",
                 "deploy/kustomize/optional/dev-browser/release/browser.zip",
                 "deploy/kustomize/optional/dev-browser/release/browser.env",
                 "deploy/kustomize/apps/dev/server/kustomization.yaml", "elsewhere/README.md",
                 "docs/research/odd\nname.md", "docs/research/data.csv"]
        for path in paths:
            with self.subTest(path=path):
                self.put(path)
                self.assertEqual(self.lane()["lane"], "full")
                self.git("checkout", "--detach", "-q", self.base)

    def test_delete_rename_modes_and_symlink(self):
        for op in ("delete", "rename", "executable", "symlink"):
            with self.subTest(op=op):
                path = self.repo / "README.md"
                if op == "delete":
                    path.unlink()
                elif op == "rename":
                    dest = self.repo / "docs/research/new.md"
                    dest.parent.mkdir(parents=True, exist_ok=True)
                    path.rename(dest)
                elif op == "executable":
                    path.chmod(0o755)
                else:
                    path.unlink()
                    path.symlink_to(UI)
                self.assertEqual(self.lane()["lane"], "full")
                self.git("checkout", "--detach", "-q", self.base)

    def test_base_checkout_and_classifier_failures(self):
        self.put("README.md", b"changed\n")
        base, head, merge = self.merge(self.snapshot())
        for values in (("0" * 40, head, merge), (base, "", merge), (base, head, head)):
            self.step(*values, ok=False)
        self.git("checkout", "-q", "--detach", head)
        self.step(base, head, merge, ok=False)
        self.put(HELPER, b'raise ValueError("fixture failure")\n')
        self.base = self.snapshot()
        self.put("README.md", b"more text\n")
        self.step(*self.merge(self.snapshot()), ok=False)

    def test_reads_reviewed_base_policy_and_bootstraps_full(self):
        self.put(HELPER, b'raise ValueError("must not execute PR policy")\n')
        self.assertEqual(self.lane()["lane"], "full")
        (self.repo / HELPER).unlink()
        self.base = self.snapshot()
        self.put(HELPER, b'raise ValueError("bootstrap must not run")\n')
        self.assertEqual(self.lane(), {"lane": "full"})

    def test_diverged_base_checks_author_and_integration(self):
        self.put("go/example.go")
        head = self.snapshot()
        self.git("checkout", "--detach", "-q", self.base)
        self.put("go/example.go")  # identical change also landed on master
        self.put("README.md", b"base docs\n")
        base = self.snapshot()
        self.assertEqual(self.step(*self.merge(head, base))["lane"], "full")

    def test_integration_result_alone_can_require_full_ci(self):
        self.put("README.md", b"docs change\n")
        head = self.snapshot()
        self.put("unexpected.go")
        tree = self.git("rev-parse", self.snapshot() + "^{tree}")
        merge = self.git("commit-tree", tree, "-p", self.base, "-p", head, "-m", "integration")
        self.git("checkout", "-q", "--detach", merge)
        self.assertEqual(self.step(self.base, head, merge)["lane"], "full")

    def test_large_diff_never_uses_a_partial_path_list(self):
        import ci_impact

        self.put("README.md", b"docs\n")
        refs = self.merge(self.snapshot())
        with chdir(self.repo):
            self.assertEqual(ci_impact.classify(*refs), ("docs", False))
            with patch.object(ci_impact, "MAX_DIFF", 16):
                self.assertEqual(ci_impact.classify(*refs), ("full", True))

    def test_no_path_limit(self):
        for n in range(320):
            self.put(f"docs/research/page-{n}.md")
        self.put("zzz-code.go")
        self.assertEqual(self.lane()["lane"], "full")


class WorkflowContract(unittest.TestCase):
    def test_all_required_names_and_unfiltered_triggers(self):
        triggers = FLOW.get("on", FLOW.get(True))
        self.assertEqual(triggers, {"push": {"branches": ["master"]}, "pull_request": {
            "types": ["opened", "synchronize", "reopened", "labeled", "unlabeled"]}})
        publisher = yaml.safe_load((ROOT / ".github/workflows/publish-images.yml").read_text())
        env = next(s["env"] for s in publisher["jobs"]["preflight"]["steps"]
                   if "REQUIRED_CHECKS" in s.get("env", {}))
        self.assertEqual((env["CI_EVENT"], env["CI_BRANCH"], env["CI_WORKFLOW_PATH"]),
                         ("push", "master", ".github/workflows/ci.yml"))
        self.assertCountEqual([j["name"] for j in JOBS.values()], env["REQUIRED_CHECKS"].splitlines())

    def test_guards_propagate_errors_and_never_skip_master(self):
        guard = ("github.event_name != 'pull_request' || (steps.impact.outputs.lane != 'docs'"
                 " && steps.impact.outputs.lane != 'browser')")
        for name in ("go", "docker"):
            job = JOBS[name]
            self.assertNotIn("if", job)
            self.assertNotIn("needs", job)
            self.assertNotIn("continue-on-error", job)
            checkout, classify, *steps = job["steps"]
            self.assertTrue(checkout["uses"].startswith("actions/checkout@"))
            self.assertNotIn("if", checkout)
            self.assertNotIn("continue-on-error", checkout)
            self.assertEqual(classify, STEP)
            self.assertNotIn("continue-on-error", classify)
            self.assertEqual(classify["if"], "github.event_name == 'pull_request'")
            for step in steps:
                title = step.get("name", step.get("uses"))
                if name == "go" and title.startswith(("Acknowledgment gate", "Toolchain is", "actions/setup-go@")):
                    self.assertNotIn("if", step)
                elif name == "go" and title.startswith("Known-defect and lint summary"):
                    self.assertEqual(step["if"], "always()")
                else:
                    self.assertEqual(step["if"], guard, title)
        for job in ("kind-e2e", "image-sbom", "image-scan"):
            self.assertEqual(JOBS[job]["needs"], "docker")
            self.assertEqual(JOBS[job]["if"], guard.replace("steps.impact", "needs.docker"))
        for job in ("workflow-policy", "manifests"):
            self.assertNotIn("if", JOBS[job])
            self.assertNotIn("needs", JOBS[job])

    def test_browser_job_exercises_checked_in_suite(self):
        steps = JOBS["manifests"]["steps"]
        self.assertEqual(steps[1], STEP)
        build, verify, chromium, _summary = steps[-4:]
        pr_browser = "github.event_name == 'pull_request' && steps.impact.outputs.browser != 'false'"
        self.assertEqual(build["if"], pr_browser)
        self.assertEqual(build["run"].splitlines(), ["npm ci", "npm run build", "git diff --exit-code -- shared"])
        self.assertEqual(verify["if"], "github.event_name == 'pull_request' && steps.impact.outputs.lane == 'browser'")
        self.assertEqual(verify["run"].splitlines(), [
            'python3 scripts/package-browser.py "$RUNNER_TEMP/browser.zip"',
            f'git cat-file blob "$GITHUB_SHA:{ZIP}" > "$RUNNER_TEMP/committed-browser.zip"',
            'cmp "$RUNNER_TEMP/browser.zip" "$RUNNER_TEMP/committed-browser.zip"',
        ])
        self.assertEqual(chromium["if"], pr_browser)
        self.assertEqual(chromium["run"], "node --test tests/browser.test.mjs")
        for step in (build, verify, chromium):
            self.assertEqual(step["working-directory"], "typescript")
            self.assertNotIn("continue-on-error", step)

    def test_selective_success_is_not_release_evidence(self):
        import ci_provenance
        from test_release_safety import SHA, job_obj, jobs_doc, run_obj, runs_doc

        names = [job["name"] for job in JOBS.values()]
        run, _ = ci_provenance.select_run(runs_doc(run_obj(event="pull_request")),
            repository="phreddrick/GB", workflow_path=".github/workflows/ci.yml",
            branch="master", event="push", sha=SHA)
        self.assertIsNone(run)
        jobs = [job_obj(job["name"], conclusion="skipped" if "needs" in job else "success")
                for job in JOBS.values()]
        for response, expected in ((jobs_doc(*jobs), False),
                                   (jobs_doc(*(job_obj(n) for n in names)), True)):
            passed, _ = ci_provenance.verify_jobs(response, run_id=100, run_attempt=1,
                                                  sha=SHA, required=names)
            self.assertEqual(passed, expected)
