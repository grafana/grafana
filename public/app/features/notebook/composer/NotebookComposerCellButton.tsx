import { css } from '@emotion/css';
import { createContext, useContext, useRef, useSyncExternalStore } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { IconButton, useStyles2 } from '@grafana/ui';
import { type ComposerSession } from 'app/features/dashboard-scene/composer/ComposerSession';
import { COMPOSER_SELECTION_CONTROL_ATTRIBUTE } from 'app/features/dashboard-scene/composer/composerGeometry';
import { type ComposerNotebookSpec } from 'app/features/dashboard-scene/composer/types';

import { type NotebookCellItem } from '../scene/layout-notebook/NotebookCellItem';

type NotebookSession = ComposerSession<ComposerNotebookSpec>;

export const NotebookComposerSelectionContext = createContext<NotebookSession | undefined>(undefined);

export function NotebookComposerCellButton({ cell }: { cell: NotebookCellItem }) {
  const session = useContext(NotebookComposerSelectionContext);
  return session ? <CellSelectionAction cell={cell} session={session} /> : null;
}

function canSelectCell(session: NotebookSession): boolean {
  const { pickMode, tool, paused, capturing } = session.getOverlayState();
  return pickMode === 'element' && tool === 'select' && !paused && !capturing;
}

function CellSelectionAction({ cell, session }: { cell: NotebookCellItem; session: NotebookSession }) {
  const styles = useStyles2(getStyles);
  const selecting = useSyncExternalStore(session.subscribe, () => canSelectCell(session));
  const buttonRef = useRef<HTMLButtonElement>(null);
  const { key } = cell.state;
  if (!selecting || key === undefined) {
    return null;
  }

  return (
    <IconButton
      {...{ [COMPOSER_SELECTION_CONTROL_ATTRIBUTE]: '' }}
      ref={buttonRef}
      name="comment-alt"
      variant="primary"
      size="lg"
      aria-label={t('notebook.assistant.select-cell', 'Select {{label}} for Assistant', {
        label: getNotebookComposerCellLabel(cell),
      })}
      className={styles.action}
      onClick={(event) => {
        if (!canSelectCell(session)) {
          return;
        }
        const pick = session.resolveElementPick(key, { x: 0.5, y: 0.5 });
        if (pick) {
          session.completePick(
            { ...pick, additive: event.metaKey || event.ctrlKey },
            event.detail === 0 ? () => buttonRef.current?.focus() : undefined
          );
        }
      }}
    />
  );
}

const MAX_LABEL_LENGTH = 60;

/** The panel title, the first line of text, or the cell's kind. */
export function getNotebookComposerCellLabel(cell: NotebookCellItem): string {
  const { body, content } = cell.state;
  if (body) {
    return body.state.title || t('notebook.composer.cell-visualization', 'Visualization');
  }
  if (content?.kind === 'Markdown') {
    return firstLine(content.spec.text.replace(/^[\s#>*+-]+|[*_`]/gm, '')) ?? t('notebook.composer.cell-text', 'Text');
  }
  if (content?.kind === 'Code') {
    return firstLine(content.spec.code) ?? t('notebook.composer.cell-code', 'Code');
  }
  return cell.state.elementName;
}

function firstLine(text: string): string | undefined {
  const line = text
    .split('\n')
    .map((candidate) => candidate.trim())
    .find(Boolean);
  if (!line) {
    return undefined;
  }
  return line.length > MAX_LABEL_LENGTH ? `${line.slice(0, MAX_LABEL_LENGTH - 1)}…` : line;
}

const getStyles = (theme: GrafanaTheme2) => ({
  action: css({
    // The standard icon button sets its own position and stacking order.
    '&&': {
      position: 'absolute',
      zIndex: 1,
    },
    insetBlockStart: theme.spacing(1),
    insetInlineEnd: theme.spacing(1),
    scrollMarginBlockStart: theme.spacing(14),
    opacity: 0,
    pointerEvents: 'none',
    '&:focus': {
      opacity: 1,
      pointerEvents: 'auto',
    },
  }),
});
