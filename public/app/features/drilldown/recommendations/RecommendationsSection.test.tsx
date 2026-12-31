import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { useAssistant } from '@grafana/assistant';

import { type KgEntity } from '../kg/kgTypes';

import { RecommendationsSection } from './RecommendationsSection';
import { type Recommendation } from './deriveRecommendations';

// jsdom computes no emotion styles, so the badge shows its color as an attribute.
jest.mock('@grafana/ui', () => ({
  ...jest.requireActual('@grafana/ui'),
  Badge: ({ text, color }: { text: string; color: string }) => <span data-badge-color={color}>{text}</span>,
}));

jest.mock('@grafana/assistant', () => ({
  ...jest.requireActual('@grafana/assistant'),
  useAssistant: jest.fn(),
}));

const useAssistantMock = jest.mocked(useAssistant);
const openAssistant = jest.fn();
const range = { startMs: 1_700_000_040_000, endMs: 1_700_003_640_000 };

function mockAssistant(state: { isAvailable: boolean; withOpen?: boolean }) {
  useAssistantMock.mockReturnValue({
    isAvailable: state.isAvailable,
    isLoading: false,
    openAssistant: state.withOpen === false ? undefined : openAssistant,
    closeAssistant: jest.fn(),
    toggleAssistant: jest.fn(),
  } as unknown as ReturnType<typeof useAssistant>);
}

function recommendation(
  overrides: Partial<Omit<Recommendation, 'entity'>> & { entity?: Partial<KgEntity> } = {}
): Recommendation {
  const { entity, ...rest } = overrides;
  return {
    id: 1,
    entity: {
      id: 1,
      name: 'banking',
      type: 'Service',
      env: 'prod',
      namespace: 'shop',
      properties: {},
      insights: [],
      ...entity,
    },
    insight: { name: 'HighLatency', severity: 'critical', category: 'Saturation' },
    otherInsightCount: 0,
    ...rest,
  };
}

describe('RecommendationsSection', () => {
  beforeEach(() => {
    openAssistant.mockReset();
    useAssistantMock.mockReset();
    mockAssistant({ isAvailable: true });
  });

  it.each([
    { name: 'the Assistant is unavailable', state: { isAvailable: false } },
    { name: 'the Assistant cannot be opened', state: { isAvailable: true, withOpen: false } },
  ])('shows the recommendations with no Analyze button and no Assistant text when $name', ({ state }) => {
    mockAssistant(state);

    render(<RecommendationsSection recommendations={[recommendation()]} range={range} />);

    expect(screen.getByRole('heading', { name: 'Recommendations' })).toBeInTheDocument();
    expect(screen.getByText('HighLatency')).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    expect(screen.getByText('Insights the Knowledge Graph holds on your services.')).toBeInTheDocument();
    expect(screen.queryByText(/Grafana Assistant/)).not.toBeInTheDocument();
  });

  it('offers to open an insight in the Assistant when it is available', () => {
    render(<RecommendationsSection recommendations={[recommendation()]} range={range} />);

    expect(
      screen.getByText(
        'Insights the Knowledge Graph holds on your services. Open one in Grafana Assistant to analyze it.'
      )
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Analyze HighLatency on banking with Assistant' })).toBeInTheDocument();
  });

  it('shows each recommendation as a row with its severity, insight, service, scope and count', () => {
    render(
      <RecommendationsSection
        recommendations={[
          recommendation(),
          recommendation({
            id: 2,
            entity: { id: 2, name: 'payments', env: 'staging', namespace: undefined },
            insight: { name: 'ErrorBurst', severity: 'warning' },
            otherInsightCount: 2,
          }),
        ]}
        range={range}
      />
    );

    expect(screen.getByRole('heading', { name: 'Recommendations' })).toBeInTheDocument();
    expect(screen.getByText('2 services')).toBeInTheDocument();
    const items = screen.getAllByRole('listitem');
    expect(items).toHaveLength(2);
    expect(within(items[0]).getByText('HighLatency')).toBeInTheDocument();
    expect(within(items[0]).getByText('Critical')).toBeInTheDocument();
    expect(within(items[0]).getByText('banking · prod · shop')).toBeInTheDocument();
    expect(within(items[1]).getByText('ErrorBurst')).toBeInTheDocument();
    expect(within(items[1]).getByText('Warning')).toBeInTheDocument();
    expect(within(items[1]).getByText('payments · staging · 2 more insights')).toBeInTheDocument();
  });

  it.each([
    { severity: 'critical', label: 'Critical', color: 'red' },
    { severity: 'warning', label: 'Warning', color: 'orange' },
    { severity: 'info', label: 'Info', color: 'blue' },
  ] as const)('colors the $label badge $color', ({ severity, label, color }) => {
    render(
      <RecommendationsSection recommendations={[recommendation({ insight: { name: 'X', severity } })]} range={range} />
    );

    expect(screen.getByText(label)).toHaveAttribute('data-badge-color', color);
  });

  it('says how many more insights a service has, in singular and plural', () => {
    render(
      <RecommendationsSection
        recommendations={[recommendation({ otherInsightCount: 1 }), recommendation({ id: 2, otherInsightCount: 3 })]}
        range={range}
      />
    );

    expect(screen.getByText('banking · prod · shop · 1 more insight')).toBeInTheDocument();
    expect(screen.getByText('banking · prod · shop · 3 more insights')).toBeInTheDocument();
  });

  it('counts one service in the singular', () => {
    render(<RecommendationsSection recommendations={[recommendation()]} range={range} />);

    expect(screen.getByText('1 service')).toBeInTheDocument();
  });

  it('shows no severity for an insight without one and no count when there are no other insights', () => {
    render(<RecommendationsSection recommendations={[recommendation({ insight: { name: 'Odd' } })]} range={range} />);

    expect(screen.getByText('Odd')).toBeInTheDocument();
    expect(screen.queryByText(/Critical|Warning|Info/)).not.toBeInTheDocument();
    expect(screen.queryByText(/more insight/)).not.toBeInTheDocument();
  });

  it('opens the Assistant on the insight of the recommendation whose button was clicked', async () => {
    const user = userEvent.setup();
    render(
      <RecommendationsSection
        recommendations={[
          recommendation(),
          recommendation({
            id: 2,
            entity: { id: 2, name: 'payments' },
            insight: { name: 'ErrorBurst', severity: 'warning' },
          }),
        ]}
        range={range}
      />
    );

    await user.click(screen.getByRole('button', { name: 'Analyze ErrorBurst on payments with Assistant' }));

    expect(openAssistant).toHaveBeenCalledTimes(1);
    expect(openAssistant).toHaveBeenCalledWith({
      origin: 'grafana/drilldown-home/recommendation',
      prompt:
        'Analyze the insight "ErrorBurst" for entity payments (Service). Focus on its health, assertions, and related issues. Restrict the analysis to the selected window from the attached context.',
      context: expect.any(Array),
    });
  });

  describe('paging', () => {
    const five = [1, 2, 3, 4, 5].map((id) =>
      recommendation({ id, entity: { id, name: `service-${id}` }, insight: { name: `Insight${id}` } })
    );
    // The pager is a list too, so the rows are the items of the unordered one.
    const rows = () => screen.getAllByRole('listitem').filter((item) => item.parentElement?.tagName === 'UL');
    const titles = () => rows().map((item) => item.textContent?.match(/Insight\d/)?.[0]);

    it('shows three recommendations a page and moves between pages', async () => {
      const user = userEvent.setup();
      render(<RecommendationsSection recommendations={five} range={range} />);

      expect(titles()).toEqual(['Insight1', 'Insight2', 'Insight3']);

      await user.click(screen.getByRole('button', { name: '2' }));
      expect(titles()).toEqual(['Insight4', 'Insight5']);

      await user.click(screen.getByRole('button', { name: 'previous page' }));
      expect(titles()).toEqual(['Insight1', 'Insight2', 'Insight3']);

      await user.click(screen.getByRole('button', { name: 'next page' }));
      expect(titles()).toEqual(['Insight4', 'Insight5']);
    });

    it('counts every service, not only those on the page', () => {
      render(<RecommendationsSection recommendations={five} range={range} />);

      expect(screen.getByText('5 services')).toBeInTheDocument();
    });

    it('opens the Assistant on the recommendation of the page that is showing', async () => {
      const user = userEvent.setup();
      render(<RecommendationsSection recommendations={five} range={range} />);

      await user.click(screen.getByRole('button', { name: '2' }));
      await user.click(screen.getByRole('button', { name: 'Analyze Insight5 on service-5 with Assistant' }));

      expect(openAssistant).toHaveBeenCalledTimes(1);
      expect(openAssistant).toHaveBeenCalledWith(
        expect.objectContaining({
          prompt: expect.stringContaining('"Insight5" for entity service-5'),
        })
      );
    });

    it('shows no pager for three recommendations or fewer', () => {
      render(<RecommendationsSection recommendations={five.slice(0, 3)} range={range} />);

      expect(screen.getAllByRole('listitem')).toHaveLength(3);
      expect(screen.queryByRole('navigation')).not.toBeInTheDocument();
    });

    it('falls back to the last page when the list shrinks under the page being read', async () => {
      const user = userEvent.setup();
      const { rerender } = render(<RecommendationsSection recommendations={five} range={range} />);
      await user.click(screen.getByRole('button', { name: '2' }));

      rerender(<RecommendationsSection recommendations={five.slice(0, 2)} range={range} />);

      expect(titles()).toEqual(['Insight1', 'Insight2']);
    });

    it('gives each row its own gradient, so one icon does not paint another', () => {
      const { container } = render(<RecommendationsSection recommendations={five} range={range} />);

      const ids = [...container.querySelectorAll('[id^="drilldown-assistant-gradient-"]')].map((node) => node.id);
      expect(ids).toHaveLength(3);
      expect(new Set(ids).size).toBe(3);
    });
  });

  it('says so when no service has an insight', () => {
    render(<RecommendationsSection recommendations={[]} range={range} />);

    expect(screen.getByText('No service has an insight to look at right now.')).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    expect(screen.queryByRole('navigation')).not.toBeInTheDocument();
    expect(screen.getByText('0 services')).toBeInTheDocument();
  });
});
