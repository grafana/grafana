import { useState } from 'react';
import { render, screen } from 'test/test-utils';

import { CORE_KINDS } from 'app/core/kinds/coreKinds';

import { ResourcesToMigrate } from './ResourcesToMigrate';
import { type FolderRow } from './hooks/useMigrationData';
import { type FolderWarning, attachUnsupported } from './unsupported';

// Users (no resources) > grace (2) > misc (1)
const folders: FolderRow[] = [
  {
    uid: 'grace',
    title: 'grace',
    path: ['Users'],
    parentUid: 'users',
    resourceCount: 2,
    directResources: [
      { uid: 'g1', title: 'grace-1', kind: CORE_KINDS.dashboard },
      { uid: 'g2', title: 'grace-2', kind: CORE_KINDS.dashboard },
    ],
  },
  {
    uid: 'misc',
    title: 'misc',
    path: ['Users', 'grace'],
    parentUid: 'grace',
    resourceCount: 1,
    directResources: [{ uid: 'm1', title: 'misc-1', kind: CORE_KINDS.dashboard }],
  },
];
const containers: FolderRow[] = [{ uid: 'users', title: 'Users', path: [], resourceCount: 0, directResources: [] }];

function Harness({ warnings = new Map<string, FolderWarning>() }: { warnings?: ReadonlyMap<string, FolderWarning> }) {
  const rows = attachUnsupported(folders, warnings, new Map());
  const [uids, setUids] = useState(new Set<string>());
  return (
    <>
      <ResourcesToMigrate
        folders={rows}
        containers={containers}
        selectedFolderUids={uids}
        selectedCount={0}
        allSelected={false}
        onSetFoldersSelected={(list, selected) =>
          setUids((prev) => {
            const next = new Set(prev);
            list.forEach((uid) => (selected ? next.add(uid) : next.delete(uid)));
            return next;
          })
        }
        onMigrateSelected={jest.fn()}
        submitDisabled={false}
        canMigrate
        connectAction={null}
      />
      <output data-testid="folders">{[...uids].sort().join(',')}</output>
    </>
  );
}

describe('recursive folder selection', () => {
  it('ticks and unticks a folder together with everything beneath it', async () => {
    const { user } = render(<Harness />);
    await user.click(screen.getByRole('button', { name: /expand users/i }));

    await user.click(screen.getByRole('checkbox', { name: /select folder grace$/i }));
    expect(screen.getByTestId('folders')).toHaveTextContent('grace,misc');

    await user.click(screen.getByRole('checkbox', { name: /select folder grace$/i }));
    expect(screen.getByTestId('folders')).toBeEmptyDOMElement();
  });

  it('ticks and unticks a top-level folder together with everything beneath it', async () => {
    const { user } = render(<Harness />);

    await user.click(screen.getByRole('checkbox', { name: /select folder users/i }));
    expect(screen.getByTestId('folders')).toHaveTextContent('grace,misc,users');

    await user.click(screen.getByRole('checkbox', { name: /select folder users/i }));
    expect(screen.getByTestId('folders')).toBeEmptyDOMElement();
  });

  it('leaves the folders above untouched when a subfolder is ticked on its own', async () => {
    const { user } = render(<Harness />);
    await user.click(screen.getByRole('button', { name: /expand users/i }));
    await user.click(screen.getByRole('button', { name: /expand grace$/i }));

    await user.click(screen.getByRole('checkbox', { name: /select folder misc/i }));
    expect(screen.getByTestId('folders')).toHaveTextContent(/^misc$/);

    await user.click(screen.getByRole('checkbox', { name: /select folder misc/i }));
    expect(screen.getByTestId('folders')).toBeEmptyDOMElement();
  });

  it('cannot clear a subfolder while the folder above it is ticked', async () => {
    const { user } = render(<Harness />);
    await user.click(screen.getByRole('button', { name: /expand users/i }));
    await user.click(screen.getByRole('button', { name: /expand grace$/i }));
    await user.click(screen.getByRole('checkbox', { name: /select folder grace$/i }));

    expect(screen.getByRole('checkbox', { name: /select folder misc/i })).toBeChecked();
    expect(screen.getByRole('checkbox', { name: /select folder misc/i })).toBeDisabled();

    await user.click(screen.getByRole('checkbox', { name: /select folder grace$/i }));
    expect(screen.getByRole('checkbox', { name: /select folder misc/i })).toBeEnabled();
    expect(screen.getByRole('checkbox', { name: /select folder misc/i })).not.toBeChecked();
  });

  it('select-all covers hidden subfolders and clears them on deselect', async () => {
    const { user } = render(<Harness />);

    // Only grace matches "grace-1"; misc is not shown.
    await user.type(screen.getByPlaceholderText(/search folders and resources/i), 'grace-1');
    await user.click(screen.getByRole('checkbox', { name: /select all/i }));
    expect(screen.getByTestId('folders')).toHaveTextContent('grace,misc');

    await user.click(screen.getByRole('checkbox', { name: /select all/i }));
    expect(screen.getByTestId('folders')).toBeEmptyDOMElement();
  });

  it('ticking a folder also selects a folder beneath it that has a warning', async () => {
    const warnings = new Map<string, FolderWarning>([['misc', 'unsupported']]);
    const { user } = render(<Harness warnings={warnings} />);
    await user.click(screen.getByRole('button', { name: /expand users/i }));

    await user.click(screen.getByRole('checkbox', { name: /select folder grace$/i }));

    expect(screen.getByTestId('folders')).toHaveTextContent('grace,misc');
  });
});
