import { render, screen } from 'test/test-utils';

import { Components } from '@grafana/e2e-selectors';
import { useMediaQueryMinWidth } from 'app/core/hooks/useMediaQueryMinWidth';

import { useExtensionSidebarContext } from '../ExtensionSidebar/ExtensionSidebarProvider';
import {
  createExtensionSidebarContext,
  createExtensionSidebarSlot,
} from '../ExtensionSidebar/extensionSidebarTestUtils';

import { SingleTopBarActions } from './SingleTopBarActions';

jest.mock('app/core/hooks/useMediaQueryMinWidth');

jest.mock('../ExtensionSidebar/ExtensionSidebarProvider', () => ({
  ...jest.requireActual('../ExtensionSidebar/ExtensionSidebarProvider'),
  useExtensionSidebarContext: jest.fn(),
}));

const docked = (dockSide: 'left' | 'right' | 'bottom') => createExtensionSidebarSlot({ dockSide });
const openSidebarContext = createExtensionSidebarContext({ slots: [docked('right')] });

/** The declarations of the class rules on `element`. */
const stylesFor = (element: Element) => {
  const selectors = new Set(Array.from(element.classList, (className) => `.${className}`));
  return Array.from(document.styleSheets)
    .flatMap((sheet) => Array.from(sheet.cssRules))
    .filter((rule): rule is CSSStyleRule => rule instanceof CSSStyleRule && selectors.has(rule.selectorText))
    .map((rule) => rule.style.cssText)
    .join('\n');
};

describe('SingleTopBarActions', () => {
  beforeEach(() => {
    jest.mocked(useMediaQueryMinWidth).mockReturnValue(true);
  });

  it('leaves room for the sidebar docked on the right', () => {
    jest.mocked(useExtensionSidebarContext).mockReturnValue(openSidebarContext);
    render(<SingleTopBarActions actions={<button type="button">Action</button>} />);

    expect(stylesFor(screen.getByTestId(Components.NavToolbar.container))).toContain('max-width: calc(100% - 300px)');
  });

  it.each(['left', 'bottom'] as const)('keeps its full width while the sidebar is docked on the %s', (dockSide) => {
    jest
      .mocked(useExtensionSidebarContext)
      .mockReturnValue(createExtensionSidebarContext({ slots: [docked(dockSide)] }));
    render(<SingleTopBarActions actions={<button type="button">Action</button>} />);

    expect(stylesFor(screen.getByTestId(Components.NavToolbar.container))).not.toContain('max-width');
  });

  it('leaves room for a right dock beside a left one', () => {
    jest.mocked(useExtensionSidebarContext).mockReturnValue(
      createExtensionSidebarContext({
        slots: [docked('left'), createExtensionSidebarSlot({ pluginId: 'other-plugin', dockSide: 'right' })],
      })
    );
    render(<SingleTopBarActions actions={<button type="button">Action</button>} />);

    expect(stylesFor(screen.getByTestId(Components.NavToolbar.container))).toContain('max-width: calc(100% - 300px)');
  });
});
