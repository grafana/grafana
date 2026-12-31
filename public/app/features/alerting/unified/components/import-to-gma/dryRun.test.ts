import { deriveDryRunResult, deriveDryRunState, parseDryRunResponse, summarizeMergeStats } from './dryRun';

describe('summarizeMergeStats', () => {
  it('returns zero counts when there are no stats', () => {
    expect(summarizeMergeStats(undefined)).toEqual({
      route: false,
      receivers: 0,
      templates: 0,
      timeIntervals: 0,
      inhibitionRules: 0,
    });
  });

  it('counts each merged resource type and flags the route', () => {
    expect(
      summarizeMergeStats({
        added_route: 'imported-prod',
        added_receivers: ['slack', 'pagerduty'],
        added_templates: ['default'],
        added_time_intervals: ['business-hours', 'weekends', 'holidays'],
        added_inhibition_rules: ['mute-warnings'],
      })
    ).toEqual({
      route: true,
      receivers: 2,
      templates: 1,
      timeIntervals: 3,
      inhibitionRules: 1,
    });
  });
});

describe('parseDryRunResponse', () => {
  it('maps merge stats onto the validation result', () => {
    const result = parseDryRunResponse({
      status: 'success',
      errorType: '',
      error: '',
      stats: { added_receivers: ['slack'], added_route: 'imported-prod' },
    });

    expect(result.valid).toBe(true);
    expect(result.stats).toEqual({
      route: true,
      receivers: 1,
      templates: 0,
      timeIntervals: 0,
      inhibitionRules: 0,
    });
  });

  it('omits stats when the response has none', () => {
    const result = parseDryRunResponse({ status: 'success', errorType: '', error: '' });

    expect(result.stats).toBeUndefined();
  });
});

describe('deriveDryRunResult', () => {
  const validResult = {
    valid: true,
    error: undefined,
    renamedReceivers: [],
    renamedTimeIntervals: [],
    stats: undefined,
  };

  it('returns undefined when there is neither data nor error', () => {
    expect(deriveDryRunResult(undefined, undefined)).toBeUndefined();
  });

  it('returns the successful result when there is no error', () => {
    expect(deriveDryRunResult(validResult, undefined)).toBe(validResult);
  });

  it('returns an invalid result carrying the error when only an error is present', () => {
    expect(deriveDryRunResult(undefined, 'boom')).toMatchObject({ valid: false, error: 'boom' });
  });

  // Regression: a pre-run failure (e.g. a template conflict) sets an error while the previous
  // successful dry-run response is still cached. The error must win over the stale data, or the
  // review step reports the config as ready to import.
  it('prioritizes the error over stale successful data', () => {
    const result = deriveDryRunResult(validResult, 'duplicate template "dupe.tmpl"');

    expect(result?.valid).toBe(false);
    expect(result?.error).toBe('duplicate template "dupe.tmpl"');
  });
});

describe('deriveDryRunState', () => {
  const validResult = {
    valid: true,
    error: undefined,
    renamedReceivers: [],
    renamedTimeIntervals: [],
    stats: undefined,
  };
  const renamedResult = {
    valid: true,
    error: undefined,
    renamedReceivers: [{ originalName: 'default', newName: 'default-2' }],
    renamedTimeIntervals: [],
    stats: undefined,
  };
  const invalidResult = {
    valid: false,
    error: 'boom',
    renamedReceivers: [],
    renamedTimeIntervals: [],
    stats: undefined,
  };

  it('is loading whenever the mutation is loading, regardless of stale result or error', () => {
    expect(deriveDryRunState(true, undefined, undefined)).toBe('loading');
    expect(deriveDryRunState(true, validResult, undefined)).toBe('loading');
    expect(deriveDryRunState(true, undefined, 'boom')).toBe('loading');
  });

  it('is idle when there is neither a result nor an error', () => {
    expect(deriveDryRunState(false, undefined, undefined)).toBe('idle');
  });

  it('is success for a valid result with no renamed resources', () => {
    expect(deriveDryRunState(false, validResult, undefined)).toBe('success');
  });

  it('is warning for a valid result that renamed resources', () => {
    expect(deriveDryRunState(false, renamedResult, undefined)).toBe('warning');
  });

  it('is warning for a valid result that only renamed time intervals', () => {
    const renamedTimeIntervalResult = {
      ...validResult,
      renamedTimeIntervals: [{ originalName: 'weekends', newName: 'weekends-2' }],
    };

    expect(deriveDryRunState(false, renamedTimeIntervalResult, undefined)).toBe('warning');
  });

  it('is error for an invalid result', () => {
    expect(deriveDryRunState(false, invalidResult, undefined)).toBe('error');
  });

  // Regression: the same stale-result precedence deriveDryRunResult guards against — an error
  // must win even if a previous successful result is still sitting in `result`.
  it('is error when an error is present alongside a stale successful result', () => {
    expect(deriveDryRunState(false, validResult, 'boom')).toBe('error');
  });
});
