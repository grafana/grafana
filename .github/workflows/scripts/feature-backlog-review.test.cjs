const assert = require('node:assert/strict');
const { test } = require('node:test');
const { detectPromotions, run, reminderBody, resolvePullRequest } = require('./feature-backlog-review.cjs');

const legacyOwner = '@grafana/dashboards-squad';
const editOwner = '@grafana/grafana-dashboards-edit';
const coreOwner = '@grafana/grafana-dashboards-core';
const feature = (name, stage, codeowner = legacyOwner, extra = {}) => ({
  metadata: { name },
  spec: { stage, codeowner, ...extra },
});
const list = (...items) => ({ kind: 'FeatureList', items });

test('finds public-preview and GA introductions for legacy Dashboards and Edit owners', () => {
  assert.deepEqual(detectPromotions(list(), list(feature('core', 'preview'), feature('edit', 'GA', editOwner))), [
    { name: 'core', from: 'new', to: 'preview', owner: legacyOwner },
    { name: 'edit', from: 'new', to: 'GA', owner: editOwner },
  ]);
});

test('recognizes the explicit Core owner for introductions and stage promotions', () => {
  for (const [from, to] of [
    [null, 'preview'],
    [null, 'GA'],
    ['experimental', 'preview'],
    ['preview', 'GA'],
  ]) {
    const base = from === null ? list() : list(feature('core', from, coreOwner));
    assert.deepEqual(detectPromotions(base, list(feature('core', to, coreOwner))), [
      { name: 'core', from: from ?? 'new', to, owner: coreOwner },
    ]);
  }
});

test('finds experimental/private-preview promotions and direct-to-GA promotions', () => {
  for (const [from, to] of [
    ['experimental', 'preview'],
    ['privatePreview', 'preview'],
    ['experimental', 'GA'],
    ['preview', 'GA'],
  ]) {
    assert.equal(detectPromotions(list(feature('flag', from)), list(feature('flag', to))).length, 1);
  }
});

test('does not count generated timestamps, descriptions, defaults or owner-only changes', () => {
  const before = feature('flag', 'preview', '@grafana/another-team', { expression: 'false' });
  const after = feature('flag', 'preview', legacyOwner, { expression: 'true', description: 'Updated' });
  after.metadata.resourceVersion = '123';
  assert.deepEqual(detectPromotions(list(before), list(after)), []);
});

test('ignores other owners, removals, experimental and private-preview flags', () => {
  assert.deepEqual(
    detectPromotions(
      list(feature('removed', 'GA')),
      list(
        feature('other', 'GA', '@grafana/grafana-dataviz'),
        feature('experimental', 'experimental'),
        feature('private', 'privatePreview')
      )
    ),
    []
  );
});

test('does not treat rollbacks or deprecated/unknown-stage restorations as promotions', () => {
  for (const from of ['GA', 'deprecated', 'unknown']) {
    assert.deepEqual(detectPromotions(list(feature('flag', from)), list(feature('flag', 'preview'))), []);
  }
});

test('rejects malformed or duplicate registries rather than reporting no candidates', () => {
  for (const invalid of [
    {},
    { kind: 'FeatureList', items: [{}] },
    list(feature('same', 'GA'), feature('same', 'GA')),
  ]) {
    assert.throws(() => detectPromotions(invalid, list()));
    assert.throws(() => detectPromotions(list(), invalid));
  }
});

function harness({ files = [{ filename: 'pkg/services/featuremgmt/toggles_gen.json' }], target = 'main' } = {}) {
  let report = '';
  const reads = [];
  const comments = [];
  const writes = [];
  const pr = {
    number: 42,
    state: 'open',
    draft: false,
    base: { ref: target, sha: 'target-tip' },
    head: { sha: 'head', repo: { full_name: 'grafana/grafana', owner: { login: 'grafana' }, name: 'grafana' } },
    user: { login: 'author', type: 'User' },
  };
  const summary = {
    addHeading: () => summary,
    addRaw: (text) => {
      report += text;
      return summary;
    },
    write: async () => {},
  };
  const context = {
    eventName: 'pull_request',
    repo: { owner: 'grafana', repo: 'grafana' },
    payload: { pull_request: { number: 42 } },
  };
  const github = {
    rest: {
      pulls: {
        get: async () => ({ data: pr }),
        listFiles: () => {},
      },
      repos: {
        compareCommitsWithBasehead: async (args) => {
          assert.equal(args.basehead, 'target-tip...head');
          return { data: { merge_base_commit: { sha: 'branch-point' } } };
        },
        getContent: async (args) => {
          if (args.path.endsWith('SKILL.md')) {
            return { data: { type: 'file' } };
          }
          reads.push(args);
          const flags = list(feature('grafana.dashboardGlobalVariables', args.ref === 'head' ? 'GA' : 'preview'));
          return {
            data: { type: 'file', encoding: 'base64', content: Buffer.from(JSON.stringify(flags)).toString('base64') },
          };
        },
      },
      issues: {
        listComments: () => {},
        createComment: async (args) => {
          writes.push({ action: 'create', ...args });
        },
        updateComment: async (args) => {
          writes.push({ action: 'update', ...args });
        },
      },
    },
    paginate: async (method, args) => {
      assert.equal(args.per_page, 100);
      return method === github.rest.issues.listComments ? comments : files;
    },
  };
  return { github, context, core: { summary }, reads, pr, comments, writes, report: () => report };
}

test('reports the transition and author using immutable snapshots from the base repository', async () => {
  const h = harness();
  assert.equal((await run(h)).length, 1);
  assert.deepEqual(
    h.reads.map(({ owner, repo, ref }) => [owner, repo, ref]),
    [
      ['grafana', 'grafana', 'branch-point'],
      ['grafana', 'grafana', 'head'],
    ]
  );
  assert.match(h.report(), /preview → GA/);
  assert.match(h.report(), /Intended recipient: @author/);
  assert.match(h.report(), /no comments or notifications are sent/);
  assert.deepEqual(h.writes, []);
});

test('forks skip both preview and delivery before reading registries or comments', async () => {
  for (const sendMessage of [false, true]) {
    const h = harness();
    h.pr.head.repo = { full_name: 'contributor/fork', owner: { login: 'contributor' }, name: 'fork' };
    h.github.paginate = async () => {
      throw new Error('Forks must skip before listing files or comments');
    };
    h.github.rest.repos.getContent = async () => {
      throw new Error('Forks must not read registry or skill contents');
    };
    assert.deepEqual(await run({ ...h, sendMessage }), []);
    assert.deepEqual(h.reads, []);
    assert.deepEqual(h.writes, []);
    assert.match(h.report(), /fork PRs are outside the scope/);
  }
});

test('supports manual replay against an existing PR', async () => {
  const h = harness();
  h.context.eventName = 'workflow_dispatch';
  delete h.context.payload.pull_request;
  assert.equal((await run({ ...h, prNumber: '139532' })).length, 1);
  assert.match(h.report(), /pull\/139532/);
});

test('supports the branch-push runner probe without delivering a message', async () => {
  const h = harness();
  h.context.eventName = 'push';
  delete h.context.payload.pull_request;
  await run({ ...h, prNumber: '139532', sendMessage: false });
  assert.match(h.report(), /pull\/139532/);
  assert.deepEqual(h.writes, []);
});

test('skips unrelated changes and non-main targets without reading registries', async () => {
  for (const options of [{ files: [] }, { target: 'release-13.3' }]) {
    const h = harness(options);
    assert.deepEqual(await run(h), []);
    assert.deepEqual(h.reads, []);
    assert.match(h.report(), /Skipped|no reminder candidate/);
  }
});

test('rejects invalid manual PR numbers and surfaces unavailable registry data', async () => {
  for (const prNumber of ['', '0', '-1', '123; echo test', 'NaN']) {
    const h = harness();
    h.context.eventName = 'workflow_dispatch';
    await assert.rejects(run({ ...h, prNumber }), /positive PR number/);
  }
  const h = harness();
  h.github.rest.repos.getContent = async () => {
    throw new Error('API unavailable');
  };
  await assert.rejects(run(h), /API unavailable/);
});

test('creates a reminder with the author, exact command and community follow-up', async () => {
  const h = harness();
  await run({ ...h, sendMessage: true });
  assert.equal(h.writes.length, 1);
  assert.equal(h.writes[0].action, 'create');
  assert.equal(h.writes[0].issue_number, 42);
  assert.match(h.writes[0].body, /@author/);
  assert.match(h.writes[0].body, /community conversations/);
  assert.match(h.writes[0].body, /\/find-resolved-issues https:\/\/github.com\/grafana\/grafana\/pull\/42/);
});

test('updates the bot-owned reminder and ignores a human copying its marker', async () => {
  const h = harness();
  const marker = '<!-- dashboards-feature-backlog-review:v1 -->';
  h.comments.push(
    { id: 1, body: marker, user: { login: 'someone', type: 'User' } },
    { id: 2, body: marker, user: { login: 'github-actions[bot]', type: 'Bot' } }
  );
  await run({ ...h, sendMessage: true });
  assert.equal(h.writes.length, 1);
  assert.equal(h.writes[0].action, 'update');
  assert.equal(h.writes[0].comment_id, 2);
});

test('does not rewrite an unchanged comment on reruns', async () => {
  const h = harness();
  const matches = [{ name: 'grafana.dashboardGlobalVariables', from: 'preview', to: 'GA', owner: legacyOwner }];
  h.comments.push({
    id: 2,
    body: reminderBody(h.pr, matches, 'https://github.com/grafana/grafana/pull/42'),
    user: { login: 'github-actions[bot]', type: 'Bot' },
  });
  await run({ ...h, sendMessage: true });
  assert.deepEqual(h.writes, []);
});

test('withdraws an existing reminder when registry changes are fully reverted', async () => {
  const h = harness({ files: [] });
  h.comments.push({
    id: 2,
    body: '<!-- dashboards-feature-backlog-review:v1 -->',
    user: { login: 'github-actions[bot]', type: 'Bot' },
  });
  await run({ ...h, sendMessage: true });
  assert.equal(h.writes[0].action, 'update');
  assert.match(h.writes[0].body, /reminder is withdrawn/);
});

test('does not post for closed or draft PRs, bots, or before the skill is merged', async () => {
  for (const change of [{ state: 'closed' }, { draft: true }, { user: { login: 'bot', type: 'Bot' } }]) {
    const h = harness();
    Object.assign(h.pr, change);
    await run({ ...h, sendMessage: true });
    assert.deepEqual(h.writes, []);
  }
  const h = harness();
  const read = h.github.rest.repos.getContent;
  h.github.rest.repos.getContent = async (args) => {
    if (args.path.endsWith('SKILL.md')) {
      throw Object.assign(new Error('Not found'), { status: 404 });
    }
    return read(args);
  };
  await run({ ...h, sendMessage: true });
  assert.deepEqual(h.writes, []);
  assert.match(h.report(), /has not been merged/);
});

test('surfaces delivery failures rather than silently treating them as sent', async () => {
  const h = harness();
  h.github.rest.issues.createComment = async () => {
    throw Object.assign(new Error('Forbidden'), { status: 403 });
  };
  await assert.rejects(run({ ...h, sendMessage: true }), /Forbidden/);
  assert.doesNotMatch(h.report(), /Posted the reminder/);
});

function resolutionHarness() {
  const h = harness();
  h.pr.head.repo = { full_name: 'grafana/grafana', owner: { login: 'grafana' }, name: 'grafana' };
  h.context.eventName = 'workflow_run';
  h.context.ref = 'refs/heads/main';
  h.context.payload = { workflow_run: { id: 123 } };
  const source = {
    event: 'pull_request',
    status: 'completed',
    conclusion: 'success',
    path: '.github/workflows/feature-backlog-review-ci.yml',
    repository: { full_name: 'grafana/grafana' },
    head_repository: { full_name: 'grafana/grafana' },
    head_sha: 'head',
    pull_requests: [{ number: 42, head: { sha: 'head' }, base: { ref: 'main' } }],
  };
  h.github.rest.actions = { getWorkflowRun: async () => ({ data: source }) };
  h.github.rest.repos.listPullRequestsAssociatedWithCommit = () => {};
  return { ...h, source };
}

test('automatic and manual delivery resolve the same PR number and current head', async () => {
  const h = resolutionHarness();
  const automatic = await resolvePullRequest(h);
  h.context.eventName = 'workflow_dispatch';
  const manual = await resolvePullRequest({ ...h, prNumber: '42' });
  assert.deepEqual(automatic, { number: 42, headSha: 'head' });
  assert.deepEqual(manual, automatic);
});

test('rejects unexpected, failed, forked or stale workflow runs', async () => {
  for (const change of [
    { event: 'workflow_dispatch' },
    { status: 'in_progress' },
    { conclusion: 'failure' },
    { path: '.github/workflows/other.yml' },
    { repository: { full_name: 'other/repo' } },
    { head_repository: { full_name: 'contributor/fork' } },
  ]) {
    const h = resolutionHarness();
    Object.assign(h.source, change);
    assert.equal(await resolvePullRequest(h), undefined);
    assert.deepEqual(h.writes, []);
  }
  const h = resolutionHarness();
  h.pr.head.sha = 'newer-head';
  assert.equal(await resolvePullRequest(h), undefined);
});

test('does not execute or consume PR artifacts when the workflow association is missing', async () => {
  const h = resolutionHarness();
  h.source.pull_requests = [];
  const association = [{ number: 42, head: { sha: 'head' }, base: { ref: 'main' } }];
  h.github.paginate = async (method, args) => {
    assert.equal(method, h.github.rest.repos.listPullRequestsAssociatedWithCommit);
    assert.equal(args.commit_sha, 'head');
    return association;
  };
  assert.deepEqual(await resolvePullRequest(h), { number: 42, headSha: 'head' });
  association.push({ ...association[0], number: 43 });
  assert.equal(await resolvePullRequest(h), undefined);
});

test('manual delivery requires main and an eligible same-repository PR', async () => {
  for (const change of [
    { draft: true },
    { state: 'closed' },
    { user: { login: 'bot', type: 'Bot' } },
    { base: { ref: 'release-13.3' } },
    { head: { sha: 'head', repo: { full_name: 'contributor/fork' } } },
  ]) {
    const h = resolutionHarness();
    h.context.eventName = 'workflow_dispatch';
    Object.assign(h.pr, change);
    assert.equal(await resolvePullRequest({ ...h, prNumber: '42' }), undefined);
  }
  const h = resolutionHarness();
  h.context.eventName = 'workflow_dispatch';
  h.context.ref = 'refs/heads/unreviewed';
  assert.equal(await resolvePullRequest({ ...h, prNumber: '42' }), undefined);
});

test('a PR push while delivery is queued causes a skip without comment writes', async () => {
  const h = harness();
  await run({ ...h, sendMessage: true, expectedHeadSha: 'older-head' });
  assert.deepEqual(h.writes, []);
  assert.deepEqual(h.reads, []);
  assert.match(h.report(), /changed while this delivery was waiting/);
});

test('a path-matched push can withdraw a reminder after a full registry revert', async () => {
  const h = resolutionHarness();
  h.source.event = 'push';
  h.source.pull_requests = [];
  const paginate = h.github.paginate;
  h.github.paginate = async (method, args) => {
    if (method === h.github.rest.repos.listPullRequestsAssociatedWithCommit) {
      assert.equal(args.commit_sha, 'head');
      return [{ number: 42, head: { sha: 'head' }, base: { ref: 'main' } }];
    }
    if (method === h.github.rest.pulls.listFiles) {
      return [];
    }
    return paginate(method, args);
  };
  h.comments.push({
    id: 2,
    body: '<!-- dashboards-feature-backlog-review:v1 -->',
    user: { login: 'github-actions[bot]', type: 'Bot' },
  });
  const target = await resolvePullRequest(h);
  assert.deepEqual(target, { number: 42, headSha: 'head' });
  await run({ ...h, prNumber: String(target.number), expectedHeadSha: target.headSha, sendMessage: true });
  assert.equal(h.writes.length, 1);
  assert.equal(h.writes[0].action, 'update');
  assert.equal(h.writes[0].comment_id, 2);
  assert.match(h.writes[0].body, /reminder is withdrawn/);
});
