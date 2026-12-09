import { css } from '@emotion/css';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { dateTime, type GrafanaTheme2, store } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import {
  Button,
  Checkbox,
  Dropdown,
  FilterInput,
  IconButton,
  Input,
  LinkButton,
  Menu,
  Modal,
  Stack,
  Text,
  useStyles2,
} from '@grafana/ui';

import { NotebookTagsField } from '../NotebookTagsField';
import { NotebookPickerList } from '../addPanel/NotebookPickerList';
import { useNotebookPicker } from '../addPanel/useNotebookPicker';
import { NOTEBOOK_EDIT_SESSION_SOURCE } from '../analytics/types';
import { createNotebook } from '../api/notebookResource';
import { BlankNotebookView, NotebookView } from '../embed/NotebookView';
import { canCreateNotebooks } from '../permissions';
import { type NotebookScene } from '../scene/NotebookScene';
import {
  isCaptureCell,
  isHeadingCell,
  isEmptyMarkdownCell,
  NotebookSidebarProvider,
  type NotebookSidebarPresentation,
} from '../scene/NotebookSidebarContext';
import { type NotebookCellItem } from '../scene/layout-notebook/NotebookCellItem';
import { findActiveNotebookScene } from '../scene/sceneContextStack';
import { NotebookToolbar } from '../toolbar/NotebookToolbar';
import { defaultSpec } from '../types';
import { notebookEditHref } from '../urls';

import { SidebarTimeRow } from './SidebarTimeRow';
import {
  clearOpenSidePanelNotebook,
  setBlankSidePanelNotebook,
  setOpenSidePanelNotebook,
} from './openSidePanelNotebook';
import { getLastUsedNotebook, getRecentNotebooks, nextNotebookTitle, rememberRecentNotebooks } from './recentNotebooks';
import { onNotebookCapture, onOpenNotebookInSidePanel, SIDE_PANEL_NOTEBOOK_STORAGE_KEY } from './sidePanelEvents';

/** From this width there's room to show everything, so nothing folds and it reads like the page. */
const NO_FOLD_WIDTH = 520;
/** How long a new capture stays highlighted. */
const HIGHLIGHT_MS = 1600;

interface Props {
  onClose: () => void;
}

/** What the sidebar shows: a blank notebook (saved once you write or add), one you picked, or the list. */
type SidebarView =
  { kind: 'blank'; key: number; title: string; uid?: string } | { kind: 'notebook'; uid: string } | { kind: 'browse' };

function blankView(): SidebarView {
  const known = [getLastUsedNotebook(), ...getRecentNotebooks()].flatMap((notebook) =>
    notebook ? [notebook.title] : []
  );
  return { kind: 'blank', key: Date.now(), title: nextNotebookTitle(known, dateTime().format('YYYY-MM-DD')) };
}

export function NotebooksSidePanel({ onClose }: Props) {
  const styles = useStyles2(getStyles);
  // Opens on a blank notebook, like a scratchpad, unless "Open in sidebar" asked for a particular one.
  const [view, setView] = useState<SidebarView>(() => {
    const requested = store.get(SIDE_PANEL_NOTEBOOK_STORAGE_KEY);
    store.delete(SIDE_PANEL_NOTEBOOK_STORAGE_KEY);
    return requested ? { kind: 'notebook', uid: requested } : blankView();
  });
  const [width, setWidth] = useState(0);
  const rootRef = useRef<HTMLDivElement>(null);

  const open = useCallback((nextUid: string | undefined) => {
    setView(nextUid ? { kind: 'notebook', uid: nextUid } : { kind: 'browse' });
  }, []);
  const openBlank = useCallback(() => setView(blankView()), []);
  // The blank notebook keeps its scene through its first save; this only records that it now exists.
  const onCreated = useCallback((uid: string) => {
    setView((current) => (current.kind === 'blank' ? { ...current, uid } : current));
  }, []);

  // "Open in sidebar" from a toast, while the sidebar is already open.
  useEffect(
    () =>
      onOpenNotebookInSidePanel((uid) => {
        store.delete(SIDE_PANEL_NOTEBOOK_STORAGE_KEY);
        open(uid);
      }),
    [open]
  );

  // The sidebar folds by its own width, not the window's.
  useEffect(() => {
    const node = rootRef.current;
    if (!node) {
      return;
    }
    const observer = new ResizeObserver(([entry]) => setWidth(entry.contentRect.width));
    observer.observe(node);
    return () => observer.disconnect();
  }, []);

  const foldable = width > 0 && width < NO_FOLD_WIDTH;

  return (
    <div ref={rootRef} className={styles.root}>
      {view.kind === 'browse' ? (
        <>
          <div className={styles.header}>
            <Text element="h2" variant="h5" truncate>
              {t('notebooks.side-panel.title', 'Notebooks')}
            </Text>
            <IconButton
              name="times"
              aria-label={t('notebooks.side-panel.close', 'Close notebooks')}
              onClick={onClose}
            />
          </div>
          <div className={styles.chooserBody}>
            <NotebookChooser onOpen={open} />
          </div>
        </>
      ) : (
        <SidebarNotebook
          key={view.kind === 'blank' ? `blank-${view.key}` : view.uid}
          uid={view.uid}
          blankTitle={view.kind === 'blank' ? view.title : undefined}
          foldable={foldable}
          onOpen={open}
          onNew={openBlank}
          onCreated={onCreated}
          onClose={onClose}
        />
      )}
    </div>
  );
}

interface SidebarNotebookProps {
  /** Unset for a blank notebook until its first save creates it. */
  uid?: string;
  /** Set for a blank notebook: its title, and the sign to render it unsaved. */
  blankTitle?: string;
  foldable: boolean;
  onOpen: (uid: string | undefined) => void;
  onNew: () => void;
  onCreated: (uid: string) => void;
  onClose: () => void;
}

/** One notebook, docked: the sidebar's own header over the notebook, which reads folded when narrow. */
function SidebarNotebook({ uid, blankTitle, foldable, onOpen, onNew, onCreated, onClose }: SidebarNotebookProps) {
  const styles = useStyles2(getStyles);
  const isBlank = blankTitle !== undefined;
  const [viewing, setViewing] = useState<NotebookCellItem | undefined>();
  const [blankScene, setBlankScene] = useState<NotebookScene | undefined>();
  const liveScene = useLiveNotebookScene(isBlank ? undefined : uid);
  const scene = isBlank ? blankScene : liveScene;
  const folding = useSidebarFolding(scene);
  const [title, setTitle] = useState(blankTitle ?? '');

  useOpenNotebookSignal(uid, title, isBlank ? blankScene : undefined);

  const presentation = useMemo<NotebookSidebarPresentation>(
    () => ({
      foldable,
      isOpen: folding.isOpen,
      toggle: folding.toggle,
      highlightedKey: folding.highlightedKey,
      onViewPanel: setViewing,
      titleAccessory: <NotebookSwitcher currentUid={uid} onOpen={onOpen} onNew={onNew} />,
      hideToolbar: true,
      belowTitle: scene ? <SidebarTimeRow scene={scene} /> : undefined,
    }),
    [foldable, folding.isOpen, folding.toggle, folding.highlightedKey, uid, onOpen, onNew, scene]
  );

  return (
    <>
      <div className={styles.header}>
        {uid ? (
          <LinkButton
            href={notebookEditHref(uid)}
            icon="expand-arrows-alt"
            variant="secondary"
            fill="text"
            size="sm"
            tooltip={t('notebooks.side-panel.expand-tooltip', 'Open as a full page')}
          >
            <Trans i18nKey="notebooks.side-panel.expand">Expand</Trans>
          </LinkButton>
        ) : (
          <Button
            icon="expand-arrows-alt"
            variant="secondary"
            fill="text"
            size="sm"
            disabled
            tooltip={t('notebooks.view.available-once-created', 'Available once you write something')}
          >
            <Trans i18nKey="notebooks.side-panel.expand">Expand</Trans>
          </Button>
        )}
        <Stack direction="row" gap={0.5} alignItems="center">
          {foldable && folding.canFold && (
            <Button
              variant="secondary"
              fill="text"
              size="sm"
              icon={folding.allOpen ? 'angle-double-up' : 'angle-double-down'}
              onClick={folding.allOpen ? folding.hideAll : folding.showAll}
            >
              {folding.allOpen ? (
                <Trans i18nKey="notebooks.side-panel.collapse-all">Collapse all</Trans>
              ) : (
                <Trans i18nKey="notebooks.side-panel.show-all">Show all</Trans>
              )}
            </Button>
          )}
          {/* The page's own share, edit mode and More actions, moved up from the controls row. */}
          {scene && <NotebookToolbar uid={uid} scene={scene} onDeleted={() => onOpen(undefined)} compact />}
          <IconButton name="times" aria-label={t('notebooks.side-panel.close', 'Close notebooks')} onClick={onClose} />
        </Stack>
      </div>
      <div className={styles.body}>
        <NotebookSidebarProvider value={presentation}>
          {/* Always editable here, as on the scratchpad: no edit toggle between you and a note. */}
          {isBlank ? (
            <BlankNotebookView
              title={blankTitle}
              onScene={setBlankScene}
              onCreated={onCreated}
              onTitleChange={setTitle}
            />
          ) : (
            uid && <NotebookView uid={uid} enterEditMode={true} onTitleChange={setTitle} />
          )}
        </NotebookSidebarProvider>
      </div>
      {viewing && <ViewPanelModal cell={viewing} onDismiss={() => setViewing(undefined)} />}
    </>
  );
}

/**
 * What's folded in the narrow sidebar. Panels and code start folded and open on demand; notes and
 * headings start open and fold on demand, and a folded heading folds its section. View-only: none of
 * it is saved.
 */
function useSidebarFolding(scene: NotebookScene | undefined) {
  const [openCaptures, setOpenCaptures] = useState<Set<string>>(new Set());
  const [foldedText, setFoldedText] = useState<Set<string>>(new Set());
  const [highlightedKey, setHighlightedKey] = useState<string | undefined>();
  // Set by Collapse all, cleared by Show all: the notebook is being read folded, so new adds join folded.
  const [collapsedAll, setCollapsedAll] = useState(false);

  const cells = useCallback(() => scene?.state.body.state.cells ?? [], [scene]);

  const isOpen = useCallback(
    (cell: NotebookCellItem) => {
      const key = cell.state.key ?? '';
      // The trailing empty block is where you type next; it never folds.
      if (isEmptyMarkdownCell(cell)) {
        return true;
      }
      return isCaptureCell(cell) ? openCaptures.has(key) : !foldedText.has(key);
    },
    [openCaptures, foldedText]
  );

  const toggle = useCallback((cell: NotebookCellItem) => {
    const key = cell.state.key;
    if (!key) {
      return;
    }
    const flip = (set: Set<string>) => {
      const next = new Set(set);
      if (next.has(key)) {
        next.delete(key);
      } else {
        next.add(key);
      }
      return next;
    };
    if (isCaptureCell(cell)) {
      setOpenCaptures(flip);
    } else {
      setFoldedText(flip);
    }
  }, []);

  const showAll = useCallback(() => {
    setOpenCaptures(new Set(cells().filter(isCaptureCell).flatMap(keyOf)));
    setFoldedText(new Set());
    setCollapsedAll(false);
  }, [cells]);

  // Every item folds to its one-line row, but sections stay open so nothing drops out of view.
  const hideAll = useCallback(() => {
    setOpenCaptures(new Set());
    setFoldedText(
      new Set(
        cells()
          .filter((cell) => !isCaptureCell(cell) && !isHeadingCell(cell) && !isEmptyMarkdownCell(cell))
          .flatMap(keyOf)
      )
    );
    setCollapsedAll(true);
  }, [cells]);

  // Everything that can fold: panels, code and notes. The trailing empty block never does.
  const foldables = cells().filter((cell) => !isEmptyMarkdownCell(cell));
  const allOpen = !collapsedAll && foldables.every(isOpen);

  // What lands from Add to notebook opens (unless everything is folded), shows, and highlights.
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const unsubscribe = onNotebookCapture((event) => {
      // Read off the scene now: a blank notebook gets its uid from the very save this add caused.
      if (!scene || event.uid !== scene.state.uid) {
        return;
      }
      const current = cells();
      const addedKeys = current.slice(event.firstPosition, event.firstPosition + event.count).flatMap(keyOf);
      // A new item can land inside a folded section; open that section.
      const heading = current.slice(0, event.firstPosition).filter(isHeadingCell).at(-1);
      const headingKey = heading?.state.key;
      if (headingKey) {
        setFoldedText((prev) => {
          const next = new Set(prev);
          next.delete(headingKey);
          return next;
        });
      }
      setOpenCaptures((prev) => {
        const earlier = current.slice(0, event.firstPosition).filter(isCaptureCell);
        const everythingFolded = earlier.length > 0 && earlier.every((cell) => !prev.has(cell.state.key ?? ''));
        if (collapsedAll || everythingFolded) {
          return prev;
        }
        return new Set([...prev, ...addedKeys]);
      });
      setHighlightedKey(addedKeys[0]);
      clearTimeout(timer);
      timer = setTimeout(() => setHighlightedKey(undefined), HIGHLIGHT_MS);
    });
    return () => {
      unsubscribe();
      clearTimeout(timer);
    };
  }, [scene, cells, collapsedAll]);

  return { isOpen, toggle, showAll, hideAll, allOpen, highlightedKey, canFold: foldables.length > 0 };
}

/**
 * The scene the sidebar's NotebookView loaded, once it is live, for the header's toolbar.
 *
 * Also keeps the sidebar editable, like the scratchpad. NotebookView's `enterEditMode` asks once, as the
 * scene loads; in development React mounts the view twice and the first teardown ends that session, so
 * this checks again once the scene is live.
 */
function useLiveNotebookScene(uid: string | undefined): NotebookScene | undefined {
  // Kept with its uid, so switching notebooks drops the old scene without a reset in the effect.
  const [live, setLive] = useState<{ uid: string; scene: NotebookScene } | undefined>();

  useEffect(() => {
    if (!uid) {
      return;
    }
    let tries = 0;
    const timer = setInterval(() => {
      const scene = findActiveNotebookScene(uid);
      tries++;
      if (scene?.isActive) {
        if (!scene.state.isEditing) {
          scene.onEnterEditMode(NOTEBOOK_EDIT_SESSION_SOURCE.ADD_TO_NOTEBOOK);
        }
        setLive({ uid, scene });
        clearInterval(timer);
      } else if (tries > 40) {
        clearInterval(timer);
      }
    }, 250);
    return () => clearInterval(timer);
  }, [uid]);

  return uid && live?.uid === uid ? live.scene : undefined;
}

/**
 * Tells "Add to notebook" elsewhere what the sidebar has open. A blank notebook is published with its
 * scene, so an add can go into it and create it; once saved it is published like any other. The panel
 * only mounts while docked, so the cleanup covers closing the sidebar as well as switching.
 */
function useOpenNotebookSignal(uid: string | undefined, title: string, blankScene: NotebookScene | undefined) {
  useEffect(() => {
    if (uid) {
      setOpenSidePanelNotebook({ uid, title });
      return clearOpenSidePanelNotebook;
    }
    if (blankScene) {
      setBlankSidePanelNotebook({ title, scene: blankScene });
      return () => setBlankSidePanelNotebook(undefined);
    }
    return undefined;
  }, [uid, title, blankScene]);
}

function keyOf(cell: NotebookCellItem): string[] {
  return cell.state.key ? [cell.state.key] : [];
}

/** The switcher beside the title: which notebook the sidebar shows and where adds go, or a new one. */
interface NotebookSwitcherProps {
  currentUid?: string;
  onOpen: (uid: string | undefined) => void;
  /** A fresh blank notebook, saved once you write in it. */
  onNew: () => void;
}

function NotebookSwitcher({ currentUid, onOpen, onNew }: NotebookSwitcherProps) {
  const picker = useNotebookPicker();
  const canCreate = canCreateNotebooks();

  // Keeps the panel menu's recent list in step with the server.
  useEffect(() => {
    if (picker.rows.length) {
      rememberRecentNotebooks(picker.rows.map(({ uid, title, updated }) => ({ uid, title, updated })));
    }
  }, [picker.rows]);

  const recent = picker.rows.filter((row) => row.uid !== currentUid).slice(0, 6);

  return (
    <Dropdown
      placement="bottom-start"
      overlay={
        <Menu>
          {recent.map((row) => (
            <Menu.Item key={row.uid} label={row.title} icon="book" onClick={() => onOpen(row.uid)} />
          ))}
          {recent.length > 0 && <Menu.Divider />}
          {canCreate && (
            <Menu.Item label={t('notebooks.side-panel.new-notebook', 'New notebook')} icon="plus" onClick={onNew} />
          )}
          <Menu.Item
            label={t('notebooks.side-panel.browse-all', 'Browse all notebooks')}
            icon="search"
            onClick={() => onOpen(undefined)}
          />
        </Menu>
      }
    >
      <IconButton
        name="exchange-alt"
        size="md"
        tooltip={t('notebooks.side-panel.switch-notebook', 'Change notebook')}
      />
    </Dropdown>
  );
}

/** View panel: the panel full size over the page, like a dashboard's View. */
function ViewPanelModal({ cell, onDismiss }: { cell: NotebookCellItem; onDismiss: () => void }) {
  const styles = useStyles2(getStyles);
  const panel = cell.state.body;
  if (!panel) {
    return null;
  }

  return (
    <Modal
      isOpen={true}
      title={panel.state.title || t('notebooks.side-panel.view-panel-untitled', 'Panel')}
      onDismiss={onDismiss}
      className={styles.viewModal}
    >
      <div className={styles.viewPanel}>
        <panel.Component model={panel} />
      </div>
    </Modal>
  );
}

function NotebookChooser({ onOpen }: { onOpen: (uid: string) => void }) {
  const picker = useNotebookPicker();
  const canCreate = canCreateNotebooks();
  const [newTitle, setNewTitle] = useState('');
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState<string | undefined>();
  const styles = useStyles2(getStyles);

  const onCreate = async () => {
    setCreating(true);
    setCreateError(undefined);
    try {
      const created = await createNotebook({
        ...defaultSpec(),
        title:
          newTitle.trim() ||
          nextNotebookTitle(
            picker.rows.map((row) => row.title),
            dateTime().format('YYYY-MM-DD')
          ),
      });
      onOpen(created.uid);
    } catch (e) {
      setCreateError(e instanceof Error ? e.message : String(e));
      setCreating(false);
    }
  };

  return (
    <Stack direction="column" gap={3} height="100%">
      {canCreate && (
        <Stack direction="column" gap={1}>
          <Text element="h3" variant="h6">
            <Trans i18nKey="notebooks.side-panel.create-heading">Create a new notebook</Trans>
          </Text>
          <Stack gap={1}>
            <Input
              value={newTitle}
              placeholder={t('notebooks.side-panel.title-placeholder', 'Notebook title (optional)')}
              aria-label={t('notebooks.side-panel.title-label', 'New notebook title')}
              onChange={(e) => setNewTitle(e.currentTarget.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !creating) {
                  onCreate();
                }
              }}
            />
            <Button icon="plus" onClick={onCreate} disabled={creating}>
              <Trans i18nKey="notebooks.side-panel.create">Create</Trans>
            </Button>
          </Stack>
          {createError && <Text color="error">{createError}</Text>}
        </Stack>
      )}

      <Stack direction="column" gap={1} flex={1} minHeight={0}>
        <Text element="h3" variant="h6">
          <Trans i18nKey="notebooks.side-panel.open-heading">Open an existing notebook</Trans>
        </Text>
        <FilterInput
          value={picker.searchQuery}
          onChange={picker.setSearchQuery}
          placeholder={t('notebooks.side-panel.search-placeholder', 'Search notebooks')}
        />
        <Stack gap={1} alignItems="center">
          <NotebookTagsField
            value={picker.tagFilter}
            onChange={picker.setTagFilter}
            disabled={picker.isLoading}
            placeholder={t('notebooks.side-panel.tag-placeholder', 'Filter by tag')}
          />
          {picker.canFilterByMe && (
            <div className={styles.filterToggle}>
              <Checkbox
                value={picker.createdByMe}
                onChange={(event) => picker.setCreatedByMe(event.currentTarget.checked)}
                label={t('notebooks.side-panel.created-by-me', 'Created by me')}
              />
            </div>
          )}
        </Stack>
        <NotebookPickerList
          notebooks={picker.rows}
          isFiltered={picker.isFiltered}
          canCreate={canCreate}
          isLoading={picker.isLoading}
          isReloading={picker.isReloading}
          error={picker.error}
          isTruncated={picker.isTruncated}
          onSelect={(uid) => onOpen(uid)}
          fill
        />
      </Stack>
    </Stack>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  root: css({
    display: 'flex',
    flexDirection: 'column',
    height: '100%',
    minHeight: 0,
  }),
  header: css({
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: theme.spacing(1),
    padding: theme.spacing(1, 1, 1, 2),
    borderBottom: `1px solid ${theme.colors.border.weak}`,
  }),
  filterToggle: css({
    display: 'flex',
    alignItems: 'center',
    minHeight: theme.spacing(theme.components.height.md),
    flexShrink: 0,
  }),
  body: css({
    flex: 1,
    minHeight: 0,
    overflow: 'auto',
    display: 'flex',
    flexDirection: 'column',
  }),
  chooserBody: css({
    flex: 1,
    minHeight: 0,
    overflow: 'auto',
    padding: theme.spacing(2),
  }),
  viewModal: css({
    width: '90vw',
    maxWidth: 1400,
  }),
  viewPanel: css({
    height: '70vh',
  }),
});
