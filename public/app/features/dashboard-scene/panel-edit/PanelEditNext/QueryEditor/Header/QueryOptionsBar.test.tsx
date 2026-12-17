import { fireEvent, screen, waitForElementToBeRemoved } from '@testing-library/react';

import { type DataSourceApi, type PanelData } from '@grafana/data';
import { InspectTab } from 'app/features/inspector/types';

import { QueryEditorType } from '../../constants';
import { QueryEditorDetailsSidebar } from '../Body/QueryEditorDetailsSidebar';
import { QueryOptionsOverlay } from '../QueryOptionsOverlay';
import { mockOptions, mockQueryOptionsState, renderWithQueryEditorProvider } from '../testUtils';
import { QueryOptionField } from '../types';

import { QueryOptionsBar } from './QueryOptionsBar';

const trackQueryMenuAction = jest.fn();
const trackQueryOptionsToggle = jest.fn();
const getDashboardSceneFor = jest.fn();
const panelInspectDrawerMock = jest.fn().mockImplementation((args) => ({ kind: 'panel-inspect-drawer', args }));

jest.mock('../../tracking', () => ({
  trackQueryMenuAction: (...args: unknown[]) => trackQueryMenuAction(...args),
  trackQueryOptionsToggle: (...args: unknown[]) => trackQueryOptionsToggle(...args),
}));

jest.mock('../../../../utils/utils', () => ({
  getDashboardSceneFor: (...args: unknown[]) => getDashboardSceneFor(...args),
}));

jest.mock('../../../../inspect/PanelInspectDrawer', () => ({
  PanelInspectDrawer: function PanelInspectDrawer(...args: unknown[]) {
    return panelInspectDrawerMock(...args);
  },
}));

describe('QueryOptionsBar', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('renders query inspector button', () => {
    renderWithQueryEditorProvider(<QueryOptionsBar />);

    expect(screen.getByRole('button', { name: /query inspector/i })).toBeInTheDocument();
  });

  it('opens query inspector drawer from the dashboard scene', async () => {
    const panel = { getRef: jest.fn().mockReturnValue('panel-ref-1') } as never;
    const showModal = jest.fn();
    getDashboardSceneFor.mockReturnValue({ showModal });

    const { user } = renderWithQueryEditorProvider(<QueryOptionsBar />, {
      panelState: { panel },
      uiStateOverrides: { cardType: QueryEditorType.Query },
    });

    await user.click(screen.getByRole('button', { name: /query inspector/i }));

    expect(getDashboardSceneFor).toHaveBeenCalledWith(panel);
    expect(panelInspectDrawerMock).toHaveBeenCalledWith({ panelRef: 'panel-ref-1', currentTab: InspectTab.Query });
    expect(showModal).toHaveBeenCalledWith({
      kind: 'panel-inspect-drawer',
      args: { panelRef: 'panel-ref-1', currentTab: InspectTab.Query },
    });
    expect(trackQueryMenuAction).toHaveBeenCalledWith('open_inspector', QueryEditorType.Query);
  });

  describe('query options', () => {
    const openSidebar = jest.fn();
    const closeSidebar = jest.fn();

    function renderBar(isQueryOptionsOpen: boolean, ui = <QueryOptionsBar />) {
      return renderWithQueryEditorProvider(ui, {
        uiStateOverrides: {
          queryOptions: { ...mockQueryOptionsState, isQueryOptionsOpen, openSidebar, closeSidebar },
        },
      });
    }

    it('opens the sidebar focused on its first field from the "Query options" button', async () => {
      const { user } = renderBar(false);

      await user.click(screen.getByRole('button', { name: 'Query options' }));

      expect(openSidebar).toHaveBeenCalledWith(QueryOptionField.maxDataPoints);
      expect(closeSidebar).not.toHaveBeenCalled();
      expect(trackQueryOptionsToggle).toHaveBeenCalledWith(true);
    });

    it('closes the sidebar from the "Query options" button when it is already open', async () => {
      const { user } = renderBar(true);

      await user.click(screen.getByRole('button', { name: 'Query options' }));

      expect(closeSidebar).toHaveBeenCalledTimes(1);
      expect(openSidebar).not.toHaveBeenCalled();
      expect(trackQueryOptionsToggle).toHaveBeenCalledWith(false);
    });

    it('opens the sidebar focused on the clicked option', async () => {
      const { user } = renderBar(false);

      await user.click(screen.getByRole('button', { name: 'Max data points, not set' }));

      expect(openSidebar).toHaveBeenCalledWith(QueryOptionField.maxDataPoints);
      expect(trackQueryOptionsToggle).toHaveBeenCalledWith(true);
    });

    it('opens the sidebar without a focused field from the read-only interval option', async () => {
      const { user } = renderBar(false);

      await user.click(screen.getByRole('button', { name: 'Interval not available, computed' }));

      expect(openSidebar).toHaveBeenCalledWith();
    });

    it('switches the open sidebar to the clicked option without treating the click as outside', async () => {
      const { user } = renderBar(
        true,
        <>
          <QueryOptionsBar />
          <QueryEditorDetailsSidebar />
        </>
      );

      await user.click(screen.getByRole('button', { name: 'Relative time, not set' }));

      expect(openSidebar).toHaveBeenCalledWith(QueryOptionField.relativeTime);
      expect(closeSidebar).not.toHaveBeenCalled();
    });
  });

  describe('option accessible names', () => {
    const requestData = { request: { maxDataPoints: 1000, interval: '30s' } } as unknown as PanelData;

    it('names user-set options by label and value', () => {
      renderWithQueryEditorProvider(<QueryOptionsBar />, {
        qrState: { data: requestData },
        uiStateOverrides: {
          queryOptions: {
            ...mockQueryOptionsState,
            options: {
              ...mockOptions,
              maxDataPoints: 500,
              minInterval: '10s',
              timeRange: { from: '2h', shift: '1d/d' },
            },
          },
        },
      });

      expect(screen.getByRole('button', { name: 'Max data points 500' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Min interval 10s' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Relative time 2h' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Time shift 1d/d' })).toBeInTheDocument();
    });

    it('announces unset options as defaults or not set instead of the displayed placeholder', () => {
      renderWithQueryEditorProvider(<QueryOptionsBar />, {
        qrState: { data: requestData },
        dsState: { datasource: { interval: '15s' } as unknown as DataSourceApi },
      });

      expect(screen.getByRole('button', { name: 'Max data points 1000, default' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Min interval 15s, default' })).toBeInTheDocument();
      // The pills display the "1h" placeholder, which is not a real value.
      expect(screen.getByRole('button', { name: 'Relative time, not set' })).toHaveTextContent('1h');
      expect(screen.getByRole('button', { name: 'Time shift, not set' })).toHaveTextContent('1h');
    });

    it('announces an unset min interval as no limit when the data source has no default', () => {
      renderWithQueryEditorProvider(<QueryOptionsBar />);

      expect(screen.getByRole('button', { name: 'Min interval No limit, default' })).toBeInTheDocument();
    });

    it('announces the computed interval value', () => {
      renderWithQueryEditorProvider(<QueryOptionsBar />, { qrState: { data: requestData } });

      expect(screen.getByRole('button', { name: 'Interval 30s, computed' })).toBeInTheDocument();
    });
  });

  describe('query options sidebar from the keyboard', () => {
    function renderWithSidebar() {
      const result = renderWithQueryEditorProvider(
        <>
          <QueryOptionsBar />
          <QueryOptionsOverlay>
            <button>Edit query</button>
          </QueryOptionsOverlay>
        </>,
        { statefulQueryOptions: true }
      );
      return { ...result, toggle: screen.getByRole('button', { name: 'Query options' }) };
    }

    it.each([
      { name: 'Enter', key: '{Enter}' },
      { name: 'Space', key: ' ' },
    ])('toggles the sidebar open and closed with $name on the "Query options" button', async ({ key }) => {
      const { user, toggle } = renderWithSidebar();
      expect(toggle).toHaveAttribute('aria-expanded', 'false');
      toggle.focus();

      await user.keyboard(key);

      const sidebar = screen.getByRole('region', { name: 'Query options' });
      expect(toggle).toHaveAttribute('aria-expanded', 'true');
      expect(toggle).toHaveAttribute('aria-controls', sidebar.id);
      expect(screen.getByLabelText('Max data points')).toHaveFocus();

      toggle.focus();
      await user.keyboard(key);

      expect(toggle).toHaveAttribute('aria-expanded', 'false');
      await waitForElementToBeRemoved(sidebar);
    });

    it('opens the sidebar with Enter on the read-only Interval option, focuses the sidebar and keeps it open on a repeat press', async () => {
      const { user, toggle } = renderWithSidebar();
      const interval = screen.getByRole('button', { name: 'Interval not available, computed' });
      interval.focus();

      await user.keyboard('{Enter}');

      const sidebar = screen.getByRole('region', { name: 'Query options' });
      expect(sidebar).toHaveFocus();
      expect(interval).toHaveAccessibleName('Interval not available, computed');

      interval.focus();
      await user.keyboard('{Enter}');

      expect(sidebar).toBeInTheDocument();
      expect(toggle).toHaveAttribute('aria-expanded', 'true');
    });

    it('stays open when Tab moves focus on from the "Query options" button', async () => {
      const { user, toggle } = renderWithSidebar();
      toggle.focus();
      await user.keyboard('{Enter}');
      toggle.focus();

      await user.tab();

      expect(toggle).toHaveAttribute('aria-expanded', 'true');
    });

    it('closes on Escape inside the sidebar, returns focus to the opener and keeps Escape from the global keybindings', async () => {
      const onDocumentKeyDown = jest.fn();
      const { user, toggle } = renderWithSidebar();
      toggle.focus();
      await user.keyboard('{Enter}');
      expect(screen.getByLabelText('Max data points')).toHaveFocus();
      document.addEventListener('keydown', onDocumentKeyDown);

      await user.keyboard('{Escape}');
      document.removeEventListener('keydown', onDocumentKeyDown);

      expect(toggle).toHaveAttribute('aria-expanded', 'false');
      expect(toggle).toHaveFocus();
      expect(onDocumentKeyDown).not.toHaveBeenCalled();
    });

    it('returns focus to the opener when Escape closes the sidebar from a field info icon', async () => {
      const { user, toggle } = renderWithSidebar();
      toggle.focus();
      await user.keyboard('{Enter}');
      await user.click(screen.getByLabelText('Min interval'));
      // Shift+Tab lands on the field's info icon, a tooltip trigger that is not an input.
      await user.tab({ shift: true });
      expect(screen.getByRole('region', { name: 'Query options' })).toContainElement(
        document.activeElement as HTMLElement
      );
      expect(document.activeElement).not.toBeInstanceOf(HTMLInputElement);

      // The first Escape dismisses the icon's tooltip, the second closes the sidebar.
      await user.keyboard('{Escape}{Escape}');

      expect(toggle).toHaveAttribute('aria-expanded', 'false');
      expect(toggle).toHaveFocus();
    });

    it('closes on Escape from the "Query options" button without reaching the global keybindings', async () => {
      const onDocumentKeyDown = jest.fn();
      const { user, toggle } = renderWithSidebar();
      toggle.focus();
      await user.keyboard('{Enter}');
      toggle.focus();
      document.addEventListener('keydown', onDocumentKeyDown);

      await user.keyboard('{Escape}');
      document.removeEventListener('keydown', onDocumentKeyDown);

      expect(toggle).toHaveAttribute('aria-expanded', 'false');
      expect(toggle).toHaveFocus();
      expect(onDocumentKeyDown).not.toHaveBeenCalled();
    });

    it('closes the sidebar on a click outside it', async () => {
      const { user, toggle } = renderWithSidebar();
      toggle.focus();
      await user.keyboard('{Enter}');
      expect(toggle).toHaveAttribute('aria-expanded', 'true');

      await user.click(document.body);

      expect(toggle).toHaveAttribute('aria-expanded', 'false');
    });
  });

  // The fade marks options clipped off the end. A fixed one would leave the last option faded with
  // the list scrolled all the way to it.
  describe('clipped-edge fade', () => {
    afterEach(() => {
      jest.restoreAllMocks();
    });

    /** jsdom has no layout, so give the item list a 300px scroll port over 500px of options. */
    function stubOverflow() {
      jest.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(300);
      jest.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(500);
    }

    function getItemList() {
      return screen.getByRole('button', { name: /^max data points/i }).closest('ul')!;
    }

    it('fades the end while options are clipped', () => {
      stubOverflow();
      renderWithQueryEditorProvider(<QueryOptionsBar />);

      expect(getComputedStyle(getItemList()).maskImage).toContain('linear-gradient');
    });

    it('drops the fade once scrolled to the end', () => {
      stubOverflow();
      renderWithQueryEditorProvider(<QueryOptionsBar />);
      const list = getItemList();

      list.scrollLeft = 200;
      fireEvent.scroll(list);

      expect(getComputedStyle(list).maskImage).toBe('');
    });
  });
});
