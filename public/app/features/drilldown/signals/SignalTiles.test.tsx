import { render, screen, within } from '@testing-library/react';

import { SignalTiles } from './SignalTiles';

describe('SignalTiles', () => {
  it('has a Start from a signal heading and one tile for each of traces, metrics, logs and profiles, in that order', () => {
    render(<SignalTiles />);

    expect(screen.getByRole('heading', { name: 'Start from a signal' })).toBeInTheDocument();
    const links = screen.getAllByRole('link');
    expect(links.map((link) => link.textContent)).toEqual([
      'View all traces',
      'View all metrics',
      'View all logs',
      'View all profiles',
    ]);
  });

  it('opens each drilldown app with no service, datasource or time range', () => {
    render(<SignalTiles />);

    expect(screen.getByRole('link', { name: 'View all traces' })).toHaveAttribute(
      'href',
      '/a/grafana-exploretraces-app/explore'
    );
    expect(screen.getByRole('link', { name: 'View all metrics' })).toHaveAttribute(
      'href',
      '/a/grafana-metricsdrilldown-app/drilldown'
    );
    expect(screen.getByRole('link', { name: 'View all logs' })).toHaveAttribute(
      'href',
      '/a/grafana-lokiexplore-app/explore'
    );
    expect(screen.getByRole('link', { name: 'View all profiles' })).toHaveAttribute(
      'href',
      '/a/grafana-pyroscope-app/explore'
    );
  });

  it('describes each signal in its own tile', () => {
    render(<SignalTiles />);

    const tile = (title: string) => screen.getByText(title).closest('div')!.parentElement!;
    expect(within(tile('Traces')).getByText('Find slow and failing requests across services.')).toBeInTheDocument();
    expect(within(tile('Metrics')).getByText('Browse every metric by label, no PromQL needed.')).toBeInTheDocument();
    expect(within(tile('Logs')).getByText('See log volume and patterns for each service.')).toBeInTheDocument();
    expect(within(tile('Profiles')).getByText('See which function burns the CPU or memory.')).toBeInTheDocument();
    expect(within(tile('Logs')).getByRole('link', { name: 'View all logs' })).toBeInTheDocument();
  });
});
