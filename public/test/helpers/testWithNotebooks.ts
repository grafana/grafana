import { FlagKeys } from '@grafana/runtime/internal';
import { testWithFlags } from '@grafana/test-utils/unstable';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

/** The notebook kind as the apiserver serves it. Pair with `getKindSearchHandler` to serve its starred objects. */
export const NOTEBOOK_KIND = {
  group: 'dashboard.grafana.app',
  version: 'v2beta1',
  kind: 'Notebook',
  resource: 'notebooks',
};

/**
 * Serves notebooks to the user `beforeEach` test: the feature is on and the user may read them. Both are undone
 * `afterEach` test, so a test can take either away for itself.
 */
export const testWithNotebooks = () => {
  let replaced: { restore: () => void };

  testWithFlags({ [FlagKeys.DashboardNotebooks]: true });

  beforeEach(() => {
    replaced = jest.replaceProperty(contextSrv.user, 'permissions', {
      ...contextSrv.user.permissions,
      [AccessControlAction.NotebooksRead]: true,
    });
  });

  afterEach(() => {
    replaced.restore();
  });
};
