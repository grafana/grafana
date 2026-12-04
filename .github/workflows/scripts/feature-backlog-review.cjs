const registryPath = 'pkg/services/featuremgmt/toggles_gen.json';
const dashboardOwners = new Set([
  '@grafana/dashboards-squad',
  '@grafana/grafana-dashboards-core',
  '@grafana/grafana-dashboards-edit',
]);
const stageRank = { experimental: 0, privatePreview: 1, preview: 2, GA: 3 };
const commentMarker = '<!-- dashboards-feature-backlog-review:v1 -->';
const skillPath = '.claude/skills/find-resolved-issues/SKILL.md';

function indexFeatures(list) {
  if (list?.kind !== 'FeatureList' || !Array.isArray(list.items)) {
    throw new Error('Expected a FeatureList with an items array');
  }
  const features = new Map();
  for (const item of list.items) {
    const name = item?.metadata?.name;
    const spec = item?.spec;
    if (
      typeof name !== 'string' ||
      !/^[a-zA-Z0-9._-]+$/.test(name) ||
      typeof spec?.stage !== 'string' ||
      typeof spec?.codeowner !== 'string'
    ) {
      throw new Error('Feature entry is missing a valid name, stage or codeowner');
    }
    if (features.has(name)) {
      throw new Error(`Duplicate feature: ${name}`);
    }
    features.set(name, spec);
  }
  return features;
}

function detectPromotions(baseList, headList) {
  const base = indexFeatures(baseList);
  const head = indexFeatures(headList);
  const matches = [];
  for (const [name, spec] of head) {
    if (!dashboardOwners.has(spec.codeowner) || !['preview', 'GA'].includes(spec.stage)) {
      continue;
    }
    const previous = base.get(name);
    if (previous && !(stageRank[previous.stage] < stageRank[spec.stage])) {
      continue;
    }
    matches.push({ name, from: previous?.stage ?? 'new', to: spec.stage, owner: spec.codeowner });
  }
  return matches.sort((a, b) => a.name.localeCompare(b.name));
}

async function readRegistry(github, owner, repo, ref) {
  const { data } = await github.rest.repos.getContent({ owner, repo, path: registryPath, ref });
  if (data.type !== 'file' || data.encoding !== 'base64' || typeof data.content !== 'string') {
    throw new Error(`Could not read the complete feature registry at ${ref}`);
  }
  return JSON.parse(Buffer.from(data.content, 'base64').toString('utf8'));
}

function reminderBody(pr, matches, url) {
  if (!matches.length) {
    return `${commentMarker}\nThis PR no longer contains a Dashboards toggle newly entering public preview or GA. The backlog review reminder is withdrawn.`;
  }
  const flags = matches.map((match) => `- \`${match.name}\`: ${match.from} → ${match.to}`).join('\n');
  return `${commentMarker}
@${pr.user.login} this PR introduces or promotes a Dashboards feature to public preview or GA:

${flags}

Please run the [feature backlog review skill](https://github.com/grafana/grafana/blob/main/${skillPath}) while the feature context is fresh:

\`\`\`text
/find-resolved-issues ${url}
\`\`\`

Review the related GitHub issues and community conversations for follow-up, including partial matches and requests that need a product decision. The skill prepares recommendations; you decide what to close or reply to. Confirm the shipped version and feature availability before closing user-facing issues as fixed.

If someone else leads this feature, please pass the review to them.`;
}

async function deliverReminder({ github, context, pr, matches, summary }) {
  const { owner, repo } = context.repo;
  if (pr.state !== 'open' || pr.draft || pr.user.type === 'Bot') {
    summary.addRaw('\nDelivery skipped: only open, ready-for-review PRs with a human author receive reminders.\n');
    return;
  }
  try {
    const { data } = await github.rest.repos.getContent({ owner, repo, path: skillPath, ref: 'main' });
    if (data.type !== 'file') {
      throw new Error('The backlog review skill is not a file on main');
    }
  } catch (error) {
    if (error.status !== 404) {
      throw error;
    }
    summary.addRaw('\nDelivery skipped: the backlog review skill has not been merged into main yet.\n');
    return;
  }
  const number = pr.number;
  const comments = await github.paginate(github.rest.issues.listComments, {
    owner,
    repo,
    issue_number: number,
    per_page: 100,
  });
  const existing = comments.find(
    (comment) =>
      comment.user?.login === 'github-actions[bot]' &&
      comment.user?.type === 'Bot' &&
      comment.body?.startsWith(commentMarker)
  );
  if (!matches.length && !existing) {
    return;
  }
  const body = reminderBody(pr, matches, `https://github.com/${owner}/${repo}/pull/${number}`);
  if (existing) {
    if (existing.body !== body) {
      await github.rest.issues.updateComment({ owner, repo, comment_id: existing.id, body });
    }
    summary.addRaw('\nReminder comment already exists; updated if its contents changed.\n');
  } else {
    await github.rest.issues.createComment({ owner, repo, issue_number: number, body });
    summary.addRaw('\nPosted the reminder comment to the PR.\n');
  }
}

async function resolvePullRequest({ github, context, prNumber = process.env.REVIEW_PR_NUMBER }) {
  const { owner, repo } = context.repo;
  const fullName = `${owner}/${repo}`;
  if (context.ref !== 'refs/heads/main') {
    return;
  }
  let number;
  let expectedHead;
  if (context.eventName === 'workflow_dispatch') {
    number = Number(prNumber);
    if (!Number.isSafeInteger(number) || number <= 0) {
      throw new Error('A positive PR number is required');
    }
  } else if (context.eventName === 'workflow_run') {
    const runId = context.payload.workflow_run?.id;
    if (!Number.isSafeInteger(runId) || runId <= 0) {
      throw new Error('A valid source workflow run is required');
    }
    const { data: source } = await github.rest.actions.getWorkflowRun({ owner, repo, run_id: runId });
    if (
      !['pull_request', 'push'].includes(source.event) ||
      source.status !== 'completed' ||
      source.conclusion !== 'success' ||
      source.path !== '.github/workflows/feature-backlog-review-ci.yml' ||
      source.repository?.full_name !== fullName ||
      source.head_repository?.full_name !== fullName
    ) {
      return;
    }
    expectedHead = source.head_sha;
    let candidates = source.pull_requests ?? [];
    if (!candidates.length) {
      candidates = await github.paginate(github.rest.repos.listPullRequestsAssociatedWithCommit, {
        owner,
        repo,
        commit_sha: expectedHead,
        per_page: 100,
      });
    }
    const matching = candidates.filter((pr) => pr.head?.sha === expectedHead && pr.base?.ref === 'main');
    if (matching.length !== 1) {
      return;
    }
    number = matching[0].number;
  } else {
    return;
  }
  if (!Number.isSafeInteger(number) || number <= 0) {
    throw new Error('A valid source PR number is required');
  }
  const { data: pr } = await github.rest.pulls.get({ owner, repo, pull_number: number });
  if (
    pr.state !== 'open' ||
    pr.draft ||
    pr.user.type === 'Bot' ||
    pr.base.ref !== 'main' ||
    pr.head.repo?.full_name !== fullName ||
    (expectedHead && pr.head.sha !== expectedHead)
  ) {
    return;
  }
  return { number, headSha: pr.head.sha };
}

async function run({
  github,
  context,
  core,
  prNumber = process.env.REVIEW_PR_NUMBER,
  sendMessage = process.env.SEND_REVIEW_MESSAGE === 'true',
  expectedHeadSha,
}) {
  const number = context.eventName === 'pull_request' ? context.payload.pull_request?.number : Number(prNumber);
  if (!Number.isSafeInteger(number) || number <= 0) {
    throw new Error('A positive PR number is required');
  }
  const { owner, repo } = context.repo;
  const { data: pr } = await github.rest.pulls.get({ owner, repo, pull_number: number });
  const summary = core.summary.addHeading('Dashboards feature backlog review');
  if (pr.head.repo?.full_name !== `${owner}/${repo}`) {
    await summary.addRaw('Skipped: fork PRs are outside the scope of this workflow.\n').write();
    return [];
  }
  if (expectedHeadSha && pr.head.sha !== expectedHeadSha) {
    await summary.addRaw('Skipped: the PR changed while this delivery was waiting.\n').write();
    return [];
  }
  summary.addRaw(
    `${sendMessage ? 'Reminder delivery requested.' : 'Preview only: no comments or notifications are sent.'} This detects a release-stage change, not proof that related issues are fixed.\n\n`
  );
  if (pr.base.ref !== 'main') {
    await summary.addRaw('Skipped: this pilot only inspects PRs targeting main.\n').write();
    return [];
  }
  const files = await github.paginate(github.rest.pulls.listFiles, { owner, repo, pull_number: number, per_page: 100 });
  if (!files.some((file) => file.filename === registryPath)) {
    summary.addRaw('No generated feature-registry change; no reminder candidate.\n');
    if (sendMessage) {
      await deliverReminder({ github, context, pr, matches: [], summary });
    }
    await summary.write();
    return [];
  }
  // Compare with the branch point so unrelated target-branch changes are not attributed to the PR.
  const { data: comparison } = await github.rest.repos.compareCommitsWithBasehead({
    owner,
    repo,
    basehead: `${pr.base.sha}...${pr.head.sha}`,
    per_page: 1,
  });
  const mergeBase = comparison.merge_base_commit?.sha;
  if (!mergeBase || !pr.head.repo) {
    throw new Error('The PR branch point and head repository must be available');
  }
  const [baseList, headList] = await Promise.all([
    readRegistry(github, owner, repo, mergeBase),
    readRegistry(github, owner, repo, pr.head.sha),
  ]);
  const matches = detectPromotions(baseList, headList);
  if (!matches.length) {
    summary.addRaw('No Dashboards feature newly entering public preview or GA.\n');
  } else {
    summary.addRaw(`PR: https://github.com/${owner}/${repo}/pull/${number}\n\n`);
    summary.addRaw(`Intended recipient: @${pr.user.login} (PR author; confirm the project lead when reviewing).\n\n`);
    for (const match of matches) {
      summary.addRaw(`- \`${match.name}\`: ${match.from} → ${match.to} (${match.owner})\n`);
    }
    summary.addRaw(
      `\nSuggested command for the reviewer:\n\n\`\`\`text\n/find-resolved-issues https://github.com/${owner}/${repo}/pull/${number}\n\`\`\`\n`
    );
  }
  if (sendMessage) {
    await deliverReminder({ github, context, pr, matches, summary });
  }
  await summary.write();
  return matches;
}

module.exports = { detectPromotions, run, reminderBody, deliverReminder, resolvePullRequest };
