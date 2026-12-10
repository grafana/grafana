import { describe, expect, it } from 'vitest';

import type { IndependentPackage } from './lib/independent-packages.mjs';
import {
  formatOutputs,
  isReachableStatus,
  planReleaseTags,
  selectPendingPrs,
  type ClosedPr,
  type VersionedPr,
} from './plan-release-tags.mjs';

const MANIFEST = 'packages/grafana-plugin-compat/package.json';
const OTHER_MANIFEST = 'packages/grafana-other/package.json';
const PLUGIN_COMPAT_TAG = '@grafana/plugin-compat@0.12.0';

const pluginCompat: IndependentPackage = {
  name: '@grafana/plugin-compat',
  manifestPath: MANIFEST,
};
const other: IndependentPackage = {
  name: '@grafana/other',
  manifestPath: OTHER_MANIFEST,
};

const pluginCompatTag = {
  name: '@grafana/plugin-compat',
  tag: PLUGIN_COMPAT_TAG,
  commit: 'm1',
};

function versionPr(
  number: number,
  mergeCommit: string,
  before: VersionedPr['before'],
  after: VersionedPr['after']
): VersionedPr {
  return { number, mergeCommit, before, after };
}

const bumpedToV12 = versionPr(7, 'm1', { [MANIFEST]: '0.11.0' }, { [MANIFEST]: '0.12.0' });

describe('planReleaseTags', () => {
  it('plans nothing when no version PR is pending', () => {
    expect(planReleaseTags([pluginCompat], 'head', [])).toEqual({
      plan: { pr: null, sha: 'head', tagged: [] },
      warnings: [],
    });
  });

  it('plans the tags of a pending version PR at its merge commit', () => {
    expect(planReleaseTags([pluginCompat], 'head', [bumpedToV12])).toEqual({
      plan: { pr: 7, sha: 'm1', tagged: [pluginCompatTag] },
      warnings: [],
    });
  });

  it('does not plan a package whose version the PR left unchanged', () => {
    const pr = versionPr(
      7,
      'm1',
      { [MANIFEST]: '0.11.0', [OTHER_MANIFEST]: '1.0.0' },
      { [MANIFEST]: '0.12.0', [OTHER_MANIFEST]: '1.0.0' }
    );

    const { plan } = planReleaseTags([pluginCompat, other], 'head', [pr]);

    expect(plan.tagged.map(({ tag }) => tag)).toEqual([PLUGIN_COMPAT_TAG]);
  });

  it('plans every package whose version changed in the same PR', () => {
    const pr = versionPr(
      7,
      'm1',
      { [MANIFEST]: '0.11.0', [OTHER_MANIFEST]: '1.0.0' },
      { [MANIFEST]: '0.12.0', [OTHER_MANIFEST]: '1.1.0' }
    );

    const { plan } = planReleaseTags([pluginCompat, other], 'head', [pr]);

    expect(plan.tagged.map(({ tag }) => tag)).toEqual([PLUGIN_COMPAT_TAG, '@grafana/other@1.1.0']);
  });

  it('treats a package that did not exist before the PR as changed', () => {
    const pr = versionPr(7, 'm1', { [MANIFEST]: null }, { [MANIFEST]: '0.1.0' });

    const { plan } = planReleaseTags([pluginCompat], 'head', [pr]);

    expect(plan.tagged.map(({ tag }) => tag)).toEqual(['@grafana/plugin-compat@0.1.0']);
  });

  it('plans only the oldest pending PR and warns that the others wait for a later run', () => {
    const second = versionPr(9, 'm2', { [MANIFEST]: '0.12.0' }, { [MANIFEST]: '0.13.0' });

    const { plan, warnings } = planReleaseTags([pluginCompat], 'head', [bumpedToV12, second]);

    expect(plan.pr).toBe(7);
    expect(plan.sha).toBe('m1');
    expect(warnings).toEqual(['PR #9 is also labelled nx-release:pending. A later run will finish it.']);
  });

  it('skips a pending PR that changes no version and plans the next one', () => {
    const noChange = versionPr(7, 'm1', { [MANIFEST]: '0.11.0' }, { [MANIFEST]: '0.11.0' });
    const next = versionPr(9, 'm2', { [MANIFEST]: '0.11.0' }, { [MANIFEST]: '0.12.0' });

    const { plan, warnings } = planReleaseTags([pluginCompat], 'head', [noChange, next]);

    expect(plan.pr).toBe(9);
    expect(plan.sha).toBe('m2');
    expect(warnings).toEqual([
      'PR #7 is labelled nx-release:pending but changes no independent package version. Leaving it alone.',
    ]);
  });

  it('warns and plans nothing when the only pending PR changes no independent package version', () => {
    const noChange = versionPr(7, 'm1', { [MANIFEST]: '0.11.0' }, { [MANIFEST]: '0.11.0' });

    expect(planReleaseTags([pluginCompat], 'head', [noChange])).toEqual({
      plan: { pr: null, sha: 'head', tagged: [] },
      warnings: ['PR #7 is labelled nx-release:pending but changes no independent package version. Leaving it alone.'],
    });
  });

  it('reports the merge commit of the PR, not the pushed commit, when they differ', () => {
    expect(planReleaseTags([pluginCompat], 'later', [bumpedToV12]).plan.sha).toBe('m1');
  });
});

describe('selectPendingPrs', () => {
  const pending = [{ name: 'nx-release:pending' }];

  const expected = { branch: 'nx-release-branch--main', title: 'chore: Release frontend packages' };

  function closedPr(overrides: Partial<ClosedPr> & { number: number }): ClosedPr {
    return {
      title: expected.title,
      head: { ref: expected.branch },
      merged_at: '2026-11-10T10:00:00Z',
      merge_commit_sha: `merge-${overrides.number}`,
      labels: pending,
      ...overrides,
    };
  }

  it('keeps merged pull requests that carry the pending label', () => {
    expect(selectPendingPrs([closedPr({ number: 1 })], expected)).toEqual([{ number: 1, mergeCommit: 'merge-1' }]);
  });

  it('drops pull requests that were closed without merging', () => {
    expect(selectPendingPrs([closedPr({ number: 1, merged_at: null, merge_commit_sha: null })], expected)).toEqual([]);
  });

  it('drops pull requests without the pending label, including the tagged ones', () => {
    const tagged = [{ name: 'nx-release:tagged' }];

    expect(
      selectPendingPrs([closedPr({ number: 1, labels: [] }), closedPr({ number: 2, labels: tagged })], expected)
    ).toEqual([]);
  });

  it('drops pull requests from any other branch, even with the pending label', () => {
    expect(selectPendingPrs([closedPr({ number: 1, head: { ref: 'someone/bump-version' } })], expected)).toEqual([]);
  });

  it('drops pull requests with any other title, even from the release branch', () => {
    expect(selectPendingPrs([closedPr({ number: 1, title: 'chore: Release something else' })], expected)).toEqual([]);
  });

  it('orders the result by merge time, oldest first, whatever order GitHub returned', () => {
    const prs = [
      closedPr({ number: 3, merged_at: '2026-11-12T10:00:00Z' }),
      closedPr({ number: 1, merged_at: '2026-11-10T10:00:00Z' }),
      closedPr({ number: 2, merged_at: '2026-11-11T10:00:00Z' }),
    ];

    expect(selectPendingPrs(prs, expected).map(({ number }) => number)).toEqual([1, 2, 3]);
  });
});

// The status GitHub's compare endpoint returns for compare/{merge commit}...{commit that started the run}.
describe('isReachableStatus', () => {
  it.each([
    ['ahead', true],
    ['identical', true],
    ['behind', false],
    ['diverged', false],
  ])('treats %s as reachable: %s', (status, expected) => {
    expect(isReachableStatus(status)).toBe(expected);
  });
});

describe('formatOutputs', () => {
  it('reports no release, no PR and an empty list when nothing is planned', () => {
    expect(formatOutputs({ pr: null, sha: 'head', tagged: [] })).toEqual({
      pr: '',
      release_created: false,
      tagged: [],
      matrix: { include: [] },
      sha: 'head',
    });
  });

  it('reports the PR, the planned tags, and the same list as a job matrix', () => {
    expect(formatOutputs({ pr: 7, sha: 'm1', tagged: [pluginCompatTag] })).toEqual({
      pr: '7',
      release_created: true,
      tagged: [pluginCompatTag],
      matrix: { include: [pluginCompatTag] },
      sha: 'm1',
    });
  });
});
