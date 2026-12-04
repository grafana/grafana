# Dashboards feature backlog review reminder

The read-only job in `feature-backlog-review-ci.yml` tests the PR's detector code and
previews matches. The separate `feature-backlog-review.yml` workflow runs trusted
code from `main` and posts one reminder comment on the PR. It tags the author and
asks them to run `/find-resolved-issues` for related GitHub issues and community
conversations. It does not run the skill or close issues.

## Scope

Only internal PRs whose head branch is in `grafana/grafana` are supported. Fork
PRs are excluded from both preview and delivery. The source job skips them before
allocating a runner, and the helper independently skips them before any registry
or comment reads. Both registry snapshots are read from the base repository at
their verified commit SHAs. Cross-repository token access is not part of this PR.

## Detection

- Compare the generated feature registry at the PR branch point with the PR head.
- Match recorded owners `@grafana/dashboards-squad` (existing registry owner),
  `@grafana/grafana-dashboards-core` (Core), and
  `@grafana/grafana-dashboards-edit` (Edit).
- Include new flags introduced at public preview (`preview`) or GA, and existing
  flags moving forward into those stages.
- Ignore unchanged stages, owner-only changes, descriptions, timestamps, defaults,
  removals, and stage rollbacks. Private preview and experimental introductions
  are outside this pilot. Deprecated or unknown prior stages are not promotions.
- Only inspect PRs targeting `main`; backports are excluded.

The PR author is the intended recipient. This is not a verified project-lead
assignment. The summary explicitly asks the reviewer to confirm the lead.
Detection uses the generated registry; the existing feature-toggle tests remain
responsible for checking that it matches the Go source.

## Delivery

After a successful `Dashboards feature backlog review checks` run, the delivery workflow validates the
source run via the GitHub API: workflow path, event, result, repository and PR
association must match. It then verifies the PR's current head and eligibility.
Drafts, closed PRs, forks, bot-authored PRs and backports receive no message.
If the PR changes while delivery waits, that run is skipped.

Both jobs in the delivery workflow explicitly check out `main`. PR contents are
read only as registry JSON through the API. No PR scripts, tests, dependencies or
workflow artifacts are executed or consumed by the privileged workflow. Its first
job resolves the target with read-only permissions. Only the delivery job has
`contents: read` and `pull-requests: write` permissions.

Automatic and manual deliveries share a job-level concurrency group keyed by the
validated PR number. `cancel-in-progress: false` lets an active delivery finish
before the next one lists or writes comments. There is no workflow-level
cancellation in the delivery workflow.

The job updates its existing `github-actions[bot]` comment when the flags change.
Unchanged reruns leave it alone. Reverting the qualifying changes withdraws the
reminder in that same comment. A matching marker in a human comment is ignored.
Delivery also waits until the skill file exists on `main`.

## Runner and API overhead

The existing feature-toggle CI workflow is unchanged. The new read-only workflow
has path filters for the registry source, generated registry, and reminder helper
and workflow files. Unrelated PRs do not schedule this job or its downstream
resolver. Failed, cancelled, unexpected-event and fork source runs are skipped by
the resolver's job condition before runner allocation. The API validation remains
in place as a second check.

A registry revert can disappear from the overall PR diff, preventing a PR path
filter from firing. A matching branch-push trigger catches the commit diff so an
existing reminder can still be withdrawn. Each event has a branch concurrency
group, so newer source runs can cancel older ones without a push check cancelling
the required PR check. A relevant PR update can schedule both checks; this cost is
limited to the matched paths. Delivery from both events keeps the same
non-cancelling PR-number lock. Successful source runs still need a
resolver to inspect PR eligibility and ownership; an unassociated branch push
finds no target and sends nothing.

## Run

Local tests (no credentials or network needed):

```sh
node --test .github/workflows/scripts/feature-backlog-review.test.cjs
```

Once the delivery workflow is merged, open **Actions → Dashboards feature backlog
review reminder → Run workflow**, select `main`, and enter an eligible PR number.
Message delivery defaults to off; enable `send_message` to post or update the
reminder. Manual runs from other branches are rejected. Manual replay does not run
the Go documentation-sync check.

The initial replay target is PR #139532. Snapshots at branch point
`c7ac34f1aeaba62759aafa63d1da34a92a5efa54` and head
`ae7787675a8d116725a47e1d8f8983f18c43adc9` produce exactly one match:
`grafana.dashboardGlobalVariables`, `preview` → `GA`, owned by
`@grafana/dashboards-squad`. The intended recipient is `@harisrozajac`.
This local replay verifies detection, not a notification delivery.

## Validation

The 25 Node 24 tests cover detection, comment creation/update/withdrawal, unchanged
reruns, source-run validation, manual/automatic target resolution, fork/draft/bot
rejection, stale-head checks and API errors. Workflow configuration checks verify
read-only PR jobs, main-only checkout in the delivery workflow, and the shared
non-cancelling PR-number lock.

The earlier [runner probe](https://github.com/grafana/grafana/actions/runs/47140158197)
passed on Grafana's `ubuntu-arm64-small` runner with delivery disabled. It verified
the runtime and detection against #139532, not the new trusted delivery workflow
or a live comment write. Those remain end-to-end checks after this workflow is
merged.

## Controlled post-merge delivery check

Status: pending. Keep this record open until the trusted workflow is on `main`
and the following checks have evidence.

- Test owner/date: pending.
- Eligible test PR URL (same repository, non-draft, human author, target `main`): pending.
- Automatic/manual run URLs and bot comment URL/ID: pending.
- [ ] Create a clearly marked, never-to-merge test PR with a test-only Dashboards
      flag promotion and consistent generated registry. Verify automatic delivery
      creates one correctly addressed comment with the expected command and links.
- [ ] Start manual delivery for that PR while automatic delivery is active; verify
      the shared lock and exactly one bot comment after both runs finish.
- [ ] Rerun unchanged; verify the comment ID and contents are unchanged.
- [ ] Change the qualifying promotion; verify the same comment is updated.
- [ ] Fully revert the qualifying registry changes; verify the push-triggered
      path withdraws the same comment even if the registry is absent from the PR diff.
- [ ] Record any delivery/API error and its job-log evidence; a skipped or failed
      delivery must not be recorded as sent. Mocked permission failures are already
      tested; a live failure should be recorded if encountered.
- [ ] Close the test PR without merging and add the run/comment evidence here or
      to the workflow PR's acceptance record.

This is rollout validation, not an additional token or concurrency defect.
