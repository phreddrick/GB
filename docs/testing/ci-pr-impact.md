# Pull request CI scopes

The seven master status-check names are shared by PR and push CI. Ordinary PRs
still run on open, synchronize, reopen, label and unlabel. There are no trigger
path filters. The independent Go, Docker and manifest jobs each check out the event merge and
run the version of the classifier stored in the **base commit**. This keeps
master jobs parallel, and a PR editing the classifier cannot select its own
scope. The introducing PR runs full checks when its verified base lacks the
helper. Missing browser-selection output also runs the browser suite.

| Change in the exact PR | Checks |
| --- | --- |
| Only added/modified regular prose files: root README, direct Markdown files in docs/research, docs/architecture or docs/architecture/adr | Integrated Git whitespace/conflict-marker check, nonempty UTF-8 text with final newline; pinned Go setup and acknowledgment gate; full manifests and workflow-policy jobs. No GB runtime build/test or image jobs. |
| Only edits to existing normal UI files directly in typescript/game, game/home or racegen (ts, tsx, css, html), or directly in typescript/tests (mjs) | Same acknowledgment, manifests and workflow policy; locked npm install, contract generation, typecheck/build, real serial Chromium suite using Go fixtures and private HTTPS, and byte comparison with the tracked release ZIP. The ZIP must reproduce the exact merge-commit blob before Chromium starts. |
| The same UI edits **including at least one existing UI source**, plus exactly the tracked browser ZIP and its generated checksum | Browser lane if each complete Git comparison independently proves this shape. Test-only edits cannot authorize a release pair. |
| Mixed scopes, added UI modules, deletions, renames, executable/type changes, empty differences, dependencies, shared code/contracts, Go, C, fixtures, deployment pins, workflow or unknown paths | Full existing Go, image, security, kind, manifest and workflow checks. PRs touching TypeScript, OpenAPI, the browser overlay kustomization or the release ZIP also run the browser build and suite. |
| Every master push, including a README merge | All seven baseline jobs and original artifacts. No PR classifier or Chromium gate. |

Allowlisted filenames use ordinary ASCII letters, digits, underscores and
hyphens (also dots in browser test names). Operational runbooks, testing
inventories, and Markdown elsewhere stay on the full path. The manifest
safety checker consumes README/ADR content. The acknowledgment step retains
the existing maintainer label rules. Changes to this policy require
`gate-change-reviewed`.

Selection checks the exact synthetic merge SHA and both ordered parents.
It examines the union of the PR's changes from its unique merge base and
the changes actually integrated into the tested base. Git reads complete
NUL-delimited tree differences locally; rename sources count as deletions.
A missing checkout, commit, nonunique merge base, classifier error or invalid
eligible document fails a required build job. Only an explicit fast result
permits skipping runtime or image work. The three image consumers skip as
jobs when the build deliberately produced no images. GitHub allows a
conditional job skip to satisfy merge requirements; a workflow path filter
can leave a required check pending. See [GitHub's required-check guidance](https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/troubleshooting-required-status-checks#handling-skipped-but-required-checks).

The public master ruleset listed all seven names during preparation. No rule change is needed.
The release-pair exception requires ordinary modifications (100644 to 100644).
For both the author's diff and the tested integration diff, the classifier
reads the old and new ZIP Git blobs (at most 900 KiB each) and hashes them
independently. The one canonical `GB_DEV_BROWSER_SHA256` literal under the
browser policy generator must match on each side. Removing only its 64 hex
digits must leave identical overlay bytes. A missing member, stale old pin,
wrong new pin, additional text change, image guard, or one range qualifying
without the other selects full CI. Overlay reads are limited to 64 KiB; tree
diffs above 1 MiB select full CI plus browser without using a partial path list.
The manifest safety checks and workflow policy still run.

The publisher independently requires one successful **push on master** from
the approved workflow, repository and exact SHA, then seven successful jobs
from that run and attempt. A passing PR or a skipped image job cannot qualify.
There is no manifest-only shortcut: the paired CLI/server pins, browser guard
and kind runtime exercise cross those boundaries. Any future shortening of
master CI must preserve complete build/scan/SBOM/kind evidence or separately
review a new publication contract.

## Hosted baseline before selection

First job start to last job completion, excluding queue time. The Go job
contains the serial race and golden-mutation steps. The measurements below
are historical full runs; the selective lanes have no hosted timing yet.

| Run | Overall | Go race | Golden mutations |
| --- | ---: | ---: | ---: |
| [README PR](https://github.com/phreddrick/GB/actions/runs/50903605898) | 30m58s | 13m49s | 14m44s |
| [Account PR](https://github.com/phreddrick/GB/actions/runs/50949188312) | 46m52s | 20m35s | 23m06s |
| [Pin PR](https://github.com/phreddrick/GB/actions/runs/50963114690) | 41m18s | 18m36s | 19m48s |
| [Master](https://github.com/phreddrick/GB/actions/runs/50947784145) | 47m16s | 20m30s | 23m32s |
| [Master](https://github.com/phreddrick/GB/actions/runs/50956668392) | 32m54s | 15m50s | 14m41s |
| [Master](https://github.com/phreddrick/GB/actions/runs/50969479184) | 42m30s | 17m15s | 22m16s |

Rollout acceptance: inspect the seven existing check contexts on a docs PR,
a browser-test PR and a full PR; ensure a master push produces all seven
successes and its usual artifacts. Chromium runs for browser-impacting PRs and the introducing PR.
The suite's private HTTPS command-completion test has intermittently timed
out after receiving a completion response. Keep it off the master release
path until the timing cause and a reliable correction are established.
There is no automatic retry. Verify runner Chrome/npm availability and
measure hosted lane durations after integration.
