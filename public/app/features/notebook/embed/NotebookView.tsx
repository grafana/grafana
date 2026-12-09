import { css } from '@emotion/css';
import { type ReactNode, useEffect, useMemo, useRef } from 'react';

import { t } from '@grafana/i18n';
import { useFlagDashboardNotebooks, usePanelPluginMetasMap } from '@grafana/runtime/internal';
import { SceneObjectStateChangedEvent } from '@grafana/scenes';
import { Alert, Box, useStyles2 } from '@grafana/ui';
import PageLoader from 'app/core/components/PageLoader/PageLoader';
import { EntityNotFound } from 'app/core/components/PageNotFound/EntityNotFound';

import { NOTEBOOK_EDIT_SESSION_SOURCE } from '../analytics/types';
import { notebookResourceFor } from '../api/notebookResource';
import { NotebookPageStateManager, type NotebookLoadError } from '../pages/NotebookPageStateManager';
import { NotebookEmbeddedHost } from '../scene/NotebookEmbeddedContext';
import { type NotebookScene } from '../scene/NotebookScene';
import { NotebookSceneControls } from '../scene/NotebookSceneControls';
import { transformNotebookSceneToSaveModel } from '../serialization/transformNotebookSceneToSaveModel';
import { transformNotebookToScene } from '../serialization/transformNotebookToScene';
import { defaultSpec as defaultNotebookSpec, type Spec as NotebookSpec } from '../types';

/**
 * How long editing has to pause before a draft reports itself. Matches the debounce a saved
 * notebook's own autosave uses, so the two feel the same to type in.
 *
 * This only paces the reporting. Whether each report is persisted is the host's decision — the
 * assistant coalesces them into one snapshot per editing session rather than one per pause.
 */
const DRAFT_REPORT_DEBOUNCE_MS = 2000;

interface CommonProps {
  /**
   * The notebook's title, reported as it loads and whenever it is edited, for a host that labels a
   * tab or a header with it. A callback rather than a rendered node: props cross the plugin
   * boundary through `writableProxy`, which passes functions through untouched but deep-clones
   * everything else.
   */
  onTitleChange?: (title: string) => void;
  /** Background for the sticky controls row */
  controlsBackground?: string;
}

/** A notebook that exists. Its autosave writes edits straight through to the resource. */
interface SavedNotebookViewProps extends CommonProps {
  /** The notebook to render, by `metadata.name`. */
  uid: string;
  /** Enters edit mode when this becomes true, e.g. right after content was added. False does nothing. */
  enterEditMode?: boolean;
  spec?: never;
  onChange?: never;
}

/**
 * A notebook with no resource behind it: the host holds the document and decides if it is ever
 * saved.
 *
 * Nothing here writes to the API — not on edit, not on unmount. Every edited document is handed
 * back through `onChange` and the host owns persisting it, so a draft can be edited for as long as
 * its host likes without a Notebook appearing in anyone's list.
 */
export interface DraftNotebookViewProps extends CommonProps {
  uid?: never;
  enterEditMode?: never;
  /** The document to edit. Read once, as the starting point — see the note in DraftNotebookView. */
  spec: NotebookSpec;
  /**
   * The edited document, debounced, and flushed once on unmount so closing a tab keeps the last
   * thing typed into it. Without this the draft is editable but nothing survives the component.
   */
  onChange?: (spec: NotebookSpec) => void;
  /** Reports pending edits immediately, before the debounced document callback. False means reported, not saved. */
  onDirtyChange?: (dirty: boolean) => void;
}

export type NotebookViewProps = SavedNotebookViewProps | DraftNotebookViewProps;

/**
 * EXPOSED COMPONENT (stable): `grafana/notebook-view/v1`
 *
 * A notebook rendered on its own, for a host that is not the notebooks route — the Grafana
 * Assistant renders one of these in a canvas tab. Fully editable: the scene brings its own edit
 * toggle, save status, undo/redo and time controls, and its autosave persists through the same
 * endpoints the route uses, so a notebook edited here is the same notebook listed under
 * /notebooks. A host that has just added content can pass `enterEditMode` to open it for editing.
 *
 * Takes a uid rather than a document, and deliberately so — this renders a notebook that EXISTS.
 * A host holding a draft has nothing to pass here and nothing to gain: core's editor writes
 * through to the resource on every edit, so pointing it at an unsaved document would either
 * create that resource behind the host's back or drop the edits on the floor. A draft is the
 * host's to render read-only until someone chooses to create it.
 *
 * This component is exposed to plugins via the Plugin Extensions system. Treat its props and
 * user-visible behavior as a stable contract; to change either in a breaking way, expose a new
 * versioned component (v2) rather than editing this one.
 */
export function NotebookView(props: NotebookViewProps) {
  const notebooksEnabled = useFlagDashboardNotebooks();

  if (!notebooksEnabled) {
    return null;
  }

  return (
    <NotebookEmbeddedHost controlsBackground={props.controlsBackground}>
      {props.uid !== undefined ? (
        <SavedNotebookView uid={props.uid} enterEditMode={props.enterEditMode} onTitleChange={props.onTitleChange} />
      ) : (
        <DraftNotebookView
          spec={props.spec}
          onChange={props.onChange}
          onDirtyChange={props.onDirtyChange}
          onTitleChange={props.onTitleChange}
        />
      )}
    </NotebookEmbeddedHost>
  );
}

interface BlankNotebookViewProps {
  /** The new notebook's title, e.g. "Notebook - 2026-12-08 (2)". Read once. */
  title: string;
  /** The scene, once built, for a host that shows its own toolbar or adds to it. */
  onScene?: (scene: NotebookScene | undefined) => void;
  /** Called once the first save has created the notebook. */
  onCreated?: (uid: string) => void;
  onTitleChange?: (title: string) => void;
}

/**
 * Not part of the exposed `notebook-view/v1` contract: for core's notebook sidebar only.
 *
 * A blank notebook, open for editing, with nothing saved behind it. Like the /notebooks/new route, its
 * first save creates it: the first thing typed, or the first panel added. Opening it costs nothing,
 * so the sidebar can start on one every time without leaving empty notebooks behind.
 */
export function BlankNotebookView(props: BlankNotebookViewProps) {
  const notebooksEnabled = useFlagDashboardNotebooks();
  const { value: panelMetas, error } = usePanelPluginMetasMap();

  if (!notebooksEnabled) {
    return null;
  }

  return (
    <NotebookEmbeddedHost>
      {error && <NotebookViewError error={{ message: error.message }} />}
      {!error && !panelMetas && (
        <Centered>
          <PageLoader />
        </Centered>
      )}
      {!error && panelMetas && <BlankNotebookDocument {...props} />}
    </NotebookEmbeddedHost>
  );
}

function BlankNotebookDocument({ title, onScene, onCreated, onTitleChange }: BlankNotebookViewProps) {
  // Built once: the scene keeps this notebook through its first save, when it gets its uid.
  const scene = useMemo(
    () => transformNotebookToScene(notebookResourceFor(undefined, { ...defaultNotebookSpec(), title })),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- the title is only the starting point
    []
  );
  const { uid } = scene.useState();

  useEffect(() => {
    onScene?.(scene);
    return () => onScene?.(undefined);
  }, [scene, onScene]);

  useEffect(() => {
    if (uid) {
      onCreated?.(uid);
    }
  }, [uid, onCreated]);

  // After NotebookDocument's own effect has activated the scene: child effects run first.
  useEffect(() => {
    if (scene.isActive && !scene.state.isEditing) {
      scene.onEnterEditMode(NOTEBOOK_EDIT_SESSION_SOURCE.ADD_TO_NOTEBOOK);
    }
  }, [scene]);

  return <NotebookDocument scene={scene} onTitleChange={onTitleChange} />;
}

function SavedNotebookView({ uid, enterEditMode, onTitleChange }: SavedNotebookViewProps) {
  // Per instance, not the module singleton, so this view has its own loading and error state. The
  // scenes themselves are still shared, through the module-level cache in NotebookPageStateManager:
  // one notebook on screen twice has to be one scene, and therefore one autosave.
  const stateManager = useMemo(() => new NotebookPageStateManager({ isLoading: false }, true), []);
  const { scene, isLoading, loadError } = stateManager.useState();

  useEffect(() => {
    stateManager.loadNotebook(uid);

    return () => {
      stateManager.clearState();
    };
  }, [stateManager, uid]);

  // Held, per notebook, until it has loaded: a host may turn the prop back off before then.
  const editRequestedFor = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (enterEditMode) {
      editRequestedFor.current = uid;
    } else if (editRequestedFor.current !== uid) {
      editRequestedFor.current = undefined;
    }
    // Right after a uid change, `scene` is still the previous notebook's.
    if (!scene || scene.state.uid !== uid || editRequestedFor.current !== uid) {
      return;
    }
    editRequestedFor.current = undefined;
    // Guarded: re-entering would reset what autosave counts as edited while an add is still saving.
    if (!scene.state.isEditing) {
      scene.onEnterEditMode(NOTEBOOK_EDIT_SESSION_SOURCE.ADD_TO_NOTEBOOK);
    }
  }, [scene, uid, enterEditMode]);

  if (!scene) {
    return loadError ? <NotebookViewError error={loadError} /> : <Centered>{isLoading && <PageLoader />}</Centered>;
  }

  return <NotebookDocument scene={scene} onTitleChange={onTitleChange} />;
}

/**
 * Split from the build below so that build stays a one-shot: the inner component mounts once, with
 * the panel metas its synchronous transform needs already in hand.
 */
function DraftNotebookView(props: DraftNotebookViewProps) {
  const { value: panelMetas, error } = usePanelPluginMetasMap();

  if (error) {
    return <NotebookViewError error={{ message: error.message }} />;
  }

  if (!panelMetas) {
    return (
      <Centered>
        <PageLoader />
      </Centered>
    );
  }

  return <DraftNotebookDocument {...props} />;
}

function DraftNotebookDocument({ spec, onChange, onDirtyChange, onTitleChange }: DraftNotebookViewProps) {
  /**
   * Built once, from the first spec. The prop is the document's starting point, not a live mirror of
   * it: rebuilding whenever the host echoed an edited spec back would throw away the caret, the undo
   * history and any cell mid-edit — on every report, since this component is what produced that spec.
   */
  const scene = useMemo(() => {
    const built = transformNotebookToScene(notebookResourceFor(undefined, spec));
    // Set before anything activates it: `isDraft` is what stops the autosave from starting and
    // creating a real notebook out from under the host on the first edit.
    built.setState({ isDraft: true });
    return built;
    // eslint-disable-next-line react-hooks/exhaustive-deps -- deliberately built from the first spec only; see above
  }, []);

  useNotebookDraftChanges(scene, onChange, onDirtyChange);

  return <NotebookDocument scene={scene} onTitleChange={onTitleChange} />;
}

/**
 * Reports the edited document to the host, debounced, with the trailing edit flushed on unmount.
 *
 * Debounced rather than per change because a scene emits state changes continuously while someone
 * types, and each report costs the host a serialization. It is deliberately not throttled down
 * further here: the host knows when an editing session ended and can coalesce, and it cannot
 * recover an edit this never reported.
 */
function useNotebookDraftChanges(
  scene: NotebookScene,
  onChange?: (spec: NotebookSpec) => void,
  onDirtyChange?: (dirty: boolean) => void
) {
  // Held in a ref so a host passing a new callback each render does not restart the subscription and
  // drop a pending edit with it.
  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;
  const onDirtyChangeRef = useRef(onDirtyChange);
  onDirtyChangeRef.current = onDirtyChange;

  useEffect(() => {
    if (!onChange) {
      return;
    }

    let timer: ReturnType<typeof setTimeout> | undefined;
    let pending = false;
    /** Whether the host has been told there are unsaved edits, so it is only told once either way. */
    let dirtyReported = false;
    // The document as last handed to the host, to compare against. Seeded with what it already has,
    // so mounting alone reports nothing.
    let reported = JSON.stringify(transformNotebookSceneToSaveModel(scene));

    const serializeNow = () => JSON.stringify(transformNotebookSceneToSaveModel(scene));

    /**
     * Both signals answer the same question — has the DOCUMENT changed — and neither answers it from
     * the event, because scene events fire for reader-owned changes too: a SceneQueryRunner writes
     * its results into its own state on every refresh and that bubbles up here. Query results are
     * not part of the serialized document, so comparing documents filters them out by construction,
     * and one definition of "changed" serves both callbacks.
     *
     * Cheap despite serializing, because it stops at the first `dirtyReported`: one serialization on
     * the transition from clean to dirty, then nothing for the rest of the editing session. While
     * clean it does cost one per bubbling event, which is a query refresh every few seconds.
     */
    const checkDirty = () => {
      if (dirtyReported || serializeNow() === reported) {
        return;
      }
      dirtyReported = true;
      onDirtyChangeRef.current?.(true);
    };

    const settle = () => {
      if (dirtyReported) {
        dirtyReported = false;
        onDirtyChangeRef.current?.(false);
      }
    };

    const report = () => {
      timer = undefined;
      pending = false;
      const spec = transformNotebookSceneToSaveModel(scene);
      const serialized = JSON.stringify(spec);

      if (serialized === reported) {
        settle();
        return;
      }

      reported = serialized;
      settle();
      onChangeRef.current?.(spec);
    };

    /**
     * `subscribeToEvent`, not `subscribeToState`: the latter observes only this object's own state,
     * and almost nothing a person edits lives there. A cell edit calls `setState` on the CELL
     * (see NotebookLayoutManager.setCellContent), so the root never hears it — which lost every
     * edit but the title. Scene state-change events bubble up the graph, which is how
     * NotebookAutosave catches the same edits.
     */
    const subscription = scene.subscribeToEvent(SceneObjectStateChangedEvent, () => {
      // Set for any event, before knowing whether the document moved, so the unmount flush below
      // never skips a real edit. `report` decides whether there is anything to hand over.
      pending = true;
      // Synchronous, so a host that guards navigation on unsaved edits is never a tick behind.
      checkDirty();
      clearTimeout(timer);
      timer = setTimeout(report, DRAFT_REPORT_DEBOUNCE_MS);
    });

    return () => {
      subscription.unsubscribe();
      clearTimeout(timer);
      if (pending) {
        report();
      }
    };
    // `onChange` only gates whether we subscribe; the ref carries the current one.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [scene, Boolean(onChange)]);
}

function NotebookDocument({ scene, onTitleChange }: { scene: NotebookScene; onTitleChange?: (title: string) => void }) {
  const styles = useStyles2(getStyles);
  const { title } = scene.useState();

  useEffect(() => scene.activate(), [scene]);

  useEffect(() => {
    onTitleChange?.(title);
  }, [onTitleChange, title]);

  /**
   * `NotebookEmbeddedHost` wraps the whole view instead of sitting here, so the host's
   * `controlsBackground` reaches the row; a nested provider would shadow it. The flex column is
   * explicit because the host is not ours, and the sticky row needs one above it.
   */
  return (
    <div className={styles.host}>
      <NotebookSceneControls model={scene} stickyOffset={0} />
      <scene.Component model={scene} />
    </div>
  );
}

/**
 * The same two failures the route distinguishes, without its Page chrome: a notebook that is not
 * there reads differently from one we could not fetch, and a host showing this in a tab has no
 * breadcrumb to carry that distinction for us.
 */
function NotebookViewError({ error }: { error: NotebookLoadError }) {
  return (
    <Centered>
      {error.status === 404 ? (
        <EntityNotFound entity={t('notebook.errors.entity', 'Notebook')} />
      ) : (
        <Alert
          title={t('notebook.errors.failed-to-load', 'Failed to load notebook')}
          severity="error"
          data-testid="notebook-view-error"
        >
          {error.message}
        </Alert>
      )}
    </Centered>
  );
}

function Centered({ children }: { children: ReactNode }) {
  return (
    <Box paddingY={4} display="flex" direction="column" alignItems="center">
      {children}
    </Box>
  );
}

const getStyles = () => ({
  host: css({
    display: 'flex',
    flexDirection: 'column',
    flexGrow: 1,
  }),
});
