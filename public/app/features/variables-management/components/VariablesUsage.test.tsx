import { http, HttpResponse } from 'msw';
import { render, screen, waitFor, within } from 'test/test-utils';

import { setBackendSrv } from '@grafana/runtime';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { folderHandlers } from '@grafana/test-utils/unstable';
import { type Variable } from 'app/api/clients/dashboard/v2beta1';
import { backendSrv } from 'app/core/services/backend_srv';
import { AnnoKeyFolder } from 'app/features/apiserver/types';

import { type VariableUsage } from '../api';

import { ConfirmVariableChangeModal } from './VariablesUsage';

setBackendSrv(backendSrv);
setupMockServer();

function setup(usage: Record<string, VariableUsage>, folders = ['']) {
  server.use(
    http.get('/apis/dashboard.grafana.app/v2/namespaces/:namespace/variables/:name/usage', ({ params }) => {
      const body = usage[String(params.name)];
      return body ? HttpResponse.json(body) : HttpResponse.json({ message: 'not indexed yet' }, { status: 503 });
    }),
    http.get(`${folderHandlers.FOLDERS}/folder-a`, () =>
      HttpResponse.json(folderHandlers.buildFolderResource({ uid: 'folder-a', title: 'Folder A' }))
    )
  );
  const variables = folders.map<Variable>((folder) => ({
    metadata: { name: folder ? `env--${folder}` : 'env', annotations: { [AnnoKeyFolder]: folder } },
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    spec: { kind: 'CustomVariable', spec: { name: 'env' } } as Variable['spec'],
  }));
  const onConfirm = jest.fn();
  const props = {
    title: 'Delete variable',
    body: 'Are you sure?',
    confirmText: 'Delete',
    onConfirm,
    onDismiss: jest.fn(),
  };
  return { onConfirm, ...render(<ConfirmVariableChangeModal variables={variables} {...props} />) };
}

describe('ConfirmVariableChangeModal', () => {
  it('lists what uses the variable and what might, and only then lets you confirm', async () => {
    const { user, onConfirm } = setup({
      env: {
        usedBy: { total: 104, hidden: 3, items: [{ name: 'shop', title: 'Shop overview' }] },
        mightBeUsedBy: { total: 1, hidden: 0, items: [{ name: 'ops', title: 'Ops' }] },
      },
    });
    expect(screen.getByText('Checking dashboards...')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Delete' })).toBeDisabled();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Close' })).toHaveFocus());

    expect(await screen.findByText('Used by 104 dashboards:')).toBeInTheDocument();
    expect(
      screen.getByText('Might be used by 1 dashboard through "All global" or another variable:')
    ).toBeInTheDocument();
    const [usedBy, mightBeUsedBy] = screen.getAllByRole('list');
    expect(within(usedBy).getByRole('link', { name: /Shop overview/ })).toHaveAttribute('href', '/d/shop');
    expect(usedBy).toHaveTextContent("Not listed: 100You don't have access: 3");
    expect(within(mightBeUsedBy).getByRole('link', { name: /Ops/ })).toHaveAttribute('href', '/d/ops');

    await user.click(screen.getByRole('button', { name: 'Delete' }));
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it('says it could not check instead of "not used" when the lookup fails, and still lets you confirm', async () => {
    const { user, onConfirm } = setup({});

    expect(await screen.findByText("Couldn't check which dashboards use this variable")).toBeInTheDocument();
    expect(screen.queryByText('No dashboards use this variable.')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Delete' }));
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it('reports on every variable, with its folder, when there are several', async () => {
    const none = { total: 0, hidden: 0, items: [] };
    const some = { total: 2, hidden: 2, items: [] };
    setup({ env: { usedBy: none, mightBeUsedBy: none }, 'env--folder-a': { usedBy: none, mightBeUsedBy: some } }, [
      '',
      'folder-a',
    ]);

    expect(await screen.findByText('Folder A')).toBeInTheDocument();
    expect(screen.getAllByText('env')).toHaveLength(2);
    expect(screen.getAllByText('No dashboards use this variable.')).toHaveLength(1);
    expect(
      screen.getByText('Might be used by 2 dashboards through "All folder" or another variable:')
    ).toBeInTheDocument();
  });
});
