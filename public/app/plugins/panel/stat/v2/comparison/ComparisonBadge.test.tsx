import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import {
  createTheme,
  dateTime,
  FieldType,
  getDefaultTimeRange,
  getFieldDisplayValues,
  toDataFrame,
} from '@grafana/data';

import { ComparisonBadge, getBadgeBackground } from './ComparisonBadge';
import { type ComparisonContent, getComparisonContent } from './comparison';
import { getComparisonLabels } from './comparisonLabels';
import { getComparisonInput } from './getComparisonInput';

const content: ComparisonContent = {
  direction: 'up',
  badgeText: '6.4%',
  basisText: 'over 7d',
  tooltipLines: ['Up 291 K (6.4%)', 'over 7d', 'Starting value: 4.53 M'],
};

describe('ComparisonBadge', () => {
  it('shows the value and, in the full form, the basis', () => {
    render(<ComparisonBadge content={content} color="#73BF69" size="medium" showBasis />);

    expect(screen.getByText('6.4%')).toBeInTheDocument();
    expect(screen.getByText('over 7d')).toBeInTheDocument();
  });

  it('draws the basis in the stat text color on a colored fill', () => {
    const appearance = { background: 'rgb(200, 220, 200)', icon: '#040608', text: 'rgb(4, 6, 8)' };
    render(<ComparisonBadge content={content} color="#73BF69" size="medium" showBasis appearance={appearance} />);

    expect(getComputedStyle(screen.getByText('over 7d')).color).toBe('rgb(4, 6, 8)');
  });

  it('hides the basis in the short form', () => {
    render(<ComparisonBadge content={content} color="#73BF69" size="small" showBasis={false} />);

    expect(screen.queryByText('over 7d')).not.toBeInTheDocument();
  });

  it('labels the triangle for screen readers', () => {
    render(<ComparisonBadge content={content} color="#73BF69" size="medium" showBasis={false} />);

    expect(screen.getByRole('img', { name: 'Up' })).toBeInTheDocument();
  });

  it('draws no triangle when there is no change', () => {
    render(
      <ComparisonBadge content={{ ...content, direction: 'flat' }} color="#73BF69" size="medium" showBasis={false} />
    );

    expect(screen.queryByRole('img')).not.toBeInTheDocument();
  });

  it('scales the badge height with the size', () => {
    const { rerender } = render(<ComparisonBadge content={content} color="#73BF69" size="small" showBasis={false} />);
    expect(getComputedStyle(screen.getByTestId('stat-comparison-badge')).height).toBe('16px');

    rerender(<ComparisonBadge content={content} color="#73BF69" size="large" showBasis={false} />);
    expect(getComputedStyle(screen.getByTestId('stat-comparison-badge')).height).toBe('20px');
  });

  it('sizes the icon, text and spacing from the badge height', () => {
    render(<ComparisonBadge content={content} color="#73BF69" size="medium" height={27} showBasis />);

    const badge = screen.getByTestId('stat-comparison-badge');
    expect(getComputedStyle(badge)).toMatchObject({ height: '27px', fontSize: '19px', padding: '0px 6px', gap: '4px' });
    expect(getComputedStyle(badge.parentElement!)).toMatchObject({ marginTop: '4px', gap: '8px' });
    expect(getComputedStyle(screen.getByRole('img', { name: 'Up' }))).toMatchObject({ width: '14px', height: '14px' });
    expect(getComputedStyle(screen.getByText('over 7d')).fontSize).toBe('19px');
  });

  it('colors the icon with the given color and keeps the text neutral', () => {
    render(<ComparisonBadge content={content} color="#73BF69" size="medium" showBasis={false} />);

    const iconColor = getComputedStyle(screen.getByRole('img', { name: 'Up' })).color;
    const textColor = getComputedStyle(screen.getByTestId('stat-comparison-badge')).color;

    expect(iconColor).toBe('rgb(115, 191, 105)');
    expect(textColor).not.toBe(iconColor);
  });
});

describe('getBadgeBackground', () => {
  it.each([
    ['dark', createTheme({ colors: { mode: 'dark' } })],
    ['light', createTheme({ colors: { mode: 'light' } })],
  ])('is an opaque rgb color in the %s theme', (_name, theme) => {
    expect(getBadgeBackground(theme, '#F2495C')).toMatch(/^rgb\(\d+, \d+, \d+\)$/);
  });

  it('mixes toward the badge color', () => {
    const theme = createTheme({ colors: { mode: 'dark' } });

    const [r, g] = getBadgeBackground(theme, '#FF0000').match(/\d+/g)!.map(Number);

    expect(r).toBeGreaterThan(g);
  });

  it('describes the change over a 7 day range, not a previous period', async () => {
    const theme = createTheme();
    const frame = toDataFrame({
      fields: [
        { name: 'time', type: FieldType.time, values: [1, 2] },
        { name: 'value', type: FieldType.number, values: [100, 150] },
      ],
    });
    const [value] = getFieldDisplayValues({
      data: [frame],
      reduceOptions: { calcs: ['lastNotNull'], values: false },
      fieldConfig: { defaults: {}, overrides: [] },
      replaceVariables: (v: string) => v,
      percentChange: true,
      theme,
    });
    const range = getDefaultTimeRange();
    const to = dateTime(range.to);
    const input = getComparisonInput(value, theme, 'utc', { ...range, from: dateTime(to).subtract(7, 'days'), to })!;

    render(
      <ComparisonBadge
        content={getComparisonContent(input, 'percent', getComparisonLabels())}
        color="#73BF69"
        size="medium"
        showBasis
      />
    );

    expect(screen.getByText('over 7d')).toBeInTheDocument();
    expect(screen.queryByText(/previous/)).not.toBeInTheDocument();

    await userEvent.hover(screen.getByTestId('stat-comparison-badge'));

    expect(await screen.findByText('Up 50 (50%)')).toBeInTheDocument();
    expect(screen.getByText('over 7d', { selector: 'div' })).toBeInTheDocument();
    expect(screen.getByText('Starting value: 100')).toBeInTheDocument();
  });
});
