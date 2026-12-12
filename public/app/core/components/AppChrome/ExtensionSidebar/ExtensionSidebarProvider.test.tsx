import { OpenFeatureProvider } from '@openfeature/react-sdk';
import { render as rtlRender, screen, act, waitFor } from '@testing-library/react';
import { type ReactElement, type ReactNode, useEffect } from 'react';
import { useAsync } from 'react-use';

import { store, EventBusSrv, type EventBus, type ExtensionInfo } from '@grafana/data';
import { getAppEvents, setAppEvents, locationService, reportInteraction } from '@grafana/runtime';
import { getTestFeatureFlagClient, setTestFlags } from '@grafana/test-utils/unstable';
import { OpenExtensionSidebarEvent, CloseExtensionSidebarEvent, ToggleExtensionSidebarEvent } from 'app/types/events';

import { ExtensionSidebarContextProvider, useExtensionSidebarContext } from './ExtensionSidebarProvider';
import {
  type FloatingExtensionSidebarHeightOptions,
  holdFloatingExtensionSidebar,
  isFloatingExtensionSidebarHeld,
  onExtensionSidebarClosed,
  resetExtensionSidebarPresentationForTests,
  setAutomaticExtensionSidebarDockSide,
  setExtensionSidebarFloatingOverride,
  setExtensionSidebarDockSide,
  setExtensionSidebarPlacement,
  setExtensionSidebarPresentation,
  setFloatingExtensionSidebarHeightOptions,
} from './extensionSidebarLayout';
import {
  EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY,
  EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY,
  getComponentIdFromComponentMeta,
  getComponentMetaFromComponentId,
} from './extensionSidebarUtils';

// The provider reads its feature flag through OpenFeature, which the app provides above it.
const FlagsWrapper = ({ children }: { children: ReactNode }) => (
  <OpenFeatureProvider client={getTestFeatureFlagClient()}>{children}</OpenFeatureProvider>
);
const render = (ui: ReactElement) => rtlRender(ui, { wrapper: FlagsWrapper });

const mockComponent = {
  title: 'Test Component',
  description: 'Test Description',
  targets: [],
} as ExtensionInfo;

const mockDifferentComponent = {
  title: 'Different Component',
  description: 'Different Description',
  targets: [],
} as ExtensionInfo;

const mockPluginMeta = {
  pluginId: 'grafana-assistant-app',
  addedComponents: [mockComponent, mockDifferentComponent],
  addedLinks: [],
};

const mockPathfinderMeta = {
  pluginId: 'grafana-pathfinder-app',
  addedComponents: [mockComponent],
  addedLinks: [],
};

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
  locationService: {
    getLocation: jest.fn().mockReturnValue({ pathname: '/test-path' }),
    getLocationObservable: jest.fn(),
  },
  usePluginLinks: jest.fn().mockImplementation(() => ({
    links: [
      {
        pluginId: mockPluginMeta.pluginId,
        title: mockComponent.title,
      },
      {
        pluginId: mockPathfinderMeta.pluginId,
        title: mockComponent.title,
      },
    ],
    isLoading: false,
  })),
}));

// Wide enough for two docked sidebars unless a test narrows it.
let mockWideWindow = true;
jest.mock('app/core/hooks/useMediaQueryMinWidth', () => ({
  useMediaQueryMinWidth: () => mockWideWindow,
}));

jest.mock('react-use', () => ({
  ...jest.requireActual('react-use'),
  useAsync: jest.fn(),
}));

describe('ExtensionSidebarProvider', () => {
  let subscribeSpy: jest.SpyInstance;
  let originalAppEvents: EventBus;
  let mockEventBus: EventBusSrv;
  let locationObservableMock: { callback: jest.Mock | null; subscribe: jest.Mock };
  const useAsyncMock = jest.mocked(useAsync);

  beforeEach(() => {
    jest.clearAllMocks();

    originalAppEvents = getAppEvents();

    mockEventBus = new EventBusSrv();
    subscribeSpy = jest.spyOn(mockEventBus, 'subscribe');

    setAppEvents(mockEventBus);

    useAsyncMock.mockReturnValue({ loading: false, value: new Map([[mockPluginMeta.pluginId, mockPluginMeta]]) });

    locationObservableMock = {
      subscribe: jest.fn((callback) => {
        locationObservableMock.callback = callback;
        return {
          unsubscribe: jest.fn(),
        };
      }),
      callback: null,
    };
    (locationService.getLocationObservable as jest.Mock).mockReturnValue(locationObservableMock);

    localStorage.clear();
  });

  afterEach(() => {
    setAppEvents(originalAppEvents);
    localStorage.clear();
  });

  const TestComponent = () => {
    const context = useExtensionSidebarContext();
    return (
      <div>
        <div data-testid="is-open">{context.isOpen.toString()}</div>
        <div data-testid="docked-component-id">{context.dockedComponentId || 'undefined'}</div>
        <div data-testid="available-components-size">{context.availableComponents.size}</div>
        <div data-testid="plugin-ids">{Array.from(context.availableComponents.keys()).join(', ')}</div>
      </div>
    );
  };

  it('should provide default context values', () => {
    render(
      <ExtensionSidebarContextProvider>
        <TestComponent />
      </ExtensionSidebarContextProvider>
    );

    expect(screen.getByTestId('is-open')).toHaveTextContent('false');
    expect(screen.getByTestId('docked-component-id')).toHaveTextContent('undefined');
    expect(screen.getByTestId('available-components-size')).toHaveTextContent('1');
  });

  it('should load docked component from storage if available', () => {
    const componentId = getComponentIdFromComponentMeta(mockPluginMeta.pluginId, mockComponent.title);
    store.set(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY, componentId);

    render(
      <ExtensionSidebarContextProvider>
        <TestComponent />
      </ExtensionSidebarContextProvider>
    );

    expect(screen.getByTestId('is-open')).toHaveTextContent('true');
    expect(screen.getByTestId('docked-component-id')).toHaveTextContent(componentId);
  });

  it('should update storage when docked component changes', () => {
    const componentId = getComponentIdFromComponentMeta(mockPluginMeta.pluginId, mockComponent.title);

    const TestComponentWithActions = () => {
      const context = useExtensionSidebarContext();
      return (
        <div>
          <button
            onClick={() => {
              context.setDockedComponentId(componentId);
            }}
          >
            Set Component
          </button>
          <button
            onClick={() => {
              context.setDockedComponentId(undefined);
            }}
          >
            Clear Component
          </button>
        </div>
      );
    };

    render(
      <ExtensionSidebarContextProvider>
        <TestComponentWithActions />
      </ExtensionSidebarContextProvider>
    );

    act(() => {
      screen.getByText('Set Component').click();
    });

    expect(store.get(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY)).toBe(componentId);

    act(() => {
      screen.getByText('Clear Component').click();
    });

    expect(store.exists(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY)).toBe(false);
  });

  it('should only include permitted plugins in available components', () => {
    const permittedPluginMeta = {
      pluginId: 'grafana-assistant-app',
      addedComponents: [mockComponent],
      addedLinks: [],
    };

    const prohibitedPluginMeta = {
      pluginId: 'disabled-plugin',
      addedComponents: [mockComponent],
      addedLinks: [],
    };

    useAsyncMock.mockReturnValue({
      loading: false,
      value: new Map([
        [permittedPluginMeta.pluginId, permittedPluginMeta],
        [prohibitedPluginMeta.pluginId, prohibitedPluginMeta],
      ]),
    });

    render(
      <ExtensionSidebarContextProvider>
        <TestComponent />
      </ExtensionSidebarContextProvider>
    );

    // Should only include the enabled plugin
    expect(screen.getByTestId('available-components-size')).toHaveTextContent('1');
    expect(screen.getByTestId('plugin-ids')).toHaveTextContent(permittedPluginMeta.pluginId);
  });

  it('should subscribe to OpenExtensionSidebarEvent and CloseExtensionSidebarEvent when feature is enabled', async () => {
    render(
      <ExtensionSidebarContextProvider>
        <TestComponent />
      </ExtensionSidebarContextProvider>
    );

    expect(subscribeSpy).toHaveBeenCalledWith(OpenExtensionSidebarEvent, expect.any(Function));
    expect(subscribeSpy).toHaveBeenCalledWith(CloseExtensionSidebarEvent, expect.any(Function));
  });

  it('should set dockedComponentId and props when receiving a valid OpenExtensionSidebarEvent', () => {
    const TestComponentWithProps = () => {
      const context = useExtensionSidebarContext();
      return (
        <div>
          <div data-testid="is-open">{context.isOpen.toString()}</div>
          <div data-testid="docked-component-id">{context.dockedComponentId || 'undefined'}</div>
          <div data-testid="props">{context.props ? JSON.stringify(context.props) : 'undefined'}</div>
        </div>
      );
    };

    render(
      <ExtensionSidebarContextProvider>
        <TestComponentWithProps />
      </ExtensionSidebarContextProvider>
    );

    expect(screen.getByTestId('is-open')).toHaveTextContent('false');
    expect(screen.getByTestId('props')).toHaveTextContent('undefined');

    expect(subscribeSpy).toHaveBeenCalledWith(OpenExtensionSidebarEvent, expect.any(Function));
    act(() => {
      // Get the event subscriber function
      const [[, subscriberFn]] = subscribeSpy.mock.calls;

      // Call it directly with the test event
      subscriberFn(
        new OpenExtensionSidebarEvent({
          pluginId: 'grafana-assistant-app',
          componentTitle: 'Test Component',
          props: { testProp: 'test value' },
        })
      );
    });

    expect(screen.getByTestId('is-open')).toHaveTextContent('true');
    expect(screen.getByTestId('props')).toHaveTextContent('{"testProp":"test value"}');
    const expectedComponentId = JSON.stringify({
      pluginId: 'grafana-assistant-app',
      componentTitle: 'Test Component',
    });
    expect(screen.getByTestId('docked-component-id')).toHaveTextContent(expectedComponentId);
  });

  it('should not open sidebar when receiving an OpenExtensionSidebarEvent with non-permitted plugin', () => {
    render(
      <ExtensionSidebarContextProvider>
        <TestComponent />
      </ExtensionSidebarContextProvider>
    );

    expect(screen.getByTestId('is-open')).toHaveTextContent('false');

    act(() => {
      // Get the event subscriber function
      const [[, subscriberFn]] = subscribeSpy.mock.calls;

      // Call it directly with the test event for a non-permitted plugin
      subscriberFn(
        new OpenExtensionSidebarEvent({
          pluginId: 'non-permitted-plugin',
          componentTitle: 'Test Component',
        })
      );
    });

    expect(screen.getByTestId('is-open')).toHaveTextContent('false');
  });

  it('should close sidebar when receiving a CloseExtensionSidebarEvent', () => {
    const componentId = getComponentIdFromComponentMeta(mockPluginMeta.pluginId, mockComponent.title);

    const TestComponentWithProps = () => {
      const context = useExtensionSidebarContext();
      return (
        <div>
          <div data-testid="is-open">{context.isOpen.toString()}</div>
          <div data-testid="docked-component-id">{context.dockedComponentId || 'undefined'}</div>
          <button onClick={() => context.setDockedComponentId(componentId)}>Open Sidebar</button>
        </div>
      );
    };

    render(
      <ExtensionSidebarContextProvider>
        <TestComponentWithProps />
      </ExtensionSidebarContextProvider>
    );

    // First open the sidebar manually
    act(() => {
      screen.getByText('Open Sidebar').click();
    });

    expect(screen.getByTestId('is-open')).toHaveTextContent('true');
    expect(screen.getByTestId('docked-component-id')).toHaveTextContent(componentId);

    // Now test the close event
    act(() => {
      // Find the CloseExtensionSidebarEvent subscriber
      const closeEventSubscriberCall = subscribeSpy.mock.calls.find((call) => call[0] === CloseExtensionSidebarEvent);

      expect(closeEventSubscriberCall).toBeDefined();
      const [, subscriberFn] = closeEventSubscriberCall!;

      // Call the close event handler
      subscriberFn(new CloseExtensionSidebarEvent());
    });

    expect(screen.getByTestId('is-open')).toHaveTextContent('false');
    expect(screen.getByTestId('docked-component-id')).toHaveTextContent('undefined');
  });

  it('should subscribe to ToggleExtensionSidebarEvent', () => {
    render(
      <ExtensionSidebarContextProvider>
        <TestComponent />
      </ExtensionSidebarContextProvider>
    );

    expect(subscribeSpy).toHaveBeenCalledWith(ToggleExtensionSidebarEvent, expect.any(Function));
  });

  it('should toggle sidebar when receiving ToggleExtensionSidebarEvent', () => {
    const TestComponentWithProps = () => {
      const context = useExtensionSidebarContext();
      return (
        <div>
          <div data-testid="is-open">{context.isOpen.toString()}</div>
          <div data-testid="docked-component-id">{context.dockedComponentId || 'undefined'}</div>
          <div data-testid="props">{context.props ? JSON.stringify(context.props) : 'undefined'}</div>
        </div>
      );
    };

    render(
      <ExtensionSidebarContextProvider>
        <TestComponentWithProps />
      </ExtensionSidebarContextProvider>
    );

    // Sidebar is closed
    expect(screen.getByTestId('is-open')).toHaveTextContent('false');

    // Toggle the sidebar to open it
    act(() => {
      // Call the toggle event handler
      const toggleEventSubscriberCall = subscribeSpy.mock.calls.find((call) => call[0] === ToggleExtensionSidebarEvent);
      expect(toggleEventSubscriberCall).toBeDefined();
      const [, subscriberFn] = toggleEventSubscriberCall!;

      subscriberFn(
        new ToggleExtensionSidebarEvent({
          pluginId: 'grafana-assistant-app',
          componentTitle: 'Test Component',
          props: { testProp: 'test value' },
        })
      );
    });

    // Sidebar is open
    expect(screen.getByTestId('is-open')).toHaveTextContent('true');
    expect(screen.getByTestId('props')).toHaveTextContent('{"testProp":"test value"}');
    const expectedComponentId = JSON.stringify({
      pluginId: 'grafana-assistant-app',
      componentTitle: 'Test Component',
    });
    expect(screen.getByTestId('docked-component-id')).toHaveTextContent(expectedComponentId);

    // Toggle the sidebar to close it
    act(() => {
      // Call the toggle event handler
      const toggleEventSubscriberCall = subscribeSpy.mock.calls
        .slice()
        .reverse()
        .find((call) => call[0] === ToggleExtensionSidebarEvent);
      expect(toggleEventSubscriberCall).toBeDefined();
      const [, subscriberFn] = toggleEventSubscriberCall!;

      subscriberFn(
        new ToggleExtensionSidebarEvent({
          pluginId: mockPluginMeta.pluginId,
          componentTitle: mockComponent.title,
        })
      );
    });

    expect(screen.getByTestId('is-open')).toHaveTextContent('false');
    expect(screen.getByTestId('docked-component-id')).toHaveTextContent('undefined');
  });

  it('should toggle to different component when receiving ToggleExtensionSidebarEvent for different component', () => {
    const componentId = getComponentIdFromComponentMeta(mockPluginMeta.pluginId, mockComponent.title);
    store.set(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY, componentId);

    const TestComponentWithProps = () => {
      const context = useExtensionSidebarContext();
      return (
        <div>
          <div data-testid="is-open">{context.isOpen.toString()}</div>
          <div data-testid="docked-component-id">{context.dockedComponentId || 'undefined'}</div>
          <button onClick={() => context.setDockedComponentId(componentId)}>Open Sidebar</button>
        </div>
      );
    };

    render(
      <ExtensionSidebarContextProvider>
        <TestComponentWithProps />
      </ExtensionSidebarContextProvider>
    );

    act(() => {
      // Find the ToggleExtensionSidebarEvent subscriber
      const toggleEventSubscriberCall = subscribeSpy.mock.calls
        .slice()
        .reverse()
        .find((call) => call[0] === ToggleExtensionSidebarEvent);
      expect(toggleEventSubscriberCall).toBeDefined();
      const [, subscriberFn] = toggleEventSubscriberCall!;

      // Call the toggle event handler with a different component
      subscriberFn(
        new ToggleExtensionSidebarEvent({
          pluginId: mockPluginMeta.pluginId,
          componentTitle: 'Different Component',
        })
      );
    });

    expect(screen.getByTestId('is-open')).toHaveTextContent('true');
    const expectedComponentId = JSON.stringify({
      pluginId: mockPluginMeta.pluginId,
      componentTitle: 'Different Component',
    });
    expect(screen.getByTestId('docked-component-id')).toHaveTextContent(expectedComponentId);
  });

  it('should unsubscribe from all event subscriptions on unmount', () => {
    const unsubscribeMocks = [jest.fn(), jest.fn(), jest.fn()];
    let callIndex = 0;

    subscribeSpy.mockImplementation(() => ({
      unsubscribe: unsubscribeMocks[callIndex++],
    }));

    const { unmount } = render(
      <ExtensionSidebarContextProvider>
        <TestComponent />
      </ExtensionSidebarContextProvider>
    );

    unmount();

    // All event subscriptions should be unsubscribed
    expect(unsubscribeMocks[0]).toHaveBeenCalled();
    expect(unsubscribeMocks[1]).toHaveBeenCalled();
    expect(unsubscribeMocks[2]).toHaveBeenCalled();
  });

  describe('bottom dock height', () => {
    const originalInnerHeight = window.innerHeight;
    const HeightComponent = () => <div data-testid="height">{useExtensionSidebarContext().extensionSidebarHeight}</div>;
    const resizeWindowTo = (height: number) => {
      Object.defineProperty(window, 'innerHeight', { value: height, configurable: true, writable: true });
      window.dispatchEvent(new Event('resize'));
    };

    afterEach(() => {
      Object.defineProperty(window, 'innerHeight', { value: originalInnerHeight, configurable: true, writable: true });
      window.localStorage.removeItem('grafana.navigation.extensionSidebarHeight');
    });

    it('keeps it at most half the window, as the window resizes', async () => {
      resizeWindowTo(1200);
      window.localStorage.setItem('grafana.navigation.extensionSidebarHeight', '600');
      render(
        <ExtensionSidebarContextProvider>
          <HeightComponent />
        </ExtensionSidebarContextProvider>
      );
      expect(screen.getByTestId('height')).toHaveTextContent('600');

      act(() => resizeWindowTo(700));

      await waitFor(() => expect(screen.getByTestId('height')).toHaveTextContent('350'));
    });
  });

  describe('floating height', () => {
    const FLOATING_HEIGHT_KEY = 'grafana.navigation.extensionSidebarFloatingHeight';
    const FloatingHeightComponent = () => {
      const { floatingExtensionSidebarHeight, setFloatingExtensionSidebarHeight } = useExtensionSidebarContext();
      return (
        <>
          <div data-testid="floating-height">{String(floatingExtensionSidebarHeight)}</div>
          <button onClick={() => setFloatingExtensionSidebarHeight(undefined)}>Reset</button>
        </>
      );
    };
    const renderFloatingHeight = () =>
      render(
        <ExtensionSidebarContextProvider>
          <FloatingHeightComponent />
        </ExtensionSidebarContextProvider>
      );

    afterEach(() => {
      window.localStorage.removeItem(FLOATING_HEIGHT_KEY);
      resetExtensionSidebarPresentationForTests();
    });

    it('applies the remembered height only while the extension lets core resize it, within its minimum', () => {
      window.localStorage.setItem(FLOATING_HEIGHT_KEY, '300');
      renderFloatingHeight();
      expect(screen.getByTestId('floating-height')).toHaveTextContent('undefined');

      act(() => setFloatingExtensionSidebarHeightOptions({ minHeight: 400 }));
      expect(screen.getByTestId('floating-height')).toHaveTextContent('400');

      act(() => setFloatingExtensionSidebarHeightOptions({ minHeight: 200 }));
      expect(screen.getByTestId('floating-height')).toHaveTextContent('300');

      act(() => setFloatingExtensionSidebarHeightOptions(null));
      expect(screen.getByTestId('floating-height')).toHaveTextContent('undefined');
    });

    it('keeps the remembered height inside the window', () => {
      // jsdom's window is 768px tall.
      window.localStorage.setItem(FLOATING_HEIGHT_KEY, '900');
      renderFloatingHeight();
      act(() => setFloatingExtensionSidebarHeightOptions({ minHeight: 400 }));
      expect(screen.getByTestId('floating-height')).toHaveTextContent('720');
    });

    it("forgets the remembered height to go back to the extension's own", () => {
      window.localStorage.setItem(FLOATING_HEIGHT_KEY, '500');
      renderFloatingHeight();
      act(() => setFloatingExtensionSidebarHeightOptions({ minHeight: 400 }));
      expect(screen.getByTestId('floating-height')).toHaveTextContent('500');

      act(() => screen.getByRole('button', { name: 'Reset' }).click());
      expect(screen.getByTestId('floating-height')).toHaveTextContent('undefined');
      expect(window.localStorage.getItem(FLOATING_HEIGHT_KEY)).toBeNull();
    });

    it('forgets the sizes when the sidebar closes or shows another extension, keeping the ones the next declares', () => {
      const declared: Record<string, FloatingExtensionSidebarHeightOptions | undefined> = {
        [mockComponent.title]: { minHeight: 400 },
        [mockDifferentComponent.title]: { minHeight: 300 },
      };
      // Declares as it mounts, as an extension calling setSizing from an effect does.
      const Extension = ({ title }: { title: string }) => {
        useEffect(() => {
          const options = declared[title];
          if (options) {
            setFloatingExtensionSidebarHeightOptions(options);
          }
        }, [title]);
        return null;
      };
      const Sidebar = () => {
        const { dockedComponentId, floatingHeightOptions } = useExtensionSidebarContext();
        const title = getComponentMetaFromComponentId(dockedComponentId ?? '')?.componentTitle;
        return (
          <>
            {title && <Extension key={title} title={title} />}
            <div data-testid="height-options">{JSON.stringify(floatingHeightOptions)}</div>
          </>
        );
      };
      render(
        <ExtensionSidebarContextProvider>
          <Sidebar />
        </ExtensionSidebarContextProvider>
      );
      const options = () => screen.getByTestId('height-options');
      const open = (title: string) =>
        act(() =>
          getAppEvents().publish(
            new OpenExtensionSidebarEvent({ pluginId: mockPluginMeta.pluginId, componentTitle: title })
          )
        );

      open(mockComponent.title);
      expect(options()).toHaveTextContent('{"minHeight":400}');

      open(mockDifferentComponent.title);
      expect(options()).toHaveTextContent('{"minHeight":300}');

      act(() => getAppEvents().publish(new CloseExtensionSidebarEvent()));
      expect(options()).toHaveTextContent('null');

      declared[mockDifferentComponent.title] = undefined;
      open(mockComponent.title);
      expect(options()).toHaveTextContent('{"minHeight":400}');
      open(mockDifferentComponent.title);
      expect(options()).toHaveTextContent('null');
    });
  });

  describe('presentation', () => {
    const FLOATING_FLAG = 'grafana.extensionSidebarFloating';
    const PLACEMENTS_FLAG = 'grafana.extensionSidebarPlacements';
    const PresentationComponent = () => (
      <div data-testid="presentation">{useExtensionSidebarContext().presentation}</div>
    );
    const renderPresentation = (pluginId = mockPluginMeta.pluginId) => {
      store.set(
        EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY,
        getComponentIdFromComponentMeta(pluginId, mockComponent.title)
      );
      render(
        <ExtensionSidebarContextProvider>
          <PresentationComponent />
        </ExtensionSidebarContextProvider>
      );
    };

    afterEach(async () => {
      resetExtensionSidebarPresentationForTests();
      await act(async () => {
        setTestFlags({});
      });
    });

    describe('held hidden by a page', () => {
      const componentId = () => getComponentIdFromComponentMeta(mockPluginMeta.pluginId, mockComponent.title);
      const HiddenComponent = () => {
        const context = useExtensionSidebarContext();
        return (
          <>
            <div data-testid="is-open">{context.isOpen.toString()}</div>
            <div data-testid="floating-hidden">{context.floatingHidden.toString()}</div>
          </>
        );
      };
      const renderOpen = async () => {
        await act(async () => {
          setTestFlags({ [FLOATING_FLAG]: true, [PLACEMENTS_FLAG]: true });
        });
        store.set(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY, componentId());
        render(
          <ExtensionSidebarContextProvider>
            <HiddenComponent />
          </ExtensionSidebarContextProvider>
        );
      };
      const latestSubscriber = (eventType: unknown) =>
        subscribeSpy.mock.calls.filter(([type]) => type === eventType).at(-1)![1];
      const payload = { pluginId: mockPluginMeta.pluginId, componentTitle: mockComponent.title };

      it('hides an open floating sidebar while held, and shows it again when released', async () => {
        await renderOpen();
        expect(screen.getByTestId('floating-hidden')).toHaveTextContent('false');

        let release = () => {};
        act(() => {
          release = holdFloatingExtensionSidebar();
        });
        expect(screen.getByTestId('floating-hidden')).toHaveTextContent('true');
        expect(screen.getByTestId('is-open')).toHaveTextContent('true');

        act(() => release());
        expect(screen.getByTestId('floating-hidden')).toHaveTextContent('false');
      });

      it('shows it on any request to open it', async () => {
        await renderOpen();
        act(() => {
          holdFloatingExtensionSidebar();
        });

        act(() => latestSubscriber(OpenExtensionSidebarEvent)(new OpenExtensionSidebarEvent(payload)));

        expect(screen.getByTestId('floating-hidden')).toHaveTextContent('false');
      });

      it('shows it on a toggle, instead of closing it unseen', async () => {
        await renderOpen();
        act(() => {
          holdFloatingExtensionSidebar();
        });

        act(() => latestSubscriber(ToggleExtensionSidebarEvent)(new ToggleExtensionSidebarEvent(payload)));

        expect(screen.getByTestId('is-open')).toHaveTextContent('true');
        expect(screen.getByTestId('floating-hidden')).toHaveTextContent('false');
      });

      it('reports the layout an open happens in, and no open or close for a layout switch alone', async () => {
        await renderOpen();
        const changes = () =>
          jest
            .mocked(reportInteraction)
            .mock.calls.filter(([name]) => name === 'grafana_extension_sidebar_changed')
            .map(([, properties]) => properties);
        expect(changes()).toEqual([expect.objectContaining({ opened: true, presentation: 'floating' })]);

        act(() => setExtensionSidebarPresentation('docked'));

        expect(changes()).toHaveLength(1);
      });

      it('never hides a docked sidebar', async () => {
        await renderOpen();
        act(() => setExtensionSidebarPresentation('docked'));
        act(() => {
          holdFloatingExtensionSidebar();
        });

        expect(screen.getByTestId('floating-hidden')).toHaveTextContent('false');
      });
    });

    it('starts floating and follows setExtensionSidebarPresentation while floating is allowed', async () => {
      await act(async () => {
        setTestFlags({ [FLOATING_FLAG]: true, [PLACEMENTS_FLAG]: true });
      });
      renderPresentation();
      expect(screen.getByTestId('presentation')).toHaveTextContent('floating');

      act(() => setExtensionSidebarPresentation('docked'));
      expect(screen.getByTestId('presentation')).toHaveTextContent('docked');

      act(() => setExtensionSidebarPresentation('floating'));
      expect(screen.getByTestId('presentation')).toHaveTextContent('floating');
    });

    it('docks a plugin that does not support floating, even when floating is requested', async () => {
      useAsyncMock.mockReturnValue({
        loading: false,
        value: new Map([
          [mockPluginMeta.pluginId, mockPluginMeta],
          [mockPathfinderMeta.pluginId, mockPathfinderMeta],
        ]),
      });
      await act(async () => {
        setTestFlags({ [FLOATING_FLAG]: true, [PLACEMENTS_FLAG]: true });
      });
      renderPresentation(mockPathfinderMeta.pluginId);

      act(() => setExtensionSidebarPresentation('floating'));

      expect(screen.getByTestId('presentation')).toHaveTextContent('docked');
      expect(reportInteraction).toHaveBeenCalledWith(
        'grafana_extension_sidebar_changed',
        expect.objectContaining({
          opened: true,
          pluginId: mockPathfinderMeta.pluginId,
          presentation: 'docked',
          placement: 'right',
        })
      );
    });

    it('stays docked when floating is requested with the flag off', () => {
      renderPresentation();

      act(() => setExtensionSidebarPresentation('floating'));

      expect(screen.getByTestId('presentation')).toHaveTextContent('docked');
    });

    it('floats while the override is on, with the flag off', () => {
      renderPresentation();

      act(() => setExtensionSidebarFloatingOverride(true));
      expect(screen.getByTestId('presentation')).toHaveTextContent('floating');

      act(() => setExtensionSidebarFloatingOverride(false));
      expect(screen.getByTestId('presentation')).toHaveTextContent('docked');
    });

    it("keeps another plugin docked while the Assistant's floating override is on", () => {
      useAsyncMock.mockReturnValue({
        loading: false,
        value: new Map([
          [mockPluginMeta.pluginId, mockPluginMeta],
          [mockPathfinderMeta.pluginId, mockPathfinderMeta],
        ]),
      });
      renderPresentation(mockPathfinderMeta.pluginId);

      act(() => setExtensionSidebarFloatingOverride(true));

      expect(screen.getByTestId('presentation')).toHaveTextContent('docked');
    });

    it('tells close listeners when the open sidebar closes or switches component, not when it opens', () => {
      const closed = jest.fn();
      const stop = onExtensionSidebarClosed(closed);
      renderPresentation();
      const open = (title: string) =>
        act(() =>
          getAppEvents().publish(
            new OpenExtensionSidebarEvent({ pluginId: mockPluginMeta.pluginId, componentTitle: title })
          )
        );

      open(mockComponent.title);
      expect(closed).not.toHaveBeenCalled();

      open(mockDifferentComponent.title);
      expect(closed).toHaveBeenCalledTimes(1);

      act(() => getAppEvents().publish(new CloseExtensionSidebarEvent()));
      expect(closed).toHaveBeenCalledTimes(2);
      stop();
    });

    it('docks a floating sidebar when the flag is turned off', async () => {
      await act(async () => {
        setTestFlags({ [FLOATING_FLAG]: true, [PLACEMENTS_FLAG]: true });
      });
      renderPresentation();
      act(() => setExtensionSidebarPresentation('floating'));
      expect(screen.getByTestId('presentation')).toHaveTextContent('floating');

      await act(async () => {
        setTestFlags({ [FLOATING_FLAG]: false });
      });

      expect(screen.getByTestId('presentation')).toHaveTextContent('docked');
    });

    it('docks on the side the user picked while the sidebar can float, and on the right otherwise', async () => {
      const DockSideComponent = () => <div data-testid="dock-side">{useExtensionSidebarContext().dockSide}</div>;
      await act(async () => {
        setTestFlags({ [FLOATING_FLAG]: true, [PLACEMENTS_FLAG]: true });
      });
      store.set(
        EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY,
        getComponentIdFromComponentMeta(mockPluginMeta.pluginId, mockComponent.title)
      );
      render(
        <ExtensionSidebarContextProvider>
          <DockSideComponent />
        </ExtensionSidebarContextProvider>
      );
      expect(screen.getByTestId('dock-side')).toHaveTextContent('right');

      act(() => setExtensionSidebarDockSide('left'));
      expect(screen.getByTestId('dock-side')).toHaveTextContent('left');

      await act(async () => {
        setTestFlags({ [FLOATING_FLAG]: false });
      });
      expect(screen.getByTestId('dock-side')).toHaveTextContent('right');
    });
  });

  it('should subscribe to location service observable', () => {
    render(
      <ExtensionSidebarContextProvider>
        <TestComponent />
      </ExtensionSidebarContextProvider>
    );

    expect(locationService.getLocationObservable).toHaveBeenCalled();
    expect(locationObservableMock.subscribe).toHaveBeenCalled();
  });

  it('should update current path when location changes', () => {
    const usePluginLinksMock = jest.fn().mockReturnValue({ links: [] });
    jest.requireMock('@grafana/runtime').usePluginLinks = usePluginLinksMock;

    render(
      <ExtensionSidebarContextProvider>
        <TestComponent />
      </ExtensionSidebarContextProvider>
    );

    expect(usePluginLinksMock).toHaveBeenCalledWith(
      expect.objectContaining({
        context: expect.objectContaining({
          path: '/test-path',
        }),
      })
    );

    act(() => {
      locationObservableMock.callback?.({ pathname: '/new-path' });
    });

    expect(usePluginLinksMock).toHaveBeenCalledWith(
      expect.objectContaining({
        context: expect.objectContaining({
          path: '/new-path',
        }),
      })
    );
  });

  it('should unsubscribe from location service on unmount', () => {
    const unsubscribeMock = jest.fn();
    locationObservableMock.subscribe.mockReturnValue({
      unsubscribe: unsubscribeMock,
    });

    const { unmount } = render(
      <ExtensionSidebarContextProvider>
        <TestComponent />
      </ExtensionSidebarContextProvider>
    );

    unmount();
    expect(unsubscribeMock).toHaveBeenCalled();
  });

  it('should not include plugins in available components when no links are returned', () => {
    jest.requireMock('@grafana/runtime').usePluginLinks.mockImplementation(() => ({
      links: [],
    }));

    useAsyncMock.mockReturnValue({ loading: false, value: new Map([[mockPluginMeta.pluginId, mockPluginMeta]]) });

    render(
      <ExtensionSidebarContextProvider>
        <TestComponent />
      </ExtensionSidebarContextProvider>
    );

    expect(screen.getByTestId('available-components-size')).toHaveTextContent('0');
  });

  describe('more than one open sidebar', () => {
    const ASSISTANT = mockPluginMeta.pluginId;
    const PATHFINDER = mockPathfinderMeta.pluginId;
    // A permitted plugin that can neither float nor choose its side, so it always docks on the right.
    const DASH = 'grafana-dash-app';
    const mockDashMeta = { pluginId: DASH, addedComponents: [mockComponent], addedLinks: [] };
    const SHORT_NAMES: Record<string, string> = {
      [ASSISTANT]: 'assistant',
      [PATHFINDER]: 'pathfinder',
      [DASH]: 'dash',
    };
    const FLAGS = {
      'grafana.extensionSidebarFloating': true,
      'grafana.extensionSidebarPlacements': true,
      'grafana.extensionSidebarMultiple': true,
    };
    const idOf = (pluginId: string) => getComponentIdFromComponentMeta(pluginId, mockComponent.title);

    /** Every open sidebar as `plugin:layout`, oldest first: `docked-left`, `floating`, and so on. */
    const SlotsComponent = () => {
      const { slots } = useExtensionSidebarContext();
      return (
        <div data-testid="slots">
          {slots
            .map((slot) => {
              const layout = slot.presentation === 'floating' ? 'floating' : `docked-${slot.dockSide}`;
              return `${SHORT_NAMES[slot.pluginId]}:${layout}`;
            })
            .join(',')}
        </div>
      );
    };
    const renderSlots = () =>
      render(
        <ExtensionSidebarContextProvider>
          <SlotsComponent />
        </ExtensionSidebarContextProvider>
      );
    const slots = () => screen.getByTestId('slots').textContent;
    const open = (pluginId: string) =>
      act(() =>
        getAppEvents().publish(new OpenExtensionSidebarEvent({ pluginId, componentTitle: mockComponent.title }))
      );

    beforeEach(async () => {
      resetExtensionSidebarPresentationForTests();
      mockWideWindow = true;
      // An earlier test swaps the links out; both plugins offer their component here.
      jest.requireMock('@grafana/runtime').usePluginLinks = jest.fn(() => ({
        links: [
          { pluginId: ASSISTANT, title: mockComponent.title },
          { pluginId: PATHFINDER, title: mockComponent.title },
          { pluginId: DASH, title: mockComponent.title },
        ],
        isLoading: false,
      }));
      useAsyncMock.mockReturnValue({
        loading: false,
        value: new Map([
          [mockPluginMeta.pluginId, mockPluginMeta],
          [mockPathfinderMeta.pluginId, mockPathfinderMeta],
          [DASH, mockDashMeta],
        ]),
      });
      await act(async () => {
        setTestFlags(FLAGS);
      });
      // The Assistant floats until the user docks it; these start with it docked.
      setExtensionSidebarPresentation('docked');
    });

    afterEach(async () => {
      resetExtensionSidebarPresentationForTests();
      await act(async () => {
        setTestFlags({});
      });
    });

    it('keeps two plugins open on different edges', () => {
      setExtensionSidebarDockSide('left');
      renderSlots();

      open(ASSISTANT);
      open(PATHFINDER);

      expect(slots()).toBe('assistant:docked-left,pathfinder:docked-right');
    });

    it('opens a plugin whose edge is held on the opposite one, rather than closing the other', () => {
      renderSlots();

      open(PATHFINDER);
      open(ASSISTANT);

      expect(slots()).toBe('pathfinder:docked-right,assistant:docked-left');
    });

    it('opens opposite even when the user picked the held edge for it before', () => {
      // A pick of the right, recorded as such by moving there from another side.
      setExtensionSidebarDockSide('left');
      setExtensionSidebarDockSide('right');
      renderSlots();

      open(PATHFINDER);
      open(ASSISTANT);

      expect(slots()).toBe('pathfinder:docked-right,assistant:docked-left');
    });

    it('docks a restored sidebar on its own edge when the one it opened beside is not restored', () => {
      const first = renderSlots();
      open(PATHFINDER);
      open(ASSISTANT);
      expect(slots()).toBe('pathfinder:docked-right,assistant:docked-left');
      first.unmount();
      // A reload that brings back the newest sidebar only.
      store.delete(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY);
      store.set(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY, idOf(ASSISTANT));

      renderSlots();

      expect(slots()).toBe('assistant:docked-right');
    });

    it('docks a restored sidebar on its own edge when the one it opened beside closes as unavailable', () => {
      const first = renderSlots();
      open(PATHFINDER);
      open(ASSISTANT);
      expect(slots()).toBe('pathfinder:docked-right,assistant:docked-left');
      first.unmount();

      // A reload brings back both while the plugin links load; then only the Assistant is offered.
      jest.requireMock('@grafana/runtime').usePluginLinks = jest.fn(() => ({ links: [], isLoading: true }));
      const tree = (
        <ExtensionSidebarContextProvider>
          <SlotsComponent />
        </ExtensionSidebarContextProvider>
      );
      const { rerender } = render(tree);
      expect(slots()).toBe('pathfinder:docked-right,assistant:docked-left');
      useAsyncMock.mockReturnValue({
        loading: false,
        value: new Map([[mockPluginMeta.pluginId, mockPluginMeta]]),
      });
      jest.requireMock('@grafana/runtime').usePluginLinks = jest.fn(() => ({
        links: [{ pluginId: ASSISTANT, title: mockComponent.title }],
        isLoading: false,
      }));
      rerender(tree);

      expect(slots()).toBe('assistant:docked-right');
    });

    it('closes a sidebar once its plugin stops offering it, and saves the one that stays', () => {
      const tree = (
        <ExtensionSidebarContextProvider>
          <SlotsComponent />
        </ExtensionSidebarContextProvider>
      );
      const { rerender } = render(tree);
      open(ASSISTANT);
      open(PATHFINDER);
      expect(slots()).toBe('assistant:docked-right,pathfinder:docked-left');
      expect(store.get(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY)).toBe(idOf(PATHFINDER));

      useAsyncMock.mockReturnValue({
        loading: false,
        value: new Map([[mockPluginMeta.pluginId, mockPluginMeta]]),
      });
      jest.requireMock('@grafana/runtime').usePluginLinks = jest.fn(() => ({
        links: [{ pluginId: ASSISTANT, title: mockComponent.title }],
        isLoading: false,
      }));
      rerender(tree);

      expect(slots()).toBe('assistant:docked-right');
      expect(store.get(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY)).toBe(idOf(ASSISTANT));
    });

    it('does not bring a sidebar back that closed because its plugin stopped offering it', () => {
      const tree = (
        <ExtensionSidebarContextProvider>
          <SlotsComponent />
        </ExtensionSidebarContextProvider>
      );
      const { rerender } = render(tree);
      open(PATHFINDER);
      const offerOnlyAssistant = () => {
        useAsyncMock.mockReturnValue({
          loading: false,
          value: new Map([[mockPluginMeta.pluginId, mockPluginMeta]]),
        });
        jest.requireMock('@grafana/runtime').usePluginLinks = jest.fn(() => ({
          links: [{ pluginId: ASSISTANT, title: mockComponent.title }],
          isLoading: false,
        }));
      };
      offerOnlyAssistant();
      rerender(tree);
      expect(slots()).toBe('');

      useAsyncMock.mockReturnValue({
        loading: false,
        value: new Map([
          [mockPluginMeta.pluginId, mockPluginMeta],
          [mockPathfinderMeta.pluginId, mockPathfinderMeta],
        ]),
      });
      jest.requireMock('@grafana/runtime').usePluginLinks = jest.fn(() => ({
        links: [
          { pluginId: ASSISTANT, title: mockComponent.title },
          { pluginId: PATHFINDER, title: mockComponent.title },
        ],
        isLoading: false,
      }));
      rerender(tree);

      expect(slots()).toBe('');
    });

    it('goes back to its own edge when it opens again with that edge free', () => {
      renderSlots();
      open(PATHFINDER);
      open(ASSISTANT);
      act(() => getAppEvents().publish(new CloseExtensionSidebarEvent({ pluginId: PATHFINDER })));
      act(() => getAppEvents().publish(new CloseExtensionSidebarEvent({ pluginId: ASSISTANT })));

      open(ASSISTANT);

      expect(slots()).toBe('assistant:docked-right');
    });

    it('closes the other sidebar when one is moved onto its edge, never the one that moved', () => {
      setExtensionSidebarDockSide('left');
      renderSlots();
      open(ASSISTANT);
      open(PATHFINDER);

      act(() => setExtensionSidebarPlacement('right', 'chat_menu', ASSISTANT));

      expect(slots()).toBe('assistant:docked-right');
    });

    it('counts a sidebar moved onto a free edge as the newest', () => {
      setExtensionSidebarDockSide('left');
      renderSlots();
      open(ASSISTANT);
      open(PATHFINDER);
      expect(slots()).toBe('assistant:docked-left,pathfinder:docked-right');

      act(() => setExtensionSidebarPlacement('bottom', 'chat_menu', ASSISTANT));

      expect(slots()).toBe('pathfinder:docked-right,assistant:docked-bottom');
    });

    it('counts a sidebar moved as the newest when the layout changes again in the same turn', () => {
      setExtensionSidebarDockSide('left');
      renderSlots();
      open(ASSISTANT);
      open(PATHFINDER);
      expect(slots()).toBe('assistant:docked-left,pathfinder:docked-right');

      act(() => {
        setExtensionSidebarPlacement('bottom', 'chat_menu', ASSISTANT);
        setAutomaticExtensionSidebarDockSide(PATHFINDER, 'right');
      });

      expect(slots()).toBe('pathfinder:docked-right,assistant:docked-bottom');
    });

    it('docks the Assistant onto a held edge as it ends the floating override, and closes the other', () => {
      setExtensionSidebarDockSide('left');
      renderSlots();
      act(() => setExtensionSidebarFloatingOverride(true));
      open(ASSISTANT);
      open(PATHFINDER);
      expect(slots()).toBe('assistant:floating,pathfinder:docked-right');

      // A new side, then the end of the override: two layout changes for one move.
      act(() => setExtensionSidebarPlacement('right', 'chat_menu', ASSISTANT));

      expect(slots()).toBe('assistant:docked-right');
    });

    it('docks the Assistant onto a held edge it already prefers as the override ends, and closes the other', () => {
      renderSlots();
      act(() => setExtensionSidebarFloatingOverride(true));
      open(ASSISTANT);
      open(PATHFINDER);
      expect(slots()).toBe('assistant:floating,pathfinder:docked-right');

      act(() => setExtensionSidebarPlacement('right', 'chat_menu', ASSISTANT));

      expect(slots()).toBe('assistant:docked-right');
    });

    it('never shows a sidebar that was just moved as older than the other one', () => {
      setExtensionSidebarDockSide('left');
      const seen: string[] = [];
      const Recorder = () => {
        const { slots } = useExtensionSidebarContext();
        seen.push(slots.map((slot) => `${SHORT_NAMES[slot.pluginId]}:${slot.dockSide}`).join(','));
        return null;
      };
      render(
        <ExtensionSidebarContextProvider>
          <Recorder />
        </ExtensionSidebarContextProvider>
      );
      open(ASSISTANT);
      open(PATHFINDER);
      seen.length = 0;

      act(() => setExtensionSidebarPlacement('bottom', 'chat_menu', ASSISTANT));

      expect(seen.length).toBeGreaterThan(0);
      expect(seen).not.toContain('assistant:bottom,pathfinder:right');
      expect(seen[seen.length - 1]).toBe('pathfinder:right,assistant:bottom');
    });

    it('floats beside a docked sidebar without taking its edge, and lets two float at once', () => {
      renderSlots();
      open(PATHFINDER);
      act(() => setExtensionSidebarPresentation('floating'));
      open(ASSISTANT);
      expect(slots()).toBe('pathfinder:docked-right,assistant:floating');

      act(() => setExtensionSidebarPlacement('floating', 'plugin', PATHFINDER));

      // The one that moved is the newest.
      expect(slots()).toBe('assistant:floating,pathfinder:floating');
    });

    it('shows only the newest docked sidebar while the window is narrow, and both again once it is wide', () => {
      setExtensionSidebarDockSide('left');
      const { rerender } = renderSlots();
      open(ASSISTANT);
      open(PATHFINDER);

      mockWideWindow = false;
      rerender(
        <ExtensionSidebarContextProvider>
          <SlotsComponent />
        </ExtensionSidebarContextProvider>
      );
      expect(slots()).toBe('pathfinder:docked-right');

      mockWideWindow = true;
      rerender(
        <ExtensionSidebarContextProvider>
          <SlotsComponent />
        </ExtensionSidebarContextProvider>
      );
      expect(slots()).toBe('assistant:docked-left,pathfinder:docked-right');
    });

    it('keeps a sidebar a narrow window hides mounted and open, without reporting it closed', () => {
      setExtensionSidebarDockSide('left');
      const HiddenComponent = () => {
        const { hiddenSlots, isComponentOpen } = useExtensionSidebarContext();
        return (
          <>
            <div data-testid="hidden">{hiddenSlots.map((slot) => slot.pluginId).join(',')}</div>
            <div data-testid="hidden-open">{String(isComponentOpen(idOf(ASSISTANT)))}</div>
          </>
        );
      };
      const tree = () => (
        <ExtensionSidebarContextProvider>
          <SlotsComponent />
          <HiddenComponent />
        </ExtensionSidebarContextProvider>
      );
      const { rerender } = render(tree());
      open(ASSISTANT);
      open(PATHFINDER);
      const closed = jest.fn();
      const stop = onExtensionSidebarClosed(closed);

      mockWideWindow = false;
      rerender(tree());

      expect(slots()).toBe('pathfinder:docked-right');
      expect(screen.getByTestId('hidden').textContent).toBe(ASSISTANT);
      // Open still, for whatever asks whether it is.
      expect(screen.getByTestId('hidden-open').textContent).toBe('true');
      expect(closed).not.toHaveBeenCalled();
      stop();
    });

    it('leaves the Assistant held hidden by a page when another plugin opens', () => {
      renderSlots();
      act(() => setExtensionSidebarPresentation('floating'));
      open(ASSISTANT);
      let release = () => {};
      act(() => {
        release = holdFloatingExtensionSidebar();
      });

      open(PATHFINDER);

      expect(isFloatingExtensionSidebarHeld()).toBe(true);
      act(() => release());
    });

    it('docks Pathfinder rather than floating it while placements are off', async () => {
      await act(async () => {
        setTestFlags({ 'grafana.extensionSidebarFloating': true });
      });
      renderSlots();
      act(() => setExtensionSidebarPlacement('floating', 'plugin', PATHFINDER));

      open(PATHFINDER);

      expect(slots()).toBe('pathfinder:docked-right');
    });

    it('keeps one sidebar open at a time while placements are off', async () => {
      await act(async () => {
        setTestFlags({ 'grafana.extensionSidebarFloating': true });
      });
      setExtensionSidebarDockSide('left');
      renderSlots();

      open(ASSISTANT);
      open(PATHFINDER);

      expect(slots()).toBe('pathfinder:docked-right');
    });

    it('closes only the plugin a close names, and every sidebar for a close that names none', () => {
      setExtensionSidebarDockSide('left');
      renderSlots();
      open(ASSISTANT);
      open(PATHFINDER);

      act(() => getAppEvents().publish(new CloseExtensionSidebarEvent({ pluginId: PATHFINDER })));
      expect(slots()).toBe('assistant:docked-left');

      open(PATHFINDER);
      act(() => getAppEvents().publish(new CloseExtensionSidebarEvent()));
      expect(slots()).toBe('');
    });

    it('toggles one component without touching the other', () => {
      setExtensionSidebarDockSide('left');
      renderSlots();
      open(ASSISTANT);
      open(PATHFINDER);

      act(() =>
        getAppEvents().publish(
          new ToggleExtensionSidebarEvent({ pluginId: PATHFINDER, componentTitle: mockComponent.title })
        )
      );

      expect(slots()).toBe('assistant:docked-left');
    });

    it('saves what is open, oldest first, and the newest one under the older key', () => {
      setExtensionSidebarDockSide('left');
      renderSlots();
      open(ASSISTANT);
      open(PATHFINDER);

      expect(store.getObject(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY)).toEqual([idOf(ASSISTANT), idOf(PATHFINDER)]);
      expect(store.get(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY)).toBe(idOf(PATHFINDER));
    });

    it('restores what was open from the open list', () => {
      setExtensionSidebarDockSide('left');
      store.setObject(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY, [idOf(ASSISTANT), idOf(PATHFINDER)]);

      renderSlots();

      expect(slots()).toBe('assistant:docked-left,pathfinder:docked-right');
    });

    it('keeps the width the user gave the left dock, and writes none before then', () => {
      const WidthComponent = () => {
        const { extensionSidebarLeftWidth, setExtensionSidebarLeftWidth } = useExtensionSidebarContext();
        return (
          <>
            <div data-testid="left-width">{extensionSidebarLeftWidth}</div>
            <button onClick={() => setExtensionSidebarLeftWidth(420)}>Resize</button>
          </>
        );
      };
      const renderWidth = () =>
        render(
          <ExtensionSidebarContextProvider>
            <WidthComponent />
          </ExtensionSidebarContextProvider>
        );

      const first = renderWidth();
      expect(store.exists('grafana.navigation.extensionSidebarLeftWidth')).toBe(false);

      act(() => screen.getByText('Resize').click());
      expect(screen.getByTestId('left-width')).toHaveTextContent('420');
      first.unmount();

      renderWidth();
      expect(screen.getByTestId('left-width')).toHaveTextContent('420');
    });

    it('keeps the left and right widths independent', () => {
      const WidthsComponent = () => {
        const { extensionSidebarWidth, setExtensionSidebarWidth, extensionSidebarLeftWidth } =
          useExtensionSidebarContext();
        return (
          <>
            <div data-testid="right-width">{extensionSidebarWidth}</div>
            <div data-testid="left-width">{extensionSidebarLeftWidth}</div>
            <button onClick={() => setExtensionSidebarWidth(600)}>Resize right</button>
          </>
        );
      };
      render(
        <ExtensionSidebarContextProvider>
          <WidthsComponent />
        </ExtensionSidebarContextProvider>
      );
      const leftBefore = screen.getByTestId('left-width').textContent;

      act(() => screen.getByText('Resize right').click());

      expect(screen.getByTestId('right-width')).toHaveTextContent('600');
      expect(screen.getByTestId('left-width').textContent).toBe(leftBefore);
      expect(store.exists('grafana.navigation.extensionSidebarLeftWidth')).toBe(false);
    });

    it('closes a sidebar that loses its edge, so closing the other does not bring it back', () => {
      renderSlots();
      open(PATHFINDER);
      act(() => setExtensionSidebarFloatingOverride(true));
      open(ASSISTANT);
      expect(slots()).toBe('pathfinder:docked-right,assistant:floating');

      act(() => setExtensionSidebarFloatingOverride(false));
      expect(slots()).toBe('assistant:docked-right');

      act(() => getAppEvents().publish(new CloseExtensionSidebarEvent({ pluginId: ASSISTANT })));
      expect(slots()).toBe('');
      expect(store.exists(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY)).toBe(false);
    });

    it('opens two sidebars requested in the same turn on different edges', () => {
      renderSlots();

      act(() => {
        getAppEvents().publish(
          new OpenExtensionSidebarEvent({ pluginId: ASSISTANT, componentTitle: mockComponent.title })
        );
        getAppEvents().publish(
          new OpenExtensionSidebarEvent({ pluginId: PATHFINDER, componentTitle: mockComponent.title })
        );
      });

      expect(slots()).toBe('assistant:docked-right,pathfinder:docked-left');
    });

    it('opens the same sidebars again after a reload', () => {
      setExtensionSidebarDockSide('left');
      const first = renderSlots();
      open(ASSISTANT);
      open(PATHFINDER);
      first.unmount();

      renderSlots();

      expect(slots()).toBe('assistant:docked-left,pathfinder:docked-right');
    });

    it('closes the oldest sidebar when a third plugin opens, not the one that holds the other edge', () => {
      setExtensionSidebarDockSide('left');
      renderSlots();
      open(ASSISTANT);
      open(PATHFINDER);

      open(DASH);

      expect(slots()).toBe('assistant:docked-left,dash:docked-right');
      expect(store.getObject(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY)).toEqual([idOf(ASSISTANT), idOf(DASH)]);
    });

    it('keeps the two newest when a restored list holds more than two', () => {
      setExtensionSidebarDockSide('left');
      act(() => setExtensionSidebarPlacement('floating', 'plugin', PATHFINDER));
      store.setObject(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY, [idOf(ASSISTANT), idOf(PATHFINDER), idOf(DASH)]);

      renderSlots();

      expect(slots()).toBe('pathfinder:floating,dash:docked-right');
      expect(store.getObject(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY)).toEqual([idOf(PATHFINDER), idOf(DASH)]);
    });

    it('closes the older of two restored sidebars that share an edge, so closing the newer does not bring it back', () => {
      store.setObject(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY, [idOf(ASSISTANT), idOf(PATHFINDER)]);

      renderSlots();
      expect(slots()).toBe('pathfinder:docked-right');
      expect(store.getObject(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY)).toEqual([idOf(PATHFINDER)]);

      act(() => getAppEvents().publish(new CloseExtensionSidebarEvent({ pluginId: PATHFINDER })));

      expect(slots()).toBe('');
    });

    it('leaves a sidebar open when a close names another plugin', () => {
      renderSlots();
      open(ASSISTANT);

      act(() => getAppEvents().publish(new CloseExtensionSidebarEvent({ pluginId: PATHFINDER })));

      expect(slots()).toBe('assistant:docked-right');
    });

    describe('while only one sidebar may be open', () => {
      // A list an earlier page saved with the flags on: nothing reads it while only one sidebar may be open.
      const seedStaleOpenList = (ids: string[]) => store.setObject(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY, ids);

      describe.each([
        ['placements are off', { 'grafana.extensionSidebarFloating': true }],
        ['floating is off', { 'grafana.extensionSidebarPlacements': true }],
        ['multiple is off', { 'grafana.extensionSidebarFloating': true, 'grafana.extensionSidebarPlacements': true }],
        ['both are off', {}],
      ])('when %s', (_name, flags) => {
        beforeEach(async () => {
          await act(async () => {
            setTestFlags(flags);
          });
        });

        it('closes the open sidebar for a close that names another plugin, as it always did', () => {
          renderSlots();
          open(ASSISTANT);

          act(() => getAppEvents().publish(new CloseExtensionSidebarEvent({ pluginId: PATHFINDER })));

          expect(slots()).toBe('');
        });

        it('closes the open sidebar for a close that names it, and for one that names none', () => {
          renderSlots();
          open(ASSISTANT);
          act(() => getAppEvents().publish(new CloseExtensionSidebarEvent({ pluginId: ASSISTANT })));
          expect(slots()).toBe('');

          open(PATHFINDER);
          act(() => getAppEvents().publish(new CloseExtensionSidebarEvent()));
          expect(slots()).toBe('');
        });

        it('saves only the older key, as the one open sidebar, and clears a list an earlier page saved', () => {
          seedStaleOpenList([idOf(ASSISTANT), idOf(PATHFINDER)]);
          renderSlots();
          open(ASSISTANT);
          open(PATHFINDER);

          expect(store.get(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY)).toBe(idOf(PATHFINDER));
          expect(store.exists(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY)).toBe(false);
        });

        it('forgets the older key when the sidebar closes', () => {
          renderSlots();
          open(ASSISTANT);
          expect(store.get(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY)).toBe(idOf(ASSISTANT));

          act(() => getAppEvents().publish(new CloseExtensionSidebarEvent()));

          expect(store.exists(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY)).toBe(false);
        });

        it('opens the same sidebar again after a reload', () => {
          const first = renderSlots();
          open(PATHFINDER);
          first.unmount();

          renderSlots();

          expect(slots()).toBe('pathfinder:docked-right');
        });

        it('restores the sidebar the older key holds, not the open list', () => {
          store.set(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY, idOf(PATHFINDER));
          seedStaleOpenList([idOf(PATHFINDER), idOf(ASSISTANT)]);

          renderSlots();

          expect(slots()).toBe('pathfinder:docked-right');
        });

        it('writes only the storage keys main writes', () => {
          renderSlots();
          open(ASSISTANT);

          expect(Object.keys(localStorage).sort()).toEqual([
            'grafana.navigation.extensionSidebarDocked',
            'grafana.navigation.extensionSidebarFloatingWidth',
            'grafana.navigation.extensionSidebarHeight',
            'grafana.navigation.extensionSidebarPresentation',
            'grafana.navigation.extensionSidebarWidth',
          ]);
        });
      });
    });

    it('tells close listeners which plugin closed', () => {
      const closed = jest.fn();
      const stop = onExtensionSidebarClosed(closed);
      setExtensionSidebarDockSide('left');
      renderSlots();
      open(ASSISTANT);
      open(PATHFINDER);

      act(() => getAppEvents().publish(new CloseExtensionSidebarEvent({ pluginId: PATHFINDER })));

      expect(closed).toHaveBeenCalledTimes(1);
      expect(closed).toHaveBeenCalledWith(PATHFINDER);
      stop();
    });
  });
});

describe('Utility Functions', () => {
  describe('getComponentIdFromComponentMeta', () => {
    it('should create a valid component ID', () => {
      const componentId = getComponentIdFromComponentMeta(mockPluginMeta.pluginId, mockComponent.title);

      expect(componentId).toBe(
        JSON.stringify({ pluginId: mockPluginMeta.pluginId, componentTitle: mockComponent.title })
      );
    });
  });

  describe('getComponentMetaFromComponentId', () => {
    it('should parse a valid component ID', () => {
      const componentId = getComponentIdFromComponentMeta(mockPluginMeta.pluginId, mockComponent.title);

      const meta = getComponentMetaFromComponentId(componentId);
      expect(meta).toEqual({
        pluginId: mockPluginMeta.pluginId,
        componentTitle: mockComponent.title,
      });
    });

    it('should return undefined for invalid JSON', () => {
      const meta = getComponentMetaFromComponentId('invalid-json');
      expect(meta).toBeUndefined();
    });

    it('should return undefined for missing required fields', () => {
      const meta = getComponentMetaFromComponentId(JSON.stringify({ pluginId: mockPluginMeta.pluginId }));
      expect(meta).toBeUndefined();
    });

    it('should return undefined for wrong field types', () => {
      const meta = getComponentMetaFromComponentId(JSON.stringify({ pluginId: 123, componentTitle: 'Test Component' }));
      expect(meta).toBeUndefined();
    });
  });
});
