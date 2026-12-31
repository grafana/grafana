import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { DEFAULT_RANGE } from 'app/features/explore/state/constants';

import { v1Migrator } from './v1';

// Avoids errors caused by circular dependencies
jest.mock('app/features/live/dashboard/dashboardWatcher', () => ({
  ignoreNextSave: jest.fn(),
}));

jest.mock('app/core/utils/explore', () => ({
  ...jest.requireActual('app/core/utils/explore'),
  generateExploreId: () => 'ID',
}));

describe('v1 migrator', () => {
  describe('parse', () => {
    it('correctly returns default state when no params are provided', () => {
      expect(v1Migrator.parse({}).to).toMatchObject({
        panes: {
          ID: {
            datasource: null,
            queries: [],
            range: DEFAULT_RANGE,
          },
        },
      });
    });

    it('correctly returns default state when panes param is an empty object', () => {
      expect(v1Migrator.parse({ panes: '{}' }).to).toMatchObject({
        panes: {
          ID: {
            datasource: null,
            queries: [],
            range: DEFAULT_RANGE,
          },
        },
      });
    });

    it('correctly returns default state when panes param is not a valid JSON object', () => {
      expect(v1Migrator.parse({ panes: '{a malformed json}' }).to).toMatchObject({
        panes: {
          ID: {
            datasource: null,
            queries: [],
            range: DEFAULT_RANGE,
          },
        },
      });
    });

    it('correctly returns default state when a pane in panes params is an empty object', () => {
      expect(v1Migrator.parse({ panes: '{"aaa": {}}' }).to).toMatchObject({
        panes: {
          aaa: {
            datasource: null,
            queries: [],
            range: DEFAULT_RANGE,
          },
        },
      });
    });

    it('correctly returns default state when a pane in panes params is not a valid JSON object', () => {
      expect(v1Migrator.parse({ panes: '{"aaa": "NOT A VALID URL STATE"}' }).to).toMatchObject({
        panes: {
          aaa: {
            datasource: null,
            queries: [],
            range: DEFAULT_RANGE,
          },
        },
      });
    });

    it('correctly parses state', () => {
      expect(
        v1Migrator.parse({
          panes: `{
            "aaa": {
              "datasource": "my-ds",
              "queries": [
                {
                  "refId": "A"
                }
              ],
              "range": {
                "from": "now",
                "to": "now-5m"
              }
            }
          }`,
        }).to
      ).toMatchObject({
        panes: {
          aaa: {
            datasource: 'my-ds',
            queries: [{ refId: 'A' }],
            range: {
              from: 'now',
              to: 'now-5m',
            },
          },
        },
      });
    });

    it('ignores variables in URL when the exploreVariables feature toggle is disabled', () => {
      setTestFlags({});
      const result = v1Migrator.parse({
        panes: JSON.stringify({
          aaa: {
            datasource: 'my-ds',
            queries: [{ refId: 'A' }],
            range: { from: 'now-1h', to: 'now' },
            variables: [{ name: 'job', query: 'demo,node', value: 'demo', text: 'demo' }],
          },
        }),
      }).to;

      expect(result.panes.aaa.variables).toBeUndefined();
    });

    it('parses valid CSV and JSON variables', () => {
      setTestFlags({ [FlagKeys.GrafanaExploreVariables]: true });
      const jsonQuery = '[{"text":"Prod","value":"prod","tier":"gold"}]';
      const result = v1Migrator.parse({
        panes: JSON.stringify({
          aaa: {
            datasource: 'my-ds',
            queries: [{ refId: 'A' }],
            range: { from: 'now-1h', to: 'now' },
            variables: [
              { name: 'job', query: 'demo,node', value: 'demo', text: 'demo' },
              {
                name: 'env',
                query: jsonQuery,
                valuesFormat: 'json',
                isMulti: true,
                includeAll: true,
                allowCustomValue: false,
              },
            ],
          },
        }),
      }).to;

      expect(result.panes.aaa.variables).toEqual([
        { name: 'job', query: 'demo,node', value: 'demo', text: 'demo' },
        {
          name: 'env',
          query: jsonQuery,
          valuesFormat: 'json',
          isMulti: true,
          includeAll: true,
          allowCustomValue: false,
        },
      ]);
      setTestFlags({});
    });

    it('skips malformed variable entries including non-string query while preserving valid ones', () => {
      setTestFlags({ [FlagKeys.GrafanaExploreVariables]: true });
      const result = v1Migrator.parse({
        panes: JSON.stringify({
          aaa: {
            datasource: 'my-ds',
            queries: [],
            range: { from: 'now-1h', to: 'now' },
            variables: [
              { name: 'valid', query: 'a,b' },
              { name: 'nonStringQuery', query: 123 },
              { name: 'objectQuery', query: { bad: true } },
              { name: 'missingQuery' },
              { name: 'badFormat', query: 'a,b', valuesFormat: 'xml' },
              { name: 'badMulti', query: 'a,b', isMulti: 'yes' },
              { name: 'badValue', query: 'a,b', value: [1, 2] },
              { name: '__from', query: 'shadow-builtin' },
              { name: 'bad-name', query: 'invalid-chars' },
              { name: '', query: 'empty-name' },
              'not-an-object',
            ],
          },
        }),
      }).to;

      expect(result.panes.aaa.variables).toEqual([{ name: 'valid', query: 'a,b' }]);
      setTestFlags({});
    });

    it('omits variables when the field is not an array or all entries are invalid', () => {
      setTestFlags({ [FlagKeys.GrafanaExploreVariables]: true });
      const notArray = v1Migrator.parse({
        panes: JSON.stringify({
          aaa: {
            datasource: 'my-ds',
            queries: [],
            range: { from: 'now-1h', to: 'now' },
            variables: 'not-an-array',
          },
        }),
      }).to;
      expect(notArray.panes.aaa.variables).toBeUndefined();

      const allInvalid = v1Migrator.parse({
        panes: JSON.stringify({
          aaa: {
            datasource: 'my-ds',
            queries: [],
            range: { from: 'now-1h', to: 'now' },
            variables: [{ name: 'bad', query: 999 }],
          },
        }),
      }).to;
      expect(allInvalid.panes.aaa.variables).toBeUndefined();
      setTestFlags({});
    });
  });

  describe('migrate', () => {
    // TODO: implement
  });
});
