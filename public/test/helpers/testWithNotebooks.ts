import { setTestFlags } from '@grafana/test-utils/unstable';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

/**
 * Serves notebooks to the user `beforeEach` test: the feature is on and the user may read them. Both are undone
 * `afterEach` test, so a test can take either away for itself.
 */
export const testWithNotebooks = () => {
  let permissions: typeof contextSrv.user.permissions;

  beforeEach(() => {
    setTestFlags({ 'dashboard.notebooks': true });
    permissions = contextSrv.user.permissions;
    contextSrv.user.permissions = { ...permissions, [AccessControlAction.NotebooksRead]: true };
  });

  afterEach(() => {
    setTestFlags({});
    contextSrv.user.permissions = permissions;
  });
};
