import { DataFrameView, arrayToDataFrame } from '@grafana/data';
import { ManagerKind } from 'app/features/apiserver/types';
import { type DashboardQueryResult } from 'app/features/search/service/types';

import { getSelectableItems } from './selectAll';

type Hit = Pick<DashboardQueryResult, 'kind' | 'uid' | 'managedBy'>;

const viewOf = (hits: Hit[]) => new DataFrameView<DashboardQueryResult>(arrayToDataFrame(hits));

describe('getSelectableItems', () => {
  it('leaves out the root folder of a folder repository, which shares its name', () => {
    const managedBy = { kind: ManagerKind.Repo, id: 'repo-a' };
    const view = viewOf([
      { kind: 'folder', uid: 'repo-a', managedBy },
      { kind: 'folder', uid: 'nested-folder', managedBy },
      // A dashboard can share a folder's UID
      { kind: 'dashboard', uid: 'repo-a', managedBy },
      // So can the folder of a manager that is no repository
      { kind: 'folder', uid: 'my-app', managedBy: { kind: ManagerKind.Plugin, id: 'my-app', allowEdits: true } },
    ]);

    expect(getSelectableItems(view, { canEditFolders: true, canEditDashboards: true })).toEqual([
      { kind: 'folder', uid: 'nested-folder' },
      { kind: 'dashboard', uid: 'repo-a' },
      { kind: 'folder', uid: 'my-app' },
    ]);
  });
});
