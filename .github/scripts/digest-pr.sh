#!/usr/bin/env bash
# Propose one verified gb-dev server digest after verify-published-image.sh.
# The workflow serializes its automatic and manual entry points. CI is started
# through the ordinary GitHub pull_request event. This script never merges.
set -euo pipefail

: "${DIGEST:?}" "${SOURCE_SHA:?}" "${IMAGE:?}" "${ENTRY_POINT:?}" "${GH_TOKEN:?}" "${RUN_URL:?}" "${APPROVED_RUN_SH_SHA256:?}" "${GITHUB_REPOSITORY:?}" "${RUNNER_TEMP:?}"
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
fail() { echo "FAIL $*" >&2; exit 1; }
summary() {
  printf '%s\n' "$@"
  if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then printf '%s\n' "$@" >> "$GITHUB_STEP_SUMMARY"; fi
}

short=${DIGEST#sha256:}; short=${short:0:12}
branch="bot/gb-server-digest-$short"
ref="refs/heads/$branch"
title="deploy(dev): pin gb-server to sha256:$short (built from ${SOURCE_SHA:0:12})"
compare="https://github.com/$GITHUB_REPOSITORY/compare/master...$branch?expand=1"
runbook="https://github.com/$GITHUB_REPOSITORY/blob/master/docs/operations/deploy.md#51-normal-image-update-while-quiesced-the-standard-sequence-cr-43"

open_proposal() {
  gh api --paginate "repos/$GITHUB_REPOSITORY/pulls?state=open&base=master&per_page=100" |
    jq -cs --arg repo "$GITHUB_REPOSITORY" '
      if length == 0 or any(.[]; type != "array") then error("invalid PR list") else add end |
      map(select(.head.repo.full_name == $repo and (.head.ref | startswith("bot/gb-server-digest-")))) |
      if length == 0 then null elif length == 1 then .[0] else error("multiple open gb-dev digest proposals") end'
}

report_pr() {
  local url=$1 head=$2 pr checks ci="Required CI is pending or its status is unavailable." failed=false
  [[ "$url" == "https://github.com/$GITHUB_REPOSITORY/pull/"* && "${url##*/}" =~ ^[0-9]+$ ]] || fail "unexpected pull request URL"
  pr=$(gh api "repos/$GITHUB_REPOSITORY/pulls/${url##*/}") || fail "cannot re-read $url"
  jq -e --arg repo "$GITHUB_REPOSITORY" --arg branch "$branch" --arg head "$head" '
    .state == "open" and .base.ref == "master" and .base.repo.full_name == $repo and
    .head.repo.full_name == $repo and .head.ref == $branch and .head.sha == $head
  ' <<<"$pr" >/dev/null || fail "pull request scope or head drifted at $url"

  # This is a snapshot. GitHub's required checks and merge box remain authoritative.
  checks=$(gh pr checks "$url" --repo "$GITHUB_REPOSITORY" --required --json name,bucket 2>/dev/null) || true
  if jq -e 'type == "array" and any(.[]; .bucket == "fail" or .bucket == "cancel")' <<<"$checks" >/dev/null 2>&1; then
    ci="Required CI failed or was cancelled. Investigate the PR checks before merging."
    failed=true
  elif jq -e 'type == "array" and length == 7 and all(.[]; .bucket == "pass")' <<<"$checks" >/dev/null 2>&1; then
    ci="Seven required checks report passing. Review the current head and merge controls on the PR."
  fi
  summary "## gb-dev digest proposal" "" "[Pull request]($url) · [Required CI]($url/checks)" \
    "Head \`$head\` will pin \`$DIGEST\`." "$ci" \
    "For a token-created PR, select **Approve workflows to run** if prompted. Review and merge after CI." \
    "Rollout still requires a verified recovery point and deliberate [approval to sync]($runbook)." \
    "Publication evidence: ${PUBLICATION_RECORD_URL:-$RUN_URL}"
  if [ -n "${GITHUB_OUTPUT:-}" ]; then printf 'pr_url=%s\n' "$url" >> "$GITHUB_OUTPUT"; fi
  [ "$failed" = false ] || fail "image was published; digest PR CI is blocked"
}

[ "$(git rev-parse --abbrev-ref HEAD)" = "master" ] || fail "not on master"
base=$(git rev-parse HEAD)
git fetch --quiet origin master
[ "$base" = "$(git rev-parse origin/master)" ] || fail "local master is not origin/master"

current=$(python3 "$HERE/set_image_digest.py" --check --file "$ENTRY_POINT" --image "$IMAGE")
if [ "$current" = "$DIGEST" ]; then
  summary "master already pins $DIGEST. No proposal needed." "[Rollout gates]($runbook)"
  exit 0
fi
if [ -n "${PUBLICATION_RECORD_URL:-}" ]; then
  # Automatic release must not supersede a pin selected after the source commit.
  source_pin=$(git show "$SOURCE_SHA:$ENTRY_POINT" |
    python3 "$HERE/set_image_digest.py" --check --file /dev/stdin --image "$IMAGE") \
    || fail "cannot verify the dev pin at the publication source commit"
  [ "$source_pin" = "$current" ] \
    || fail "master's dev pin changed since publication source $SOURCE_SHA; review older-image recovery manually"
fi
pr=$(open_proposal) || fail "cannot establish the set of open gb-dev digest proposals"
if [ "$pr" != null ] && [ "$(jq -r '.head.ref' <<<"$pr")" != "$branch" ]; then
  fail "another gb-dev digest proposal is open: $(jq -r '.html_url' <<<"$pr")"
fi
remote=$(git ls-remote --heads origin "$ref") || fail "cannot read $ref"
remote_head=${remote%%$'\t'*}

python3 "$HERE/set_image_digest.py" --file "$ENTRY_POINT" --image "$IMAGE" --digest "$DIGEST"
one_line=$(printf '1\t1\t%s' "$ENTRY_POINT")
[ "$(git diff --numstat)" = "$one_line" ] || fail "expected exactly one digest line in $ENTRY_POINT"

if [ -n "$remote_head" ]; then
  git fetch --quiet origin "$ref"
  [ "$(git rev-parse FETCH_HEAD)" = "$remote_head" ] || fail "existing digest branch moved"
  parent=$(git show -s --format=%P "$remote_head")
  [[ "$parent" =~ ^[0-9a-f]{40}$ ]] && git merge-base --is-ancestor "$parent" "$base" \
    || fail "existing digest branch was not cut as one commit from master"
  [ "$(git diff --numstat "$parent" "$remote_head")" = "$one_line" ] \
    && [ -z "$(git diff --summary "$parent" "$remote_head")" ] \
    && cmp -s <(git show "$parent:$ENTRY_POINT") <(git show "$base:$ENTRY_POINT") \
    && cmp -s <(git show "$remote_head:$ENTRY_POINT") "$ENTRY_POINT" \
    || fail "existing branch is stale or differs from the exact digest proposal"
  [ "$pr" != null ] || fail "verified branch has no open PR; inspect the existing branch at $compare"
  report_pr "$(jq -r '.html_url' <<<"$pr")" "$remote_head"
  exit
fi
[ "$pr" = null ] || fail "open digest PR is missing its expected branch"

actual=$(sha256sum deploy/kustomize/tests/run.sh | cut -d' ' -f1)
[ "$actual" = "$APPROVED_RUN_SH_SHA256" ] || fail "deploy/kustomize/tests/run.sh is not the reviewed runner ($actual)"
mkdir -p "${KUSTOMIZE_RENDER_DIR:-$RUNNER_TEMP/render}"
deploy/kustomize/tests/run.sh --require-published-image
git fetch --quiet origin master
[ "$base" = "$(git rev-parse origin/master)" ] || fail "master moved during validation; recheck before proposing"
[ "$(open_proposal || echo conflict)" = null ] || fail "a digest proposal appeared during validation or GitHub could not be checked"

git switch -q -c "$branch"
git -c user.name="github-actions[bot]" -c user.email="41898282+github-actions[bot]@users.noreply.github.com" \
  commit -qm "$title" -m "Verified publication for $SOURCE_SHA. $RUN_URL" -- "$ENTRY_POINT"
head=$(git rev-parse HEAD)
# A lease with an empty expected tip checks that the branch is still absent.
git push -q --force-with-lease="$ref:" origin "HEAD:$ref"
git fetch --quiet origin master
if [ "$base" != "$(git rev-parse origin/master)" ] || [ "$(open_proposal || echo conflict)" != null ]; then
  summary "[Inspect the pushed branch]($compare) against the current master and open PRs."
  fail "master or the open proposal set changed before PR creation"
fi

body=$(cat <<EOF
Pin \`$IMAGE@$DIGEST\` from commit \`$SOURCE_SHA\` (previous digest \`$current\`).
The registry identity and strict offline validation passed for this one-line proposal.

[Workflow run]($RUN_URL) · [Publication evidence](${PUBLICATION_RECORD_URL:-$RUN_URL}) · [Rollout gates]($runbook)

Select **Approve workflows to run** on this token-created PR if prompted
([GitHub's GITHUB_TOKEN behavior](https://docs.github.com/en/actions/concepts/security/github_token)).
Review and merge after required CI succeeds. Live sync has its own approval.
EOF
)
if ! pr_url=$(gh pr create --repo "$GITHUB_REPOSITORY" --base master --head "$branch" --title "$title" --body "$body"); then
  summary "## Image published, digest PR needs attention" "" \
    "[Inspect the pushed branch]($compare). Check whether Actions may create pull requests or open the verified proposal by hand."
  fail "GitHub could not open the digest pull request. Check Allow GitHub Actions to create and approve pull requests."
fi
report_pr "$pr_url" "$head"
