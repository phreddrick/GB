"""Classify verified PR commits using Git objects only. Unknown changes run full CI."""
import hashlib
import os
import re
import subprocess
import sys

# Prose only. Deployment/ADR safety assertions still run in the manifests job.
DOC = re.compile(rb"(?:README\.md|docs/(?:research|architecture(?:/adr)?)/[A-Za-z0-9_-]+\.md)")
# Existing browser UI and browser-test modules only. Shared code, fixtures, new
# modules, build inputs and release outputs normally require the full integration suite.
UI = re.compile(rb"typescript/(?:(?:game(?:/home)?|racegen)/[A-Za-z0-9_-]+\.(?:tsx?|css|html)|tests/[A-Za-z0-9_.-]+\.mjs)")
KUSTOMIZATION = b"deploy/kustomize/optional/dev-browser/kustomization.yaml"
# Exact block emitted by this overlay. Compare all surrounding bytes verbatim.
PIN = re.compile(rb"^configMapGenerator:\n(?: [^\n]*\n)*?  - name: gb-browser-policy\n    literals:\n      - GB_DEV_BROWSER_SHA256=([0-9a-f]{64})\n", re.M)
MAX_BUNDLE = 900 * 1024  # typescript/scripts/browser_policy.py
MAX_OVERLAY = 64 * 1024
MAX_DIFF = 1024 * 1024
BUNDLE = b"deploy/kustomize/optional/dev-browser/release/browser.zip"


def git(*args):
    return subprocess.check_output(["git", *args])


def tree_diff(old, new):
    # Never decide from a truncated path list. Large diffs run all checks.
    args = ["git", "diff", "--raw", "-z", "--no-renames", "--no-ext-diff",
            "--ignore-submodules=none", old, new, "--"]
    with subprocess.Popen(args, stdout=subprocess.PIPE) as proc:
        raw = proc.stdout.read(MAX_DIFF + 1)
        if len(raw) > MAX_DIFF:
            proc.kill()
            return None
        if proc.wait():
            raise subprocess.CalledProcessError(proc.returncode, args)
        return raw


def bounded_blob(rev, path, limit):
    spec = rev + ":" + path.decode("ascii")
    size = int(git("cat-file", "-s", spec))
    if not 0 < size <= limit:
        return None
    return git("cat-file", "blob", spec)


def overlay_without_verified_digest(rev):
    overlay = bounded_blob(rev, KUSTOMIZATION, MAX_OVERLAY)
    if overlay is None or overlay.count(b"GB_DEV_BROWSER_SHA256") != 1:
        return None
    match = PIN.search(overlay)
    if not match:
        return None
    bundle = bounded_blob(rev, BUNDLE, MAX_BUNDLE)
    if bundle is None or hashlib.sha256(bundle).hexdigest().encode("ascii") != match[1]:
        return None
    return overlay[:match.start(1)] + overlay[match.end(1):]


def diff_scope(old, new, docs):
    raw = tree_diff(old, new)
    if raw is None:
        return "full", True
    if not raw:
        return "full", False
    fields = raw.split(b"\0")
    if fields.pop() != b"" or len(fields) % 2:
        raise ValueError("malformed git diff")
    scopes = set()
    release_files = set()
    browser = source = False
    for info, path in zip(fields[::2], fields[1::2]):
        before, after, _, _, status = info.split()
        browser |= path.startswith((b"typescript/", b"api/openapi/")) or path in (BUNDLE, KUSTOMIZATION)
        ordinary = (before, after, status)
        modified = ordinary == (b":100644", b"100644", b"M")
        if DOC.fullmatch(path) and (modified or ordinary == (b":000000", b"100644", b"A")):
            scopes.add("docs")
            docs.add(path)
        elif modified and UI.fullmatch(path):
            scopes.add("browser")
            source |= not path.startswith(b"typescript/tests/")
        elif modified and path in (BUNDLE, KUSTOMIZATION):
            release_files.add(path)
        else:
            scopes.add("full")

    if release_files:
        if release_files == {BUNDLE, KUSTOMIZATION} and scopes == {"browser"} and source:
            before = overlay_without_verified_digest(old)
            if before is not None and before == overlay_without_verified_digest(new):
                return "browser-with-bundle", True
        return "full", browser
    if scopes == {"docs"}:
        return "docs", False
    if scopes == {"browser"}:
        return "browser", True
    return "full", browser


def classify(base, head, merge):
    for sha in (base, head, merge):
        if not re.fullmatch("[0-9a-f]{40}", sha):
            raise ValueError("invalid event commit")
    identity = git("rev-list", "--parents", "-1", "HEAD").decode().split()
    if identity != [merge, base, head]:
        raise ValueError("checkout does not match the event merge, base and head")
    ancestors = git("merge-base", "--all", base, head).decode().split()
    if len(ancestors) != 1:
        raise ValueError("no unique merge base")

    scopes = set()
    browser = False
    docs = set()
    # Check both the author's complete change and its actual integration into
    # the current base. Disabling rename detection exposes both sides as D/A.
    for old, new in ((ancestors[0], head), (base, merge)):
        scope, touches_browser = diff_scope(old, new, docs)
        scopes.add(scope)
        browser |= touches_browser

    if scopes == {"docs"}:
        # Check the integrated text without following repository symlinks or
        # treating Markdown as shell input. Limit diff diagnostics to status.
        git("diff", "--check", base, merge, "--")
        for path in docs:
            text = git("show", merge + ":" + path.decode("ascii")).decode("utf-8")
            if not text.strip() or "\0" in text or not text.endswith("\n"):
                raise ValueError("invalid documentation text or missing final newline")
        return "docs", False
    # A paired change must independently qualify in BOTH complete diffs.
    if scopes in ({"browser"}, {"browser-with-bundle"}):
        return "browser", True
    return "full", browser


if __name__ == "__main__":
    lane, browser = classify(*sys.argv[1:])
    print(f"PR check scope = {lane}; browser suite = {browser}")
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="ascii") as out:
        print(f"lane={lane}", f"browser={str(browser).lower()}", sep="\n", file=out)
