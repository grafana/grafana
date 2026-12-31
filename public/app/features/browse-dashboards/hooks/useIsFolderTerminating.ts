import { useBooleanFlagValue } from '@openfeature/react-sdk';

import { type FolderDTO } from 'app/types/folders';

/** Whether the folder is being deleted by a cascade, so create, move and delete are blocked on it. */
export function useIsFolderTerminating(folder?: Pick<FolderDTO, 'deletionTimestamp'>) {
  const enabled = useBooleanFlagValue('grafana.kubernetesFolderDelete', false);
  return enabled && Boolean(folder?.deletionTimestamp);
}
