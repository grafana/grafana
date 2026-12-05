import { setTestFlags } from '@grafana/test-utils/unstable';

import { shouldClearPreviousFieldValues } from './shouldClearPreviousFieldValues';

describe('shouldClearPreviousFieldValues', () => {
  afterEach(() => {
    setTestFlags({});
  });

  it('clears previous field values when streaming is not enabled for any datasource type', () => {
    expect(shouldClearPreviousFieldValues()).toBe(true);
  });

  it('clears previous field values when the list of enabled datasource types is empty', () => {
    setTestFlags({ 'datasources.querier.fe-chunked-types': { types: [] } });

    expect(shouldClearPreviousFieldValues()).toBe(true);
  });

  it('keeps previous field values when streaming is enabled for a datasource type', () => {
    setTestFlags({ 'datasources.querier.fe-chunked-types': { types: ['grafana-oracle-datasource'] } });

    expect(shouldClearPreviousFieldValues()).toBe(false);
  });

  it('clears previous field values when the flag has an unexpected shape', () => {
    setTestFlags({ 'datasources.querier.fe-chunked-types': { types: 'grafana-oracle-datasource' } });

    expect(shouldClearPreviousFieldValues()).toBe(true);
  });
});
