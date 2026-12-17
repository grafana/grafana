import { css, cx } from '@emotion/css';
import { DragDropContext, Draggable, Droppable, type DropResult } from '@hello-pangea/dnd';
import { useCallback } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Box, Button, Icon, IconButton, Stack, Text, useStyles2 } from '@grafana/ui';

import { getNormalizedFieldName } from '../panel/processing';

export interface DisplayedFieldsProps {
  fields: string[];
  onRemove(field: string): void;
  onReorder(fields: string[]): void;
  onReset(): void;
}

export const DisplayedFields = ({ fields, onRemove, onReorder, onReset }: DisplayedFieldsProps) => {
  const styles = useStyles2(getStyles);

  const onDragEnd = useCallback(
    (result: DropResult) => {
      if (!result.destination || result.destination.index === result.source.index) {
        return;
      }
      const reordered = [...fields];
      const [moved] = reordered.splice(result.source.index, 1);
      reordered.splice(result.destination.index, 0, moved);
      onReorder(reordered);
    },
    [fields, onReorder]
  );

  return (
    <div className={styles.container}>
      <Box paddingBottom={1}>
        <Stack direction="column" gap={1}>
          <Stack alignItems="center" justifyContent="space-between">
            <Stack alignItems="center" gap={1}>
              <Text color="secondary">
                <Icon name="eye" />
              </Text>
              <Text variant="bodySmall" weight="medium">
                {t('logs.log-fields.displayed-fields', 'Displayed fields')}
              </Text>
              <Text color="secondary" variant="bodySmall">
                {fields.length}
              </Text>
            </Stack>
            <Button fill="text" onClick={onReset} size="sm" variant="secondary">
              {t('logs.log-fields.reset', 'Reset')}
            </Button>
          </Stack>
          <DragDropContext onDragEnd={onDragEnd}>
            <Droppable droppableId="displayed-fields">
              {(provided, snapshot) => (
                <div
                  className={cx(styles.list, snapshot.isDraggingOver && styles.listDraggingOver)}
                  ref={provided.innerRef}
                  role="list"
                  {...provided.droppableProps}
                >
                  {fields.map((field, index) => (
                    <Draggable draggableId={field} index={index} key={field}>
                      {(draggable, draggableSnapshot) => (
                        <div
                          className={cx(styles.row, draggableSnapshot.isDragging && styles.rowDragging)}
                          ref={draggable.innerRef}
                          role="listitem"
                          {...draggable.draggableProps}
                          {...draggable.dragHandleProps}
                        >
                          <Icon className={styles.dragIcon} name="draggabledots" />
                          <span className={styles.name}>{getNormalizedFieldName(field)}</span>
                          <IconButton
                            aria-label={t('logs.log-fields.remove-field', 'Remove {{field}}', {
                              field: getNormalizedFieldName(field),
                            })}
                            name="times"
                            onClick={() => onRemove(field)}
                            size="sm"
                          />
                        </div>
                      )}
                    </Draggable>
                  ))}
                  {provided.placeholder}
                </div>
              )}
            </Droppable>
          </DragDropContext>
        </Stack>
      </Box>
    </div>
  );
};

function getStyles(theme: GrafanaTheme2) {
  return {
    container: css({
      borderBottom: `1px solid ${theme.colors.border.weak}`,
    }),
    list: css({
      borderRadius: theme.shape.radius.default,
    }),
    listDraggingOver: css({
      background: theme.colors.action.hover,
    }),
    // The margin is on the row, not a gap on the list, so the library accounts for it when it opens a gap
    row: css({
      alignItems: 'center',
      background: theme.colors.background.primary,
      border: `1px solid ${theme.colors.border.medium}`,
      borderRadius: theme.shape.radius.default,
      display: 'flex',
      gap: theme.spacing(1),
      marginBottom: theme.spacing(0.5),
      // Content-sized, capped at the sidebar width so a long name gets an ellipsis
      maxWidth: '100%',
      padding: theme.spacing(0.25, 1),
      width: 'fit-content',
    }),
    rowDragging: css({
      background: theme.colors.background.secondary,
      borderColor: theme.colors.primary.border,
      boxShadow: theme.shadows.z3,
    }),
    dragIcon: css({
      color: theme.colors.text.secondary,
      flexShrink: 0,
    }),
    name: css({
      flex: 1,
      fontFamily: theme.typography.fontFamilyMonospace,
      fontSize: theme.typography.bodySmall.fontSize,
      minWidth: 0,
      overflow: 'hidden',
      textOverflow: 'ellipsis',
      whiteSpace: 'nowrap',
    }),
  };
}
