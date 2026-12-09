import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { useStyles2 } from '@grafana/ui';

import { NotebookEditHistoryControls } from '../scene/NotebookEditHistoryControls';
import { NotebookSaveStatus } from '../scene/NotebookSaveStatus';
import { type NotebookScene } from '../scene/NotebookScene';

/**
 * The sidebar's time row, one line under the title: undo/redo first, then the notebook's time range,
 * then the save status. Smaller than the page's controls row, and without refresh: the dashboard
 * beside it has its own, and a scratchpad rarely needs auto-refresh.
 */
export function SidebarTimeRow({ scene }: { scene: NotebookScene }) {
  const styles = useStyles2(getStyles);
  const { timePicker, isEditing } = scene.useState();

  return (
    <div className={styles.row}>
      {isEditing && <NotebookEditHistoryControls history={scene.editHistory} size="sm" />}
      <div className={styles.timePicker}>
        <timePicker.Component model={timePicker} />
      </div>
      <div className={styles.status}>
        <NotebookSaveStatus autosave={scene.autosave} />
      </div>
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  row: css({
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(1),
    width: '100%',
    minWidth: 0,
  }),
  // The scenes time picker has no small size, so its buttons are brought down to the 24px of the
  // small controls around it.
  timePicker: css({
    display: 'flex',
    minWidth: 0,
    button: {
      height: theme.spacing(3),
      padding: theme.spacing(0, 0.75),
      fontSize: theme.typography.bodySmall.fontSize,
    },
  }),
  status: css({
    marginLeft: 'auto',
    color: theme.colors.text.secondary,
    fontSize: theme.typography.bodySmall.fontSize,
  }),
});
