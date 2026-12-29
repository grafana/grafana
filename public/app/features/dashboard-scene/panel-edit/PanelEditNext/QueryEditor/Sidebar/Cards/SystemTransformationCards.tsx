import { css, cx } from '@emotion/css';

import { type GrafanaTheme2, colorManipulator, standardTransformersRegistry } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t, Trans } from '@grafana/i18n';
import { type SystemTransformationPosition } from '@grafana/scenes';
import { Icon, Text, Tooltip, useStyles2 } from '@grafana/ui';
import { NavToolbarSeparator } from 'app/core/components/AppChrome/NavToolbar/NavToolbarSeparator';

import { QueryEditorType, SIDEBAR_CARD_HEIGHT, SIDEBAR_CARD_INDENT, SIDEBAR_CARD_SPACING } from '../../../constants';
import { useQueryEditorTypeConfig } from '../../QueryEditorContext';
import { type TransformationConfigs } from '../../hooks/useTransformedFrames';

interface SystemTransformationCardsProps {
  transformations: TransformationConfigs;
  position: SystemTransformationPosition;
  /** `stacked` renders bars that line up with the headers of the stacked view. */
  variant?: 'sidebar' | 'stacked';
}

/**
 * The read-only cards for the transformations a panel's plugin contributes.
 *
 * Deliberately not built on `SidebarCard` or `StackedSection`: those are selectable and carry
 * actions, none of which apply — there is no editor to open, nothing to reorder, nothing to delete.
 */
export function SystemTransformationCards({
  transformations,
  position,
  variant = 'sidebar',
}: SystemTransformationCardsProps) {
  const styles = useStyles2(getStyles);
  const typeConfig = useQueryEditorTypeConfig();
  const isStacked = variant === 'stacked';

  if (transformations.length === 0) {
    return null;
  }

  const readOnlyLabel = t(
    'query-editor-next.system-transformations.tooltip',
    'Added automatically by the panel. Read-only.'
  );

  return (
    <ul className={cx(styles.list, isStacked && styles.stackedList)} aria-label={getGroupLabel(position)}>
      {transformations.map((transformation, index) => (
        // The list is never reordered, and a custom operator carries no id to key on.
        <Tooltip key={index} content={readOnlyLabel}>
          <li
            className={cx(styles.card, isStacked && styles.stackedCard)}
            data-testid={selectors.components.Transforms.systemTransformationRow}
          >
            <Icon name={typeConfig[QueryEditorType.Transformation].icon} size="sm" />
            {isStacked && (
              <>
                <Text weight="light" variant="body">
                  <Trans i18nKey="query-editor-next.header.transformation">Transformation</Trans>
                </Text>
                <NavToolbarSeparator />
              </>
            )}
            <span className={styles.title}>{getTransformationName(transformation)}</span>
            {/* Labelled, not decorative: the tooltip needs a pointer, so this is what tells a screen reader. */}
            <Icon name="lock" size="sm" aria-label={readOnlyLabel} />
          </li>
        </Tooltip>
      ))}
    </ul>
  );
}

function getTransformationName(transformation: TransformationConfigs[number]): string {
  if (typeof transformation === 'function') {
    return t('query-editor-next.system-transformations.custom-name', 'Custom transformation (code defined)');
  }

  return standardTransformersRegistry.getIfExists(transformation.id)?.name ?? transformation.id;
}

function getGroupLabel(position: SystemTransformationPosition): string {
  return position === 'prepend'
    ? t(
        'query-editor-next.system-transformations.group-label-prepend',
        'Panel transformations, applied before your transformations'
      )
    : t(
        'query-editor-next.system-transformations.group-label-append',
        'Panel transformations, applied after your transformations'
      );
}

function getStyles(theme: GrafanaTheme2) {
  return {
    list: css({
      listStyle: 'none',
      display: 'flex',
      flexDirection: 'column',
      gap: theme.spacing(SIDEBAR_CARD_SPACING),
      margin: theme.spacing(0, SIDEBAR_CARD_INDENT, SIDEBAR_CARD_SPACING, SIDEBAR_CARD_INDENT),
      padding: 0,
      // The draggable list leaves no space below its last card.
      '* + &': {
        marginTop: theme.spacing(SIDEBAR_CARD_SPACING),
      },
    }),
    card: css({
      minHeight: SIDEBAR_CARD_HEIGHT,
      display: 'flex',
      flexDirection: 'row',
      alignItems: 'center',
      gap: theme.spacing(1),
      padding: theme.spacing(0, 1),
      // Muted against the editable cards: signals "not yours to change" before the lock icon is read.
      background: colorManipulator.alpha(theme.colors.background.secondary, 0.5),
      border: `1px dashed ${theme.colors.border.weak}`,
      borderRadius: theme.shape.radius.default,
      color: theme.colors.text.secondary,
      cursor: 'not-allowed',
    }),
    // The gaps are the height of a collapsed add bar, which separates the editable sections.
    stackedList: css({
      gap: theme.spacing(1.5),
      margin: theme.spacing(0, 0, 1.5),
      '* + &': {
        marginTop: 0,
      },
    }),
    // The same surface, height and left inset as a header in the stacked view.
    stackedCard: css({
      minHeight: theme.spacing(5),
      padding: theme.spacing(0, 1, 0, 1.5),
      background: theme.colors.background.secondary,
    }),
    title: css({
      flex: 1,
      minWidth: 0,
      overflow: 'hidden',
      textOverflow: 'ellipsis',
      whiteSpace: 'nowrap',
      ...theme.typography.body,
      fontWeight: theme.typography.fontWeightLight,
    }),
  };
}
