---
name: find-resolved-issues
description: Review GitHub issues and community forum conversations around a shipping Grafana feature, starting from a PR, toggle, epic, or announcement. Return evidence-backed resolutions, related maybes and follow-ups for the feature lead; do not post or change issues or topics.
---

# Find issues resolved by a shipping feature

Turn a feature shipment into a broad backlog review for the project lead. Favor recall: show plausible candidates even when the chance of closure is small, alongside unresolved requests that need a product decision. Distinguish discovery confidence from confidence that an issue is fixed. A GA toggle or completed epic starts the investigation; neither proves that every related request is fixed or that an OSS release contains it.

## Input and scope

Accept a PR, epic, toggle name, or announcement URL, plus an optional target release/build. If the release is missing, establish it from primary evidence before classifying candidates. Default to public `grafana/grafana` issues owned by Dashboards Core/Edit for the initial pilot; honor an explicit different scope.

Use the caller's available GitHub tools or authenticated CLI. Do not require a particular assistant, private repository, internal dashboard, or spreadsheet. Keep private-source findings in the caller's private output; do not draft public comments containing private material.

## Establish what shipped

- For a What's New page, source document or CMS PR, read the announcement and follow links to feature documentation, implementation PRs and epics before searching for missed resolutions. If implementation links are absent, search the repository using the feature names, toggle names and distinctive behavior described; verify the match instead of assuming it. Record any missing or inaccessible implementation evidence. An announcement's publication or CMS merge is not proof of implementation delivery.
- Split announcements covering multiple features into separate feature investigations within the caller's scope. Establish each feature's implementation, availability and candidates independently; deduplicate issues that appear under several features while retaining the relevant connections. Search using both the announcement's current wording and older names or UI terminology found in docs and implementation history. Keep announcement claims distinct from verified behavior.
- Read the source and its substantive discussion. For a PR, inspect the diff and merge state. For an epic, read the closure reason, discussion, all paginated sub-issues, and linked implementation PRs. Open children and stretch goals remain independent requests. Closing an epic as completed is not proof that its children were delivered.
- Identify the actual feature boundary: supported operations, datasource types, UI contexts, configuration, and known exceptions. A toggle-only promotion changes availability, not implementation coverage.
- In `pkg/services/featuremgmt/registry.go`, check the toggle's stage, owner, default expression, and relevant conditions. Follow renamed or removed toggles through history when necessary. Generated feature lists and announcement dates are discovery aids.
- Separate Cloud availability, merged main-branch code, release branches, published OSS releases, and a tested running build. Read the relevant release tag/source and versioned docs; do not treat a live What's New page or the latest docs as proof that an OSS version has shipped.
- Record contradictions explicitly (for example, an announcement is live but its self-managed release is still future). If release availability is unproven, use **waiting for release**, even if the implementation is merged.

## Find and qualify candidates

1. Enumerate all open issues in the selected epic/project when accessible, following pagination. Follow implementation references, linked PRs and their closing references, then expand searches across user-facing names, older terminology, component names, requested operations, bugs, docs and maintenance tasks. Include current and legacy labels. Deduplicate issue IDs and account for each in-scope result. Do not stop at a top three or after finding easy closures. Record queries, counts, pagination, inaccessible sources and unexplored leads; distinguish a fully enumerated cohort from keyword discovery, which cannot prove global exhaustiveness.
2. Read each plausible candidate's full request and relevant timeline, including later scope clarifications and reactions. Inspect Markdown task lists and native sub-issues individually: completed checklists or all completed children can make an open tracking issue a strong completion candidate. Preserve unchecked items, caveats, later regressions and contradictory evidence; checked boxes establish recorded completion, not browser verification. Check current state immediately before reporting. Distinguish an unanswered request from one addressed by a reaction or another artifact.
   Before dismissing an issue, inspect existing documentation and linked implementations, not only the triggering GA diff. A documentation task may already be satisfied by an existing guide; compare its actual acceptance criteria with the text and separately track any outstanding GA wording or screenshots. An internal tracking/docs task can be recommended as recorded complete with artifact evidence without inventing a browser test or requiring a later OSS release unnecessarily. For user-facing behavior, retain the shipped-build verification gate below. A linked closing PR that remains open means pending PR, not done; a PR closed unmerged is not delivery evidence.
3. Verify current ownership through the selected projects, team labels, and human routing context. Respect a later human handoff over a bot-restored label. Project-v2 REST timeline events can omit project identity: resolve the actual project before using them as ownership evidence.
4. For issues assigned to someone on the selected team with human activity in the last 30 days inclusive, withhold a direct closure recommendation but keep the issue visible under an active-owner hold. Check discussion and linked work rather than treating a bot update as human activity. If membership/activity cannot be established, show an ownership-review hold. Holds affect disposition, not discovery coverage.
5. Match every material part of the original request to the implementation. A similar name, shared UI, old age, silence, closed parent, merged PR, partial fix, or generic GA announcement is insufficient. Preserve unsupported datasource, operator, accessibility, and persistence cases as open questions.

## Verify the exact request

To call user-facing behavior verified fixed, reproduce the exact request on an identified shipped OSS build using the required flags/configuration. Lack of a reproduction does not exclude it from the review list: show the hypothesis and smallest check. Prefer an existing minimal reproduction or shareable dashboard; otherwise give precise setup and steps. Record actual behavior and tested version/build. Do not modify a shared dashboard or external issue without separate authorization.

Use these dispositions:

- **Verified fixed — ready for human closure review:** the exact request passed on a shipped OSS build, with evidence and supported scope. Clearly disclose preview/opt-in requirements; a preview feature is not automatically equivalent to a request for default availability.
- **Recorded complete — review for closure:** a tracking or documentation task's acceptance criteria are satisfied by checked items, completed children or an existing artifact. Link that evidence, identify any caveats, and do not imply a browser test was run.
- **Pending closing PR:** a linked, still-open PR will satisfy the request; name the PR and remaining merge/release conditions. Do not count as a closure or delivered fix.
- **Needs retest:** implementation looks relevant and is available, but the exact behavior has not been verified. Include the smallest concrete check and expected result. If no suitable instance is available, say so; code inspection is not a browser reproduction.
- **Waiting for release:** the relevant implementation/default/stage is not established in a published OSS build. Name the release or missing release evidence and the future test.
- **Not covered / hold:** a material request remains unsupported, the reporter still reproduces it, ownership/activity conflicts exist, or evidence contradicts closure. Explain the specific gap.
- **Product decision — consider not planned, duplicate or superseded:** explain the unresolved request and why the lead might retire or redirect it. Preserve contrary use cases and distinguish an alternative workflow from the exact requested UI. This is a decision for the lead, not evidence that the feature fixed the issue.

Return every related open issue found within the caller's repository/team scope individually, including low-confidence possibilities, partially covered requests, broader requests and not covered / hold entries. A request exceeding the shipped feature's scope is still related backlog for the lead to review: explain the missing behavior rather than omitting it. Never replace individual entries with a sentence such as "broader requests exceed this feature's scope." Briefly explain relevance and what would change the disposition. Only discard search hits with no meaningful feature, workflow or component connection; do not treat low closure confidence as irrelevance. Already closed issues are outcomes/history, not new closure candidates.

If the main review list contains two or fewer unique open issues, including its related / hold entries, make an additional discovery pass and propose one additional **Next best fit — reviewer calibration** issue. Choose the closest unlisted open request by shared user goal, workflow or component, within the caller's repository/team scope. Read its request and relevant timeline before proposing it; explain the connection, why it is weaker than the main candidates, what the feature does not cover, and the next check or product decision. This is a boundary example for the reviewer, not a claim that the issue is fixed. Count before adding this example, exclude already closed historical matches, and do not duplicate an issue already listed. If no defensible additional open match is found or accessible, state that explicitly with the search limit instead of fabricating a fit or closure. Never reinterpret a request to obtain a closure.

## Output for the feature lead

Make the human-readable list the primary deliverable; an evidence file is supplementary. Group by feature, then show promising closure reviews, pending PRs, **Related issues / maybes — including not covered and holds**, and the separate community section described below. List every related issue individually in these groups even when there are zero confident closure candidates. Include product-decision cases and any next-best-fit calibration entry. Do not silently truncate: use a linked continuation containing individual entries with an explicit count when necessary. Use one compact entry per issue: link/title, suggested disposition, why it is on the list, and the lead's next check or decision. Keep lower-confidence entries visible with their uncertainty. For each candidate include:

- Issue URL and exact request; current state and ownership/activity check.
- Implementation/epic and evidence URLs; what is covered and what is missing.
- Disposition; OSS release/build, flags, and actual reproduction evidence (or **not run**).
- A ready-to-use repro link or precise retest steps and expected outcome.
- A draft closing message only for **verified fixed** candidates, pointing to the release/implementation and tested scope.

## Community conversations worth following up

Include a read-only search of public `community.grafana.com` conversations about the same feature and user goals, unless the caller limits the run to GitHub. Use current and older feature names, common how-to wording and linked forum discussions; forum categories/tags are discovery aids, not proof of team ownership. Keep this search bounded to the selected feature and disclose queries and coverage limits. Do not let forum work replace the GitHub review or fill its next-best-fit quota.

Read the complete topic before recommending a reply: opening question, all pages/posts, accepted solution if exposed, reactions where relevant, and later corrections or contradictory reports. Check topic open/closed/solved status and latest activity when available. Search snippets, missing solution badges, old age and silence do not prove a question is unanswered. If topic reads are cached, incomplete, inaccessible or disagree with search results, identify the specific limit and use a hold pending a current full-topic read. A closed topic can still be worth a documentation update, but do not suggest reopening it or posting elsewhere as an automatic workaround.

Return each meaningfully related topic individually under **Community conversations worth following up**, using these dispositions:

- **Answer now available:** the exact question can be answered from verified shipped behavior and official documentation. State the minimum supported version, flags, edition/datasource conditions and any retest still needed. An answer valid for an older version may need an update for newer versions rather than a correction.
- **Partial answer / needs clarification:** explain the part answered and the precise missing use case, affected version or verification. Include low-confidence possibilities rather than silently dropping them.
- **Already addressed:** link the relevant reply or accepted solution and explain what it resolves. Later contradictory reports override this disposition. Do not propose a redundant reply just because there is no solved badge.
- **Not covered / hold:** identify unsupported scope, missing access, incomplete/stale topic history or uncertain ownership. Leave the topic visible for the lead's decision.

For each topic give its URL/title, the user's actual question, relevant reply/solution permalink, disposition and a concrete next step. For answer/update candidates, offer a short draft reply only when the answer's scope is supported, linking official docs or release/implementation evidence. Label code-based or preview-only evidence and remaining retests explicitly; do not present them as verified user reproduction. Keep drafts respectful of earlier answers and avoid promising a response time or roadmap. Link related GitHub issues/PRs without treating separate authors or use cases as duplicates automatically.

The feature lead decides whether to reply. Do not post, mark a solution, close/reopen a topic, create a GitHub issue, or contact participants. Count forum suggestions, human-posted replies, contributor acknowledgments/reactions, and confirmed resolutions separately from GitHub closures and unique fixes; multiple conversations about one fix are not multiple delivered fixes.

## Run record and boundaries

Record the run date, source announcement/doc/PR/epic and SHA where available, skill version (`0.5`), actual model ID if exposed (otherwise **unknown**), search coverage, and access/verification limits. Keep recommendations separate from the human verdict and later actual outcome. Count suggestions, actual closures, routed-away issues and unique delivered fixes separately. A human not-planned closure is not a delivered fix.

If the caller provides previous run state, reuse announcement identity/path (following renames), feature milestone and issue IDs to avoid repeated suggestions. Date/slug-only edits update timing rather than create a new shipment. A materially different scope or new release can justify reassessment. Store state only in a location the caller authorizes.

Before returning the complete review list, check that every discovered related open issue has its own entry, that none was suppressed because it was not confidently closeable, that the next-best-fit rule was applied when the main list contained two or fewer open issues, and that relevant forum topics are individually accounted for in their separate section. Do not post comments or forum replies, close issues/topics, mark solutions, change labels/projects, update shared logs, create reminders, or enable automation as part of running this skill.
