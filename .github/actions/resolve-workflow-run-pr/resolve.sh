#!/usr/bin/env bash
# Finds the PR behind a pull_request or pull_request_review workflow_run from what GitHub recorded
# about the run, and writes its details to GITHUB_OUTPUT. Writes nothing unless exactly one PR matches.
set -euo pipefail

skip() {
  echo "::notice::$1, skipping"
  exit 0
}

[[ "$RUN_EVENT" =~ ^(pull_request|pull_request_review)$ ]] || skip "Unsupported event '$RUN_EVENT'"
[[ "$RUN_HEAD_SHA" =~ ^[0-9a-f]{40}$ ]] || skip "The run has no head commit"
[[ -n "$RUN_HEAD_BRANCH" ]] || skip "The run has no head branch"
if [[ "$RUN_EVENT" == "pull_request" ]]; then
  [[ "$RUN_HEAD_REPO" =~ ^[^/]+/[^/]+$ ]] || skip "The run has no head repository"
fi

# Prints the only line of $1, nothing when it is empty, and fails when it has more than one.
only() {
  (($(grep -c . <<<"$1" || true) <= 1)) && printf '%s' "$1"
}

# Prints the status of comparing $1...$2, or "none" when GitHub doesn't know one of the commits.
# Any other error fails the run, so a failed request never counts as a non-match.
compare() {
  local out
  if out=$(gh api "repos/$REPO/compare/$1...$2?per_page=1" --jq .status 2>&1); then
    printf '%s' "$out"
  elif [[ "$out" == *"(HTTP 404)"* ]]; then
    printf 'none'
  else
    echo "::error::Comparing $1...$2 failed: $out" >&2
    return 1
  fi
}

# Whether the run's commit is $1 or one of its ancestors, and not already on branch $2.
contains() {
  local status
  [[ "$1" == "$RUN_HEAD_SHA" ]] && return 0
  status=$(compare "$RUN_HEAD_SHA" "$1") || exit 1
  [[ "$status" == "ahead" || "$status" == "identical" ]] || return 1
  status=$(compare "$2" "$RUN_HEAD_SHA") || exit 1
  [[ "$status" == "ahead" || "$status" == "diverged" ]]
}

FORCE_PUSHES_QUERY=$(
  cat <<'GRAPHQL'
query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      timelineItems(itemTypes: [HEAD_REF_FORCE_PUSHED_EVENT], last: 100) {
        nodes { ... on HeadRefForcePushedEvent { beforeCommit { oid } } }
      }
    }
  }
}
GRAPHQL
)

SEARCH_QUERY=$(
  cat <<'GRAPHQL'
query($q: String!, $endCursor: String) {
  search(query: $q, type: ISSUE, first: 100, after: $endCursor) {
    nodes { ... on PullRequest { number headRefName headRefOid updatedAt baseRefName createdAt } }
    pageInfo { hasNextPage endCursor }
  }
}
GRAPHQL
)

# GitHub lists the PRs it linked to the run, but leaves the list empty for fork PRs.
PR_NUMBER=$(only "$(jq -r --arg url "$GITHUB_API_URL/repos/$REPO" \
  '[.[] | select(.base.repo.url == $url) | .number] | unique | .[]' <<<"${RUN_PULL_REQUESTS:-[]}")") ||
  skip "GitHub linked the run to more than one PR"

if [[ -z "$PR_NUMBER" ]]; then
  # Every event bumps the PR's updated_at, so PRs not updated since before the run can't be the
  # one behind it. The margin covers the time between the event and the run being created.
  [[ "$RUN_CREATED_AT" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:]{8}Z$ ]] || skip "The run has no creation time"
  SINCE=$(jq -rn --arg t "$RUN_CREATED_AT" '$t | fromdateiso8601 - 600 | todateiso8601')

  # Prints "number head-sha base-branch" for each PR on the run's branch that was updated since then
  # and already existed when the run was created.
  list_candidates() {
    if [[ "$RUN_EVENT" == "pull_request" ]]; then
      gh api -X GET "repos/$REPO/pulls" -f head="${RUN_HEAD_REPO%%/*}:$RUN_HEAD_BRANCH" \
        -f state=all -f per_page=100 --paginate \
        --jq '.[] | [.number, .head.sha, .head.repo.full_name // "", .updated_at, .base.ref, .created_at] | @tsv' |
        awk -F'\t' -v repo="$RUN_HEAD_REPO" -v since="$SINCE" -v run="$RUN_CREATED_AT" \
          '$3 == repo && $4 >= since && $6 <= run { print $1, $2, $5 }'
    else
      # pull_request_review runs report the base repo as their head repo, even for fork PRs, so
      # PRs from any repo with this branch name count.
      gh api graphql --paginate -f query="$SEARCH_QUERY" \
        -f q="repo:$REPO is:pr head:$RUN_HEAD_BRANCH updated:>=$SINCE sort:updated-desc" \
        --jq '.data.search.nodes[] | [.number, .headRefName, .headRefOid, .updatedAt, .baseRefName, .createdAt] | @tsv' |
        awk -F'\t' -v branch="$RUN_HEAD_BRANCH" -v since="$SINCE" -v run="$RUN_CREATED_AT" \
          '$2 == branch && $4 >= since && $6 <= run { print $1, $3, $5 }'
    fi
  }

  # Prints each candidate where the run's commit is the head, or is in the head or in a head a
  # force push replaced, and isn't on the base branch.
  match_candidates() {
    local number head_sha base_ref tips tip
    while read -r number head_sha base_ref; do
      [[ -n "$number" ]] || continue
      tips=$(
        printf '%s\n' "$head_sha"
        gh api graphql -F owner="${REPO%/*}" -F name="${REPO#*/}" -F number="$number" -f query="$FORCE_PUSHES_QUERY" \
          --jq '.data.repository.pullRequest.timelineItems.nodes[].beforeCommit.oid // empty'
      ) || exit 1
      while read -r tip; do
        if contains "$tip" "$base_ref"; then
          echo "$number"
          break
        fi
      done <<<"$tips"
    done <<<"$CANDIDATES" | sort -u
  }

  # Search can take a moment to list a new PR, so review runs try again when nothing matches.
  # Every candidate is checked each time, so a second match skips.
  ATTEMPTS=1
  [[ "$RUN_EVENT" == "pull_request_review" ]] && ATTEMPTS=3
  for ((attempt = 1; attempt <= ATTEMPTS; attempt++)); do
    CANDIDATES=$(list_candidates)
    COUNT=$(grep -c . <<<"$CANDIDATES" || true)
    ((COUNT <= 10)) || skip "$COUNT PRs on branch $RUN_HEAD_BRANCH were updated since $SINCE"
    MATCHES=$(match_candidates)
    PR_NUMBER=$(only "$MATCHES") || skip "Commit $RUN_HEAD_SHA matches more than one PR"
    [[ -n "$PR_NUMBER" ]] && break
    if ((attempt < ATTEMPTS)); then
      sleep 20
    fi
  done
  [[ -n "$PR_NUMBER" ]] ||
    skip "Commit $RUN_HEAD_SHA is not part of any PR on branch $RUN_HEAD_BRANCH updated since $SINCE"
fi

PR=$(gh api "repos/$REPO/pulls/$PR_NUMBER")
[[ "$(jq -r .head.ref <<<"$PR")" == "$RUN_HEAD_BRANCH" ]] ||
  skip "PR #$PR_NUMBER is not on branch $RUN_HEAD_BRANCH"

if [[ -n "${PR_NUMBER_FILE:-}" ]]; then
  [[ "$(head -n1 "$PR_NUMBER_FILE" 2>/dev/null || true)" == "$PR_NUMBER" ]] ||
    skip "The trigger's artifact is not for PR #$PR_NUMBER"
fi

{
  printf 'number=%s\n' "$PR_NUMBER"
  printf 'draft=%s\n' "$(jq -r .draft <<<"$PR")"
  printf 'author=%s\n' "$(jq -r .user.login <<<"$PR")"
  printf 'author_association=%s\n' "$(jq -r .author_association <<<"$PR")"
  printf 'labels=%s\n' "$(jq -c '[.labels[].name]' <<<"$PR")"
} >>"$GITHUB_OUTPUT"
