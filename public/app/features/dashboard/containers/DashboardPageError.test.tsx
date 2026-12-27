import { render, screen } from '@testing-library/react';
import { TestProvider } from 'test/helpers/TestProvider';

import { DashboardPageError } from './DashboardPageError';

describe('DashboardPageError', () => {
  it('shows the trace ID when one is available', () => {
    render(
      <TestProvider>
        <DashboardPageError
          error={{ status: 500, message: 'Failed to load home dashboard', traceId: 'abc123' }}
        />
      </TestProvider>
    );

    expect(screen.getByText('Trace ID: abc123')).toBeInTheDocument();
  });

  it('does not render a trace ID when one is unavailable', () => {
    render(
      <TestProvider>
        <DashboardPageError error={{ status: 500, message: 'Failed to load home dashboard' }} />
      </TestProvider>
    );

    expect(screen.queryByText(/Trace ID:/)).not.toBeInTheDocument();
  });
});
