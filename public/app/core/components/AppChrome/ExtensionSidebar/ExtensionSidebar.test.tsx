import { fireEvent, render, screen } from '@testing-library/react';

import { createTheme, type ExtensionInfo, PluginExtensionTypes, ThemeContext } from '@grafana/data';
import { config, usePluginComponents } from '@grafana/runtime';
import { setTestFlags } from '@grafana/test-utils/feature-flags';
import { type AddedComponentRegistryItem } from 'app/features/plugins/extensions/registry/AddedComponentsRegistry';
import { createComponentWithMeta } from 'app/features/plugins/extensions/usePluginComponents';

import { ExtensionSidebar } from './ExtensionSidebar';
import {
  type ExtensionSidebarContextType,
  type ExtensionSidebarSlot,
  useExtensionSidebarContext,
} from './ExtensionSidebarProvider';
import { setExtensionSidebarPlacement } from './extensionSidebarLayout';
import { createExtensionSidebarContext } from './extensionSidebarTestUtils';
import { getComponentIdFromComponentMeta, getComponentMetaFromComponentId } from './extensionSidebarUtils';
import { useDockedDrag, useFloatingDrag } from './useFloatingDrag';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  usePluginComponents: jest.fn(),
}));

jest.mock('./ExtensionSidebarProvider', () => ({
  ...jest.requireActual('./ExtensionSidebarProvider'),
  useExtensionSidebarContext: jest.fn(),
}));

jest.mock('./extensionSidebarLayout', () => ({
  ...jest.requireActual('./extensionSidebarLayout'),
  setExtensionSidebarPlacement: jest.fn(),
}));

jest.mock('./useFloatingDrag', () => ({
  ...jest.requireActual('./useFloatingDrag'),
  useFloatingDrag: jest.fn(),
  useDockedDrag: jest.fn(),
}));

const mockUsePluginComponents = jest.mocked(usePluginComponents);
const mockUseExtensionSidebarContext = jest.mocked(useExtensionSidebarContext);
const mockUseFloatingDrag = jest.mocked(useFloatingDrag);
const mockUseDockedDrag = jest.mocked(useDockedDrag);

const MockComponent = ({ extensionSidebarPresentation }: { extensionSidebarPresentation?: string }) => (
  <div data-testid="working-component" data-presentation={extensionSidebarPresentation}>
    Mock Component
  </div>
);
const pluginId = 'test-plugin';
const extensionPointId = 'grafana/extension-sidebar/v0-alpha';

MockComponent.meta = {
  pluginId,
  title: 'Test Component',
  id: 'test-component-id',
  type: PluginExtensionTypes.component,
  description: 'Test Component',
};

const addedComponentConfigMock: ExtensionInfo = {
  targets: extensionPointId,
  title: 'Test Component',
};

const extensionSidebarContextMock: ExtensionSidebarContextType = createExtensionSidebarContext({
  dockedComponentId: getComponentIdFromComponentMeta(pluginId, addedComponentConfigMock.title),
  props: {},
  isOpen: true,
});

/**
 * The open sidebar the mocked context describes, as `AppChrome` hands it to `ExtensionSidebar`: its component, layout
 * and props.
 */
function slotFromContext(): ExtensionSidebarSlot {
  const context = mockUseExtensionSidebarContext();
  const componentId = context.dockedComponentId ?? '';
  return {
    componentId,
    pluginId: getComponentMetaFromComponentId(componentId)?.pluginId ?? '',
    presentation: context.presentation,
    dockSide: context.dockSide,
    floatingHidden: context.floatingHidden,
    props: context.props,
  };
}

/** `ExtensionSidebar` for the open sidebar the mocked context describes. */
function Sidebar() {
  return <ExtensionSidebar slot={slotFromContext()} />;
}

const addedComponentRegistryItemMock: AddedComponentRegistryItem = {
  pluginId,
  title: addedComponentConfigMock.title,
  component: MockComponent,
};

describe('ExtensionSidebar', () => {
  const originalEnv = config.buildInfo.env;

  beforeEach(() => {
    jest.clearAllMocks();
    config.buildInfo.env = 'development';
    mockUseFloatingDrag.mockReturnValue(null);
    mockUseDockedDrag.mockReturnValue(null);
  });

  afterEach(() => {
    config.buildInfo.env = originalEnv;
  });

  it('should render nothing when the extension sidebar is enabled but no component is docked', () => {
    mockUseExtensionSidebarContext.mockReturnValue({
      ...extensionSidebarContextMock,
      dockedComponentId: undefined,
    });

    mockUsePluginComponents.mockReturnValue({
      components: [createComponentWithMeta(addedComponentRegistryItemMock, extensionPointId)],
      isLoading: false,
    });

    const { container } = render(<Sidebar />);
    expect(container.firstChild).toBeNull();
  });

  it('should render nothing when the extension sidebar is enabled but the component docked is not found in the available components', () => {
    mockUseExtensionSidebarContext.mockReturnValue({
      ...extensionSidebarContextMock,
      dockedComponentId: 'test-component-id-not-found',
    });

    mockUsePluginComponents.mockReturnValue({
      components: [createComponentWithMeta(addedComponentRegistryItemMock, extensionPointId)],
      isLoading: false,
    });

    const { container } = render(<Sidebar />);
    expect(container.firstChild).toBeNull();
  });

  it('should render nothing when the extension sidebar is enabled but the component docked is not found in the available components', () => {
    mockUseExtensionSidebarContext.mockReturnValue({
      ...extensionSidebarContextMock,
      dockedComponentId: 'test-component-id-not-found',
    });

    mockUsePluginComponents.mockReturnValue({
      components: [createComponentWithMeta(addedComponentRegistryItemMock, extensionPointId)],
      isLoading: false,
    });

    const { container } = render(<Sidebar />);
    expect(container.firstChild).toBeNull();
  });

  it('should render nothing when components are loading', () => {
    mockUseExtensionSidebarContext.mockReturnValue({
      ...extensionSidebarContextMock,
    });

    mockUsePluginComponents.mockReturnValue({
      components: [createComponentWithMeta(addedComponentRegistryItemMock, extensionPointId)],
      isLoading: true,
    });

    const { container } = render(<Sidebar />);
    expect(container.firstChild).toBeNull();
  });

  it('should render the component when all conditions are met', () => {
    mockUseExtensionSidebarContext.mockReturnValue({
      ...extensionSidebarContextMock,
    });

    mockUsePluginComponents.mockReturnValue({
      components: [createComponentWithMeta(addedComponentRegistryItemMock, extensionPointId)],
      isLoading: false,
    });

    const { container } = render(<Sidebar />);
    expect(container.firstChild).toBeInTheDocument();
    expect(screen.getByText('Mock Component')).toBeInTheDocument();
  });

  it('tells the extension its presentation without remounting it', () => {
    mockUsePluginComponents.mockReturnValue({
      components: [createComponentWithMeta(addedComponentRegistryItemMock, extensionPointId)],
      isLoading: false,
    });
    mockUseExtensionSidebarContext.mockReturnValue({ ...extensionSidebarContextMock, presentation: 'floating' });

    const { rerender } = render(<Sidebar />);
    const component = screen.getByTestId('working-component');
    expect(component).toHaveAttribute('data-presentation', 'floating');

    mockUseExtensionSidebarContext.mockReturnValue({ ...extensionSidebarContextMock, presentation: 'docked' });
    rerender(<Sidebar />);
    expect(screen.getByTestId('working-component')).toBe(component);
    expect(component).toHaveAttribute('data-presentation', 'docked');
  });

  describe('while floating', () => {
    beforeEach(() => {
      mockUsePluginComponents.mockReturnValue({
        components: [createComponentWithMeta(addedComponentRegistryItemMock, extensionPointId)],
        isLoading: false,
      });
      mockUseExtensionSidebarContext.mockReturnValue({ ...extensionSidebarContextMock, presentation: 'floating' });
    });

    it('puts the width handle on the moved sidebar, never on the docked one', () => {
      const { container, rerender } = render(<Sidebar />);
      expect(screen.getByRole('separator', { name: 'Resize sidebar width' }).parentElement).toBe(container.firstChild);

      mockUseExtensionSidebarContext.mockReturnValue({ ...extensionSidebarContextMock, presentation: 'docked' });
      rerender(<Sidebar />);
      expect(screen.queryByRole('separator', { name: 'Resize sidebar width' })).not.toBeInTheDocument();
    });

    it('adds the top and corner handles only while the extension lets core resize its height', () => {
      const { container, rerender } = render(<Sidebar />);
      expect(screen.queryByRole('separator', { name: 'Resize sidebar height' })).not.toBeInTheDocument();
      expect(screen.queryByTestId('extension-sidebar-floating-corner-handle')).not.toBeInTheDocument();

      const floatingHeightOptions = { minHeight: 400, collapsedHeight: 100 };
      mockUseExtensionSidebarContext.mockReturnValue({
        ...extensionSidebarContextMock,
        presentation: 'floating',
        floatingHeightOptions,
        floatingHeightOptionsOf: () => floatingHeightOptions,
      });
      rerender(<Sidebar />);
      const top = screen.getByRole('separator', { name: 'Resize sidebar height' });
      expect(top.parentElement).toBe(container.firstChild);
      expect(screen.getByTestId('extension-sidebar-floating-corner-handle').parentElement).toBe(container.firstChild);
      // On the edge above the extension, so before its header in reading and tab order.
      expect(
        screen.getByTestId('working-component').compareDocumentPosition(top) & Node.DOCUMENT_POSITION_PRECEDING
      ).toBeTruthy();

      mockUseExtensionSidebarContext.mockReturnValue({
        ...extensionSidebarContextMock,
        presentation: 'docked',
        floatingHeightOptions,
        floatingHeightOptionsOf: () => floatingHeightOptions,
      });
      rerender(<Sidebar />);
      expect(screen.queryByRole('separator', { name: 'Resize sidebar height' })).not.toBeInTheDocument();
      expect(screen.queryByTestId('extension-sidebar-floating-corner-handle')).not.toBeInTheDocument();
    });

    it('hands the resized height to the extension as a CSS variable, only while floating', () => {
      const resized = {
        ...extensionSidebarContextMock,
        floatingHeightOptions: { minHeight: 400 },
        floatingHeightOptionsOf: () => ({ minHeight: 400 }),
        floatingExtensionSidebarHeight: 560,
        floatingHeightOf: () => 560,
      };
      mockUseExtensionSidebarContext.mockReturnValue({ ...resized, presentation: 'floating' });
      const { container, rerender } = render(<Sidebar />);
      const sidebar = container.querySelector<HTMLElement>('[data-extension-sidebar]');
      expect(sidebar?.style.getPropertyValue('--extension-sidebar-floating-height')).toBe('560px');

      mockUseExtensionSidebarContext.mockReturnValue({ ...resized, presentation: 'docked' });
      rerender(<Sidebar />);
      expect(sidebar?.style.getPropertyValue('--extension-sidebar-floating-height')).toBe('');
    });

    it('holds a height remembered in a taller window to the room under the top bar', () => {
      const page = document.createElement('div');
      page.id = 'pageContent';
      document.body.appendChild(page);
      const rect = jest.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
        this: HTMLElement
      ) {
        if (this.id === 'pageContent') {
          return { top: 48, bottom: 600, height: 552, left: 0, right: 1440, width: 1440 } as DOMRect;
        }
        if (this.hasAttribute('data-extension-sidebar')) {
          return { top: 32, bottom: 584, height: 552, left: 900, right: 1380, width: 480 } as DOMRect;
        }
        return { top: 0, bottom: 0, height: 0, left: 0, right: 0, width: 0 } as DOMRect;
      });
      try {
        mockUseExtensionSidebarContext.mockReturnValue({
          ...extensionSidebarContextMock,
          presentation: 'floating',
          floatingHeightOptions: { minHeight: 400 },
          floatingHeightOptionsOf: () => ({ minHeight: 400 }),
          floatingExtensionSidebarHeight: 828,
          floatingHeightOf: () => 828,
        });
        const { container } = render(<Sidebar />);
        const sidebar = container.querySelector<HTMLElement>('[data-extension-sidebar]');
        // 584 at the bottom, less the content's top at 48 and the 8px gutter.
        expect(sidebar?.style.getPropertyValue('--extension-sidebar-floating-height')).toBe('528px');

        // The handle steps from the height shown, not the one remembered.
        fireEvent.keyDown(screen.getByRole('separator', { name: 'Resize sidebar height' }), { key: 'ArrowDown' });
        expect(extensionSidebarContextMock.setFloatingExtensionSidebarHeight).toHaveBeenCalledWith(512);
      } finally {
        rect.mockRestore();
        page.remove();
      }
    });

    it.each(['left', 'right', 'bottom'] as const)('docks on the %s when the drag asks it to', (side) => {
      render(<Sidebar />);

      mockUseFloatingDrag.mock.lastCall?.[1].onDock(side);

      // Reported as a drag, apart from a layout chosen from a menu.
      expect(setExtensionSidebarPlacement).toHaveBeenCalledWith(side, 'drag', pluginId);
    });

    it('offers the left and bottom docks only while the sidebar can float', () => {
      render(<Sidebar />);
      const { canDockLeft, canDockBottom } = mockUseFloatingDrag.mock.lastCall![1];
      expect(canDockLeft()).toBe(false);
      expect(canDockBottom()).toBe(false);

      setTestFlags({ 'grafana.extensionSidebarFloating': true, 'grafana.extensionSidebarPlacements': true });
      expect(canDockLeft()).toBe(true);
      expect(canDockBottom()).toBe(true);
      setTestFlags({});
    });

    it('previews the bottom dock at the height it docks at', () => {
      mockUseExtensionSidebarContext.mockReturnValue({ ...extensionSidebarContextMock, extensionSidebarHeight: 280 });

      render(<Sidebar />);

      expect(mockUseFloatingDrag.mock.lastCall?.[1]).toMatchObject({ dockHeight: 280 });
    });

    it('shows the bottom dock preview across the page, below it', () => {
      mockUseFloatingDrag.mockReturnValue({
        action: 'dock',
        side: 'bottom',
        top: 448,
        left: 320,
        width: 704,
        height: 320,
      });

      render(<Sidebar />);

      const preview = screen.getByTestId('extension-sidebar-dock-preview');
      expect(preview).toHaveStyle({ top: '448px', left: '320px', width: '704px', height: '320px' });
      // Rounded at every corner, as the strip is: no corner meets the window's top.
      expect(preview.style.borderTopLeftRadius).toBe('');
      expect(preview.style.borderTopRightRadius).toBe('');
    });

    it("insets the bottom dock preview as the page's card is, with the visual refresh", () => {
      mockUseFloatingDrag.mockReturnValue({
        action: 'dock',
        side: 'bottom',
        top: 448,
        left: 320,
        width: 704,
        height: 320,
      });

      render(
        <ThemeContext.Provider value={{ ...createTheme(), flags: { visualDesignRefresh: true } }}>
          <Sidebar />
        </ThemeContext.Provider>
      );

      // 4px in from the page area's left and right edges and from the window's bottom.
      expect(screen.getByTestId('extension-sidebar-dock-preview')).toHaveStyle({
        top: '448px',
        left: '324px',
        width: '696px',
        height: '316px',
      });
    });

    it('shows the left dock preview after the nav, with its top-left corner square', () => {
      mockUseFloatingDrag.mockReturnValue({
        action: 'dock',
        side: 'left',
        top: 80,
        left: 320,
        width: 300,
        height: 688,
      });

      render(<Sidebar />);

      expect(screen.getByTestId('extension-sidebar-dock-preview')).toHaveStyle({
        top: '80px',
        left: '320px',
        width: '300px',
        height: '688px',
        borderTopLeftRadius: '0',
      });
    });

    it('shows the dock preview over the page, with its top-right corner square', () => {
      mockUseFloatingDrag.mockReturnValue({ action: 'dock', top: 0, left: 700, width: 300, height: 768 });

      render(<Sidebar />);

      const preview = screen.getByTestId('extension-sidebar-dock-preview');
      expect(preview.parentElement).toBe(document.body);
      expect(preview).toHaveStyle({
        top: '0px',
        left: '700px',
        width: '300px',
        height: '768px',
        borderTopRightRadius: '0',
      });
    });

    it('shows the collapse preview where the drag puts it', () => {
      mockUseFloatingDrag.mockReturnValue({ action: 'collapse', top: 588, left: 300, width: 400, height: 168 });

      render(<Sidebar />);

      expect(screen.getByTestId('extension-sidebar-collapse-preview')).toHaveStyle({
        top: '588px',
        left: '300px',
        width: '400px',
        height: '168px',
      });
    });
  });

  describe('while docked', () => {
    const floatingPluginId = 'grafana-assistant-app';
    const FloatingCapable = (props: { extensionSidebarPresentation?: string }) => <MockComponent {...props} />;
    FloatingCapable.meta = { ...MockComponent.meta, pluginId: floatingPluginId };

    const renderDocked = (
      component: typeof MockComponent | typeof FloatingCapable,
      context: Partial<ExtensionSidebarContextType> = {}
    ) => {
      const item: AddedComponentRegistryItem = {
        ...addedComponentRegistryItemMock,
        pluginId: component.meta.pluginId,
        component,
      };
      mockUsePluginComponents.mockReturnValue({
        components: [createComponentWithMeta(item, extensionPointId)],
        isLoading: false,
      });
      mockUseExtensionSidebarContext.mockReturnValue({
        ...extensionSidebarContextMock,
        dockedComponentId: getComponentIdFromComponentMeta(component.meta.pluginId, addedComponentConfigMock.title),
        ...context,
      });
      render(<Sidebar />);
    };

    afterEach(() => setTestFlags({}));

    it('lets a plugin that can float be dragged out to float', () => {
      setTestFlags({ 'grafana.extensionSidebarFloating': true, 'grafana.extensionSidebarPlacements': true });
      renderDocked(FloatingCapable);

      expect(mockUseDockedDrag.mock.lastCall?.[0]).toBeInstanceOf(HTMLElement);
      expect(mockUseDockedDrag.mock.lastCall?.[1]).toMatchObject({ floatingWidth: 480, dockSide: 'right' });
      mockUseDockedDrag.mock.lastCall?.[1].onFloat();
      expect(setExtensionSidebarPlacement).toHaveBeenCalledWith('floating', 'drag', floatingPluginId);
    });

    it("lines up with the page's card when docked at the bottom, with the visual refresh", () => {
      mockUsePluginComponents.mockReturnValue({
        components: [createComponentWithMeta(addedComponentRegistryItemMock, extensionPointId)],
        isLoading: false,
      });
      const theme = { ...createTheme(), flags: { visualDesignRefresh: true } };
      const renderOn = (dockSide: ExtensionSidebarContextType['dockSide']) => {
        mockUseExtensionSidebarContext.mockReturnValue({ ...extensionSidebarContextMock, dockSide });
        const { container, unmount } = render(
          <ThemeContext.Provider value={theme}>
            <Sidebar />
          </ThemeContext.Provider>
        );
        const marginLeft = getComputedStyle(container.firstElementChild!).marginLeft;
        unmount();
        return marginLeft;
      };

      // The page's card is inset 4px from the page area's edges; docked on the right, the gap is at the window's edge.
      expect(renderOn('bottom')).toBe('4px');
      expect(renderOn('right')).toBe('');
    });

    it.each(['left', 'bottom'] as const)('drags out from the %s it is docked on', (dockSide) => {
      setTestFlags({ 'grafana.extensionSidebarFloating': true, 'grafana.extensionSidebarPlacements': true });
      renderDocked(FloatingCapable, { dockSide, extensionSidebarHeight: 280 });

      expect(mockUseDockedDrag.mock.lastCall?.[0]).toBeInstanceOf(HTMLElement);
      expect(mockUseDockedDrag.mock.lastCall?.[1]).toMatchObject({ dockSide, dockHeight: 280 });
    });

    it.each(['left', 'right'] as const)(
      'previews the width each edge gives a docked sidebar, whichever edge %s it is docked on',
      (dockSide) => {
        setTestFlags({ 'grafana.extensionSidebarFloating': true, 'grafana.extensionSidebarPlacements': true });
        renderDocked(FloatingCapable, { dockSide, extensionSidebarWidth: 420, extensionSidebarLeftWidth: 300 });

        expect(mockUseDockedDrag.mock.lastCall?.[1]).toMatchObject({ dockWidths: { left: 300, right: 420 } });
      }
    );

    it('docks on the other side when the drag asks it to', () => {
      setTestFlags({ 'grafana.extensionSidebarFloating': true, 'grafana.extensionSidebarPlacements': true });
      renderDocked(FloatingCapable, { extensionSidebarWidth: 420 });

      mockUseDockedDrag.mock.lastCall?.[1].onDock('left');

      expect(setExtensionSidebarPlacement).toHaveBeenCalledWith('left', 'drag', floatingPluginId);
    });

    it('offers the left and bottom docks only while placements are on', () => {
      setTestFlags({ 'grafana.extensionSidebarFloating': true });
      renderDocked(FloatingCapable);
      const { canDockLeft, canDockBottom } = mockUseDockedDrag.mock.lastCall![1];
      expect(canDockLeft()).toBe(false);
      expect(canDockBottom()).toBe(false);

      setTestFlags({ 'grafana.extensionSidebarFloating': true, 'grafana.extensionSidebarPlacements': true });
      expect(canDockLeft()).toBe(true);
      expect(canDockBottom()).toBe(true);
    });

    it('offers no drag while the sidebar cannot float, or for a plugin that cannot', () => {
      renderDocked(FloatingCapable);
      expect(mockUseDockedDrag.mock.lastCall?.[0]).toBeNull();

      setTestFlags({ 'grafana.extensionSidebarFloating': true, 'grafana.extensionSidebarPlacements': true });
      renderDocked(MockComponent);
      expect(mockUseDockedDrag.mock.lastCall?.[0]).toBeNull();
    });

    it('shows the float preview where the drag puts it', () => {
      mockUseDockedDrag.mockReturnValue({ action: 'float', top: 216, left: 60, width: 480, height: 168 });
      setTestFlags({ 'grafana.extensionSidebarFloating': true, 'grafana.extensionSidebarPlacements': true });
      renderDocked(FloatingCapable);

      expect(screen.getByTestId('extension-sidebar-float-preview')).toHaveStyle({
        top: '216px',
        left: '60px',
        width: '480px',
        height: '168px',
      });
    });
  });

  describe('Pathfinder', () => {
    const pathfinderId = 'grafana-pathfinder-app';
    const Pathfinder = (props: { extensionSidebarPresentation?: string }) => <MockComponent {...props} />;
    Pathfinder.meta = { ...MockComponent.meta, pluginId: pathfinderId };
    const pathfinderItem: AddedComponentRegistryItem = {
      ...addedComponentRegistryItemMock,
      pluginId: pathfinderId,
      component: Pathfinder,
    };

    afterEach(() => setTestFlags({}));

    it('lets a docked Pathfinder be dragged to another edge or out to float, moving only its own sidebar', () => {
      setTestFlags({ 'grafana.extensionSidebarFloating': true, 'grafana.extensionSidebarPlacements': true });
      mockUsePluginComponents.mockReturnValue({
        components: [createComponentWithMeta(pathfinderItem, extensionPointId)],
        isLoading: false,
      });
      mockUseExtensionSidebarContext.mockReturnValue({
        ...extensionSidebarContextMock,
        dockedComponentId: getComponentIdFromComponentMeta(pathfinderId, addedComponentConfigMock.title),
      });

      render(<Sidebar />);

      expect(mockUseDockedDrag.mock.lastCall?.[0]).not.toBeNull();
      expect(mockUseDockedDrag.mock.lastCall?.[1]).toMatchObject({ canFloat: true });
      mockUseDockedDrag.mock.lastCall?.[1].onDock('bottom');
      expect(setExtensionSidebarPlacement).toHaveBeenCalledWith('bottom', 'drag', pathfinderId);
    });
  });

  describe('two floating sidebars', () => {
    const ids = ['grafana-assistant-app', 'grafana-pathfinder-app'] as const;
    const components = ids.map((id) => {
      const Component = (props: { extensionSidebarPresentation?: string }) => <MockComponent {...props} />;
      Component.meta = { ...MockComponent.meta, pluginId: id };
      const item: AddedComponentRegistryItem = {
        ...addedComponentRegistryItemMock,
        pluginId: id,
        component: Component,
      };
      return createComponentWithMeta(item, extensionPointId);
    });
    const floatingSlot = (id: string): ExtensionSidebarSlot => ({
      componentId: getComponentIdFromComponentMeta(id, addedComponentConfigMock.title),
      pluginId: id,
      presentation: 'floating',
      dockSide: 'right',
      floatingHidden: false,
    });

    it('starts the second one clear of the first, where the first is now, while it remembers no place', () => {
      mockUsePluginComponents.mockReturnValue({ components, isLoading: false });
      mockUseExtensionSidebarContext.mockReturnValue(extensionSidebarContextMock);
      // Both start in the same natural place, 400px wide, so the second one overlaps the first until shifted.
      const rect = jest.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
        x: 1000,
        y: 500,
        left: 1000,
        top: 500,
        right: 1400,
        bottom: 900,
        width: 400,
        height: 400,
        toJSON: () => ({}),
      });
      const element = document.createElement('div');

      const { rerender } = render(<ExtensionSidebar slot={floatingSlot(ids[0])} />);
      const first = mockUseFloatingDrag.mock.lastCall?.[1];
      // It never counts itself: nothing else floats yet.
      expect(first?.getDefaultShiftX?.(element)).toBe(0);

      rerender(
        <>
          <ExtensionSidebar slot={floatingSlot(ids[0])} />
          <ExtensionSidebar slot={floatingSlot(ids[1])} />
        </>
      );
      const second = mockUseFloatingDrag.mock.calls
        .map(([, options]) => options)
        .filter((options) => options.storageKey?.endsWith(ids[1]))
        .pop();

      // Past the first one's 400px and the gap between them.
      expect(second?.getDefaultShiftX?.(element)).toBe(416);
      expect(second?.storageKey).toBe(`grafana.navigation.extensionSidebarFloatingOffset.${ids[1]}`);
      rect.mockRestore();
    });

    it('starts the second one clear of the first while a page holds the first hidden', () => {
      mockUsePluginComponents.mockReturnValue({ components, isLoading: false });
      mockUseExtensionSidebarContext.mockReturnValue(extensionSidebarContextMock);
      const visible = {
        x: 1000,
        y: 500,
        left: 1000,
        top: 500,
        right: 1400,
        bottom: 900,
        width: 400,
        height: 400,
        toJSON: () => ({}),
      };
      // Held hidden (display: none), a box has no size.
      const hidden = { ...visible, left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0, x: 0, y: 0 };
      const element = document.createElement('div');
      let firstHeld = false;
      const rect = jest.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
        this: HTMLElement
      ) {
        return this === element || !firstHeld ? visible : hidden;
      });

      const { rerender } = render(<ExtensionSidebar slot={floatingSlot(ids[0])} />);
      firstHeld = true;
      rerender(
        <>
          <ExtensionSidebar slot={{ ...floatingSlot(ids[0]), floatingHidden: true }} />
          <ExtensionSidebar slot={floatingSlot(ids[1])} />
        </>
      );
      const second = mockUseFloatingDrag.mock.calls
        .map(([, options]) => options)
        .filter((options) => options.storageKey?.endsWith(ids[1]))
        .pop();

      // Clear of where the first one comes back, past its 400px and the gap.
      expect(second?.getDefaultShiftX?.(element)).toBe(416);
      rect.mockRestore();
    });

    it('starts the first one in its natural place', () => {
      mockUsePluginComponents.mockReturnValue({ components, isLoading: false });
      mockUseExtensionSidebarContext.mockReturnValue(extensionSidebarContextMock);
      render(<ExtensionSidebar slot={{ ...floatingSlot(ids[0]), presentation: 'docked' }} />);
      const options = mockUseFloatingDrag.mock.lastCall?.[1];
      expect(options?.getDefaultShiftX?.(document.createElement('div'))).toBe(0);
    });
  });
});
