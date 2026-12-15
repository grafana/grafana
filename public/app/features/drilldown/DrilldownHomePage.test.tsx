import userEvent from '@testing-library/user-event';
import { act, render, screen } from 'test/test-utils';

import { createAssistantContextItem, useAssistant } from '@grafana/assistant';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';

import { DrilldownHomePage } from './DrilldownHomePage';
import { useDataSourceChoices } from './datasources/useDataSourceChoices';
import { useHomeGates } from './gates/useHomeGates';
import { type KgEntity } from './kg/kgTypes';
import { type ServiceListState, useServiceList } from './services/useServiceList';
import { useSignalTargets } from './telemetry/useSignalTargets';

jest.mock('app/core/components/Page/Page', () => {
  const Page = ({
    children,
    renderTitle,
  }: {
    children: React.ReactNode;
    renderTitle?: (title: string) => React.ReactNode;
  }) => (
    <div>
      {renderTitle?.('Drilldown')}
      {children}
    </div>
  );
  Page.Contents = ({ children }: { children: React.ReactNode }) => <div>{children}</div>;
  return { Page };
});

jest.mock('app/core/components/NavLandingPage/NavLandingPage', () => ({
  NavLandingPage: ({ navId }: { navId: string }) => <div>Landing page for {navId}</div>,
}));

jest.mock('@grafana/assistant', () => ({
  ...jest.requireActual('@grafana/assistant'),
  useAssistant: jest.fn(),
}));

jest.mock('./datasources/DataSourcesButton', () => ({
  renderDrilldownTitle: (title: string, knowledgeGraph: boolean) => (
    <button>
      Data sources for {title} {knowledgeGraph ? 'with' : 'without'} the Knowledge Graph
    </button>
  ),
}));
jest.mock('./datasources/useDataSourceChoices', () => ({ useDataSourceChoices: jest.fn() }));
jest.mock('./gates/useHomeGates', () => ({ useHomeGates: jest.fn() }));
jest.mock('./fallback/FallbackRecommendations', () => ({
  FallbackRecommendations: () => <section data-testid="fallback-recommendations" />,
}));
jest.mock('./fallback/FallbackServices', () => ({
  FallbackServices: ({ range }: { range: { startMs: number; endMs: number } }) => (
    <div data-testid="fallback-services">{`fallback services from ${range.startMs} to ${range.endMs}`}</div>
  ),
}));
jest.mock('./services/useServiceList', () => ({ useServiceList: jest.fn() }));
jest.mock('./telemetry/useSignalTargets', () => ({ useSignalTargets: jest.fn() }));
jest.mock('./scope/ScopeFilter', () => ({
  ScopeFilter: ({ onChange }: { onChange: (scope: { cluster: string; namespace: string }) => void }) => (
    <button onClick={() => onChange({ cluster: 'prod', namespace: 'shop' })}>pick scope</button>
  ),
}));
jest.mock('./services/ServiceCard', () => ({
  ServiceCard: ({ name, lastSearched, onUnpin }: { name: string; lastSearched?: boolean; onUnpin?: () => void }) => (
    <div data-testid="card">
      {name}
      {lastSearched && onUnpin && <button onClick={onUnpin}>Unpin {name}</button>}
    </div>
  ),
}));

const choicesMock = jest.mocked(useDataSourceChoices);
const gatesMock = jest.mocked(useHomeGates);
const listMock = jest.mocked(useServiceList);
const targetsMock = jest.mocked(useSignalTargets);
const assistantMock = jest.mocked(useAssistant);

const search = jest.fn();
const clearSearch = jest.fn();
const unpin = jest.fn();
const openAssistant = jest.fn();

function entity(id: number, name: string, overrides: Partial<KgEntity> = {}): KgEntity {
  return { id, name, type: 'Service', env: 'prod', properties: {}, insights: [], ...overrides };
}

const critical = entity(1, 'banking', {
  severity: 'critical',
  insights: [{ name: 'HighLatency', severity: 'critical' }],
});
const warning = entity(2, 'payments', { severity: 'warning', insights: [{ name: 'ErrorBurst', severity: 'warning' }] });
const quiet = entity(3, 'ledger');
const extra = [4, 5, 6].map((id) => entity(id, `svc-${id}`, { insights: [{ name: `I${id}`, severity: 'info' }] }));

const ready = (overrides: Partial<Extract<ServiceListState, { status: 'ready' }>> = {}): ServiceListState => ({
  status: 'ready',
  entities: [critical, warning, quiet],
  allEntities: [critical, warning, quiet, ...extra],
  capped: false,
  complete: true,
  ...overrides,
});

function setup(list: ServiceListState = ready()) {
  gatesMock.mockReturnValue({ status: 'ready', kgDatasourceUid: 'kg-1' });
  listMock.mockReturnValue({ state: list, search, clearSearch, unpin });
  targetsMock.mockReturnValue({ status: 'loading' });
  return render(<DrilldownHomePage />);
}

const headings = () => screen.getAllByRole('heading', { level: 2 }).map((heading) => heading.textContent);

describe('DrilldownHomePage', () => {
  beforeEach(() => {
    setTestFlags({ [FlagKeys.GrafanaDrilldownFrontDoor]: true });
    jest.spyOn(Date, 'now').mockReturnValue(1_700_000_045_000);
    for (const mock of [gatesMock, listMock, targetsMock, choicesMock, search, clearSearch, unpin, openAssistant]) {
      mock.mockReset();
    }
    choicesMock.mockReturnValue({});
    assistantMock.mockReturnValue({
      isAvailable: true,
      isLoading: false,
      openAssistant,
      closeAssistant: jest.fn(),
      toggleAssistant: jest.fn(),
    } as unknown as ReturnType<typeof useAssistant>);
  });

  afterEach(async () => {
    await act(async () => setTestFlags({}));
    jest.restoreAllMocks();
  });

  it('shows the landing page and looks nothing up while the flag is off', async () => {
    await act(async () => setTestFlags({ [FlagKeys.GrafanaDrilldownFrontDoor]: false }));
    setup();

    expect(screen.getByText('Landing page for drilldown')).toBeInTheDocument();
    expect(gatesMock).not.toHaveBeenCalled();
    expect(listMock).not.toHaveBeenCalled();
    expect(screen.queryByRole('heading', { level: 2 })).not.toBeInTheDocument();
  });

  it('shows the home page, not the landing page, while the flag is on', () => {
    setup();

    expect(screen.queryByText('Landing page for drilldown')).not.toBeInTheDocument();
    expect(gatesMock).toHaveBeenCalled();
  });

  it('puts the Data sources button in the page title, told that the Knowledge Graph is there once the gates are ready', () => {
    setup();
    expect(
      screen.getByRole('button', { name: 'Data sources for Drilldown with the Knowledge Graph' })
    ).toBeInTheDocument();
  });

  it.each([{ status: 'loading' as const }, { status: 'unavailable' as const }])(
    'still has the Data sources button while the gates are $status, told that there is no Knowledge Graph',
    (gates) => {
      gatesMock.mockReturnValue(gates);

      render(<DrilldownHomePage />);

      expect(
        screen.getByRole('button', { name: 'Data sources for Drilldown without the Knowledge Graph' })
      ).toBeInTheDocument();
    }
  );

  it('gives the signal targets the data sources the URL names', () => {
    choicesMock.mockReturnValue({ logs: 'loki-9' });

    setup();

    expect(targetsMock).toHaveBeenLastCalledWith('kg-1', expect.any(Array), { logs: 'loki-9' }, {});
  });

  it('shows only the signal tiles while the gates are loading, and never calls the Knowledge Graph', () => {
    gatesMock.mockReturnValue({ status: 'loading' });

    render(<DrilldownHomePage />);

    expect(headings()).toEqual(['Start from a signal']);
    expect(screen.queryByTestId('fallback-services')).not.toBeInTheDocument();
    expect(listMock).not.toHaveBeenCalled();
    expect(targetsMock).not.toHaveBeenCalled();
  });

  it('shows the signal tiles and the services of the data sources without the Knowledge Graph, and never calls it', () => {
    gatesMock.mockReturnValue({ status: 'unavailable' });

    render(<DrilldownHomePage />);

    expect(headings()).toEqual(['Start from a signal']);
    expect(screen.getByTestId('fallback-recommendations')).toBeInTheDocument();
    // One window for the page: the hour before it opened, rounded to the minute.
    expect(screen.getByTestId('fallback-services')).toHaveTextContent(
      'fallback services from 1699996440000 to 1700000040000'
    );
    expect(listMock).not.toHaveBeenCalled();
    expect(targetsMock).not.toHaveBeenCalled();
  });

  it('shows the Knowledge Graph services, and not the data source services, when the gates are ready', () => {
    setup();

    expect(screen.queryByTestId('fallback-services')).not.toBeInTheDocument();
    expect(screen.queryByTestId('fallback-recommendations')).not.toBeInTheDocument();
  });

  it('orders the sections Recommendations, Start from a signal, Your services when the gates are ready', () => {
    setup();

    expect(headings()).toEqual(['Recommendations', 'Start from a signal', 'Your services']);
  });

  it('derives three recommendations from every searched service, not only the listed ones', () => {
    setup();

    const cards = screen.getAllByRole('listitem');
    expect(cards.map((card) => card.textContent)).toEqual([
      expect.stringContaining('HighLatency'),
      expect.stringContaining('ErrorBurst'),
      expect.stringContaining('I4'),
    ]);
  });

  it('opens the Assistant with the listed services when the user asks a question', async () => {
    const user = userEvent.setup();
    setup();

    await user.type(screen.getByRole('textbox', { name: 'Ask the Assistant' }), 'Why?{Enter}');

    expect(openAssistant).toHaveBeenCalledWith(
      expect.objectContaining({ prompt: 'Why?', origin: 'grafana/drilldown-home/ask', autoSend: true })
    );
  });

  it('counts every searched service for the Assistant and lists only the ones the page shows', async () => {
    jest.mocked(createAssistantContextItem).mockImplementation((type, params) => ({ type, params }) as never);
    const user = userEvent.setup();
    setup();

    await user.type(screen.getByRole('textbox', { name: 'Ask the Assistant' }), 'Why?{Enter}');

    const [request] = openAssistant.mock.calls[0];
    const snapshot = request.context[0].params.data;
    expect(snapshot.totalServices).toBe(6);
    expect(snapshot.criticalServices).toBe(1);
    expect(snapshot.warningServices).toBe(1);
    expect(snapshot.topServices.map((service: { name: string }) => service.name)).toEqual([
      'banking',
      'payments',
      'ledger',
    ]);
  });

  it('gives the list and the signal targets one window, the hour before the page opened rounded to the minute', () => {
    setup();

    const window = { startMs: 1_699_996_440_000, endMs: 1_700_000_040_000 };
    expect(listMock).toHaveBeenCalledWith({ kgDatasourceUid: 'kg-1', range: window, scope: {} });
    expect(targetsMock).toHaveBeenCalledWith('kg-1', [critical, warning, quiet], {}, {});
  });

  it('gives the chosen cluster and namespace to the list and to the signal targets', async () => {
    const user = userEvent.setup();
    setup();

    await user.click(screen.getByRole('button', { name: 'pick scope' }));

    const scope = { cluster: 'prod', namespace: 'shop' };
    expect(listMock).toHaveBeenLastCalledWith(expect.objectContaining({ scope }));
    expect(targetsMock).toHaveBeenLastCalledWith('kg-1', expect.any(Array), {}, scope);
  });

  it('asks for no signal targets until the list is ready', () => {
    setup({ status: 'loading' });

    expect(targetsMock).toHaveBeenCalledWith('kg-1', [], {}, {});
  });

  it('shows no recommendations or question box while the list loads or after it fails, and keeps the tiles and the services section', () => {
    const { unmount } = setup({ status: 'loading' });
    expect(headings()).toEqual(['Start from a signal', 'Your services']);
    expect(screen.queryByRole('textbox', { name: 'Ask the Assistant' })).not.toBeInTheDocument();
    unmount();

    setup({ status: 'error', message: 'kg down' });
    expect(headings()).toEqual(['Start from a signal', 'Your services']);
    expect(screen.getByText('kg down')).toBeInTheDocument();
  });

  it('shows the recommendations and the services, with no question box or Analyze button, when the Assistant is unavailable', () => {
    assistantMock.mockReturnValue({ isAvailable: false, isLoading: false } as unknown as ReturnType<
      typeof useAssistant
    >);

    setup();

    expect(headings()).toEqual(['Recommendations', 'Start from a signal', 'Your services']);
    expect(screen.queryByRole('textbox', { name: 'Ask the Assistant' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /with Assistant$/ })).not.toBeInTheDocument();
  });

  it('passes the search and clear handlers of the list to the services section', async () => {
    const user = userEvent.setup();
    setup(ready({ searchedName: 'banking', lastSearchedId: 1 }));

    await user.type(screen.getByRole('textbox', { name: 'Search for a service by name' }), 'payments{Enter}');
    await user.click(screen.getByRole('button', { name: 'Clear the search' }));

    expect(search).toHaveBeenCalledWith('payments');
    expect(clearSearch).toHaveBeenCalledTimes(1);
  });

  it('passes the unpin handler of the list to the last searched service', async () => {
    const user = userEvent.setup();
    const notConfigured = { status: 'not-configured' } as const;
    gatesMock.mockReturnValue({ status: 'ready', kgDatasourceUid: 'kg-1' });
    listMock.mockReturnValue({ state: ready({ lastSearchedId: 1 }), search, clearSearch, unpin });
    targetsMock.mockReturnValue({
      status: 'ready',
      targets: new Map([
        [1, { trace: notConfigured, metric: notConfigured, log: notConfigured, profile: notConfigured }],
      ]),
    });
    render(<DrilldownHomePage />);

    await user.click(screen.getByRole('button', { name: 'Unpin banking' }));

    expect(unpin).toHaveBeenCalledTimes(1);
  });
});
