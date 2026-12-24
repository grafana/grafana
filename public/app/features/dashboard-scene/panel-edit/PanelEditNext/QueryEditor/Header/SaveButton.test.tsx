import { screen } from '@testing-library/react';

import { type DataQuery } from '@grafana/schema';

import { QueryEditorType } from '../../constants';
import { makeQueryActionTarget, renderWithQueryEditorProvider } from '../testUtils';

import { SaveButton } from './SaveButton';

// Capture the callbacks the SaveButton hands to renderSavedQueryButtons so we can invoke them
// directly, instead of standing up the whole enterprise saved-queries drawer.
let capturedOnSelectQuery: ((query: DataQuery) => void) | undefined;
let capturedOnSelectQueries: ((queries: DataQuery[]) => void) | undefined;

jest.mock('app/features/explore/QueryLibrary/QueryLibraryContext', () => ({
  useQueryLibraryContext: () => ({
    queryLibraryEnabled: true,
    isEditingQuery: false,
    setIsEditingQuery: jest.fn(),
    renderSavedQueryButtons: (options: {
      onSelectQuery: (query: DataQuery) => void;
      onSelectQueries?: (queries: DataQuery[]) => void;
    }) => {
      capturedOnSelectQuery = options.onSelectQuery;
      capturedOnSelectQueries = options.onSelectQueries;
      return <div data-testid="saved-query-buttons" />;
    },
  }),
}));

const selectedQuery: DataQuery = { refId: 'A', datasource: { uid: 'prom', type: 'prometheus' } };

describe('SaveButton', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    capturedOnSelectQuery = undefined;
    capturedOnSelectQueries = undefined;
  });

  it('renders the saved-query buttons and exposes a multi-query select callback', () => {
    renderWithQueryEditorProvider(<SaveButton target={makeQueryActionTarget(selectedQuery)} />, {
      selectedQuery,
      uiStateOverrides: { cardType: QueryEditorType.Query },
    });

    expect(screen.getByTestId('saved-query-buttons')).toBeInTheDocument();
    expect(capturedOnSelectQueries).toBeDefined();
  });

  it('replaces the target query with all the selected queries in one go and selects the first', () => {
    const updateSelectedQuery = jest.fn();
    const replaceQuery = jest.fn();
    const setSelectedQuery = jest.fn();
    const runQueries = jest.fn();
    const addQuery = jest.fn();

    renderWithQueryEditorProvider(<SaveButton target={makeQueryActionTarget(selectedQuery)} />, {
      selectedQuery,
      uiStateOverrides: { cardType: QueryEditorType.Query, setSelectedQuery },
      actionsOverrides: { updateSelectedQuery, replaceQuery, addQuery, runQueries },
    });

    const q1: DataQuery = { refId: 'X', datasource: { uid: 'prom', type: 'prometheus' } };
    const q2: DataQuery = { refId: 'Y', datasource: { uid: 'loki', type: 'loki' } };
    const q3: DataQuery = { refId: 'Z', datasource: { uid: 'tempo', type: 'tempo' } };

    capturedOnSelectQueries!([q1, q2, q3]);

    expect(replaceQuery).toHaveBeenCalledTimes(1);
    expect(replaceQuery).toHaveBeenCalledWith('A', [q1, q2, q3]);
    expect(setSelectedQuery).toHaveBeenCalledWith({ ...q1, refId: 'A' });
    expect(updateSelectedQuery).not.toHaveBeenCalled();
    expect(addQuery).not.toHaveBeenCalled();
    expect(runQueries).toHaveBeenCalledTimes(1);
    expect(jest.mocked(replaceQuery).mock.invocationCallOrder[0]).toBeLessThan(
      jest.mocked(runQueries).mock.invocationCallOrder[0]
    );
  });

  it('is a no-op when selecting an empty query list', () => {
    const replaceQuery = jest.fn();
    const setSelectedQuery = jest.fn();
    const runQueries = jest.fn();

    renderWithQueryEditorProvider(<SaveButton target={makeQueryActionTarget(selectedQuery)} />, {
      selectedQuery,
      uiStateOverrides: { cardType: QueryEditorType.Query, setSelectedQuery },
      actionsOverrides: { replaceQuery, runQueries },
    });

    capturedOnSelectQueries!([]);

    expect(replaceQuery).not.toHaveBeenCalled();
    expect(setSelectedQuery).not.toHaveBeenCalled();
    expect(runQueries).not.toHaveBeenCalled();
  });

  it('replaces the target query rather than the selected one', () => {
    const replaceQuery = jest.fn();
    const setSelectedQuery = jest.fn();
    const target: DataQuery = { refId: 'B', datasource: { uid: 'prom', type: 'prometheus' } };

    renderWithQueryEditorProvider(<SaveButton target={makeQueryActionTarget(target)} />, {
      selectedQuery,
      uiStateOverrides: { cardType: QueryEditorType.Query, setSelectedQuery },
      actionsOverrides: { replaceQuery },
    });

    const fromLibrary: DataQuery = { refId: 'X', datasource: { uid: 'prom', type: 'prometheus' } };
    capturedOnSelectQuery!(fromLibrary);

    expect(replaceQuery).toHaveBeenCalledWith('B', [fromLibrary]);
    expect(setSelectedQuery).toHaveBeenCalledWith({ ...fromLibrary, refId: 'B' });
  });

  it('still replaces a single query in place via the single-query callback', () => {
    const updateSelectedQuery = jest.fn();
    const replaceQuery = jest.fn();
    const setSelectedQuery = jest.fn();
    const runQueries = jest.fn();
    const addQuery = jest.fn();

    renderWithQueryEditorProvider(<SaveButton target={makeQueryActionTarget(selectedQuery)} />, {
      selectedQuery,
      uiStateOverrides: { cardType: QueryEditorType.Query, setSelectedQuery },
      actionsOverrides: { updateSelectedQuery, replaceQuery, addQuery, runQueries },
    });

    const single: DataQuery = { refId: 'X', datasource: { uid: 'prom', type: 'prometheus' } };
    capturedOnSelectQuery!(single);

    expect(replaceQuery).toHaveBeenCalledTimes(1);
    expect(replaceQuery).toHaveBeenCalledWith('A', [single]);
    expect(setSelectedQuery).toHaveBeenCalledWith({ ...single, refId: 'A' });
    expect(updateSelectedQuery).not.toHaveBeenCalled();
    expect(addQuery).not.toHaveBeenCalled();
    expect(runQueries).toHaveBeenCalledTimes(1);
  });
});
