import { OpenFeatureProvider } from '@openfeature/react-sdk';
import { render, screen } from '@testing-library/react';
import { TestProvider } from 'test/helpers/TestProvider';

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

let observedButtonRowWidth = 0;

class MockResizeObserver implements ResizeObserver {
  constructor(private callback: ResizeObserverCallback) {}

  observe(target: Element) {
    this.callback(
      [
        {
          target,
          contentRect: {
            x: 0,
            y: 0,
            top: 0,
            left: 0,
            bottom: 500,
            right: observedButtonRowWidth,
            width: observedButtonRowWidth,
            height: 500,
          },
          contentBoxSize: [{ inlineSize: observedButtonRowWidth, blockSize: 500 }],
        } as unknown as ResizeObserverEntry,
      ],
      this
    );
  }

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

const setup = (containerWidth: number) => {
  const store = configureStore({
    explore: {
      ...initialExploreState,
      panes: {
        left: makeExplorePaneState({ containerWidth }),
      },
    },
  });

  return render(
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
};

describe('ExploreToolbar', () => {
  it('collapses the time controls when the button row is too narrow even if the results area is wide', async () => {
    observedButtonRowWidth = 900;
    setup(2000);

    expect(await screen.findByText('compact-time-controls')).toBeInTheDocument();
  });

  it('expands the time controls when the button row is wide enough', async () => {
    observedButtonRowWidth = 1300;
    setup(900);

    expect(await screen.findByText('expanded-time-controls')).toBeInTheDocument();
  });
});
