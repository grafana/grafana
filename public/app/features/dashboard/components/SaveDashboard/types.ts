import { type ObjectMeta } from 'app/features/apiserver/types';
import { type DraftCreatedFrom } from 'app/features/dashboard-scene/utils/interactions';
import { type CloneOptions } from 'app/features/dashboard/state/DashboardModel';
import { type DashboardMeta } from 'app/types/dashboard';

export interface SaveDashboardOptions extends CloneOptions {
  folderUid?: string;
  overwrite?: boolean;
  message?: string;
  makeEditable?: boolean;
  // for schema v2 we need to pass the k8s metadata
  k8s?: Partial<ObjectMeta>;
  // Save the dashboard published: see SaveDashboardCommand.publish
  publish?: boolean;
}

export interface SaveDashboardAsOptions {
  saveAsCopy?: boolean;
  isNew?: boolean;
  copyTags?: boolean;
  title?: string;
  description?: string;
}

export interface SaveDashboardCommand<T> {
  dashboard: T;
  message?: string;
  folderUid?: string;
  overwrite?: boolean;
  showErrorAlert?: boolean;

  // When loading dashboards from k8s, we need to have access to the metadata wrapper
  k8s?: Partial<ObjectMeta>;
  initialMeta?: DashboardMeta;

  // Create the dashboard, under k8s.name when it is set, instead of updating the dashboard it names.
  create?: boolean;

  // Save the dashboard published: a create skips the draft extension's labels, and an update removes the draft label
  publish?: boolean;

  // Where a create came from, for the draft lifecycle events. Ignored on updates.
  createdFrom?: DraftCreatedFrom;
}
