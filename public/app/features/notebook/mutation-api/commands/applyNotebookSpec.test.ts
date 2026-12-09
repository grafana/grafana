import { getPanelPlugin } from '@grafana/data/test';
import { setPluginImportUtils } from '@grafana/runtime';
import { SceneObjectBase, type VizPanel } from '@grafana/scenes';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { appEvents } from 'app/core/app_events';
import { contextSrv } from 'app/core/services/context_srv';
import { ShowConfirmModalEvent } from 'app/types/events';

import {
  createNotebook,
  notebookResourceFor,
  readNotebookResourceVersion,
  updateNotebook,
} from '../../api/notebookResource';
import { NOTEBOOK_EDIT_KIND } from '../../scene/NotebookEditHistory';
import { NotebookLayoutManager } from '../../scene/layout-notebook/NotebookLayoutManager';
import { transformNotebookToScene } from '../../serialization/transformNotebookToScene';
import { NotebookMutationClient } from '../NotebookMutationClient';
import {
  NOTEBOOKS_FLAG,
  cellNamesOf,
  codeCell,
  markdownCell,
  notebookScene,
  notebookSpec,
  panelCell,
} from '../test-utils';

// Only the network write is stubbed. `notebookResourceFor` and everything else in the module stay real,
// so the spec these tests assert on is the one that would be sent.
jest.mock('../../api/notebookResource', () => ({
  ...jest.requireActual('../../api/notebookResource'),
  updateNotebook: jest.fn(),
  createNotebook: jest.fn(),
  readNotebookResourceVersion: jest.fn(),
}));

setPluginImportUtils({
  importPanelPlugin: (id: string) => Promise.resolve(getPanelPlugin({ id }).useFieldConfig()),
  getPanelPluginFromCache: () => undefined,
});

/** Concrete stand-in: SceneObjectBase is abstract, and overlay just needs a SceneObject. */
class TestOverlay extends SceneObjectBase {}

describe('APPLY_NOTEBOOK_SPEC', () => {
  beforeEach(() => {
    setTestFlags({ [NOTEBOOKS_FLAG]: true });
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
    jest.mocked(updateNotebook).mockReset().mockResolvedValue({ generation: 2 });
    jest.mocked(createNotebook).mockReset();
    jest.mocked(readNotebookResourceVersion).mockReset().mockResolvedValue(undefined);
  });

  afterEach(() => {
    setTestFlags({});
    jest.restoreAllMocks();
  });

  it('replaces the document: cell order, content and count', async () => {
    const scene = notebookScene();
    const client = new NotebookMutationClient(scene);

    const next = notebookSpec({
      elements: {
        summary: markdownCell('## Resolved'),
        'latency-panel': panelCell(1, 'p95 latency'),
      },
      cells: ['latency-panel', 'summary'],
    });

    const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: next } });

    expect(result.success).toBe(true);
    expect(cellNamesOf(scene)).toEqual(['latency-panel', 'summary']);
    expect(scene.state.body.state.cells[1].state.content).toEqual({
      kind: 'Markdown',
      spec: { text: '## Resolved' },
    });
  });

  // A lost name orphans every comment anchored to it, so a whole-spec write must carry names through
  // untouched, whether legacy (`heading-2`) or minted (`heading-k3x9qa`).
  it('keeps the element names it was given, legacy and minted alike', async () => {
    const scene = notebookScene();
    const client = new NotebookMutationClient(scene);

    const next = notebookSpec({
      elements: {
        'heading-2': markdownCell('## Legacy'),
        'heading-k3x9qa': markdownCell('## Minted'),
      },
      cells: ['heading-k3x9qa', 'heading-2'],
    });

    const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: next } });

    expect(result.success).toBe(true);
    expect(cellNamesOf(scene)).toEqual(['heading-k3x9qa', 'heading-2']);
  });

  it('restores the document header from the applied spec', async () => {
    const scene = notebookScene();
    const client = new NotebookMutationClient(scene);

    const next = notebookSpec({ title: 'Postmortem', tags: ['resolved'] });
    await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: next } });

    expect(scene.state.title).toBe('Postmortem');
    // The rebuild replaces the layout manager, which holds the header on its own state.
    expect(scene.state.body.state.title).toBe('Postmortem');
    expect(scene.state.body.state.tags).toEqual(['resolved']);
  });

  it('keeps the scene key so the client keeps pointing at the same object', async () => {
    const scene = notebookScene();
    const key = scene.state.key;
    const client = new NotebookMutationClient(scene);

    await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: notebookSpec({ title: 'Renamed' }) } });

    expect(scene.state.key).toBe(key);
    // Same client instance still reaches the mutated scene.
    const read = await client.execute({ type: 'GET_NOTEBOOK_SPEC', payload: {} });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- narrowing the command's own result shape
    expect((read.data as { spec: { title: string } }).spec.title).toBe('Renamed');
  });

  it('echoes the applied spec, so a caller does not need a follow-up read', async () => {
    const client = new NotebookMutationClient(notebookScene());
    const next = notebookSpec({ title: 'Echoed' });

    const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: next } });

    expect(result.data).toEqual({ applied: true, spec: next });
  });

  it("echoes the save's resourceVersion, so a caller does not need a follow-up read to learn the new revision", async () => {
    jest.mocked(updateNotebook).mockResolvedValue({ generation: 2, resourceVersion: '1756' });
    const client = new NotebookMutationClient(notebookScene());
    const next = notebookSpec({ title: 'Echoed' });

    const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: next } });

    expect(result.data).toEqual({ applied: true, spec: next, resourceVersion: '1756' });
  });

  it('warns about a cell it silently dropped', async () => {
    const client = new NotebookMutationClient(notebookScene());

    // 'ghost' is referenced by the layout but absent from elements: the deserializer skips it, so without
    // the warning this write reports plain success one cell short.
    const next = notebookSpec({
      elements: { intro: markdownCell('## Intro') },
      cells: ['intro', 'ghost'],
    });

    const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: next } });

    expect(result.success).toBe(true);
    expect(result.warnings).toEqual(['These cells were not applied and are missing from the notebook: ghost.']);
  });

  // The save model leaves out the empty block the editor keeps at the bottom, so a caller that sends one
  // would otherwise be told its cell went missing when nothing did.
  it('does not warn about a trailing empty block it was asked to apply', async () => {
    const client = new NotebookMutationClient(notebookScene());

    const next = notebookSpec({
      elements: { intro: markdownCell('## Intro'), trailing: markdownCell('') },
      cells: ['intro', 'trailing'],
    });

    const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: next } });

    expect(result.success).toBe(true);
    expect(result.warnings).toBeUndefined();
  });

  // The exemption has to be precise: excusing the trailing block must not excuse a cell genuinely lost
  // from in front of it. 'ghost' is referenced with no element, so it really does go missing.
  it('still warns about a lost cell sitting in front of a trailing empty block', async () => {
    const client = new NotebookMutationClient(notebookScene());

    const next = notebookSpec({
      elements: { intro: markdownCell('## Intro'), trailing: markdownCell('') },
      cells: ['intro', 'ghost', 'trailing'],
    });

    const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: next } });

    expect(result.warnings).toEqual(['These cells were not applied and are missing from the notebook: ghost.']);
  });

  it('leaves the uid alone, including when the notebook has none', async () => {
    const withUid = notebookScene();
    await new NotebookMutationClient(withUid).execute({
      type: 'APPLY_NOTEBOOK_SPEC',
      payload: { spec: notebookSpec({ title: 'Renamed' }) },
    });

    // An apply replaces the contents, not the identity of the document.
    expect(withUid.state.uid).toBe('nb-1');

    // Built here rather than through the fixture, whose `uid` default swallows an explicit undefined.
    const withoutUid = transformNotebookToScene(notebookResourceFor(undefined, notebookSpec()));
    withoutUid.activate();
    await new NotebookMutationClient(withoutUid).execute({
      type: 'APPLY_NOTEBOOK_SPEC',
      payload: { spec: notebookSpec({ title: 'Renamed' }) },
    });

    expect(withoutUid.state.uid).toBeUndefined();
  });

  it('passes the schema warnings through on a validated write', async () => {
    const client = new NotebookMutationClient(notebookScene());

    // An element no cell references: a warning rather than an error.
    const next = notebookSpec({
      elements: { intro: markdownCell('## Intro'), orphan: markdownCell('unused') },
      cells: ['intro'],
    });

    const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: next, validate: true } });

    expect(result.success).toBe(true);
    expect(result.warnings).toEqual([
      'elements.orphan: not referenced by any cell in layout.spec.cells, so it will not render',
    ]);
  });

  // The save serializes the same scene, so a serializer that throws stops the write as well as the check.
  it('says so when it cannot tell which cells survived, and that nothing was saved', async () => {
    const scene = notebookScene();
    const client = new NotebookMutationClient(scene);
    // Spied on the prototype because the rebuild swaps in a new layout manager, so the instance the scene
    // starts with is not the one that gets serialized.
    jest.spyOn(NotebookLayoutManager.prototype, 'serialize').mockImplementation(() => {
      throw new Error('cannot serialize');
    });

    const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: notebookSpec() } });

    expect(result.success).toBe(false);
    expect(result.error).toContain('could not be saved');
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- narrowing the command's own result shape
    expect((result.data as { spec?: unknown }).spec).toBeUndefined();
    expect(result.warnings).toEqual([
      'The notebook could not be checked after the write, so it is unknown which cells survived it.',
    ]);
  });

  it('still reports success when the dropped-cell check itself fails', async () => {
    const scene = notebookScene();
    const client = new NotebookMutationClient(scene);

    // A Set survives the dispatcher's structuredClone and is iterable, so the rebuild walks it and the
    // write lands, and then the comparison calls .map on it and throws. Reporting `success: false` there
    // would say nothing happened to a notebook that has already changed.
    const spec = notebookSpec({ elements: { intro: markdownCell('## Intro') }, cells: ['intro'] });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- exercising a payload shape only an unvalidated caller can produce
    spec.layout.spec.cells = new Set(spec.layout.spec.cells) as unknown as typeof spec.layout.spec.cells;

    const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec } });

    expect(result.success).toBe(true);
    expect(result.warnings).toEqual([
      'The notebook could not be checked after the write, so it is unknown which cells survived it.',
    ]);
  });

  it('rejects an unknown payload key rather than ignoring it', async () => {
    const scene = notebookScene();
    const before = cellNamesOf(scene);
    const client = new NotebookMutationClient(scene);

    // A mistyped `validate` would otherwise apply the spec with validation off, the path that loses a cell.
    const result = await client.execute({
      type: 'APPLY_NOTEBOOK_SPEC',
      payload: { spec: notebookSpec(), validat: true },
    });

    expect(result.success).toBe(false);
    expect(result.error).toContain('Validation failed');
    expect(cellNamesOf(scene)).toEqual(before);
  });

  it('rejects a dangling reference outright when asked to validate', async () => {
    const scene = notebookScene();
    const before = cellNamesOf(scene);
    const client = new NotebookMutationClient(scene);

    const next = notebookSpec({ elements: { intro: markdownCell('## Intro') }, cells: ['intro', 'ghost'] });

    const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: next, validate: true } });

    expect(result.success).toBe(false);
    expect(result.error).toContain('no element named "ghost"');
    // Rejected before mutating: the document is untouched.
    expect(cellNamesOf(scene)).toEqual(before);
  });

  it('rejects a structurally invalid spec when asked to validate', async () => {
    const client = new NotebookMutationClient(notebookScene());

    const result = await client.execute({
      type: 'APPLY_NOTEBOOK_SPEC',
      payload: { spec: { title: 'no layout' }, validate: true },
    });

    expect(result.success).toBe(false);
    expect(result.error).toContain('Validation failed');
  });

  it('keeps auto-refresh running after the rebuild swaps the refresh picker', async () => {
    // Nothing here renders the picker, so NotebookScene activates it itself.
    const scene = notebookScene(notebookSpec({ autoRefresh: '30s' }));
    const before = scene.state.refreshPicker;
    expect(before.isActive).toBe(true);

    const client = new NotebookMutationClient(scene);
    await client.execute({
      type: 'APPLY_NOTEBOOK_SPEC',
      payload: { spec: notebookSpec({ autoRefresh: '1m' }) },
    });

    expect(scene.state.refreshPicker).not.toBe(before);
    expect(scene.state.refreshPicker.state.refresh).toBe('1m');
    expect(scene.state.refreshPicker.isActive).toBe(true);
    expect(before.isActive).toBe(false);
  });

  // setState merges, so an overlay opened against the old tree would stay mounted after the swap.
  it('closes an open overlay so it cannot keep showing cells the apply discarded', async () => {
    const scene = notebookScene();
    scene.showModal(new TestOverlay({}));

    const client = new NotebookMutationClient(scene);
    const result = await client.execute({
      type: 'APPLY_NOTEBOOK_SPEC',
      payload: { spec: notebookSpec({ elements: { only: markdownCell('## After') }, cells: ['only'] }) },
    });

    expect(result.success).toBe(true);
    expect(scene.state.overlay).toBeUndefined();
  });

  // setState merges, so the rebuild keeps `isEditing: true` on the scene while handing it a fresh body
  // with no edit state.
  it('keeps the rebuilt body in edit mode when the notebook was being edited', async () => {
    const scene = notebookScene();
    scene.onEnterEditMode();
    expect(scene.state.isEditing).toBe(true);
    expect(scene.state.body.state.isEditing).toBe(true);
    const before = scene.state.body;

    const client = new NotebookMutationClient(scene);
    const result = await client.execute({
      type: 'APPLY_NOTEBOOK_SPEC',
      payload: { spec: notebookSpec({ elements: { only: markdownCell('## After') }, cells: ['only'] }) },
    });

    expect(result.success).toBe(true);
    expect(scene.state.body).not.toBe(before);
    // The header and the cells must not disagree about the mode.
    expect(scene.state.isEditing).toBe(true);
    expect(scene.state.body.state.isEditing).toBe(true);
  });

  it('enters edit mode for the rebuilt body when the notebook was not being edited', async () => {
    const scene = notebookScene();
    expect(scene.state.isEditing).toBeFalsy();

    const client = new NotebookMutationClient(scene);
    await client.execute({
      type: 'APPLY_NOTEBOOK_SPEC',
      payload: { spec: notebookSpec({ elements: { only: markdownCell('## After') }, cells: ['only'] }) },
    });

    // The assistant/workspace writing the notebook puts it into edit mode, same as a person clicking
    // the toolbar's Edit toggle would, rather than leaving the toggle saying View over changed cells.
    expect(scene.state.isEditing).toBe(true);
    expect(scene.state.body.state.isEditing).toBe(true);
  });

  it('saves the applied change, which the explicit saveDocumentChange call guarantees regardless of debounce', async () => {
    const scene = notebookScene();
    const client = new NotebookMutationClient(scene);

    const result = await client.execute({
      type: 'APPLY_NOTEBOOK_SPEC',
      payload: { spec: notebookSpec({ elements: { summary: markdownCell('## Resolved') }, cells: ['summary'] }) },
    });

    expect(result.success).toBe(true);
    // Entering edit mode is itself part of the write; nothing undoes it once the spec is applied.
    expect(scene.state.isEditing).toBe(true);
    // Asserted on the request, not on a call to autosave, so what was sent is what the caller asked for.
    expect(updateNotebook).toHaveBeenCalledTimes(1);
    const [, sent] = jest.mocked(updateNotebook).mock.calls[0];
    expect(sent.layout.spec.cells.map((cell) => cell.spec.element.name)).toEqual(['summary']);
  });

  describe('undo/redo', () => {
    it('undoes an assistant write back to the document that was there before it', async () => {
      const scene = notebookScene();
      const client = new NotebookMutationClient(scene);
      const before = cellNamesOf(scene);
      const beforeTitle = scene.state.title;
      expect(scene.editHistory.state.canUndo).toBe(false);

      const result = await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: {
          spec: notebookSpec({ title: 'Renamed', elements: { only: markdownCell('## After') }, cells: ['only'] }),
        },
      });

      expect(result.success).toBe(true);
      expect(scene.editHistory.state.canUndo).toBe(true);

      scene.editHistory.undo();

      expect(scene.state.title).toBe(beforeTitle);
      expect(cellNamesOf(scene)).toEqual(before);
      // Undoing the content doesn't flip the toggle back to View: entering edit mode isn't part of
      // what this undo step is undoing.
      expect(scene.state.isEditing).toBe(true);
    });

    it('keeps the uid autosave adopted on create after that write is undone, and saves to it rather than creating a second notebook', async () => {
      jest.mocked(createNotebook).mockResolvedValue({ uid: 'created-1', url: '/notebooks/created-1' });
      const scene = transformNotebookToScene(notebookResourceFor(undefined, notebookSpec()));
      scene.activate();
      const client = new NotebookMutationClient(scene);
      const before = cellNamesOf(scene);

      await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: { spec: notebookSpec({ elements: { only: markdownCell('## First') }, cells: ['only'] }) },
      });

      expect(scene.state.uid).toBe('created-1');

      scene.editHistory.undo();

      expect(scene.state.uid).toBe('created-1');
      expect(cellNamesOf(scene)).toEqual(before);

      jest.mocked(updateNotebook).mockClear();
      await scene.autosave.saveDocumentChange();

      const [calledUid] = jest.mocked(updateNotebook).mock.calls[0];
      expect(calledUid).toBe('created-1');
      expect(createNotebook).toHaveBeenCalledTimes(1);

      scene.editHistory.redo();

      expect(scene.state.uid).toBe('created-1');
    });

    it('records the write under NOTEBOOK_EDIT_KIND.EDIT', async () => {
      const scene = notebookScene();
      const executeSpy = jest.spyOn(scene.editHistory, 'execute');
      const client = new NotebookMutationClient(scene);

      await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: { spec: notebookSpec({ elements: { only: markdownCell('## After') }, cells: ['only'] }) },
      });

      expect(executeSpy).toHaveBeenCalledWith(expect.objectContaining({ kind: NOTEBOOK_EDIT_KIND.EDIT }));
    });

    it('redoes an undone assistant write', async () => {
      const scene = notebookScene();
      const client = new NotebookMutationClient(scene);

      await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: { spec: notebookSpec({ elements: { only: markdownCell('## After') }, cells: ['only'] }) },
      });
      const afterApply = cellNamesOf(scene);

      scene.editHistory.undo();
      expect(scene.editHistory.state.canRedo).toBe(true);

      scene.editHistory.redo();

      expect(cellNamesOf(scene)).toEqual(afterApply);
      expect(scene.editHistory.state.canRedo).toBe(false);
    });

    it('keeps an earlier assistant write undoable after a second one', async () => {
      const scene = notebookScene();
      const client = new NotebookMutationClient(scene);
      const beforeTitle = scene.state.title;

      await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: {
          spec: notebookSpec({ title: 'First', elements: { only: markdownCell('## First') }, cells: ['only'] }),
        },
      });
      await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: {
          spec: notebookSpec({ title: 'Second', elements: { only: markdownCell('## Second') }, cells: ['only'] }),
        },
      });

      expect(scene.editHistory.undo()).toBe(true); // undoes the second write
      expect(scene.state.title).toBe('First');

      expect(scene.editHistory.undo()).toBe(true); // undoes the first write too
      expect(scene.state.title).toBe(beforeTitle);
    });

    // The assistant's write is one entry among others, like any other edit: a manual change from
    // before it, the write itself, and a manual change after it all stay independently reachable in
    // strict LIFO order. Undoing the write swaps the body back without disturbing what's above or
    // below it on either stack — there is nothing here that treats a body swap specially.
    it('undoes and redoes a full stack of manual edits around an assistant write, in strict LIFO order', async () => {
      const scene = notebookScene();
      const client = new NotebookMutationClient(scene);
      const tagsBeforeAnything = scene.state.tags;

      scene.onEnterEditMode();
      scene.onTagsChange([...(scene.state.tags ?? []), 'before']);
      const tagsAfterBefore = scene.state.tags;

      await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: { spec: notebookSpec({ elements: { only: markdownCell('## After') }, cells: ['only'] }) },
      });
      const afterApply = cellNamesOf(scene);

      // A manual edit after the write, recorded on top of it.
      scene.onTagsChange([...(scene.state.tags ?? []), 'after']);
      const afterManualEdit = scene.state.tags;

      scene.editHistory.undo(); // undoes the manual tag edit made after the write
      expect(scene.editHistory.state.canRedo).toBe(true);

      scene.editHistory.undo(); // undoes the assistant write — swaps the body back
      // The edit from before the write was never discarded: it's still reachable underneath.
      expect(scene.editHistory.state.canUndo).toBe(true);

      scene.editHistory.undo(); // undoes the edit from before the write too
      expect(scene.editHistory.state.canUndo).toBe(false);
      expect(scene.state.tags).toEqual(tagsBeforeAnything);

      scene.editHistory.redo(); // redoes the edit from before the write
      expect(scene.state.tags).toEqual(tagsAfterBefore);

      scene.editHistory.redo(); // redoes the assistant write
      expect(cellNamesOf(scene)).toEqual(afterApply);
      expect(scene.editHistory.state.canRedo).toBe(true);

      scene.editHistory.redo(); // redoes the manual edit made after the write
      expect(scene.state.tags).toEqual(afterManualEdit);
      expect(scene.editHistory.state.canRedo).toBe(false);
    });

    // Regression: onTitleChange used to write the title directly, with no editHistory entry of its
    // own. Undoing the assistant write restores the whole previousState wholesale, so a rename that
    // isn't itself a tracked step has nothing to protect it — it would be silently discarded instead
    // of being the thing undo() undoes first.
    it('does not discard a rename made after the assistant write when undoing it', async () => {
      const scene = notebookScene();
      const client = new NotebookMutationClient(scene);

      await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: { spec: notebookSpec({ elements: { only: markdownCell('## After') }, cells: ['only'] }) },
      });
      const titleAfterApply = scene.state.title;

      scene.onTitleChange('Renamed after the assistant edit');

      scene.editHistory.undo(); // undoes the rename, not the assistant write
      expect(scene.state.title).toBe(titleAfterApply);
      expect(cellNamesOf(scene)).toEqual(['only']); // the assistant's write is still in place

      scene.editHistory.redo();
      expect(scene.state.title).toBe('Renamed after the assistant edit');
    });

    it('keeps a rename typed back to its start as its own step, even across an intervening write', async () => {
      const scene = notebookScene();
      const client = new NotebookMutationClient(scene);
      const titleBeforeRename = scene.state.title;

      scene.onTitleChange('Renamed mid-keystroke');

      // title is set explicitly so the spec swap preserves the in-progress rename instead of
      // resetting it to the fixture's default.
      await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: {
          spec: notebookSpec({
            title: 'Renamed mid-keystroke',
            elements: { only: markdownCell('## After') },
            cells: ['only'],
          }),
        },
      });

      scene.onTitleChange(titleBeforeRename);

      scene.editHistory.undo();
      scene.editHistory.undo();
      expect(scene.state.title).toBe('Renamed mid-keystroke');
      expect(cellNamesOf(scene)).not.toEqual(['only']);
      expect(scene.editHistory.state.canUndo).toBe(true);

      scene.editHistory.undo();
      expect(scene.state.title).toBe(titleBeforeRename);
    });
  });

  // The scene already shows the new document, but nothing durable happened. A caller told this succeeded
  // would tell someone their notebook was written when the server never got it.
  it('reports a failure when the applied change could not be saved', async () => {
    jest.mocked(updateNotebook).mockRejectedValue(new Error('The notebook was changed by someone else.'));
    const scene = notebookScene();
    const client = new NotebookMutationClient(scene);

    const result = await client.execute({
      type: 'APPLY_NOTEBOOK_SPEC',
      payload: { spec: notebookSpec({ elements: { summary: markdownCell('## Resolved') }, cells: ['summary'] }) },
    });

    expect(result.success).toBe(false);
    expect(result.error).toContain('The notebook was changed by someone else.');
  });

  describe('when someone else saved the notebook since it was opened', () => {
    const spec = () => notebookSpec({ elements: { summary: markdownCell('## Resolved') }, cells: ['summary'] });

    function staleScene() {
      const scene = notebookScene();
      scene.autosave.setState({ savedResourceVersion: '5' });
      jest.mocked(readNotebookResourceVersion).mockResolvedValue('6');
      return scene;
    }

    it('refuses before touching the notebook, naming onConflict, and raises no modal', async () => {
      const scene = staleScene();
      const before = cellNamesOf(scene);
      const publish = jest.spyOn(appEvents, 'publish');
      const client = new NotebookMutationClient(scene);

      const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: spec() } });

      expect(result.success).toBe(false);
      expect(result.error).toContain('onConflict');
      expect(result.data).toMatchObject({ applied: false, conflict: true });
      expect(cellNamesOf(scene)).toEqual(before);
      expect(scene.state.isEditing).toBeFalsy();
      expect(updateNotebook).not.toHaveBeenCalled();
      expect(publish.mock.calls.some(([published]) => published instanceof ShowConfirmModalEvent)).toBe(false);
    });

    it('saves over the other version when retried with onConflict overwrite', async () => {
      const scene = staleScene();
      jest.mocked(updateNotebook).mockResolvedValueOnce({ generation: 3, resourceVersion: '7' });
      const client = new NotebookMutationClient(scene);

      const result = await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: { spec: spec(), onConflict: 'overwrite' },
      });

      expect(result.success).toBe(true);
      expect(cellNamesOf(scene)).toEqual(['summary']);
      // No resourceVersion precondition on the forced write, and no need to ask the server first.
      expect(jest.mocked(updateNotebook).mock.calls[0][2]).toBeUndefined();
      expect(readNotebookResourceVersion).not.toHaveBeenCalled();
    });

    it('applies normally when the server still holds the version this notebook saved', async () => {
      const scene = notebookScene();
      scene.autosave.setState({ savedResourceVersion: '5' });
      jest.mocked(readNotebookResourceVersion).mockResolvedValue('5');
      jest.mocked(updateNotebook).mockResolvedValueOnce({ generation: 3, resourceVersion: '6' });

      const result = await new NotebookMutationClient(scene).execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: { spec: spec() },
      });

      expect(result.success).toBe(true);
    });

    it('does not read this scene’s own save, landing during the check, as someone else’s', async () => {
      const scene = notebookScene();
      scene.autosave.setState({ savedResourceVersion: '5' });
      // The scene's own autosave finishes while the server is being asked: both versions move to 6.
      jest.mocked(readNotebookResourceVersion).mockImplementation(async () => {
        scene.autosave.setState({ savedResourceVersion: '6' });
        return '6';
      });
      jest.mocked(updateNotebook).mockResolvedValueOnce({ generation: 3, resourceVersion: '7' });

      const result = await new NotebookMutationClient(scene).execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: { spec: spec() },
      });

      expect(result.success).toBe(true);
    });

    it('does not save a waiting manual edit while checking, so the modal and the chat never both ask', async () => {
      const scene = staleScene();
      const publish = jest.spyOn(appEvents, 'publish');
      // The person's own edit, still inside the autosave debounce when the assistant's request arrives.
      scene.onEnterEditMode();
      scene.state.body.setCellContent(scene.state.body.state.cells[0], {
        kind: 'Markdown',
        spec: { text: 'typed by hand' },
      });
      const client = new NotebookMutationClient(scene);

      const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: spec() } });

      expect(result.data).toMatchObject({ conflict: true });
      expect(updateNotebook).not.toHaveBeenCalled();
      expect(publish.mock.calls.some(([published]) => published instanceof ShowConfirmModalEvent)).toBe(false);
    });

    it('applies when the server version cannot be read, leaving the save to carry its own precondition', async () => {
      const scene = notebookScene();
      scene.autosave.setState({ savedResourceVersion: '5' });
      jest.mocked(readNotebookResourceVersion).mockResolvedValue(undefined);
      jest.mocked(updateNotebook).mockResolvedValueOnce({ generation: 3, resourceVersion: '6' });

      const result = await new NotebookMutationClient(scene).execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: { spec: spec() },
      });

      expect(result.success).toBe(true);
    });
  });

  it('is refused without dashboard write permission', async () => {
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);
    const scene = notebookScene();
    const before = cellNamesOf(scene);
    const client = new NotebookMutationClient(scene);

    const result = await client.execute({
      type: 'APPLY_NOTEBOOK_SPEC',
      payload: { spec: notebookSpec({ elements: { only: codeCell('1') }, cells: ['only'] }) },
    });

    expect(result.success).toBe(false);
    expect(result.error).toContain('insufficient permissions');
    expect(cellNamesOf(scene)).toEqual(before);
  });

  describe('when the reader has an unsaved view-only panel change', () => {
    function recolour(panel: VizPanel, color = 'red') {
      panel.setState({
        fieldConfig: {
          defaults: {},
          overrides: [
            {
              matcher: { id: 'byName', options: 'up' },
              properties: [{ id: 'color', value: { mode: 'fixed', fixedColor: color } }],
            },
          ],
        },
      });
    }

    /** `latency-panel` recoloured while the notebook is in view mode, mirroring a reader using it. */
    async function sceneWithPendingChange() {
      const scene = notebookScene();
      const client = new NotebookMutationClient(scene);
      const cell = scene.state.body.state.cells.find((c) => c.state.elementName === 'latency-panel');

      const panel = cell!.state.body as VizPanel;
      const stopPanel = panel.activate();

      recolour(panel);

      return { scene, client, panel, stopPanel };
    }

    it('is refused and leaves the notebook untouched when the change is not resolved', async () => {
      const { scene, client, stopPanel } = await sceneWithPendingChange();
      const before = cellNamesOf(scene);

      const result = await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: { spec: notebookSpec({ elements: { only: markdownCell('## After') }, cells: ['only'] }) },
      });

      expect(result.success).toBe(false);
      expect(result.error).toContain('latency-panel');
      expect(cellNamesOf(scene)).toEqual(before);
      expect(scene.state.isEditing).toBeFalsy();
      expect(updateNotebook).not.toHaveBeenCalled();

      stopPanel();
    });

    it('asks about the change before reading the server for a conflict', async () => {
      const { scene, client, stopPanel } = await sceneWithPendingChange();
      // Someone else saved too: the view-only question still comes first, without a server read.
      scene.autosave.setState({ savedResourceVersion: '5' });
      jest.mocked(readNotebookResourceVersion).mockResolvedValue('6');

      const result = await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: { spec: notebookSpec({ elements: { only: markdownCell('## After') }, cells: ['only'] }) },
      });

      expect(result.success).toBe(false);
      expect(result.error).toContain('latency-panel');
      expect(result.data).toBeUndefined();
      expect(readNotebookResourceVersion).not.toHaveBeenCalled();

      stopPanel();
    });

    it('saves the reader’s look when told to keep it', async () => {
      const { client, stopPanel } = await sceneWithPendingChange();

      const result = await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: { spec: notebookSpec(), viewOnlyChanges: 'keep' },
      });

      expect(result.success).toBe(true);
      expect(updateNotebook).toHaveBeenCalledTimes(1);
      const [, sent] = jest.mocked(updateNotebook).mock.calls[0];
      const element = sent.elements['latency-panel'];
      expect(element.kind).toBe('Panel');
      if (element.kind === 'Panel') {
        expect(element.spec.vizConfig.spec.fieldConfig.overrides).toHaveLength(1);
      }

      stopPanel();
    });

    // The assistant may have read this same recoloured look through a prior GET_NOTEBOOK_SPEC and
    // carried it into its own spec: discard has to win over that, not just over an untouched one. The
    // title change is an unrelated real edit, so the write actually happens rather than being skipped
    // as a no-op against the baseline.
    it('discards the reader’s look when told to, even if the caller’s own spec still carries it', async () => {
      const { client, stopPanel } = await sceneWithPendingChange();

      const taintedSpec = notebookSpec({ title: 'Renamed by assistant' });
      const taintedElement = taintedSpec.elements['latency-panel'];
      if (taintedElement.kind === 'Panel') {
        taintedElement.spec.vizConfig = {
          ...taintedElement.spec.vizConfig,
          spec: {
            options: {},
            fieldConfig: {
              defaults: {},
              overrides: [
                {
                  matcher: { id: 'byName', options: 'up' },
                  properties: [{ id: 'color', value: { mode: 'fixed', fixedColor: 'red' } }],
                },
              ],
            },
          },
        };
      }

      const result = await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: { spec: taintedSpec, viewOnlyChanges: 'discard' },
      });

      expect(result.success).toBe(true);
      const [, sent] = jest.mocked(updateNotebook).mock.calls[0];
      const element = sent.elements['latency-panel'];
      expect(element.kind).toBe('Panel');
      if (element.kind === 'Panel') {
        expect(element.spec.vizConfig.spec.fieldConfig.overrides).toEqual([]);
      }

      stopPanel();
    });

    // Discard goes back to the look from before the reader's change, as the modal's discard does. That
    // is not always the saved look: an edit whose save failed is still the notebook's own.
    it('keeps an earlier edit whose save failed when discarding a later view-only change', async () => {
      const scene = notebookScene();
      const client = new NotebookMutationClient(scene);
      const panel = scene.state.body.state.cells.find((c) => c.state.elementName === 'latency-panel')!.state
        .body as VizPanel;
      const stopPanel = panel.activate();

      // The writer's own edit, which the server refuses.
      scene.onEnterEditMode();
      recolour(panel, 'red');
      jest.mocked(updateNotebook).mockRejectedValueOnce(new Error('apiserver said no'));
      scene.onExitEditMode();
      await scene.autosave.awaitPendingSave().catch(() => undefined);
      expect(updateNotebook).toHaveBeenCalledTimes(1);

      // Then a reader changes the same panel in view mode.
      recolour(panel, 'green');

      const result = await client.execute({
        type: 'APPLY_NOTEBOOK_SPEC',
        payload: { spec: notebookSpec({ title: 'Renamed by assistant' }), viewOnlyChanges: 'discard' },
      });

      expect(result.success).toBe(true);
      const [, sent] = jest.mocked(updateNotebook).mock.calls[1];
      const element = sent.elements['latency-panel'];
      expect(element.kind).toBe('Panel');
      if (element.kind === 'Panel') {
        expect(element.spec.vizConfig.spec.fieldConfig.overrides[0].properties[0].value).toEqual({
          mode: 'fixed',
          fixedColor: 'red',
        });
      }

      stopPanel();
    });
  });

  // Entering edit mode changes the mode and what autosave counts as edited, so it has to wait until the
  // replacement exists. A spec that cannot be rebuilt must leave the notebook as it was.
  describe('when the spec cannot be rebuilt', () => {
    function unbuildableSpec() {
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- deliberately malformed
      return { ...notebookSpec(), elements: undefined } as unknown as ReturnType<typeof notebookSpec>;
    }

    it('fails without putting the notebook into edit mode', async () => {
      const scene = notebookScene();
      const client = new NotebookMutationClient(scene);
      const before = cellNamesOf(scene);
      expect(scene.state.isEditing).toBeFalsy();

      const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: unbuildableSpec() } });

      expect(result.success).toBe(false);
      expect(scene.state.isEditing).toBeFalsy();
      expect(cellNamesOf(scene)).toEqual(before);
      expect(updateNotebook).not.toHaveBeenCalled();
    });

    it('does not forget an edit whose save failed, so a retry still writes it', async () => {
      const scene = notebookScene();
      const client = new NotebookMutationClient(scene);
      const panel = scene.state.body.state.cells.find((c) => c.state.elementName === 'latency-panel')!.state
        .body as VizPanel;
      const stopPanel = panel.activate();

      scene.onEnterEditMode();
      panel.setState({
        fieldConfig: {
          defaults: {},
          overrides: [
            {
              matcher: { id: 'byName', options: 'up' },
              properties: [{ id: 'color', value: { mode: 'fixed', fixedColor: 'red' } }],
            },
          ],
        },
      });
      jest.mocked(updateNotebook).mockRejectedValueOnce(new Error('apiserver said no'));
      scene.onExitEditMode();
      await scene.autosave.awaitPendingSave().catch(() => undefined);

      const result = await client.execute({ type: 'APPLY_NOTEBOOK_SPEC', payload: { spec: unbuildableSpec() } });
      expect(result.success).toBe(false);

      scene.autosave.retry();
      await scene.autosave.awaitPendingSave();

      const [, sent] = jest.mocked(updateNotebook).mock.calls.at(-1) ?? [];
      const element = sent?.elements['latency-panel'];
      expect(element?.kind).toBe('Panel');
      if (element?.kind === 'Panel') {
        expect(element.spec.vizConfig.spec.fieldConfig.overrides).toHaveLength(1);
      }

      stopPanel();
    });
  });
});
