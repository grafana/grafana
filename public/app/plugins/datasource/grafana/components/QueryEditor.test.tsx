import { render, waitFor } from 'test/test-utils';

import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';

import { type GrafanaDatasource } from '../datasource';
import { type GrafanaQuery, GrafanaQueryType } from '../types';

import { QueryEditor } from './QueryEditor';

jest.mock('app/features/live/info', () => ({
  getManagedChannelInfo: jest.fn(() => Promise.resolve({ channels: [], channelFields: {} })),
}));

beforeEach(() => {
  setTestFlags({});
});

describe('QueryEditor', () => {
  const mockOnChange = jest.fn();
  const mockOnRunQuery = jest.fn();
  const mockDatasource = {} as GrafanaDatasource;

  beforeEach(() => {
    jest.clearAllMocks();
  });

  describe('Random Walk configuration', () => {
    it('should render random walk editor when feature toggle is enabled', async () => {
      setTestFlags({ [FlagKeys.DashboardTemplates]: true });

      const query: GrafanaQuery = {
        refId: 'A',
        queryType: GrafanaQueryType.RandomWalk,
      };

      render(
        <QueryEditor datasource={mockDatasource} query={query} onChange={mockOnChange} onRunQuery={mockOnRunQuery} />
      );

      // Wait for async operations to complete
      await waitFor(() => {
        // Verify random walk configuration fields are rendered using IDs
        expect(document.querySelector('#randomWalk-seriesCount-A')).toBeInTheDocument();
        expect(document.querySelector('#randomWalk-startValue-A')).toBeInTheDocument();
        expect(document.querySelector('#randomWalk-spread-A')).toBeInTheDocument();
      });
    });

    it('should not render random walk editor when feature toggle is disabled', async () => {
      setTestFlags({ [FlagKeys.DashboardTemplates]: false });

      const query: GrafanaQuery = {
        refId: 'A',
        queryType: GrafanaQueryType.RandomWalk,
      };

      render(
        <QueryEditor datasource={mockDatasource} query={query} onChange={mockOnChange} onRunQuery={mockOnRunQuery} />
      );

      // Wait for component to settle
      await waitFor(() => {
        // Verify random walk configuration fields are NOT rendered
        expect(document.querySelector('#randomWalk-seriesCount-A')).not.toBeInTheDocument();
        expect(document.querySelector('#randomWalk-startValue-A')).not.toBeInTheDocument();
        expect(document.querySelector('#randomWalk-spread-A')).not.toBeInTheDocument();
      });
    });
  });
});
