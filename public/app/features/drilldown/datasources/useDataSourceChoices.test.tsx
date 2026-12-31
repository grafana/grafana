import { render, screen, act } from 'test/test-utils';

import { locationService } from '@grafana/runtime';

import { useDataSourceChoices } from './useDataSourceChoices';

function Show({ onRender }: { onRender: (choices: ReturnType<typeof useDataSourceChoices>) => void }) {
  const choices = useDataSourceChoices();
  onRender(choices);
  return <div>{JSON.stringify(choices)}</div>;
}

describe('useDataSourceChoices', () => {
  it('reads the data sources from the URL', () => {
    render(<Show onRender={() => {}} />, {
      historyOptions: { initialEntries: ['/drilldown?var-ds-logs=loki-9&var-ds-traces=tempo-9&other=1'] },
    });

    expect(screen.getByText('{"logs":"loki-9","traces":"tempo-9"}')).toBeInTheDocument();
  });

  it('is empty when the URL names none', () => {
    render(<Show onRender={() => {}} />, { historyOptions: { initialEntries: ['/drilldown'] } });

    expect(screen.getByText('{}')).toBeInTheDocument();
  });

  it('keeps one object across renders until the URL changes, and follows the URL when it does', async () => {
    const seen: unknown[] = [];
    render(<Show onRender={(choices) => seen.push(choices)} />, {
      historyOptions: { initialEntries: ['/drilldown?var-ds-logs=loki-9'] },
    });
    const first = seen[0];

    // A change to another variable renders the page again with the same data sources.
    act(() => {
      locationService.partial({ other: '1' });
    });
    expect(new Set(seen).size).toBe(1);

    act(() => {
      locationService.partial({ 'var-ds-logs': 'loki-10' });
    });
    expect(await screen.findByText('{"logs":"loki-10"}')).toBeInTheDocument();
    expect(seen.at(-1)).not.toBe(first);
  });
});
