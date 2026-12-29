import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axe from 'axe-core';
import { seedDataSources } from 'test/helpers/seedDataSources';

import { type ResolvedSystemTransformations, standardTransformersRegistry } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { reportInteraction } from '@grafana/runtime';
import { type DataQuery } from '@grafana/schema';
import { getStandardTransformers } from 'app/features/transformers/standardTransformers';

import { type QueryEditorUIState } from '../QueryEditorContext';
import { dashboardDsSettingsMock, ds1SettingsMock, renderWithQueryEditorProvider } from '../testUtils';
import { type Transformation } from '../types';

import { QueriesAndTransformationsView } from './QueriesAndTransformationsView';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
}));

const mockQueryLibrary = { queryLibraryEnabled: false, openDrawer: jest.fn() };

jest.mock('app/features/explore/QueryLibrary/QueryLibraryContext', () => ({
  ...jest.requireActual('app/features/explore/QueryLibrary/QueryLibraryContext'),
  useQueryLibraryContext: () => mockQueryLibrary,
}));

jest.mock('app/features/explore/QueryLibrary/utils/identity', () => ({
  hasSavedQueryReadPermissions: () => true,
}));

const mockReportInteraction = jest.mocked(reportInteraction);

const organizeTransformation: Transformation = {
  transformId: 'organize',
  registryItem: undefined,
  transformConfig: { id: 'organize', options: {} },
};

describe('QueryEditorSidebar', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockQueryLibrary.queryLibraryEnabled = false;
    seedDataSources([ds1SettingsMock], { legacySrv: 'none' });
  });

  describe('plugin-registered transformations', () => {
    beforeAll(() => {
      standardTransformersRegistry.setInit(getStandardTransformers);
    });

    function renderWithSystemTransformations(
      transformations = [organizeTransformation],
      systemTransformations: ResolvedSystemTransformations = {
        prepend: [{ id: 'limit', options: {} }],
        append: [{ id: 'reduce', options: {} }],
      },
      uiStateOverrides: Partial<QueryEditorUIState> = {}
    ) {
      renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
        transformations,
        panelState: { systemTransformations },
        uiStateOverrides,
      });

      return screen.getAllByTestId(selectors.components.Transforms.systemTransformationRow);
    }

    it('lists them around the user transformations, in pipeline order', async () => {
      const [prepended, appended] = renderWithSystemTransformations();

      // The user cards remount once the drag and drop library has loaded.
      await waitFor(() => {
        expect(document.querySelector('[data-rfd-droppable-id="query-sidebar-transformations"]')).toBeInTheDocument();
      });

      // Named from the registry, so the row reads the way the transformation does everywhere else.
      expect(prepended).toHaveTextContent('Limit');
      expect(appended).toHaveTextContent('Reduce');

      // Position is the only thing conveying when each group runs, so it has to be the DOM order and
      // not just the two rows being present.
      const userCard = screen.getByRole('button', { name: 'organize' });
      expect(prepended.compareDocumentPosition(userCard)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
      expect(appended.compareDocumentPosition(userCard)).toBe(Node.DOCUMENT_POSITION_PRECEDING);

      // The order is not announced, so the group labels have to say it in words.
      expect(
        screen.getByRole('list', { name: 'Panel transformations, applied before your transformations' })
      ).toContainElement(prepended);
      expect(
        screen.getByRole('list', { name: 'Panel transformations, applied after your transformations' })
      ).toContainElement(appended);
    });

    it('shows the placeholder for a new transformation where it will be added', () => {
      const [prepended, appended] = renderWithSystemTransformations([], undefined, { pendingTransformation: {} });

      // New ones go to the end of the user's list, which is still ahead of the appended group.
      const placeholder = screen.getByText('New Transformation');
      expect(prepended.compareDocumentPosition(placeholder)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
      expect(appended.compareDocumentPosition(placeholder)).toBe(Node.DOCUMENT_POSITION_PRECEDING);
    });

    it('still names a transformation the registry cannot', () => {
      const [unknown, custom] = renderWithSystemTransformations([], {
        prepend: [{ id: 'not-registered', options: {} }, jest.fn()],
        append: [],
      });

      expect(unknown).toHaveTextContent('not-registered');
      expect(custom).toHaveTextContent('Custom transformation (code defined)');
    });

    it('renders them read-only, with none of the card affordances', async () => {
      const [prepended] = renderWithSystemTransformations([]);

      await userEvent.hover(prepended);
      expect(await screen.findByRole('tooltip')).toHaveTextContent('Added automatically by the panel. Read-only.');

      // A `SidebarCard` is a role=button with delete/hide actions. There is nothing to select here —
      // a system transformation has no editor — and nothing to reorder or remove.
      expect(prepended).not.toHaveAttribute('role', 'button');
      expect(prepended.querySelector('button')).toBeNull();
    });

    it('replaces the empty state when the user has no transformations of their own', () => {
      // The section is showing rows, so "No transformations" would contradict what is on screen.
      expect(renderWithSystemTransformations([])).toHaveLength(2);
      expect(screen.queryByText('No transformations')).not.toBeInTheDocument();
    });
  });

  it('should always render transformations section even when no transformations exist', async () => {
    const queries: DataQuery[] = [{ refId: 'A', datasource: { type: 'test', uid: 'test' } }];

    renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
      queries,
      selectedQuery: queries[0],
    });

    await waitFor(() => {
      expect(document.querySelector('[data-rfd-droppable-id="query-sidebar-queries"]')).toBeInTheDocument();
    });

    expect(screen.getByText('Transformations')).toBeInTheDocument();
  });

  it('should render queries section even when no queries exist', () => {
    renderWithQueryEditorProvider(<QueriesAndTransformationsView />);

    // Should still render the queries section header
    expect(screen.getByText(/queries & expressions/i)).toBeInTheDocument();
  });

  it('shows an empty state in each section when there are no cards', () => {
    renderWithQueryEditorProvider(<QueriesAndTransformationsView />, { queries: [], transformations: [] });

    expect(screen.getByText('No queries or expressions')).toBeInTheDocument();
    expect(screen.getByText('No transformations')).toBeInTheDocument();
  });

  it('does not show section empty states when queries exist but transformations do not', async () => {
    const queries: DataQuery[] = [{ refId: 'A', datasource: { type: 'test', uid: 'test' } }];

    renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
      queries,
      transformations: [],
      selectedQuery: queries[0],
    });

    expect(await screen.findByAltText('Test logo')).toBeInTheDocument();
    expect(screen.queryByText('No queries or expressions')).not.toBeInTheDocument();
    expect(screen.queryByText('No transformations')).not.toBeInTheDocument();
  });

  it('hides the queries empty state while a pending expression ghost card is shown', () => {
    renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
      queries: [],
      transformations: [],
      uiStateOverrides: { pendingExpression: { insertAfter: '' } },
    });

    expect(screen.queryByText('No queries or expressions')).not.toBeInTheDocument();
    expect(screen.getByText('No transformations')).toBeInTheDocument();
  });

  it('should only render DataTransformerConfig cards and not CustomTransformerDefinition', async () => {
    const queries: DataQuery[] = [{ refId: 'A', datasource: { type: 'test', uid: 'test' } }];

    const transformations: Transformation[] = [
      organizeTransformation,
      { transformId: 'reduce', registryItem: undefined, transformConfig: { id: 'reduce', options: {} } },
    ];

    renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
      queries,
      transformations,
      selectedQuery: queries[0],
    });

    expect(await screen.findByAltText('Test logo')).toBeInTheDocument();

    // getByRole throws on duplicates, so this also asserts exactly one card each.
    expect(screen.getByRole('button', { name: 'organize' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'reduce' })).toBeInTheDocument();
  });

  it('should handle mix of query cards and transformation cards', async () => {
    const queries: DataQuery[] = [
      { refId: 'A', datasource: { type: 'test', uid: 'test' } },
      { refId: 'B', datasource: { type: 'test', uid: 'test' } },
    ];

    renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
      queries,
      transformations: [organizeTransformation],
      selectedQuery: queries[0],
    });

    // Should render both query cards, each with its data source logo
    expect(await screen.findAllByAltText('Test logo')).toHaveLength(2);
    expect(screen.getByRole('button', { name: 'A' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'B' })).toBeInTheDocument();

    // Should render transformation card
    expect(screen.getByRole('button', { name: 'organize' })).toBeInTheDocument();
  });

  it('renders draggable cards with their actions without nesting interactive controls', async () => {
    const queries: DataQuery[] = [{ refId: 'A', datasource: { type: 'test', uid: 'test' } }];

    const { container } = renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
      queries,
      transformations: [organizeTransformation],
      selectedQuery: queries[0],
    });

    await waitFor(() => expect(container.querySelector('[data-rfd-drag-handle-draggable-id="A"]')).toBeInTheDocument());
    expect(screen.getByRole('button', { name: /remove query/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /remove transformation/i })).toBeInTheDocument();

    const results = await axe.run(container, { runOnly: ['nested-interactive'] });

    expect(results.violations.flatMap((violation) => violation.nodes.map((node) => node.html))).toEqual([]);
  });

  it('gives every query and transformation card a keyboard reorder handle named after the card', async () => {
    const queries: DataQuery[] = [{ refId: 'A', datasource: { type: 'test', uid: 'test' } }];

    renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
      queries,
      transformations: [organizeTransformation],
      selectedQuery: queries[0],
    });

    // The test type config capitalises type labels; production uses lowercase ones.
    expect(await screen.findByRole('button', { name: /^reorder query A$/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^reorder transformation organize$/i })).toBeInTheDocument();
  });

  it('offers no reorder handles in multi-select mode, where dragging is disabled', async () => {
    const queries: DataQuery[] = [{ refId: 'A', datasource: { type: 'test', uid: 'test' } }];

    const { container } = renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
      queries,
      transformations: [organizeTransformation],
      selectedQuery: queries[0],
      uiStateOverrides: { multiSelectMode: true },
    });

    await waitFor(() =>
      expect(container.querySelector('[data-rfd-droppable-id="query-sidebar-queries"]')).toBeInTheDocument()
    );
    expect(screen.getByRole('button', { name: 'A' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Reorder/ })).not.toBeInTheDocument();
  });

  describe('Queries & Expressions header split button', () => {
    it('adds a query at the end and selects it in one click', async () => {
      const queries: DataQuery[] = [{ refId: 'A', datasource: { type: 'test', uid: 'test' } }];
      const addQuery = jest.fn().mockReturnValue('B');
      const setSelectedQuery = jest.fn();

      const { user } = renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
        queries,
        selectedQuery: queries[0],
        actionsOverrides: { addQuery },
        uiStateOverrides: { setSelectedQuery },
      });

      await user.click(screen.getByRole('button', { name: 'Add query' }));

      expect(screen.queryByRole('menu')).not.toBeInTheDocument();
      expect(addQuery).toHaveBeenCalledWith(undefined, undefined);
      expect(setSelectedQuery).toHaveBeenCalledWith({ refId: 'B', hide: false });
      expect(mockReportInteraction).toHaveBeenCalledWith(
        'grafana_panel_edit_next_interaction',
        { action: 'add_query', source: 'new_query', card_source: 'section_header', editor: 'next' },
        undefined
      );
    });

    it('opens a menu with the query options followed by Add transformation', async () => {
      const { user } = renderWithQueryEditorProvider(<QueriesAndTransformationsView />);

      await user.click(screen.getByRole('button', { name: 'More add options' }));

      const itemNames = screen.getAllByRole('menuitem').map((item) => item.textContent);
      expect(itemNames).toEqual(['Add query', 'Add expression', 'Add transformation']);
    });

    it('should expand collapsed queries section when adding an expression', async () => {
      const queries: DataQuery[] = [{ refId: 'A', datasource: { type: 'test', uid: 'test' } }];

      const { user } = renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
        queries,
        selectedQuery: queries[0],
      });

      await user.click(screen.getByRole('button', { name: /queries & expressions/i }));
      expect(screen.queryByRole('button', { name: 'A' })).not.toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: 'More add options' }));
      await user.click(screen.getByRole('menuitem', { name: /add expression/i }));

      expect(screen.getByRole('button', { name: 'A' })).toBeInTheDocument();
    });

    it('should expand collapsed queries section when opening the saved query picker', async () => {
      mockQueryLibrary.queryLibraryEnabled = true;
      const queries: DataQuery[] = [{ refId: 'A', datasource: { type: 'test', uid: 'test' } }];

      const { user } = renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
        queries,
        selectedQuery: queries[0],
      });

      await user.click(screen.getByRole('button', { name: /queries & expressions/i }));
      expect(screen.queryByRole('button', { name: 'A' })).not.toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: 'More add options' }));
      await user.click(screen.getByRole('menuitem', { name: 'Add saved query' }));

      expect(mockQueryLibrary.openDrawer).toHaveBeenCalled();
      expect(screen.getByRole('button', { name: 'A' })).toBeInTheDocument();
    });

    it.each([
      { state: 'collapsed', collapse: true },
      { state: 'open', collapse: false },
    ])('starts the transformation picker from the menu with Transformations $state', async ({ collapse }) => {
      const setPendingTransformation = jest.fn();

      const { user } = renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
        transformations: [organizeTransformation],
        uiStateOverrides: { setPendingTransformation },
      });

      if (collapse) {
        await user.click(screen.getByRole('button', { name: /^transformations$/i }));
        expect(screen.queryByRole('button', { name: 'organize' })).not.toBeInTheDocument();
      }

      await user.click(screen.getByRole('button', { name: 'More add options' }));
      await user.click(screen.getByRole('menuitem', { name: 'Add transformation' }));

      expect(screen.getByRole('button', { name: 'organize' })).toBeInTheDocument();
      expect(setPendingTransformation).toHaveBeenCalledWith({ insertAfter: undefined });
      expect(mockReportInteraction).toHaveBeenCalledWith(
        'grafana_panel_edit_next_interaction',
        { action: 'add_transformation_initiated', source: 'section_header' },
        undefined
      );
    });

    it('should disable "Add expression" when panel datasource is dashboard datasource', async () => {
      const queries: DataQuery[] = [{ refId: 'A', datasource: { type: 'dashboard', uid: '-- Dashboard --' } }];

      const { user } = renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
        queries,
        selectedQuery: queries[0],
        dsState: { dsSettings: dashboardDsSettingsMock },
      });

      await user.click(screen.getByRole('button', { name: 'More add options' }));

      expect(screen.getByRole('menuitem', { name: /add expression/i })).toBeDisabled();
    });
  });

  it('starts the transformation picker from the Transformations header without a menu', async () => {
    const setPendingTransformation = jest.fn();

    const { user } = renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
      uiStateOverrides: { setPendingTransformation },
    });

    await user.click(screen.getByRole('button', { name: 'Add transformation' }));

    expect(screen.queryByRole('menu')).not.toBeInTheDocument();
    expect(setPendingTransformation).toHaveBeenCalledWith({ insertAfter: undefined });
    expect(mockReportInteraction).toHaveBeenCalledWith(
      'grafana_panel_edit_next_interaction',
      { action: 'add_transformation_initiated', source: 'section_header' },
      undefined
    );
  });

  it('should render "Add below" buttons for both query/expression and transformation cards', async () => {
    const queries: DataQuery[] = [
      { refId: 'A', datasource: { type: 'test', uid: 'test' } },
      { refId: 'B', datasource: { type: 'test', uid: 'test' } },
    ];

    renderWithQueryEditorProvider(<QueriesAndTransformationsView />, {
      queries,
      transformations: [organizeTransformation],
      selectedQuery: queries[0],
    });

    expect(await screen.findAllByAltText('Test logo')).toHaveLength(2);

    // Query cards should have an "Add below" button
    expect(screen.getByRole('button', { name: /add below A/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /add below B/i })).toBeInTheDocument();

    // Transformation cards should also have an add button
    expect(screen.getByRole('button', { name: /add transformation below organize/i })).toBeInTheDocument();
  });
});
