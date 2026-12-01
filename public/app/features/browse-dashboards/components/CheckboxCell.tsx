import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { Checkbox, useStyles2 } from '@grafana/ui';
import { useIsProvisionedInstance } from 'app/features/provisioning/hooks/useIsProvisionedInstance';
import { useSelectionRepoValidation } from 'app/features/provisioning/hooks/useSelectionRepoValidation';
import {
  isItemManagedByRepository,
  isPluginManagedFolderReadOnly,
} from 'app/features/provisioning/utils/managedResource';
import { getManagedReadOnlyTooltip, getReadOnlyTooltipText } from 'app/features/provisioning/utils/tooltip';
import { useSelector } from 'app/types/store';

import { canEditItemType } from '../permissions';
import { type DashboardsTreeCellProps, SelectionState } from '../types';
import { isNonSelectableVirtualFolder, isUnderTeamFolders } from '../utils/dashboards';

import { DisabledCheckbox } from './DisabledCheckbox';

export default function CheckboxCell({
  row: { original: row },
  isSelected,
  onItemSelectionChange,
  permissions,
}: DashboardsTreeCellProps) {
  const item = row.item;

  // Get current selection state for repository validation
  const selectedItems = useSelector((state) => state.browseDashboards.selectedItems);
  const { isInLockedRepo, isItemInReadOnlyRepo } = useSelectionRepoValidation(selectedItems);
  const isProvisionedInstance = useIsProvisionedInstance();

  // Early returns for cases where we should show a spacer instead of checkbox
  // If no isSelected fn passed in, return spacer
  if (!isSelected) {
    return <CheckboxSpacer />;
  }

  if (item.kind === 'ui') {
    if (item.uiKind === 'pagination-placeholder') {
      return <Checkbox disabled value={false} />;
    } else {
      return <CheckboxSpacer />;
    }
  }

  if (isNonSelectableVirtualFolder(item.uid) || isUnderTeamFolders(item.uid)) {
    return <CheckboxSpacer />;
  }

  // Disable the checkbox for the root provisioned folder (if the entire instance is not provisioned)
  if (!isProvisionedInstance && isItemManagedByRepository(item) && !item.parentUID) {
    return <CheckboxSpacer />;
  }

  if (isPluginManagedFolderReadOnly(item)) {
    const state = isSelected(item);
    return (
      <DisabledCheckbox
        tooltip={getManagedReadOnlyTooltip()}
        value={state === SelectionState.Selected}
        indeterminate={state === SelectionState.Mixed}
      />
    );
  }

  if ((permissions && permissions.isReadOnlyRepo) || isItemInReadOnlyRepo(item)) {
    // When the folder is read-only (inherited from repository), disable checkbox with tooltip
    return <DisabledCheckbox tooltip={getReadOnlyTooltipText({})} />;
  }

  // Check if user can edit this specific item type
  if (permissions && !canEditItemType(item.kind, permissions)) {
    return <CheckboxSpacer />;
  }

  // check if current item uid has different repo uid than selected items
  if (!isInLockedRepo(item)) {
    return (
      <DisabledCheckbox
        tooltip={t(
          'browse-dashboards.dashboards-tree.checkbox.disabled-not-in-same-repo',
          'This item is not in the same repository as the selected items.'
        )}
      />
    );
  }

  const state = isSelected(item);

  return (
    <Checkbox
      data-testid={selectors.pages.BrowseDashboards.table.checkbox(item.uid)}
      aria-label={t('browse-dashboards.dashboards-tree.select-checkbox', 'Select')}
      value={state === SelectionState.Selected}
      indeterminate={state === SelectionState.Mixed}
      onChange={(ev) => onItemSelectionChange?.(item, ev.currentTarget.checked)}
    />
  );
}

function CheckboxSpacer() {
  const styles = useStyles2(getStyles);
  return <span className={styles.checkboxSpacer} />;
}

const getStyles = (theme: GrafanaTheme2) => ({
  // Should be the same size as the <IconButton /> so Dashboard name is aligned to Folder name siblings
  checkboxSpacer: css({
    paddingLeft: theme.spacing(2),
  }),
});
