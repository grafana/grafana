import { HttpResponse, delay, http } from 'msw';
import { render, screen, waitFor } from 'test/test-utils';

import { PROVISIONING_API_BASE as BASE } from '@grafana/test-utils/handlers';
import server from '@grafana/test-utils/server';
import { type RepositoryView } from 'app/api/clients/provisioning/v0alpha1';
import { type FolderDTO } from 'app/types/folders';

import { usePRBranch } from '../../hooks/usePRBranch';
import {
  type ProvisionedFolderFormDataResult,
  useProvisionedFolderFormData,
} from '../../hooks/useProvisionedFolderFormData';
import { setupProvisioningMswServer } from '../../mocks/server';

import { RenameProvisionedFolderForm } from './RenameProvisionedFolderForm';

setupProvisioningMswServer();

jest.mock('../../hooks/usePRBranch', () => ({
  usePRBranch: jest.fn().mockReturnValue(undefined),
}));

jest.mock('../../hooks/useLastBranch', () => ({
  useLastBranch: jest.fn().mockReturnValue({
    getLastBranch: jest.fn().mockReturnValue(undefined),
    setLastBranch: jest.fn(),
  }),
}));

jest.mock('../../hooks/useGetRepositoryFolders', () => ({
  useGetRepositoryFolders: jest.fn().mockReturnValue({ options: [], loading: false, error: null }),
}));

jest.mock('../../hooks/useProvisionedFolderFormData', () => ({
  useProvisionedFolderFormData: jest.fn(),
}));

jest.mock('../../hooks/useGetResourceRepositoryView', () => ({
  ...jest.requireActual('../../hooks/useGetResourceRepositoryView'),
  useGetResourceRepositoryView: jest.fn(),
}));

jest.mock('react-router-dom-v5-compat', () => {
  const actual = jest.requireActual('react-router-dom-v5-compat');
  return {
    ...actual,
    useNavigate: () => jest.fn(),
  };
});

const mockFolder: FolderDTO = {
  id: 1,
  uid: 'folder-uid',
  title: 'Test Folder',
  url: '/dashboards/f/folder-uid/test-folder',
  hasAcl: false,
  canSave: true,
  canEdit: true,
  canAdmin: true,
  canDelete: true,
  createdBy: '',
  created: '',
  updatedBy: '',
  updated: '',
  version: 1,
  parentUid: 'parent-folder-uid',
};

const mockRepository: RepositoryView = {
  name: 'test-repo',
  target: 'folder' as const,
  title: 'Test Repository',
  type: 'git' as const,
  branch: 'main',
  workflows: ['write', 'branch'],
};

const mockFormData = {
  repo: 'test-repo',
  path: 'folders/test-folder/',
  ref: 'main',
  comment: '',
  title: 'Test Folder',
};

// The real useProvisionedRequestHandler reads data.resource.upsert, so every
// success response must include a resource wrapper.
const successResponse = {
  resource: {
    upsert: {
      apiVersion: 'v1',
      kind: 'Folder',
      metadata: { name: 'test-folder', uid: 'test-folder' },
      spec: { title: 'Test Folder' },
    },
  },
};

const defaultHookData: ProvisionedFolderFormDataResult = {
  repository: mockRepository,
  folder: {
    metadata: {
      name: 'test-folder',
      annotations: {
        'grafana.app/sourcePath': 'folders/test-folder/',
      },
    },
    spec: {
      title: 'Test Folder',
    },
  },
  initialValues: mockFormData,
  isReadOnlyRepo: false,
  isMissingRepo: false,
  canPushToConfiguredBranch: true,
  isLoading: false,
};

function setup(props: Partial<Parameters<typeof RenameProvisionedFolderForm>[0]> = {}, hookData = defaultHookData) {
  (useProvisionedFolderFormData as jest.Mock).mockReturnValue(hookData);

  const onDismiss = jest.fn();
  const defaultProps = {
    folder: mockFolder,
    onDismiss,
  };

  return {
    ...render(<RenameProvisionedFolderForm {...defaultProps} {...props} />),
    onDismiss,
  };
}

function requireCapturedRequest(req: { url: URL; body: unknown } | null): { url: URL; body: unknown } {
  expect(req).not.toBeNull();
  return req as { url: URL; body: unknown };
}

describe('RenameProvisionedFolderForm', () => {
  let capturedRequest: { url: URL; body: unknown } | null = null;

  beforeEach(() => {
    capturedRequest = null;
    jest.clearAllMocks();
    jest.spyOn(console, 'error').mockImplementation(() => {});
  });

  describe('rendering', () => {
    it('should render the form with pre-filled folder name', async () => {
      setup();

      expect(await screen.findByDisplayValue('Test Folder')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: /^rename$/i })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: /cancel/i })).toBeInTheDocument();
      // ResourceEditFormSharedFields renders real fields (comment input)
      expect(screen.getByRole('textbox', { name: /comment/i })).toBeInTheDocument();
    });

    it('should show read-only banner when repository is read-only', () => {
      setup({}, { ...defaultHookData, isReadOnlyRepo: true });

      expect(screen.queryByRole('button', { name: /^rename$/i })).not.toBeInTheDocument();
    });

    it('should show banner when the repository is missing', () => {
      setup({}, { ...defaultHookData, repository: undefined, initialValues: undefined, isMissingRepo: true });

      expect(screen.queryByRole('button', { name: /^rename$/i })).not.toBeInTheDocument();
    });
  });

  describe('form submission', () => {
    it('should call replaceFile with folder metadata body when renaming on a branch', async () => {
      server.use(
        http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
          const url = new URL(request.url);
          capturedRequest = { url, body: await request.json() };
          return HttpResponse.json(successResponse);
        })
      );

      const branchFormData = {
        ...mockFormData,
        ref: 'my-branch',
      };
      const { user } = setup({}, { ...defaultHookData, initialValues: branchFormData });

      const renameButton = await screen.findByRole('button', { name: /^rename$/i });
      await user.click(renameButton);

      await waitFor(() => {
        expect(capturedRequest).not.toBeNull();
      });

      const request = requireCapturedRequest(capturedRequest);
      expect(request.url.pathname).toContain('/repositories/test-repo/files/');
      expect(request.url.searchParams.get('ref')).toBe('my-branch');
      expect(request.url.searchParams.get('message')).toBe('Rename folder: Test Folder');
      // No metadata.name — omitting the ID lets the backend preserve the existing UID from the repo.
      expect(request.body).toEqual({
        spec: { title: 'Test Folder' },
      });
    });

    it('renders the message from the repo commit template when comment is empty', async () => {
      server.use(
        http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
          const url = new URL(request.url);
          capturedRequest = { url, body: await request.json() };
          return HttpResponse.json(successResponse);
        })
      );

      const { user } = setup(
        {},
        {
          ...defaultHookData,
          repository: {
            ...defaultHookData.repository!,
            commit: { singleResourceMessageTemplate: 'chore({{resourceKind}}s): {{action}} {{title}}' },
          },
          initialValues: { ...mockFormData, ref: 'my-branch' },
        }
      );

      await user.click(await screen.findByRole('button', { name: /^rename$/i }));

      await waitFor(() => {
        expect(capturedRequest).not.toBeNull();
      });
      const request = requireCapturedRequest(capturedRequest);
      expect(request.url.searchParams.get('message')).toBe('chore(folders): rename Test Folder');
    });

    it('should clear ref on the configured branch', async () => {
      server.use(
        http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
          const url = new URL(request.url);
          capturedRequest = { url, body: await request.json() };
          return HttpResponse.json(successResponse);
        })
      );

      const writeFormData = {
        ...mockFormData,
        ref: 'main',
      };
      const { user, onDismiss } = setup({}, { ...defaultHookData, initialValues: writeFormData });

      const renameButton = await screen.findByRole('button', { name: /^rename$/i });
      await user.click(renameButton);

      await waitFor(() => {
        expect(capturedRequest).not.toBeNull();
      });

      const request = requireCapturedRequest(capturedRequest);
      // The configured branch sends no ref query param
      expect(request.url.searchParams.get('ref')).toBeNull();

      // The real request handler dismisses the form after a successful save
      await waitFor(() => {
        expect(onDismiss).toHaveBeenCalled();
      });
    });

    it('should keep path unchanged (no path calculation)', async () => {
      server.use(
        http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
          const url = new URL(request.url);
          capturedRequest = { url, body: await request.json() };
          return HttpResponse.json(successResponse);
        })
      );

      const branchFormData = {
        ...mockFormData,
        ref: 'my-branch',
      };
      const { user } = setup({}, { ...defaultHookData, initialValues: branchFormData });

      // Change the title — path should NOT change
      const input = await screen.findByDisplayValue('Test Folder');
      await user.clear(input);
      await user.type(input, 'New Folder Name');

      const renameButton = screen.getByRole('button', { name: /^rename$/i });
      await user.click(renameButton);

      await waitFor(() => {
        expect(capturedRequest).not.toBeNull();
      });

      const request = requireCapturedRequest(capturedRequest);
      // Path stays the same — only the title in the body changes
      expect(request.url.pathname).toContain('folders/test-folder/');
      // No metadata.name — omitting the ID lets the backend preserve the existing UID from the repo.
      expect(request.body).toEqual({
        spec: { title: 'New Folder Name' },
      });
    });

    it('should send path from initialValues directly without modification', async () => {
      server.use(
        http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
          const url = new URL(request.url);
          capturedRequest = { url, body: await request.json() };
          return HttpResponse.json(successResponse);
        })
      );

      // The hook normalizes the trailing slash; the form must pass it through as-is.
      const formDataWithTrailingSlash = {
        ...mockFormData,
        path: 'folders/my-folder/',
        ref: 'my-branch',
      };
      const { user } = setup({}, { ...defaultHookData, initialValues: formDataWithTrailingSlash });

      const renameButton = await screen.findByRole('button', { name: /^rename$/i });
      await user.click(renameButton);

      await waitFor(() => {
        expect(capturedRequest).not.toBeNull();
      });

      const request = requireCapturedRequest(capturedRequest);
      expect(request.url.pathname).toContain('folders/my-folder/');
    });

    it('should use custom commit message when provided', async () => {
      server.use(
        http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
          const url = new URL(request.url);
          capturedRequest = { url, body: await request.json() };
          return HttpResponse.json(successResponse);
        })
      );

      const customFormData = {
        ...mockFormData,
        comment: 'Custom rename message',
      };
      const { user } = setup({}, { ...defaultHookData, initialValues: customFormData });

      const renameButton = await screen.findByRole('button', { name: /^rename$/i });
      await user.click(renameButton);

      await waitFor(() => {
        expect(capturedRequest).not.toBeNull();
      });

      const request = requireCapturedRequest(capturedRequest);
      expect(request.url.searchParams.get('message')).toBe('Custom rename message');
    });

    it('should not submit if repository name is missing', async () => {
      server.use(
        http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
          const url = new URL(request.url);
          capturedRequest = { url, body: await request.json() };
          return HttpResponse.json(successResponse);
        })
      );

      const { user } = setup({}, { ...defaultHookData, repository: undefined });

      const renameButton = await screen.findByRole('button', { name: /^rename$/i });
      await user.click(renameButton);

      // Give some time for a request to fire (it should not)
      await waitFor(() => {
        expect(capturedRequest).toBeNull();
      });
    });
  });

  describe('loading state', () => {
    it('should show loading text and disable button when request is loading', async () => {
      server.use(
        http.put(`${BASE}/repositories/:name/files/*`, async () => {
          await delay('infinite');
          return HttpResponse.json({});
        })
      );

      const { user } = setup();

      const renameButton = await screen.findByRole('button', { name: /^rename$/i });
      await user.click(renameButton);

      await waitFor(() => {
        expect(screen.getByRole('button', { name: /renaming/i })).toBeDisabled();
      });
    });
  });

  describe('error handling', () => {
    it('should show the API error in an alert when the request fails', async () => {
      server.use(
        http.put(`${BASE}/repositories/:name/files/*`, () => {
          return HttpResponse.json({ message: 'API Error' }, { status: 500 });
        })
      );

      const { user, onDismiss } = setup();

      const renameButton = await screen.findByRole('button', { name: /^rename$/i });
      await user.click(renameButton);

      // The form catches the error and surfaces it in an alert; it stays open
      expect(await screen.findByText('API Error')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: /^rename$/i })).toBeInTheDocument();
      expect(onDismiss).not.toHaveBeenCalled();
    });
  });
});

describe('RenameProvisionedFolderForm opened from a pull-request branch', () => {
  let capturedRequest: { url: URL; body: unknown } | null = null;

  afterEach(() => {
    jest.mocked(usePRBranch).mockReturnValue(undefined);
  });

  it('defaults to the pull-request branch and renames there, though the branch template is enforced', async () => {
    // The pull request may have been opened outside Grafana, so its branch needn't match the template.
    jest.mocked(usePRBranch).mockReturnValue('someone/external-pr');
    server.use(
      http.get(`${BASE}/repositories/:name/refs`, () =>
        HttpResponse.json({ items: [{ name: 'main' }, { name: 'someone/external-pr' }] })
      ),
      http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        capturedRequest = { url: new URL(request.url), body: await request.json() };
        return HttpResponse.json(successResponse);
      })
    );

    const { user } = setup(
      {},
      {
        ...defaultHookData,
        repository: {
          ...mockRepository,
          type: 'github',
          branchOptions: { nameTemplate: 'grafana/{{action}}-{{title}}', enforceTemplate: true },
        },
        // What useProvisionedFolderFormData derives from loadedFromRef (asserted below).
        initialValues: { ...mockFormData, ref: 'someone/external-pr' },
      }
    );

    expect(useProvisionedFolderFormData).toHaveBeenCalledWith(
      expect.objectContaining({ loadedFromRef: 'someone/external-pr' })
    );
    const branch = await screen.findByRole('combobox', { name: /branch/i });
    // Give the template effect a chance to run; it must leave the pull-request branch alone.
    await waitFor(() => expect(branch).toHaveValue('someone/external-pr'));

    await user.click(screen.getByRole('button', { name: /^rename$/i }));

    await waitFor(() => expect(capturedRequest).not.toBeNull());
    expect(requireCapturedRequest(capturedRequest).url.searchParams.get('ref')).toBe('someone/external-pr');
  });
});

describe('RenameProvisionedFolderForm commit message template', () => {
  it('pre-fills Comment from the repository template', async () => {
    setup(
      {},
      {
        ...defaultHookData,
        repository: {
          ...defaultHookData.repository!,
          commit: { singleResourceMessageTemplate: 'feat({{resourceKind}}s): {{action}} {{title}}' },
        },
      }
    );

    const comment = await screen.findByRole('textbox', { name: /comment/i });
    await waitFor(() => expect(comment).toHaveValue('feat(folders): rename Test Folder'));
    expect(comment).not.toHaveAttribute('readonly');
  });
});
