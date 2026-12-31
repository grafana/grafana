import { OpenFeatureProvider } from '@openfeature/react-sdk';
import { act, render, screen } from '@testing-library/react';
import { TestProvider } from 'test/helpers/TestProvider';

import { selectors } from '@grafana/e2e-selectors';
import { getTestFeatureFlagClient } from '@grafana/test-utils/unstable';
import { configureStore } from 'app/store/configureStore';

import { ExploreToolbar } from './ExploreToolbar';
import { initialExploreState } from './state/main';
import { makeExplorePaneState } from './state/utils';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  config: {
    ...jest.requireActual('@grafana/runtime').config,
  },
  getDataSourceSrv: () => ({
    get: () => Promise.resolve({}),
    getList: () => [],
    getInstanceSettings: () => undefined,
  }),
}));

jest.mock('./extensions/ToolbarExtensionPoint', () => ({
  ToolbarExtensionPoint: () => null,
}));

jest.mock('./ExploreTimeControls', () => ({
  ExploreTimeControls: ({ hideText }: { hideText?: boolean }) => (
    <span>{hideText ? 'compact-time-controls' : 'expanded-time-controls'}</span>
  ),
}));

let resizeObserverCallbacks: Array<() => void> = [];

class MockResizeObserver implements ResizeObserver {
  constructor(private callback: ResizeObserverCallback) {
    resizeObserverCallbacks.push(() => this.callback([], this));
  }

  observe() {}

  unobserve() {}

  disconnect() {}
}

const originalResizeObserver = global.ResizeObserver;

beforeAll(() => {
  global.ResizeObserver = MockResizeObserver;
});

afterAll(() => {
  global.ResizeObserver = originalResizeObserver;
});

beforeEach(() => {
  resizeObserverCallbacks = [];
});

const setup = (containerWidth: number) => {
  const store = configureStore({
    explore: {
      ...initialExploreState,
      panes: {
        left: makeExplorePaneState({ containerWidth }),
      },
    },
  });

  const view = render(
    <TestProvider store={store}>
      <OpenFeatureProvider client={getTestFeatureFlagClient()}>
        <ExploreToolbar
          exploreId="left"
          onChangeTime={jest.fn()}
          onContentOutlineToogle={jest.fn()}
          isContentOutlineOpen={false}
        />
      </OpenFeatureProvider>
    </TestProvider>
  );

  return {
    ...view,
    setButtonRowWidth: (width: number) => {
      const buttonRow = view.getByTestId(selectors.pages.Explore.toolbar.bar).lastElementChild;
      expect(buttonRow).toBeInTheDocument();
      Object.defineProperty(buttonRow, 'clientWidth', { configurable: true, get: () => width });
      act(() => {
        resizeObserverCallbacks.forEach((callback) => callback());
      });
    },
  };
};

describe('ExploreToolbar', () => {
  it('collapses the time controls when the button row is too narrow even if the results area is wide', async () => {
    const { setButtonRowWidth } = setup(2000);
    setButtonRowWidth(900);

    expect(await screen.findByText('compact-time-controls')).toBeInTheDocument();
  });

  it('expands the time controls when the button row is wide enough', async () => {
    const { setButtonRowWidth } = setup(900);
    setButtonRowWidth(1300);

    expect(await screen.findByText('expanded-time-controls')).toBeInTheDocument();
  });
});
