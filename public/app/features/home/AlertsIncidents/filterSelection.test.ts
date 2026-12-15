import { isEqual } from 'lodash';

import { ALL_SCOPE, canEncodeFilterLabel, encodeFilterLabel, resolveFilterScope } from './filterSelection';

describe('filter selection', () => {
  it.each([
    // The value keeps any colons of its own; only the first one separates.
    { label: { key: 'runbook', value: 'https://example.com' }, encodable: true },
    { label: { key: 'team:name', value: 'Platform' }, encodable: false },
  ])('allows a label only if it reads back unchanged: $label.key', ({ label, encodable }) => {
    expect(canEncodeFilterLabel(label)).toBe(encodable);
    expect(isEqual(resolveFilterScope(encodeFilterLabel(label), 'everything'), { kind: 'label', label })).toBe(
      encodable
    );
  });

  it.each([
    { selection: '', expected: { kind: 'default' } },
    { selection: ALL_SCOPE, expected: { kind: 'all' } },
    // Names no label, e.g. a hand-edited stored value, so it's read as no pick.
    { selection: 'platform', expected: { kind: 'default' } },
  ])('resolves "$selection" to the $expected.kind scope', ({ selection, expected }) => {
    expect(resolveFilterScope(selection, 'everything')).toEqual(expected);
  });

  it.each([
    { listScope: 'your-teams' as const, kind: 'all' },
    // Not known yet, so nothing is ruled out: the pick must not flip while the list loads.
    { listScope: undefined, kind: 'all' },
    // Nothing wider than the default to pick, e.g. a pick stored before the list kept to the teams.
    { listScope: 'your-teams-only' as const, kind: 'default' },
    { listScope: 'nothing-owned' as const, kind: 'default' },
  ])('resolves a pick of everything to the $kind scope on a list of scope $listScope', ({ listScope, kind }) => {
    expect(resolveFilterScope(ALL_SCOPE, listScope)).toEqual({ kind });
  });
});
