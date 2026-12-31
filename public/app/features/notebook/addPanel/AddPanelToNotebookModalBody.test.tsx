import { fireEvent, render, screen, waitFor, within } from 'test/test-utils';

import { onInteraction, setEchoSrv } from '@grafana/runtime';
import { mockComboboxRect } from '@grafana/test-utils';
import { createSuccessNotification } from 'app/core/copy/appNotification';
import { contextSrv } from 'app/core/services/context_srv';
import { Echo } from 'app/core/services/echo/Echo';
import { AccessControlAction } from 'app/types/accessControl';

import { NotebookConflictError } from '../api/notebookResource';
import { type NotebookRow } from '../list/useNotebooksList';
import { defaultPanelKind, type PanelKind } from '../types';

import { type AddNotebookCell, AddPanelToNotebookModalBody } from './AddPanelToNotebookModalBody';
import { addToExistingNotebook, createNotebookWithContent } from './addPanelToNotebook';
import { type CapturedTimeRange } from './capturedTimeRange';
import { setRecentNotebook } from './recentNotebook';
import { useNotebookPicker } from './useNotebookPicker';

jest.mock('./useNotebookPicker', () => ({
  ...jest.requireActual('./useNotebookPicker'),
  useNotebookPicker: jest.fn(),
}));

jest.mock('./addPanelToNotebook', () => ({
  ...jest.requireActual('./addPanelToNotebook'),
  addToExistingNotebook: jest.fn(),
  createNotebookWithContent: jest.fn(),
}));

jest.mock('./recentNotebook', () => ({ setRecentNotebook: jest.fn() }));

jest.mock('app/core/services/context_srv');

// The existing route's tag filter offers the library's tags, which reads a facet off this module. It
// calls injectEndpoints on the real client as it loads, which nothing here provides.
jest.mock('../list/notebookSearchApi', () => ({
  useLazyNotebookFieldFacetQuery: jest.fn(() => [
    jest.fn().mockResolvedValue({ data: { items: [], facets: { tags: [{ value: 'latency', count: 1 }] } } }),
  ]),
}));

jest.mock('app/core/copy/appNotification', () => ({
  ...jest.requireActual('app/core/copy/appNotification'),
  createSuccessNotification: jest.fn(jest.requireActual('app/core/copy/appNotification').createSuccessNotification),
}));

const mockUseNotebookPicker = jest.mocked(useNotebookPicker);
const addToExisting = jest.mocked(addToExistingNotebook);
const createWithContent = jest.mocked(createNotebookWithContent);
const mockContextSrv = jest.mocked(contextSrv);
const mockCreateSuccessNotification = jest.mocked(createSuccessNotification);

function row(uid: string, title: string): NotebookRow {
  return {
    uid,
    title,
    tags: [],
    authorUid: 'user:1',
    authorName: 'Marcus Chen',
    created: Date.UTC(2026, 0, 1),
    updated: Date.UTC(2026, 0, 1),
  };
}

function setPicker(overrides: Partial<ReturnType<typeof useNotebookPicker>> = {}) {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the modal reads only these fields
  mockUseNotebookPicker.mockReturnValue({
    rows: [row('nb1', 'Q2 latency regression'), row('nb2', 'Checkout error spike')],
    isFiltered: false,
    isTruncated: false,
    isLoading: false,
    isReloading: false,
    isLoadingMore: false,
    error: undefined,
    searchQuery: '',
    setSearchQuery: jest.fn(),
    createdByMe: false,
    setCreatedByMe: jest.fn(),
    canFilterByMe: true,
    tagFilter: [],
    setTagFilter: jest.fn(),
    sort: 'updated',
    setSort: jest.fn(),
    ...overrides,
  } as ReturnType<typeof useNotebookPicker>);
}

/** Both granted unless told otherwise — the two tabs are gated on different actions. */
function grant(permissions: string[]) {
  mockContextSrv.hasPermission.mockImplementation((permission) => permissions.includes(permission));
}

function panel(): PanelKind {
  const base = defaultPanelKind();
  return { ...base, spec: { ...base.spec, id: 1, title: 'p95 latency' } };
}

/** The heading button is the card's only control, and is what actually selects a notebook. */
function selectNotebook(title: string) {
  return screen.getByRole('radio', { name: title });
}

function isNotebookRadio(el: Element | null) {
  return el?.getAttribute('name') === 'notebook-picker';
}

/** Tabs forward until focus lands in the notebook list, so the test does not depend on what precedes it. */
async function tabIntoNotebooks(user: ReturnType<typeof render>['user']) {
  for (let i = 0; i < 30 && !isNotebookRadio(document.activeElement); i++) {
    await user.tab();
  }
}

/**
 * The modal opens on "New notebook", matching the add-to-dashboard modal, so anything exercising the
 * picker has to ask for the other route first.
 */
async function chooseExisting(user: ReturnType<typeof render>['user']) {
  await user.click(screen.getByRole('radio', { name: 'Existing notebook' }));
}

/** A relative window, so the lock starts off and the panel reaches the write exactly as built. */
const RELATIVE_CAPTURE: CapturedTimeRange = { from: 'now-6h', to: 'now', timeZone: 'utc' };

/** What a zoom leaves behind, which is the capture the lock defaults on for. */
const ABSOLUTE_CAPTURE: CapturedTimeRange = {
  from: '2026-10-05T08:00:00.000Z',
  to: '2026-10-05T09:30:00.000Z',
  timeZone: 'utc',
};

function renderModal(
  buildPanel = jest.fn(async (): Promise<PanelKind> => panel()),
  isLibraryPanel = false,
  capturedTimeRange = RELATIVE_CAPTURE
) {
  const onDismiss = jest.fn();
  const result = render(
    <AddPanelToNotebookModalBody
      buildPanel={buildPanel}
      onDismiss={onDismiss}
      entryPoint="dashboard_panel"
      isLibraryPanel={isLibraryPanel}
      capturedTimeRange={capturedTimeRange}
    />
  );
  return { ...result, buildPanel, onDismiss };
}

/**
 * Named by its own label plus its description, which grafana-ui's Checkbox puts inside the same
 * label element — so the name is matched from the start rather than in full.
 */
function lockCheckbox() {
  return screen.getByRole('checkbox', { name: /^Lock time range/ });
}

describe('AddPanelToNotebookModalBody', () => {
  beforeEach(() => {
    mockComboboxRect();
    setPicker();
    grant([AccessControlAction.NotebooksWrite, AccessControlAction.NotebooksCreate]);
    addToExisting.mockResolvedValue({ uid: 'nb1', title: 'Q2 latency regression' });
    createWithContent.mockResolvedValue({ uid: 'nb3', title: 'New investigation' });
  });

  afterEach(() => jest.clearAllMocks());

  // The create route refuses a name that is already taken, and it checks against the picker's rows —
  // which are empty until the first page lands and keep filling after it.
  describe('creating while the notebook list is still loading', () => {
    function submitButton() {
      return screen.getByRole('button', { name: 'Add to notebook' });
    }

    it('cannot be submitted before the first page arrives', async () => {
      setPicker({ rows: [], isLoading: true });
      renderModal();

      expect(submitButton()).toBeDisabled();
    });

    // Rows keep accumulating after `isLoading` goes false, so gating on that alone would still accept
    // a name held by a notebook on a later page.
    it('cannot be submitted while later pages are still arriving', async () => {
      setPicker({ isLoadingMore: true });
      renderModal();

      expect(submitButton()).toBeDisabled();
    });

    it('can be submitted once the rows have stopped arriving', async () => {
      renderModal();

      expect(submitButton()).toBeEnabled();
    });

    // The gate belongs to the create route only — picking an existing notebook does not consult the
    // titles, so a slow walk must not block it.
    it('does not block choosing an existing notebook', async () => {
      setPicker({ isLoadingMore: true });
      const { user } = renderModal();
      await chooseExisting(user);
      await user.click(selectNotebook('Q2 latency regression'));

      expect(submitButton()).toBeEnabled();
    });
  });

  describe('the notebook cards', () => {
    // Card's own heading button would make every card a tab stop of its own.
    it('offer one control each, a radio in a single group', async () => {
      const { user } = renderModal();
      await chooseExisting(user);

      const group = await screen.findByRole('radiogroup', { name: 'Notebooks' });
      expect(within(group).getAllByRole('radio')).toHaveLength(2);
      expect(within(group).queryAllByRole('button')).toHaveLength(0);
    });

    // The outline says which card is chosen to anyone who can see it; this is what says so to anyone
    // who cannot.
    it('say which one is chosen', async () => {
      const { user } = renderModal();
      await chooseExisting(user);
      await user.click(await screen.findByRole('radio', { name: 'Q2 latency regression' }));

      expect(selectNotebook('Q2 latency regression')).toBeChecked();
      expect(selectNotebook('Checkout error spike')).not.toBeChecked();
    });

    describe('from the keyboard', () => {
      it('enter the list on the first notebook when none is chosen', async () => {
        const { user } = renderModal();
        await chooseExisting(user);

        await tabIntoNotebooks(user);

        expect(selectNotebook('Q2 latency regression')).toHaveFocus();
      });

      it('enter the list on the chosen notebook', async () => {
        const { user } = renderModal();
        await chooseExisting(user);
        await user.click(selectNotebook('Checkout error spike'));
        await user.tab({ shift: true });

        await tabIntoNotebooks(user);

        expect(selectNotebook('Checkout error spike')).toHaveFocus();
      });

      it('choose with the arrow keys', async () => {
        const { user } = renderModal();
        await chooseExisting(user);
        await user.click(selectNotebook('Q2 latency regression'));

        await user.keyboard('{ArrowDown}');

        expect(selectNotebook('Checkout error spike')).toHaveFocus();
        expect(selectNotebook('Checkout error spike')).toBeChecked();
        expect(selectNotebook('Q2 latency regression')).not.toBeChecked();
      });

      // The whole point: picking a notebook near the top must not mean tabbing past the rest.
      it('leave the list with a single tab', async () => {
        const { user } = renderModal();
        await chooseExisting(user);
        await user.click(selectNotebook('Q2 latency regression'));

        await user.tab();

        expect(isNotebookRadio(document.activeElement)).toBe(false);
      });

      // Arrows choose, so Enter is free to do what it does for any radio in a form: press the form's
      // submit button. Asserted through the form owner rather than by pressing Enter, because
      // user-event only finds a submit button inside the <form>, and this one is in the modal footer.
      it('submit with Enter on the chosen notebook', async () => {
        const { user } = renderModal();
        await chooseExisting(user);
        await user.click(selectNotebook('Checkout error spike'));

        const radio = screen.getByRole<HTMLInputElement>('radio', { name: 'Checkout error spike' });
        const submit = screen.getByRole<HTMLButtonElement>('button', { name: 'Add to notebook' });
        expect(submit).toHaveAttribute('type', 'submit');
        expect(submit).toBeEnabled();
        expect(radio.form).not.toBeNull();
        expect(radio.form).toBe(submit.form);
      });
    });

    // The name is the title alone, so the rest of the card has to arrive as the description.
    it('describe each notebook by its author and age', async () => {
      const { user } = renderModal();
      await chooseExisting(user);

      expect(selectNotebook('Q2 latency regression')).toHaveAccessibleDescription(/Updated .* By Marcus Chen/);
    });
  });

  describe('adding to an existing notebook', () => {
    it('cannot be submitted until a notebook is chosen', async () => {
      const { user } = renderModal();
      await chooseExisting(user);

      const submit = screen.getByRole('button', { name: 'Add to notebook' });
      expect(submit).toBeDisabled();

      await user.click(selectNotebook('Q2 latency regression'));

      expect(submit).toBeEnabled();
    });

    it('adds the panel to the chosen notebook and closes', async () => {
      addToExisting.mockResolvedValue({ uid: 'nb2', title: 'Checkout error spike' });
      const { user, buildPanel, onDismiss } = renderModal();
      await chooseExisting(user);

      await user.click(selectNotebook('Checkout error spike'));
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() => expect(setRecentNotebook).toHaveBeenCalledWith('nb2', 'Checkout error spike'));

      await waitFor(() =>
        expect(addToExisting).toHaveBeenCalledWith(
          'nb2',
          [{ kind: 'panel', panel: panel(), isLibraryPanel: false }],
          'dashboard_panel',
          'user',
          false,
          false,
          undefined,
          'picker'
        )
      );
      // Built on submit, so a panel edited while the modal was open is the one that lands.
      expect(buildPanel).toHaveBeenCalledTimes(1);
      expect(onDismiss).toHaveBeenCalled();
    });

    // A library panel arrives inlined, so the element cannot be asked. The caller passes the flag
    // in, and it has to reach the write.
    it('tells the write that the panel came from the library', async () => {
      const { user } = renderModal(undefined, true);
      await chooseExisting(user);

      await user.click(selectNotebook('Checkout error spike'));
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() =>
        expect(addToExisting).toHaveBeenCalledWith(
          'nb2',
          [{ kind: 'panel', panel: panel(), isLibraryPanel: true }],
          'dashboard_panel',
          'user',
          false,
          false,
          undefined,
          'picker'
        )
      );
    });

    it('stays open when the write fails, so the choice is not lost', async () => {
      addToExisting.mockRejectedValue(new NotebookConflictError('the object has been modified'));
      const { user, onDismiss } = renderModal();
      await chooseExisting(user);

      await user.click(selectNotebook('Q2 latency regression'));
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() => expect(addToExisting).toHaveBeenCalled());
      expect(onDismiss).not.toHaveBeenCalled();
      expect(screen.getByRole('button', { name: 'Add to notebook' })).toBeEnabled();
    });

    // The uid stays in state so relaxing the filter brings the choice back, but nothing may be
    // submitted to a notebook that is no longer on screen.
    it('cannot be submitted once filtering hides the selected notebook', async () => {
      const { user, rerender } = renderModal();
      await chooseExisting(user);

      await user.click(selectNotebook('Q2 latency regression'));
      expect(screen.getByRole('button', { name: 'Add to notebook' })).toBeEnabled();

      setPicker({ rows: [row('nb2', 'Checkout error spike')] });
      rerender(
        <AddPanelToNotebookModalBody
          buildPanel={jest.fn()}
          onDismiss={jest.fn()}
          entryPoint="dashboard_panel"
          isLibraryPanel={false}
          capturedTimeRange={RELATIVE_CAPTURE}
        />
      );

      expect(screen.getByRole('button', { name: 'Add to notebook' })).toBeDisabled();
      expect(addToExisting).not.toHaveBeenCalled();
    });

    /**
     * The submit branch used to read "existing *with* a selection -> append, everything else ->
     * create", which made creating a notebook the fallback for every unexpected state. Nothing
     * reached it — the button is disabled without a selection, and a disabled default button also
     * suppresses Enter-to-submit — but the shape was one loosened condition away from writing a
     * notebook with no title, so the refusal is now explicit.
     */
    it('writes nothing when submitted on the existing route with no notebook chosen', async () => {
      const { user } = renderModal();
      await chooseExisting(user);

      // Straight at the form, bypassing the disabled button the way a stray Enter would.
      fireEvent.submit(document.getElementById('add-panel-to-notebook')!);

      await waitFor(() => expect(addToExisting).not.toHaveBeenCalled());
      expect(createWithContent).not.toHaveBeenCalled();
    });

    it('says the list is partial when the server had more pages', async () => {
      setPicker({ isTruncated: true });
      const { user } = renderModal();
      await chooseExisting(user);

      expect(screen.getByText(/Not every notebook is shown/)).toBeInTheDocument();
    });

    /**
     * `isLoading` is the first load only, so once anything has been shown, a change of filters leaves
     * the rows empty while the request is out. Saying "no notebooks match these filters" then claims a
     * result that has not arrived - which is why the hook reports the two states separately.
     */
    it('keeps showing a loading state while new filters are in flight', async () => {
      setPicker({ rows: [], isLoading: false, isReloading: true, isFiltered: true });
      const { user } = renderModal();
      await chooseExisting(user);

      expect(screen.queryByText(/No notebooks match these filters/)).not.toBeInTheDocument();
      expect(screen.getByTestId('Spinner')).toBeInTheDocument();
    });

    // Told apart by whether anything is filtering rather than by a total: a count of zero is the
    // same number either way, so it cannot say which of the two this is.
    it('tells an empty library apart from an empty result', async () => {
      setPicker({ rows: [], isFiltered: false });
      const first = renderModal();
      await chooseExisting(first.user);
      expect(screen.getByText(/You have no notebooks yet/)).toBeInTheDocument();
      first.unmount();

      setPicker({ rows: [], isFiltered: true });
      const second = renderModal();
      await chooseExisting(second.user);
      expect(screen.getByText(/No notebooks match these filters/)).toBeInTheDocument();
    });
  });

  describe('creating a notebook', () => {
    it('will not submit without a name', async () => {
      const { user } = renderModal();

      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      expect(await screen.findByText('A notebook name is required')).toBeInTheDocument();
      expect(createWithContent).not.toHaveBeenCalled();
    });

    // The toast is dispatched to the app notification store rather than rendered in the modal, so
    // this asserts on what the notification was built with.
    it('reports success with a link to the new notebook', async () => {
      const { user, onDismiss } = renderModal();

      await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), 'New investigation');
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() => expect(onDismiss).toHaveBeenCalled());
      const [title, , , component] = mockCreateSuccessNotification.mock.calls[0];
      expect(title).toContain('New investigation');
      expect(component).toBeDefined();
    });

    // t() HTML-escapes interpolated values by default, which the toast would show as `Checkout&#39;s`.
    it('leaves punctuation in the success toast alone', async () => {
      createWithContent.mockResolvedValue({ uid: 'nb3', title: "Checkout's errors/sec" });
      const { user, onDismiss } = renderModal();

      await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), "Checkout's errors/sec");
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() => expect(onDismiss).toHaveBeenCalled());
      expect(mockCreateSuccessNotification.mock.calls[0][0]).toBe("Panel added to Checkout's errors/sec");
    });

    // Saving a dashboard refuses a name already in use; a notebook that silently becomes the second
    // "Checkout latency" is the same confusion, one list further down.
    it('refuses a name another notebook already has', async () => {
      const { user } = renderModal();

      // 'Q2 latency regression' is one of the notebooks the picker is holding.
      await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), 'Q2 latency regression');
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      expect(await screen.findByText('A notebook with this name already exists')).toBeInTheDocument();
      expect(createWithContent).not.toHaveBeenCalled();
    });

    // Two notebooks differing only in case read as the same one in a list, so the check is not
    // sensitive to it - and neither is the surrounding whitespace, which is trimmed before saving.
    it('refuses a name that differs only by case or surrounding space', async () => {
      const { user } = renderModal();

      await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), '  q2 LATENCY regression  ');
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      expect(await screen.findByText('A notebook with this name already exists')).toBeInTheDocument();
      expect(createWithContent).not.toHaveBeenCalled();
    });

    // `required` is satisfied by any non-empty string, and the name is trimmed on the way out, so
    // without validating the trimmed value a notebook could be created titled nothing at all.
    it('will not submit a name that is only whitespace', async () => {
      const { user } = renderModal();

      await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), '   ');
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      expect(await screen.findByText('A notebook name is required')).toBeInTheDocument();
      expect(createWithContent).not.toHaveBeenCalled();
    });

    // Submitted through the form rather than the button because that is the reachable path: the
    // button goes disabled on the next render, but Enter in the name field submits the form directly,
    // and two of those can both get through before React re-renders.
    it('writes once even if the form is submitted twice before it re-renders', async () => {
      const { user } = renderModal();

      await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), 'New investigation');

      const form = document.getElementById('add-panel-to-notebook')!;
      fireEvent.submit(form);
      fireEvent.submit(form);

      await waitFor(() => expect(createWithContent).toHaveBeenCalledTimes(1));
    });

    // Same fact as the existing route. The create event describes the panel it was created around.
    it('tells the create that the panel came from the library', async () => {
      const { user } = renderModal(undefined, true);

      await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), 'New investigation');
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() =>
        expect(createWithContent).toHaveBeenCalledWith(
          { title: 'New investigation' },
          [{ kind: 'panel', panel: panel(), isLibraryPanel: true }],
          'dashboard_panel',
          'user',
          false,
          false,
          undefined
        )
      );
    });

    it('creates the notebook with the panel under the trimmed name', async () => {
      const { user, onDismiss } = renderModal();

      await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), '  Checkout latency  ');
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() =>
        expect(createWithContent).toHaveBeenCalledWith(
          // Trimmed, so a stray space doesn't become part of the notebook's name.
          { title: 'Checkout latency' },
          [{ kind: 'panel', panel: panel(), isLibraryPanel: false }],
          'dashboard_panel',
          'user',
          false,
          false,
          undefined
        )
      );
      expect(onDismiss).toHaveBeenCalled();
    });

    // The modal is about capturing the panel. Tags are edited from the notebook's own header once it
    // is open, and a description has nowhere in the notebook to be read back.
    it('asks for a name only, not a description or tags', () => {
      renderModal();

      expect(screen.getByRole('textbox', { name: /Notebook name/ })).toBeInTheDocument();
      expect(screen.queryByRole('textbox', { name: /Description/ })).not.toBeInTheDocument();
      expect(screen.queryByLabelText('Tag filter')).not.toBeInTheDocument();
    });
  });

  /**
   * Zooming into an interval is usually the reason a panel gets captured at all, so an absolute
   * window is kept by default rather than being replaced by the notebook's own range on arrival.
   */
  describe('the captured time range', () => {
    function lockedPanel(): PanelKind {
      const base = panel();
      return {
        ...base,
        spec: {
          ...base.spec,
          data: {
            ...base.spec.data,
            spec: {
              ...base.spec.data.spec,
              queryOptions: {
                ...base.spec.data.spec.queryOptions,
                timeFrom: '2026-10-05T08:00:00.000Z',
                timeTo: '2026-10-05T09:30:00.000Z',
              },
            },
          },
        },
      };
    }

    it('starts locked for an absolute capture, naming the window it will keep', () => {
      renderModal(undefined, false, ABSOLUTE_CAPTURE);

      expect(lockCheckbox()).toBeChecked();
    });

    it('starts unlocked for a relative capture, so the panel follows the notebook range', () => {
      renderModal(undefined, false, RELATIVE_CAPTURE);

      expect(lockCheckbox()).not.toBeChecked();
    });

    it('locks the added panel to the captured window', async () => {
      const { user } = renderModal(undefined, false, ABSOLUTE_CAPTURE);
      await chooseExisting(user);

      await user.click(selectNotebook('Checkout error spike'));
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() =>
        expect(addToExisting).toHaveBeenCalledWith(
          'nb2',
          [{ kind: 'panel', panel: lockedPanel(), isLibraryPanel: false }],
          'dashboard_panel',
          'user',
          true,
          false,
          undefined,
          'picker'
        )
      );
    });

    it('adds the panel unlocked when the user turns the default off', async () => {
      const { user } = renderModal(undefined, false, ABSOLUTE_CAPTURE);
      await user.click(lockCheckbox());
      await chooseExisting(user);

      await user.click(selectNotebook('Checkout error spike'));
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() =>
        expect(addToExisting).toHaveBeenCalledWith(
          'nb2',
          [{ kind: 'panel', panel: panel(), isLibraryPanel: false }],
          'dashboard_panel',
          'user',
          false,
          false,
          undefined,
          'picker'
        )
      );
    });

    // The relative raw is stored rather than resolved, so the cell keeps re-evaluating it - the same
    // as a relative range locked from the cell's own control.
    it('locks a relative capture to its raw window when the user turns the lock on', async () => {
      const { user } = renderModal(undefined, false, RELATIVE_CAPTURE);
      await user.click(lockCheckbox());

      await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), 'New investigation');
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() => expect(createWithContent).toHaveBeenCalled());
      const [, [created]] = createWithContent.mock.calls[0];
      if (created.kind !== 'panel' || created.panel.kind !== 'Panel') {
        throw new Error('expected a panel cell');
      }
      expect(created.panel.spec.data.spec.queryOptions).toMatchObject({ timeFrom: 'now-6h', timeTo: 'now' });
    });

    // The choice belongs to the capture, not to the destination, so switching routes must not throw
    // away an override the user has already made.
    it('keeps the user override when the destination route changes', async () => {
      const { user } = renderModal(undefined, false, ABSOLUTE_CAPTURE);
      await user.click(lockCheckbox());
      await chooseExisting(user);

      expect(lockCheckbox()).not.toBeChecked();
    });

    describe('converting a relative range to an absolute one', () => {
      const convertCheckbox = () => screen.getByRole('checkbox', { name: /^Convert to an absolute time range/ });
      const queryConvertCheckbox = () => screen.queryByRole('checkbox', { name: /^Convert to an absolute/ });

      it('is offered below the lock, and usable once the lock is on', async () => {
        const { user } = renderModal(undefined, false, RELATIVE_CAPTURE);

        expect(convertCheckbox()).not.toBeChecked();
        expect(convertCheckbox()).toBeDisabled();
        expect(
          lockCheckbox().compareDocumentPosition(convertCheckbox()) & Node.DOCUMENT_POSITION_FOLLOWING
        ).toBeTruthy();

        await user.click(lockCheckbox());

        expect(convertCheckbox()).toBeEnabled();
      });

      it('is not offered for an absolute capture', () => {
        renderModal(undefined, false, ABSOLUTE_CAPTURE);

        expect(queryConvertCheckbox()).not.toBeInTheDocument();
      });

      it('is disabled again when the lock is turned off', async () => {
        const { user } = renderModal(undefined, false, RELATIVE_CAPTURE);
        await user.click(lockCheckbox());
        await user.click(lockCheckbox());

        expect(convertCheckbox()).toBeDisabled();
      });

      it('locks to the instants the range covers, not to the relative window', async () => {
        const { user } = renderModal(undefined, false, RELATIVE_CAPTURE);
        await user.click(lockCheckbox());
        await user.click(convertCheckbox());

        await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), 'New investigation');
        await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

        await waitFor(() => expect(createWithContent).toHaveBeenCalled());
        const [, [created]] = createWithContent.mock.calls[0];
        if (created.kind !== 'panel' || created.panel.kind !== 'Panel') {
          throw new Error('expected a panel cell');
        }
        const { timeFrom, timeTo } = created.panel.spec.data.spec.queryOptions;
        const iso = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$/;
        expect(timeFrom).toMatch(iso);
        expect(timeTo).toMatch(iso);
        // Six hours, give or take the milliseconds between resolving the two ends.
        expect(Math.abs(Date.parse(timeTo!) - Date.parse(timeFrom!) - 6 * 3600 * 1000)).toBeLessThan(1000);
      });

      it('does not carry the choice into an add that ends up unlocked', async () => {
        const { user } = renderModal(undefined, false, RELATIVE_CAPTURE);
        await user.click(lockCheckbox());
        await user.click(convertCheckbox());
        await user.click(lockCheckbox());

        await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), 'New investigation');
        await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

        await waitFor(() => expect(createWithContent).toHaveBeenCalled());
        expect(createWithContent.mock.calls[0][1]).toEqual([{ kind: 'panel', panel: panel(), isLibraryPanel: false }]);
      });
    });
  });

  describe('the text block', () => {
    const noteBox = () => screen.getByRole('textbox', { name: /^Text above the panel/ });

    it('is added as a markdown cell before the panel', async () => {
      const { user } = renderModal();
      await user.type(noteBox(), '  Latency spiked after the deploy  ');
      await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), 'New investigation');
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() => expect(createWithContent).toHaveBeenCalled());
      expect(createWithContent.mock.calls[0][1]).toEqual([
        { kind: 'markdown', text: 'Latency spiked after the deploy' },
        { kind: 'panel', panel: panel(), isLibraryPanel: false },
      ]);
      expect(createWithContent.mock.calls[0][4]).toBe(false);
      expect(createWithContent.mock.calls[0][5]).toBe(true);
    });

    it('adds nothing when left blank', async () => {
      const { user } = renderModal();
      await user.type(noteBox(), '   ');
      await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), 'New investigation');
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() => expect(createWithContent).toHaveBeenCalled());
      expect(createWithContent.mock.calls[0][1]).toEqual([{ kind: 'panel', panel: panel(), isLibraryPanel: false }]);
    });
  });

  describe('the notebook cards', () => {
    // The design separates the meta line with dots; Card.Meta's own default is a vertical bar.
    it('separates the meta line with dots rather than bars', async () => {
      const { user } = renderModal();
      await chooseExisting(user);

      // Card.Meta renders each separator as its own element, so this is the separator itself rather
      // than a dot that happens to be inside some other text. Two cards, one separator each.
      expect(screen.getAllByText('·')).toHaveLength(2);
      expect(screen.queryByText('|')).not.toBeInTheDocument();
    });

    /**
     * The design puts the tags on their own line under the meta. Card.Tags is a right-hand column of
     * the card's grid, so they have to come from the row below Meta instead - which is the shape this
     * asserts, rather than the CSS: the tag list must not be inside the element holding the meta line.
     */
    it('puts the tags on their own line rather than beside the meta', async () => {
      setPicker({ rows: [{ ...row('nb1', 'Q2 latency regression'), tags: ['errors', 'checkout'] }] });
      const { user } = renderModal();
      await chooseExisting(user);

      const wrapper = screen.getByText('errors').closest('div');

      // Asserted on the grid area because that is what decides this: Card lays its slots out on a
      // grid, where `Tags` is a column beside the meta and `Description` is the row beneath it.
      // Document order is identical either way, so nothing else here can tell the two apart.
      expect(wrapper && getComputedStyle(wrapper).gridArea).toBe('Description');

      // That row spans the card, and TagList right-aligns its chips by default, so without this they
      // would sit at the far edge instead of under the meta line they belong to.
      const list = screen.getByRole('list', { name: 'Tags' });
      expect(getComputedStyle(list).justifyContent).toBe('flex-start');
    });
  });

  describe('the picker list', () => {
    /**
     * A card's focus ring sits 2px outside it and extends 4px past that, and the list scrolls, so
     * something between the card and the scrolling element has to hold that room. ScrollContainer's
     * own `padding` prop cannot: it lands on an outer Box, while the inner div is the one with
     * `overflow: auto` — so padding the component insets the whole list and still clips the ring.
     *
     * Asserted as a DOM relationship rather than a measurement, because jsdom does no layout and so
     * cannot be asked whether anything is actually clipped.
     */
    it('holds the room for a card focus ring inside the scrolling element, not outside it', async () => {
      const { user } = renderModal();
      await chooseExisting(user);

      const card = selectNotebook('Q2 latency regression');
      const scroller = card.closest('[tabindex="0"]');
      expect(scroller).not.toBeNull();

      // The scroller's own first child, rather than anything found by walking up from the card: Card
      // has padding of its own, so a walk reports success before it ever leaves the card.
      const inner = scroller!.firstElementChild;
      expect(parseFloat(getComputedStyle(inner!).paddingLeft || '0')).toBeGreaterThan(0);
    });
  });

  describe('filters', () => {
    // No author dropdown: filtering by an author is supported server-side but listing them is not,
    // so the modal offers the one author it can name without an enumeration.
    it('offers a created-by-me toggle in place of an author picker', async () => {
      const setCreatedByMe = jest.fn();
      setPicker({ canFilterByMe: true, setCreatedByMe });
      const { user } = renderModal();
      await chooseExisting(user);

      expect(screen.queryByRole('combobox', { name: 'Filter by author' })).not.toBeInTheDocument();
      await user.click(screen.getByRole('checkbox', { name: 'Created by me' }));

      expect(setCreatedByMe).toHaveBeenCalledWith(true);
    });

    // Checkbox is shorter than the inputs beside it, so centring the row is not enough on its own -
    // it has to be given their height to land on the same centre line. Asserted on the declared
    // height rather than a measurement, since jsdom does no layout.
    it('sits the created-by-me toggle at the height of the controls beside it', async () => {
      const { user } = renderModal();
      await chooseExisting(user);

      // The parent of Checkbox's own root label: it has an inner div of its own, so `closest('div')`
      // would stop inside the component rather than reaching the wrapper this styles.
      const wrapper = screen.getByRole('checkbox', { name: 'Created by me' }).closest('label')?.parentElement;

      // theme.spacing(theme.components.height.md) — the height of the inputs it shares the row with.
      expect(getComputedStyle(wrapper!).minHeight).toBe('32px');
    });

    // Server-side, through the same query the search box uses - the picker does not narrow the rows
    // it was handed.
    it('reports a chosen tag to the filter rather than filtering locally', async () => {
      const setTagFilter = jest.fn();
      setPicker({ setTagFilter });
      const { user } = renderModal();
      await chooseExisting(user);

      // Options load when the field is focused, and are matched by text: every option carries the
      // same "Tag option" aria-label.
      await user.click(screen.getByLabelText('Tag filter'));
      const listbox = await screen.findByRole('listbox');
      await user.click(await within(listbox).findByText('latency'));

      expect(setTagFilter).toHaveBeenCalledWith(['latency']);
    });

    // TagFilter reads its options once per focus, so a picker opened while the rows are still
    // loading would cache the empty set and go on claiming there are no tags. Nothing to offer yet,
    // so nothing to open.
    it('holds the tag filter shut until the notebooks have loaded', async () => {
      setPicker({ isLoading: true });
      const { user } = renderModal();
      await chooseExisting(user);

      expect(screen.getByLabelText('Tag filter')).toBeDisabled();
    });

    it('opens the tag filter once they have', async () => {
      const { user } = renderModal();
      await chooseExisting(user);

      expect(screen.getByLabelText('Tag filter')).toBeEnabled();
    });

    // Nothing to mean without an identity, so the control is not offered at all.
    it('hides the toggle when there is no current user to filter by', async () => {
      setPicker({ canFilterByMe: false });
      const { user } = renderModal();
      await chooseExisting(user);

      expect(screen.queryByRole('checkbox', { name: 'Created by me' })).not.toBeInTheDocument();
    });
  });

  describe('an empty library', () => {
    it('suggests creating one when the reader could', async () => {
      setPicker({ rows: [], isFiltered: false });
      const { user } = renderModal();
      await chooseExisting(user);

      expect(screen.getByText(/Create one instead/)).toBeInTheDocument();
    });

    // notebooks:write opens this picker and notebooks:create is what the create tab needs, so a
    // reader can arrive here with no way to make the notebook they are being told to make.
    it('does not suggest it to a reader who cannot create', () => {
      grant([AccessControlAction.NotebooksWrite]);
      setPicker({ rows: [], isFiltered: false });
      renderModal();

      expect(screen.getByText(/no permission to create one/)).toBeInTheDocument();
      expect(screen.queryByText(/Create one instead/)).not.toBeInTheDocument();
    });
  });

  describe('permissions', () => {
    // With one route open there is nothing to choose, so the control is not offered at all rather
    // than offered with a single option in it.
    it('drops the chooser and goes straight to the picker for a user who can only add to existing', () => {
      grant([AccessControlAction.NotebooksWrite]);
      renderModal();

      expect(screen.queryByRole('radio', { name: 'New notebook' })).not.toBeInTheDocument();
      expect(screen.queryByRole('radio', { name: 'Existing notebook' })).not.toBeInTheDocument();
      expect(selectNotebook('Q2 latency regression')).toBeInTheDocument();
    });

    it('drops it the other way for a user who can only create', () => {
      grant([AccessControlAction.NotebooksCreate]);
      renderModal();

      expect(screen.queryByRole('radio', { name: 'Existing notebook' })).not.toBeInTheDocument();
      expect(screen.getByRole('textbox', { name: /Notebook name/ })).toBeInTheDocument();
    });

    // Both routes open: the chooser appears, and it opens on New the way the add-to-dashboard modal
    // does rather than on the picker.
    it('opens on a new notebook when both routes are available', () => {
      renderModal();

      expect(screen.getByRole('radio', { name: 'New notebook' })).toBeChecked();
      expect(screen.getByRole('textbox', { name: /Notebook name/ })).toBeInTheDocument();
    });
  });
  /**
   * The flow has no other failure signal. The success events fire inside addPanelToNotebook, which a
   * failed write never reaches.
   *
   * Read from the echo service rather than mocking the analytics module. The test then asserts the
   * payload that goes out.
   */
  describe('reporting a failed add', () => {
    let failures: Array<Record<string, unknown>>;
    let unsubscribe: () => void;

    beforeEach(() => {
      setEchoSrv(new Echo());
      failures = [];
      unsubscribe = onInteraction('grafana_notebook_add_to_notebook_failed', (properties) => failures.push(properties));
    });

    afterEach(() => unsubscribe());

    it('reports a conflict against the notebook that was chosen', async () => {
      addToExisting.mockRejectedValue(new NotebookConflictError('the object has been modified'));
      const { user } = renderModal();
      await chooseExisting(user);

      await user.click(selectNotebook('Q2 latency regression'));
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() =>
        expect(failures).toEqual([
          {
            notebookUid: 'nb1',
            source: 'dashboard_panel',
            target: 'existing',
            reason: 'conflict',
            lockTimeRange: false,
            hasText: false,
            schema_version: 1,
          },
        ])
      );
    });

    // Nothing was created, so there is no uid to send.
    it('reports that text was typed when the add fails', async () => {
      createWithContent.mockRejectedValue(new Error('notebook is too large'));
      const { user } = renderModal();

      await user.type(screen.getByRole('textbox', { name: /^Text above the panel/ }), 'Latency spiked');
      await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), 'New investigation');
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() => expect(failures).toEqual([expect.objectContaining({ hasText: true })]));
    });

    it('reports a failed create with no notebook uid', async () => {
      createWithContent.mockRejectedValue(new Error('notebook is too large'));
      const { user } = renderModal();

      await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), 'New investigation');
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() =>
        expect(failures).toEqual([
          {
            notebookUid: '',
            source: 'dashboard_panel',
            target: 'new',
            reason: 'write_failed',
            lockTimeRange: false,
            hasText: false,
            schema_version: 1,
          },
        ])
      );
    });

    // The panel is serialized on submit, so this fails before either write starts.
    it('reports a panel that could not be serialized as a build failure', async () => {
      const buildPanel = jest.fn(async (): Promise<PanelKind> => {
        throw new Error('nothing to serialize');
      });
      const { user } = renderModal(buildPanel);

      await user.type(screen.getByRole('textbox', { name: /Notebook name/ }), 'New investigation');
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() =>
        expect(failures).toEqual([
          {
            notebookUid: '',
            source: 'dashboard_panel',
            target: 'new',
            reason: 'build_failed',
            lockTimeRange: false,
            hasText: false,
            schema_version: 1,
          },
        ])
      );
      expect(createWithContent).not.toHaveBeenCalled();
    });
  });

  describe('with ordered cells', () => {
    function titledPanel(title: string): PanelKind {
      const base = defaultPanelKind();
      return { ...base, spec: { ...base.spec, id: 1, title } };
    }

    function panelCell(title: string, capturedTimeRange: CapturedTimeRange): AddNotebookCell {
      return { kind: 'panel', buildPanel: async () => titledPanel(title), capturedTimeRange };
    }

    function renderCells(cells: AddNotebookCell[], extra: { defaultTitle?: string; onAdded?: jest.Mock } = {}) {
      const onDismiss = jest.fn();
      const result = render(
        <AddPanelToNotebookModalBody
          cells={cells}
          cellSource="assistant"
          onDismiss={onDismiss}
          entryPoint="plugin"
          {...extra}
        />
      );
      return { ...result, onDismiss };
    }

    beforeEach(() => {
      createWithContent.mockResolvedValue({ uid: 'nb9', title: 'Checkout latency' });
      addToExisting.mockResolvedValue({ uid: 'nb2', title: 'Checkout error spike' });
    });

    it('creates a notebook with the cells in order under the prefilled title', async () => {
      const { user, onDismiss } = renderCells(
        [
          { kind: 'markdown', text: 'Latency rose.' },
          panelCell('p95', RELATIVE_CAPTURE),
          { kind: 'markdown', text: 'Done.' },
        ],
        { defaultTitle: 'Checkout latency' }
      );

      expect(screen.getByRole('textbox', { name: /Notebook name/ })).toHaveValue('Checkout latency');
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() =>
        expect(createWithContent).toHaveBeenCalledWith(
          { title: 'Checkout latency' },
          [
            { kind: 'markdown', text: 'Latency rose.' },
            { kind: 'panel', panel: titledPanel('p95') },
            { kind: 'markdown', text: 'Done.' },
          ],
          'plugin',
          'assistant',
          false,
          false,
          undefined
        )
      );
      expect(mockCreateSuccessNotification).toHaveBeenCalledWith(
        'Added to Checkout latency',
        '',
        undefined,
        expect.anything()
      );
      expect(onDismiss).toHaveBeenCalled();
    });

    it('locks each panel to its own window when several were captured', async () => {
      const other: CapturedTimeRange = {
        from: '2026-10-06T10:00:00.000Z',
        to: '2026-10-06T11:00:00.000Z',
        timeZone: 'utc',
      };
      const { user } = renderCells([panelCell('first', ABSOLUTE_CAPTURE), panelCell('second', other)]);

      const lock = screen.getByRole('checkbox', { name: /^Lock panels to the time ranges they showed/ });
      expect(lock).toBeChecked();
      await chooseExisting(user);
      await user.click(selectNotebook('Checkout error spike'));
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() => expect(addToExisting).toHaveBeenCalled());
      const [, cells] = addToExisting.mock.calls[0];
      const ranges = cells.map((cell) =>
        cell.kind === 'panel' && cell.panel.kind === 'Panel' ? cell.panel.spec.data.spec.queryOptions : undefined
      );
      expect(ranges).toEqual([
        expect.objectContaining({ timeFrom: ABSOLUTE_CAPTURE.from, timeTo: ABSOLUTE_CAPTURE.to }),
        expect.objectContaining({ timeFrom: other.from, timeTo: other.to }),
      ]);
    });

    it('locks only the absolute captures and leaves relative ones following the notebook', async () => {
      const { user } = renderCells([panelCell('pinned', ABSOLUTE_CAPTURE), panelCell('live', RELATIVE_CAPTURE)]);

      // One lockable panel, so the checkbox names its window.
      const lock = screen.getByRole('checkbox', { name: /^Lock time range/ });
      expect(lock).toBeChecked();
      await chooseExisting(user);
      await user.click(selectNotebook('Checkout error spike'));
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));

      await waitFor(() => expect(addToExisting).toHaveBeenCalled());
      const [, cells] = addToExisting.mock.calls[0];
      const ranges = cells.map((cell) =>
        cell.kind === 'panel' && cell.panel.kind === 'Panel'
          ? cell.panel.spec.data.spec.queryOptions.timeFrom
          : undefined
      );
      expect(ranges).toEqual([ABSOLUTE_CAPTURE.from, undefined]);
    });

    it('offers no lock when every captured panel is relative', () => {
      renderCells([panelCell('live', RELATIVE_CAPTURE)]);

      expect(screen.queryByRole('checkbox', { name: /^Lock/ })).not.toBeInTheDocument();
    });

    it('offers no lock for text-only content', () => {
      renderCells([{ kind: 'markdown', text: 'Only prose.' }]);

      expect(screen.queryByRole('checkbox', { name: /^Lock/ })).not.toBeInTheDocument();
    });

    it('reports the written notebook to onAdded, and only on success', async () => {
      const onAdded = jest.fn();
      const { user } = renderCells([{ kind: 'markdown', text: 'Note.' }], {
        defaultTitle: 'Checkout latency',
        onAdded,
      });

      createWithContent.mockRejectedValueOnce(new Error('denied'));
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));
      await waitFor(() => expect(createWithContent).toHaveBeenCalledTimes(1));
      expect(onAdded).not.toHaveBeenCalled();

      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));
      await waitFor(() =>
        expect(onAdded).toHaveBeenCalledWith({ uid: 'nb9', title: 'Checkout latency', url: '/notebooks/nb9' })
      );
    });
  });

  describe('annotations', () => {
    const annotations = [
      {
        kind: 'AnnotationQuery' as const,
        spec: {
          name: 'Deploys',
          enable: true,
          hide: false,
          iconColor: 'blue',
          query: { kind: 'DataQuery' as const, version: 'v0', group: 'prometheus', spec: { expr: 'deploys' } },
        },
      },
    ];

    function renderWithAnnotations(buildAnnotations?: () => typeof annotations) {
      return render(
        <AddPanelToNotebookModalBody
          buildPanel={async () => panel()}
          onDismiss={jest.fn()}
          entryPoint="dashboard_panel"
          isLibraryPanel={false}
          capturedTimeRange={RELATIVE_CAPTURE}
          buildAnnotations={buildAnnotations}
        />
      );
    }

    async function addToCheckoutNotebook(user: ReturnType<typeof render>['user']) {
      await chooseExisting(user);
      await user.click(selectNotebook('Checkout error spike'));
      await user.click(screen.getByRole('button', { name: 'Add to notebook' }));
    }

    it('adds the panel with its annotations by default', async () => {
      const { user } = renderWithAnnotations(() => annotations);

      expect(screen.getByRole('checkbox', { name: /^Include annotations/ })).toBeChecked();
      await addToCheckoutNotebook(user);

      await waitFor(() => expect(addToExisting).toHaveBeenCalled());
      expect(addToExisting.mock.calls[0][1]).toEqual([
        { kind: 'panel', panel: { ...panel(), spec: { ...panel().spec, annotations } }, isLibraryPanel: false },
      ]);
    });

    it('adds the panel without annotations, and does not build them, when unchecked', async () => {
      const buildAnnotations = jest.fn(() => annotations);
      const { user } = renderWithAnnotations(buildAnnotations);

      await user.click(screen.getByRole('checkbox', { name: /^Include annotations/ }));
      await addToCheckoutNotebook(user);

      await waitFor(() => expect(addToExisting).toHaveBeenCalled());
      expect(addToExisting.mock.calls[0][1]).toEqual([{ kind: 'panel', panel: panel(), isLibraryPanel: false }]);
      expect(buildAnnotations).not.toHaveBeenCalled();
    });

    it('offers no annotations checkbox for a panel that shows none', () => {
      renderWithAnnotations(undefined);

      expect(lockCheckbox()).toBeInTheDocument();
      expect(screen.queryByRole('checkbox', { name: /^Include annotations/ })).not.toBeInTheDocument();
    });
  });
});
