# Dashboards feature backlog review reminder

This non-blocking job in `feature-toggles-ci.yml` detects Dashboards flags entering
public preview or GA and posts one reminder comment on the PR. It tags the author
and asks them to run `/find-resolved-issues` for related GitHub issues and community
conversations. It does not run the skill or close issues.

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

Automatic reminders run for same-repository PRs on open, push, reopen and
ready-for-review events. Drafts, closed PRs and bot-authored PRs receive no message.
Delivery waits until the skill file exists on `main`, so the pending skill PR
cannot produce a broken reminder link.

The job updates its existing `github-actions[bot]` comment when the flags change.
Unchanged reruns leave it alone. Reverting the qualifying changes withdraws the
reminder in that same comment. A matching marker in a human comment is ignored.
The token has only `contents: read` and `pull-requests: write` permissions.
The automatic job skips fork PRs; manual inspection reads their registry as data,
without checking out or executing the inspected fork's code.

## Run

Local rule and API-adapter tests (no credentials or network needed):

```sh
node --test .github/workflows/scripts/feature-backlog-review.test.cjs
```

Once the workflow is merged, PR events automatically produce a summary and reminder.
For an existing PR, open **Actions → Feature toggles CI → Run workflow**, select
the default branch, and enter its PR number. Message delivery defaults to off;
enable `send_message` to post or update the reminder. In manual mode the existing
Go documentation-sync job is skipped.

The initial replay target is PR #139532. Snapshots at branch point
`c7ac34f1aeaba62759aafa63d1da34a92a5efa54` and head
`ae7787675a8d116725a47e1d8f8983f18c43adc9` produce exactly one match:
`grafana.dashboardGlobalVariables`, `preview` → `GA`, owned by
`@grafana/dashboards-squad`. The intended recipient is `@harisrozajac`.
This local replay verifies detection, not a notification delivery.

## Validation

[Runner test 47140158197](https://github.com/grafana/grafana/actions/runs/47140158197)
passed on Grafana's `ubuntu-arm64-small` runner: checkout, all 17 tests under the
bundled Node 24 runtime, and the detector step succeeded. The summary showed
`grafana.dashboardGlobalVariables`, `preview` → `GA`, with intended recipient
`@harisrozajac`. The temporary branch-only probe had read-only permissions and
message delivery disabled. Its push trigger is not part of this workflow.

Comment creation, updates, reruns, withdrawal and delivery gates are covered by
mocked API tests. Posting a real reminder remains an end-to-end check after the
skill is merged.
