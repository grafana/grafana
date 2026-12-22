import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TestProvider } from 'test/helpers/TestProvider';

import { selectors } from '@grafana/e2e-selectors';
import { CustomVariable, SceneVariableSet } from '@grafana/scenes';

import { configureStore } from '../../../store/configureStore';
import { makeExplorePaneState } from '../state/utils';

import { ExploreVariableEditor } from './ExploreVariableEditor';

jest.mock('@grafana/runtime', () => {
  const actual = jest.requireActual('@grafana/runtime');
  return {
    ...actual,
    reportInteraction: jest.fn(),
  };
});

function createStoreWithPane(variableSet: SceneVariableSet) {
  const store = configureStore();
  const paneState = makeExplorePaneState({ variableSet });
  store.getState().explore.panes = { left: paneState };
  return store;
}

function renderEditor(props: {
  variableSet?: SceneVariableSet;
  initialVariableKey?: string;
  initialDraftName?: string;
  onClose?: () => void;
}) {
  const variableSet = props.variableSet ?? new SceneVariableSet({ variables: [] });
  const onClose = props.onClose ?? jest.fn();
  const store = createStoreWithPane(variableSet);

  return {
    onClose,
    store,
    ...render(
      <TestProvider store={store}>
        <ExploreVariableEditor
          exploreId="left"
          variableSet={variableSet}
          initialVariableKey={props.initialVariableKey}
          initialDraftName={props.initialDraftName}
          onClose={onClose}
        />
      </TestProvider>
    ),
  };
}

describe('ExploreVariableEditor', () => {
  it('renders empty state when opened with no variables and creates a custom variable on Add', async () => {
    const user = userEvent.setup();
    const { store } = renderEditor({});

    expect(screen.getByText('No variables defined yet.')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /add variable/i }));

    expect(store.getState().explore.panes['left']?.variableSet.state.variables).toHaveLength(1);
    expect(store.getState().explore.panes['left']?.variableSet.state.variables[0]).toBeInstanceOf(CustomVariable);
  });

  it('opens editor form directly for initialVariableKey without type or display selectors', async () => {
    const variable = new CustomVariable({ name: 'custom0', query: 'a,b' });
    const variableSet = new SceneVariableSet({ variables: [variable] });
    renderEditor({ variableSet, initialVariableKey: variable.state.key });

    const editorForm = await screen.findByRole('form', { name: /variable editor form/i });
    expect(editorForm).toBeInTheDocument();
    expect(screen.queryByLabelText(/variable type/i)).not.toBeInTheDocument();
    expect(
      screen.queryByTestId(selectors.pages.Dashboard.Settings.Variables.Edit.General.generalDisplaySelect)
    ).not.toBeInTheDocument();
  });

  it('lists existing variables, supports editing, and confirms deletion once', async () => {
    const user = userEvent.setup();
    const v1 = new CustomVariable({ name: 'myvar', query: 'a,b,c' });
    const v2 = new CustomVariable({ name: 'othervar', query: 'x,y' });
    const variableSet = new SceneVariableSet({ variables: [v1, v2] });
    const { store } = renderEditor({ variableSet });

    expect(screen.getByText('myvar')).toBeInTheDocument();
    expect(screen.getByText('othervar')).toBeInTheDocument();

    // Edit first variable and go back to list
    await user.click(screen.getByRole('button', { name: 'Edit myvar' }));
    expect(await screen.findByRole('form', { name: /variable editor form/i })).toBeInTheDocument();

    await user.click(screen.getByTestId(selectors.pages.Dashboard.Settings.Variables.Edit.General.applyButton));
    expect(await screen.findByText('othervar')).toBeInTheDocument();

    // Delete from list shows confirmation modal and removes on confirm
    await user.click(screen.getByRole('button', { name: 'Delete myvar' }));
    expect(screen.getByText('Delete variable')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /^delete$/i }));

    expect(store.getState().explore.panes['left']?.variableSet.state.variables.map((v) => v.state.name)).toEqual([
      'othervar',
    ]);
  });

  it('deletes from editor with a single confirmation modal', async () => {
    const user = userEvent.setup();
    const v1 = new CustomVariable({ name: 'toDelete', query: 'a,b' });
    const variableSet = new SceneVariableSet({ variables: [v1] });
    const { store } = renderEditor({ variableSet, initialVariableKey: v1.state.key });

    await screen.findByRole('form', { name: /variable editor form/i });
    await user.click(screen.getByRole('button', { name: /^delete$/i }));

    // Confirm in VariableEditorForm's modal
    const confirmButton = await screen.findByRole('button', { name: /delete variable/i });
    await user.click(confirmButton);

    await waitFor(() => {
      expect(store.getState().explore.panes['left']?.variableSet.state.variables).toHaveLength(0);
    });
    // Must not open a second confirmation modal
    expect(screen.queryByText(/are you sure you want to delete/i)).not.toBeInTheDocument();
  });

  it('validates reserved and duplicate variable names', async () => {
    const user = userEvent.setup();
    const existingVar = new CustomVariable({ name: 'existing', query: 'a' });
    const editedVar = new CustomVariable({ name: 'custom0', query: '' });
    const variableSet = new SceneVariableSet({ variables: [existingVar, editedVar] });
    renderEditor({ variableSet, initialVariableKey: editedVar.state.key });

    const nameInput = await screen.findByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.General.generalNameInputV2
    );

    await user.clear(nameInput);
    await user.type(nameInput, '__reserved');
    await waitFor(() => {
      expect(
        screen.getByText("Template names cannot begin with '__', that's reserved for Grafana's global variables")
      ).toBeInTheDocument();
    });

    await user.clear(nameInput);
    await user.type(nameInput, 'existing');
    await waitFor(() => {
      expect(screen.getByText(/variable with the same name already exists/i)).toBeInTheDocument();
    });
  });

  it('removes an untouched draft variable when closing the drawer, but keeps it if edited', async () => {
    const user = userEvent.setup();
    const untouched = new CustomVariable({ name: 'custom0', query: '' });
    const set1 = new SceneVariableSet({ variables: [untouched] });
    const { store: store1, unmount } = renderEditor({
      variableSet: set1,
      initialVariableKey: untouched.state.key,
      initialDraftName: 'custom0',
    });

    await screen.findByRole('form', { name: /variable editor form/i });
    await user.click(screen.getByRole('button', { name: /close/i }));
    expect(store1.getState().explore.panes['left']?.variableSet.state.variables).toHaveLength(0);
    unmount();

    const edited = new CustomVariable({ name: 'custom0', query: '' });
    const set2 = new SceneVariableSet({ variables: [edited] });
    const { store: store2 } = renderEditor({
      variableSet: set2,
      initialVariableKey: edited.state.key,
      initialDraftName: 'custom0',
    });

    const nameInput = await screen.findByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.General.generalNameInputV2
    );
    await user.clear(nameInput);
    await user.type(nameInput, 'env');
    await user.click(screen.getByRole('button', { name: /close/i }));
    expect(store2.getState().explore.panes['left']?.variableSet.state.variables.map((v) => v.state.name)).toEqual([
      'env',
    ]);
  });
});
