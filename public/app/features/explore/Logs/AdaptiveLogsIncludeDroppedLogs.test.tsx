import { act, render, screen } from 'test/test-utils';

import { LoadingState } from '@grafana/data';
import { usePluginComponent } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { LogsSortOrder } from '@grafana/schema';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { createLogLine, createLogRow } from 'app/features/logs/components/mocks/logRow';

import { AdaptiveLogsIncludeDroppedLogs } from './AdaptiveLogsIncludeDroppedLogs';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  usePluginComponent: jest.fn(),
}));

const usePluginComponentMock = jest.mocked(usePluginComponent);

const receivedProps = jest.fn();
function PluginComponent(props: object) {
  receivedProps(props);
  return <div>Include dropped logs</div>;
}

function mockPluginComponent(result: { component: typeof PluginComponent | null; isLoading: boolean }) {
  usePluginComponentMock.mockReturnValue(result as unknown as ReturnType<typeof usePluginComponent>);
}

const props = {
  includeAdditionalLogs: jest.fn(),
  logs: [createLogLine({ uid: 'log-1' })],
  logsLoadingState: LoadingState.Streaming,
  queries: [{ refId: 'A' }],
  renderedLogsWindow: {
    startRowIndex: 0,
    endRowIndex: 0,
    logsSortOrder: LogsSortOrder.Descending,
    logs: [createLogLine({ uid: 'log-1' })],
  },
};

describe('AdaptiveLogsIncludeDroppedLogs', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    setTestFlags({ [FlagKeys.AdaptivelogsEnableTimeMachine]: true });
  });

  afterEach(() => {
    act(() => {
      setTestFlags({});
    });
  });

  it('renders nothing when the adaptivelogs.enableTimeMachine flag is disabled', () => {
    setTestFlags({ [FlagKeys.AdaptivelogsEnableTimeMachine]: false });
    mockPluginComponent({ component: PluginComponent, isLoading: false });

    const { container } = render(<AdaptiveLogsIncludeDroppedLogs {...props} />);

    expect(container).toBeEmptyDOMElement();
    expect(receivedProps).not.toHaveBeenCalled();
    expect(usePluginComponentMock).not.toHaveBeenCalled();
  });

  it('renders the plugin component with all props passed through when everything is present', () => {
    mockPluginComponent({ component: PluginComponent, isLoading: false });

    render(<AdaptiveLogsIncludeDroppedLogs {...props} />);

    expect(screen.getByText('Include dropped logs')).toBeInTheDocument();
    expect(receivedProps).toHaveBeenLastCalledWith(props);
    expect(usePluginComponentMock).toHaveBeenCalledWith('grafana-adaptivelogs-app/include-dropped-logs/v1');
  });

  it('renders nothing while the plugin component is loading', () => {
    mockPluginComponent({ component: PluginComponent, isLoading: true });

    const { container } = render(<AdaptiveLogsIncludeDroppedLogs {...props} />);

    expect(container).toBeEmptyDOMElement();
    expect(receivedProps).not.toHaveBeenCalled();
  });

  it('renders nothing when the plugin does not expose the component', () => {
    mockPluginComponent({ component: null, isLoading: false });

    const { container } = render(<AdaptiveLogsIncludeDroppedLogs {...props} />);

    expect(container).toBeEmptyDOMElement();
  });

  it('renders nothing when renderedLogsWindow.logs is longer than logs (stale window backstop)', () => {
    mockPluginComponent({ component: PluginComponent, isLoading: false });

    const { container } = render(<AdaptiveLogsIncludeDroppedLogs {...props} logs={[]} />);

    expect(container).toBeEmptyDOMElement();
    expect(receivedProps).not.toHaveBeenCalled();
  });

  it.each([
    { desc: 'missing', queries: undefined },
    { desc: 'empty', queries: [] },
  ])('renders nothing when queries is $desc', ({ queries }) => {
    mockPluginComponent({ component: PluginComponent, isLoading: false });

    const { container } = render(<AdaptiveLogsIncludeDroppedLogs {...props} queries={queries} />);

    expect(container).toBeEmptyDOMElement();
    expect(receivedProps).not.toHaveBeenCalled();
  });

  it.each([
    { desc: 'renderedLogsWindow is missing', override: { renderedLogsWindow: undefined } },
    { desc: 'includeAdditionalLogs is missing', override: { includeAdditionalLogs: undefined } },
    {
      desc: 'logs is empty',
      override: { logs: [], renderedLogsWindow: { ...props.renderedLogsWindow, logs: [] } },
    },
    {
      desc: 'renderedLogsWindow.logs is empty',
      override: { renderedLogsWindow: { ...props.renderedLogsWindow, logs: [] } },
    },
    {
      desc: 'logs is non-empty but renderedLogsWindow.logs is empty',
      override: { logs: props.logs, renderedLogsWindow: { ...props.renderedLogsWindow, logs: [] } },
    },
  ])('renders the plugin component when $desc', ({ override }) => {
    mockPluginComponent({ component: PluginComponent, isLoading: false });

    render(<AdaptiveLogsIncludeDroppedLogs {...props} {...override} />);

    expect(screen.getByText('Include dropped logs')).toBeInTheDocument();
    expect(receivedProps).toHaveBeenLastCalledWith({ ...props, ...override });
  });
});
