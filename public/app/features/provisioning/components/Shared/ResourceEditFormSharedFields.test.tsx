import { HttpResponse, http } from 'msw';
import { type ReactNode } from 'react';
import { FormProvider, useForm } from 'react-hook-form';
import { render, renderHook, screen, waitFor } from 'test/test-utils';

import { type KindInfo } from '@grafana/runtime/unstable';
import { mockComboboxRect } from '@grafana/test-utils';
import { PROVISIONING_API_BASE as BASE } from '@grafana/test-utils/handlers';
import server from '@grafana/test-utils/server';
import {
  type RepositoryView,
  provisioningAPIv0alpha1,
  useGetRepositoryRefsQuery,
} from 'app/api/clients/provisioning/v0alpha1';
import { CORE_KINDS } from 'app/core/kinds/coreKinds';
import { configureStore } from 'app/store/configureStore';

import { useBranchDropdownOptions } from '../../hooks/useBranchDropdownOptions';
import { useGetRepositoryFolders } from '../../hooks/useGetRepositoryFolders';
import { usePRBranch } from '../../hooks/usePRBranch';
import { pluginKind } from '../../mocks/factories';
import { setupProvisioningMswServer } from '../../mocks/server';
import { type ProvisionedDashboardFormData } from '../../types/form';

import { ResourceEditFormSharedFields } from './ResourceEditFormSharedFields';

setupProvisioningMswServer();

// Mock the new hooks that depend on router context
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

const mockRepo: { github: RepositoryView; local: RepositoryView } = {
  github: {
    type: 'github',
    name: 'test-repo',
    title: 'Test Repo',
    workflows: ['branch', 'write'],
    target: 'folder',
  },
  local: {
    type: 'local',
    name: 'local-repo',
    title: 'Local Repo',
    workflows: [],
    target: 'folder',
  },
};

interface SetupOptions {
  formDefaultValues?: Partial<ProvisionedDashboardFormData>;
  isNew?: boolean;
  readOnly?: boolean;
  repository?: RepositoryView;
  canPushToConfiguredBranch?: boolean;
  allowPathEdit?: boolean;
  lockComment?: boolean;
  commitMessage?: string;
  lockBranch?: boolean;
  templateBranch?: string;
  kind?: KindInfo;
  /** Rendered next to the component, inside the same form and store. */
  extra?: ReactNode;
}

function setup(options: SetupOptions = {}) {
  const {
    formDefaultValues = {},
    canPushToConfiguredBranch = true,
    isNew,
    readOnly,
    repository,
    allowPathEdit,
    lockComment,
    commitMessage,
    lockBranch,
    templateBranch,
    kind = CORE_KINDS.dashboard,
    extra,
  } = options;

  const defaultFormValues: Partial<ProvisionedDashboardFormData> = {
    path: '',
    comment: '',
    ref: '',
    ...formDefaultValues,
  };

  const FormWrapper = ({ children }: { children: ReactNode }) => {
    const methods = useForm<ProvisionedDashboardFormData>({
      defaultValues: defaultFormValues,
      mode: 'onChange',
    });
    return <FormProvider {...methods}>{children}</FormProvider>;
  };

  const componentProps = {
    canPushToConfiguredBranch,
    isNew,
    readOnly,
    repository,
    allowPathEdit,
    lockComment,
    commitMessage,
    lockBranch,
    templateBranch,
  };

  const store = configureStore();
  return {
    ...render(
      <FormWrapper>
        <ResourceEditFormSharedFields {...componentProps} kind={kind} />
        {extra}
      </FormWrapper>,
      { store }
    ),
    store,
  };
}

describe('ResourceEditFormSharedFields', () => {
  describe('Basic Rendering', () => {
    it('should render path and comment fields by default', () => {
      setup();

      expect(screen.getByRole('textbox', { name: /Path/ })).toBeInTheDocument();
      expect(screen.getByRole('textbox', { name: 'Comment' })).toBeInTheDocument();
    });

    it('should not render the branch field when repository is false', () => {
      setup({ repository: mockRepo.local });

      expect(screen.queryByLabelText(/branch/i)).not.toBeInTheDocument();
    });

    it('should render the branch field when the repository is git-backed', () => {
      setup({ repository: mockRepo.github });

      expect(screen.getByRole('combobox', { name: /branch/i })).toBeInTheDocument();
    });
  });

  describe('ReadOnly State', () => {
    it('should make path field readonly when readOnly is true', () => {
      setup({ readOnly: true });

      const pathInput = screen.getByRole('textbox', { name: /path/i });
      expect(pathInput).toHaveAttribute('readonly');
    });

    it('should disable comment field when readOnly is true', () => {
      setup({ readOnly: true });

      const commentTextarea = screen.getByRole('textbox', { name: /comment/i });
      expect(commentTextarea).toBeDisabled();
    });

    it('should not render the branch field when readOnly is true and repository is true', () => {
      setup({ readOnly: true, repository: mockRepo.github });

      expect(screen.queryByLabelText(/branch/i)).not.toBeInTheDocument();
    });

    it('should make comment field readonly but not disabled when lockComment is true', () => {
      const commitMessage = 'feat(dashboards): update My dashboard';
      setup({ lockComment: true, commitMessage });

      const commentTextarea = screen.getByRole('textbox', { name: /comment/i });
      expect(commentTextarea).toHaveValue(commitMessage);
      expect(commentTextarea).toHaveAttribute('readonly');
      expect(commentTextarea).toBeEnabled();
    });
  });

  describe('Branch field', () => {
    it('should render a read-only branch input when only configured branch is allowed', () => {
      const restrictedRepo: RepositoryView = {
        ...mockRepo.github,
        workflows: ['write'],
      };

      setup({
        formDefaultValues: { ref: 'main' },
        repository: restrictedRepo,
        canPushToConfiguredBranch: true,
      });

      const branchInput = screen.getByLabelText(/branch/i);
      expect(branchInput).toHaveAttribute('readonly');
      expect(screen.queryByRole('combobox', { name: /branch/i })).not.toBeInTheDocument();
    });

    it('should allow selecting a branch when only non-configured branches are allowed', () => {
      setup({
        repository: mockRepo.github,
        canPushToConfiguredBranch: false,
      });

      expect(screen.getByRole('combobox', { name: /branch/i })).toBeInTheDocument();
      expect(screen.queryByText('This repository is restricted to the configured branch only')).not.toBeInTheDocument();
    });

    it('should disable the configured branch option when configured branch pushes are not allowed', () => {
      const { result } = renderHook(() =>
        useBranchDropdownOptions({
          repository: { ...mockRepo.github, branch: 'main' },
          branchData: { items: [] },
          canPushToConfiguredBranch: false,
          canPushToNonConfiguredBranch: true,
        })
      );

      const configuredOption = result.current[0];
      expect(configuredOption.value).toBe('main');
      expect(configuredOption.infoOption).toBe(true);
      expect(configuredOption.label).toBe('main (read-only)');
    });

    describe('branch name template', () => {
      const repository: RepositoryView = { ...mockRepo.github, branch: 'main' };
      const renderOptions = (overrides: Partial<Parameters<typeof useBranchDropdownOptions>[0]>) =>
        renderHook(() =>
          useBranchDropdownOptions({
            repository,
            branchData: { items: [{ name: 'develop' }] },
            canPushToConfiguredBranch: true,
            canPushToNonConfiguredBranch: true,
            templateBranch: 'grafana/ada/dashboard-x',
            ...overrides,
          })
        ).result.current.map((option) => option.value);

      it('lists the template branch after the configured branch on a write-first repository', () => {
        expect(renderOptions({ repository: { ...repository, workflows: ['write', 'branch'] } })).toEqual([
          'main',
          'grafana/ada/dashboard-x',
          'develop',
        ]);
      });

      it('lists the template branch first on a branch-first repository', () => {
        expect(renderOptions({})).toEqual(['grafana/ada/dashboard-x', 'main', 'develop']);
      });

      it('offers only the configured, template and pull-request branches when enforced', () => {
        expect(renderOptions({ lockBranch: true, prBranch: 'someone/external-pr' })).toEqual([
          'grafana/ada/dashboard-x',
          'main',
          'someone/external-pr',
        ]);
      });

      it.each<[string, RepositoryView['workflows'], string, string[]]>([
        ['write-first', ['write', 'branch'], 'main', ['main', 'grafana/ada/dashboard-x']],
        ['branch-first', ['branch', 'write'], 'grafana/ada/dashboard-x', ['grafana/ada/dashboard-x', 'main']],
      ])(
        'renders a choice without custom names when enforced on a %s repository',
        async (_label, workflows, ref, expected) => {
          const { user } = setup({
            formDefaultValues: { ref },
            repository: { ...repository, workflows },
            lockBranch: true,
            templateBranch: 'grafana/ada/dashboard-x',
          });

          mockComboboxRect();
          const branch = screen.getByRole('combobox', { name: /branch/i });
          expect(branch).toHaveValue(ref);
          expect(
            screen.getByText("New branches are named by the repository's branch naming template")
          ).toBeInTheDocument();

          await user.click(branch);
          expect((await screen.findAllByRole('option')).map((option) => option.textContent)).toEqual(
            expected.map((name) => expect.stringContaining(name))
          );
          await user.type(branch, 'feature/typed');
          expect(screen.queryByText('Press Enter to create new branch')).not.toBeInTheDocument();
        }
      );

      it('renders a choice of the template and pull-request branches when enforced and direct writes are off', async () => {
        jest.mocked(usePRBranch).mockReturnValue('someone/external-pr');
        server.use(
          http.get(`${BASE}/repositories/:name/refs`, () =>
            HttpResponse.json({ items: [{ name: 'main' }, { name: 'someone/external-pr' }] })
          )
        );
        try {
          const { user } = setup({
            formDefaultValues: { ref: 'someone/external-pr' },
            repository: { ...repository, workflows: ['branch'] },
            canPushToConfiguredBranch: false,
            lockBranch: true,
            templateBranch: 'grafana/ada/dashboard-x',
          });

          mockComboboxRect();
          const branch = screen.getByRole('combobox', { name: /branch/i });
          expect(branch).toHaveValue('someone/external-pr');

          await user.click(branch);
          const options = await screen.findAllByRole('option');
          expect(options.map((option) => option.textContent)).toEqual([
            expect.stringContaining('grafana/ada/dashboard-x'),
            // Listed for context, but it can't take the commit.
            expect.stringContaining('main (read-only)'),
            expect.stringContaining('someone/external-pr'),
          ]);
        } finally {
          jest.mocked(usePRBranch).mockReturnValue(undefined);
        }
      });

      it('stops offering a pull-request branch under an enforced template once the refs show it does not exist', async () => {
        // `?ref=` is a URL anyone can edit, so it must not become a way around the template.
        jest.mocked(usePRBranch).mockReturnValue('anything-i-want');
        try {
          setup({
            formDefaultValues: { ref: 'grafana/ada/dashboard-x' },
            repository: { ...repository, workflows: ['branch'] },
            canPushToConfiguredBranch: false,
            lockBranch: true,
            templateBranch: 'grafana/ada/dashboard-x',
          });

          // Once the refs load without it, only the template branch is left, so the field is read-only.
          await waitFor(() => expect(screen.getByRole('textbox', { name: /branch/i })).toHaveAttribute('readonly'));
          expect(screen.getByRole('textbox', { name: /branch/i })).toHaveValue('grafana/ada/dashboard-x');
        } finally {
          jest.mocked(usePRBranch).mockReturnValue(undefined);
        }
      });
    });

    it('should add selected custom branch as a new option', () => {
      const customBranch = 'feature/new-branch';

      const { result } = renderHook(() =>
        useBranchDropdownOptions({
          repository: { ...mockRepo.github, branch: 'main' },
          selectedBranch: customBranch,
          branchData: { items: [{ name: 'develop' }] },
          canPushToConfiguredBranch: true,
          canPushToNonConfiguredBranch: true,
        })
      );

      const customOption = result.current.find((option) => option.value === customBranch);
      expect(customOption).toEqual(
        expect.objectContaining({
          label: 'feature/new-branch',
          description: 'New branch',
          value: 'feature/new-branch',
        })
      );
    });

    it('should keep the selected branch without the new-branch label until the refs load', () => {
      const { result } = renderHook(() =>
        useBranchDropdownOptions({
          repository: { ...mockRepo.github, branch: 'main' },
          selectedBranch: 'develop',
          branchData: undefined,
          canPushToConfiguredBranch: true,
          canPushToNonConfiguredBranch: true,
        })
      );

      expect(result.current.find((option) => option.value === 'develop')).toEqual({
        label: 'develop',
        value: 'develop',
        description: undefined,
      });
    });

    it('should not mark selected branch as new when it already exists in repository refs', () => {
      const existingBranch = 'feature/existing-branch';

      const { result } = renderHook(() =>
        useBranchDropdownOptions({
          repository: { ...mockRepo.github, branch: 'main' },
          selectedBranch: existingBranch,
          branchData: { items: [{ name: existingBranch }] },
          canPushToConfiguredBranch: true,
          canPushToNonConfiguredBranch: true,
        })
      );

      const existingOption = result.current.find((option) => option.value === existingBranch);
      expect(existingOption).toEqual(
        expect.objectContaining({
          label: existingBranch,
          value: existingBranch,
        })
      );
    });
  });

  describe('Branch list fetch failure', () => {
    const fetchError = 'Failed to fetch branches';

    // Shares the form's refs cache entry, so once it reports the error the form has seen it too.
    const RefsErrorProbe = () => {
      const { isError } = useGetRepositoryRefsQuery({ name: 'test-repo' });
      return isError ? <span>refs failed</span> : null;
    };

    beforeEach(() => {
      server.use(
        http.get(`${BASE}/repositories/:name/refs`, () => HttpResponse.json({ message: 'forbidden' }, { status: 403 }))
      );
    });

    it('does not request branches when only the configured branch is allowed', () => {
      const { store } = setup({
        formDefaultValues: { ref: 'main' },
        repository: { ...mockRepo.github, workflows: ['write'] },
      });

      const refs = provisioningAPIv0alpha1.endpoints.getRepositoryRefs.select({ name: 'test-repo' })(store.getState());
      expect(refs.isUninitialized).toBe(true);
      expect(screen.getByLabelText(/branch/i)).toHaveAttribute('readonly');
      expect(screen.queryByText(fetchError)).not.toBeInTheDocument();
    });

    it('hides the error when the branch is locked by the template', async () => {
      setup({
        formDefaultValues: { ref: 'grafana/edit' },
        repository: mockRepo.github,
        canPushToConfiguredBranch: false,
        lockBranch: true,
        extra: <RefsErrorProbe />,
      });

      expect(await screen.findByText('refs failed')).toBeInTheDocument();
      expect(screen.getByLabelText(/branch/i)).toHaveAttribute('readonly');
      expect(screen.queryByText(fetchError)).not.toBeInTheDocument();
    });

    it('shows the error when the branch can be picked', async () => {
      setup({ repository: mockRepo.github });

      expect(await screen.findByText(fetchError)).toBeInTheDocument();
    });
  });

  describe('User Interactions', () => {
    it('should render folder and filename fields for new dashboards', async () => {
      const { user } = setup({ isNew: true });

      const filenameInput = screen.getByRole('textbox', { name: /filename/i });
      expect(screen.getByRole('combobox', { name: /folder/i })).toBeInTheDocument();

      await user.type(filenameInput, 'test.json');
      expect(filenameInput).toHaveValue('test.json');
    });

    it('should render folder and filename fields for a copy of the dashboard kind', () => {
      setup({ isNew: true, kind: { ...CORE_KINDS.dashboard } });

      expect(screen.getByRole('textbox', { name: /filename/i })).toBeInTheDocument();
      expect(screen.getByRole('combobox', { name: /folder/i })).toBeInTheDocument();
    });

    it.each([
      [mockRepo.github, 'Folder inside the repository. Leave empty for the repository root.'],
      [
        {
          ...mockRepo.local,
          path: '/var/lib/grafana/dashboards',
        },
        'Folder inside the repository. Leave empty for the repository root.',
      ],
      [
        {
          ...mockRepo.github,
          path: 'dashboards/production',
        },
        'Folder inside the repository. Leave empty for the configured repository path (dashboards/production).',
      ],
      [
        {
          ...mockRepo.github,
          path: '/team-a/dashboards/',
        },
        'Folder inside the repository. Leave empty for the configured repository path (team-a/dashboards).',
      ],
    ])('should display correct repository folder description', (repository, expectedDescription) => {
      setup({ isNew: true, repository });

      expect(screen.getByText(expectedDescription)).toBeInTheDocument();
    });

    it('should retain neutral placeholder when repository path is configured', () => {
      setup({
        isNew: true,
        repository: {
          ...mockRepo.github,
          path: 'dashboards/production',
        },
      });

      expect(screen.getByRole('combobox', { name: /folder/i })).toHaveAttribute(
        'placeholder',
        'Select or enter folder path'
      );
    });

    it('should render folder and filename fields for existing dashboards when allowPathEdit is true', () => {
      setup({ isNew: false, allowPathEdit: true, formDefaultValues: { path: 'dashboards/my-dashboard.json' } });

      expect(screen.getByRole('combobox', { name: /folder/i })).toBeInTheDocument();
      expect(screen.getByRole('textbox', { name: /filename/i })).toBeInTheDocument();
      expect(screen.getByRole('combobox', { name: /folder/i })).toHaveValue('dashboards');
      expect(screen.getByRole('textbox', { name: /filename/i })).toHaveValue('my-dashboard.json');
      expect(screen.queryByRole('textbox', { name: /path/i })).not.toBeInTheDocument();
    });

    it('should render read-only path field for existing dashboards when allowPathEdit is false', () => {
      setup({ isNew: false, formDefaultValues: { path: 'dashboards/my-dashboard.json' } });

      const pathInput = screen.getByRole('textbox', { name: /path/i });
      expect(pathInput).toHaveAttribute('readonly');
      expect(screen.queryByRole('combobox', { name: /folder/i })).not.toBeInTheDocument();
      expect(screen.queryByRole('textbox', { name: /filename/i })).not.toBeInTheDocument();
    });

    it('should allow typing in comment field', async () => {
      const { user } = setup();

      const commentTextarea = screen.getByRole('textbox', { name: /comment/i });
      await user.type(commentTextarea, 'Test comment');

      expect(commentTextarea).toHaveValue('Test comment');
    });

    it('accepts a typed branch name', async () => {
      const { user } = setup({
        repository: mockRepo.github,
      });

      const branchInput = screen.getByRole('combobox', { name: /branch/i });
      await user.click(branchInput);
      await user.type(branchInput, 'feature-branch');
      await user.keyboard('{Enter}');

      expect(branchInput).toHaveValue('feature-branch');
    });
  });

  describe('Form Integration', () => {
    it('should update form state when fields are changed', async () => {
      let formValues: Partial<ProvisionedDashboardFormData> | undefined;

      const TestComponent = () => {
        const methods = useForm<ProvisionedDashboardFormData>({
          defaultValues: { path: '', comment: '', ref: '' },
        });

        // Capture form values for assertion
        formValues = methods.watch();

        return (
          <FormProvider {...methods}>
            <ResourceEditFormSharedFields canPushToConfiguredBranch={true} isNew={true} kind={CORE_KINDS.dashboard} />
          </FormProvider>
        );
      };

      const { user } = render(<TestComponent />);

      const filenameInput = screen.getByRole('textbox', { name: /filename/i });
      const commentTextarea = screen.getByRole('textbox', { name: /comment/i });

      await user.type(filenameInput, 'test.json');
      await user.type(commentTextarea, 'Test comment');

      expect(formValues?.path).toBe('test.json');
      expect(formValues?.comment).toBe('Test comment');
    });

    it('should combine folder and filename into path value', async () => {
      let formValues: Partial<ProvisionedDashboardFormData> | undefined;

      const TestComponent = () => {
        const methods = useForm<ProvisionedDashboardFormData>({
          defaultValues: { path: 'dashboards/test.json', comment: '', ref: '' },
        });

        formValues = methods.watch();

        return (
          <FormProvider {...methods}>
            <ResourceEditFormSharedFields canPushToConfiguredBranch={true} isNew={true} kind={CORE_KINDS.dashboard} />
          </FormProvider>
        );
      };

      const { user } = render(<TestComponent />);

      // Verify initial split
      expect(screen.getByRole('combobox', { name: /folder/i })).toHaveValue('dashboards');
      expect(screen.getByRole('textbox', { name: /filename/i })).toHaveValue('test.json');

      // Change filename and verify combined path
      const filenameInput = screen.getByRole('textbox', { name: /filename/i });
      await user.clear(filenameInput);
      await user.type(filenameInput, 'new-dashboard.json');

      expect(formValues?.path).toBe('dashboards/new-dashboard.json');
    });
  });

  describe('Validation', () => {
    it('should show validation error for invalid branch name', async () => {
      const { user } = setup({
        formDefaultValues: { ref: 'feature/new-branch' },
        repository: mockRepo.github,
      });

      const branchInput = screen.getByRole('combobox', { name: /branch/i });
      await user.click(branchInput);
      await user.type(branchInput, 'invalid//branch'); // Invalid branch name with consecutive slashes
      await user.keyboard('{Enter}');

      // Trigger validation by blurring the field
      await user.tab();

      // Check if validation error appears
      expect(screen.getByRole('alert')).toBeInTheDocument();
    });

    it('blocks submitting the configured branch when pushes to it are disabled', async () => {
      // The read-only configured-branch option stays listed for context, and a typed name can match it;
      // committing it would be a direct write the backend rejects with a 403.
      const onValid = jest.fn();
      const TestComponent = () => {
        const methods = useForm<ProvisionedDashboardFormData>({
          defaultValues: { path: 'dashboards/test.json', comment: '', ref: 'main' },
        });
        return (
          <FormProvider {...methods}>
            <form onSubmit={methods.handleSubmit(onValid)}>
              <ResourceEditFormSharedFields
                canPushToConfiguredBranch={false}
                repository={{ ...mockRepo.github, branch: 'main' }}
                kind={CORE_KINDS.dashboard}
              />
              <button type="submit">Submit</button>
            </form>
          </FormProvider>
        );
      };
      const { user } = render(<TestComponent />);

      await user.click(screen.getByRole('button', { name: 'Submit' }));

      expect(await screen.findByRole('alert')).toHaveTextContent(
        'Pushing to the configured branch is disabled for this repository'
      );
      expect(onValid).not.toHaveBeenCalled();
    });
  });

  describe('Path validation for new dashboards', () => {
    let validationRequested: boolean;

    beforeEach(() => {
      validationRequested = false;
      // Default: file does not exist (404) — prevents MSW "unhandled request" warnings
      // for tests that render with isNew but don't care about the validation outcome.
      server.use(
        http.get(`${BASE}/repositories/:name/files/*`, () => {
          validationRequested = true;
          return new HttpResponse(null, { status: 404 });
        })
      );
    });

    it('should show error when file already exists at path', async () => {
      server.use(
        http.get(`${BASE}/repositories/:name/files/*`, () => {
          validationRequested = true;
          return HttpResponse.json({ path: 'existing.json' });
        })
      );

      const { user } = setup({
        isNew: true,
        repository: mockRepo.github,
        formDefaultValues: { path: 'dashboards/existing.json' },
      });

      const filenameInput = screen.getByRole('textbox', { name: /filename/i });
      await user.clear(filenameInput);
      await user.type(filenameInput, 'test.json');

      await waitFor(() => {
        expect(screen.getByText('A file with this name already exists at this path')).toBeInTheDocument();
      });
    });

    it('should show error when a new resource of a plugin kind has a path that already exists', async () => {
      server.use(http.get(`${BASE}/repositories/:name/files/*`, () => HttpResponse.json({ path: 'existing.json' })));

      const { user } = setup({ isNew: true, kind: pluginKind, repository: mockRepo.github });

      await user.type(screen.getByRole('textbox', { name: /Path/ }), 'things/existing.json');

      expect(await screen.findByText('A file with this name already exists at this path')).toBeInTheDocument();
    });

    it('should not show error when file does not exist (404)', async () => {
      const { user } = setup({
        isNew: true,
        repository: mockRepo.github,
        formDefaultValues: { path: 'dashboards/new-file.json' },
      });

      const filenameInput = screen.getByRole('textbox', { name: /filename/i });
      await user.clear(filenameInput);
      await user.type(filenameInput, 'test.json');

      await waitFor(() => {
        expect(validationRequested).toBe(true);
      });

      expect(screen.queryByText('A file with this name already exists at this path')).not.toBeInTheDocument();
    });

    it('should not validate path when not a new dashboard', () => {
      setup({
        isNew: false,
        repository: mockRepo.github,
        formDefaultValues: { path: 'dashboards/existing.json' },
      });

      expect(validationRequested).toBe(false);
    });

    it('should not validate path when isNew is not set', () => {
      setup({
        repository: mockRepo.github,
        formDefaultValues: { path: 'dashboards/existing.json' },
      });

      expect(validationRequested).toBe(false);
    });

    it('should trigger path validation when folder changes', async () => {
      // File exists at the new path → validation should fire and show error
      server.use(
        http.get(`${BASE}/repositories/:name/files/*`, () => {
          validationRequested = true;
          return HttpResponse.json({ path: 'existing.json' });
        })
      );

      // Provide folder options so the combobox has selectable items
      jest.mocked(useGetRepositoryFolders).mockReturnValue({
        hint: null,
        options: [{ label: 'other-folder', value: 'other-folder' }],
        loading: false,
        error: null,
      });

      const { user } = setup({
        isNew: true,
        repository: mockRepo.github,
        formDefaultValues: { path: 'dashboards/test.json' },
      });

      validationRequested = false;

      // Change folder via combobox
      const folderCombobox = screen.getByRole('combobox', { name: /folder/i });
      await user.clear(folderCombobox);
      await user.type(folderCombobox, 'other-folder');
      await user.keyboard('{Enter}');

      // shouldValidate: true means the path validator reruns after folder change
      await waitFor(() => {
        expect(validationRequested).toBe(true);
      });
    });

    it('should re-trigger path validation when the branch changes', async () => {
      const refsInRequest: string[] = [];
      server.use(
        http.get(`${BASE}/repositories/:name/files/*`, ({ request }) => {
          const url = new URL(request.url);
          refsInRequest.push(url.searchParams.get('ref') ?? '');
          return new HttpResponse(null, { status: 404 });
        })
      );

      const { user } = setup({
        isNew: true,
        repository: mockRepo.github,
        formDefaultValues: { path: 'dashboards/test.json', ref: 'main' },
      });

      // Seed the validator by editing the filename so the path field is touched.
      const filenameInput = screen.getByRole('textbox', { name: /filename/i });
      await user.clear(filenameInput);
      await user.type(filenameInput, 'check.json');
      await waitFor(() => expect(refsInRequest).toContain('main'));

      refsInRequest.length = 0;

      // Change branch → deps on the ref field should re-run validatePath.
      const branchCombobox = screen.getByRole('combobox', { name: /branch/i });
      await user.click(branchCombobox);
      await user.clear(branchCombobox);
      await user.paste('feature-branch');
      await user.keyboard('{Enter}');

      await waitFor(() => expect(refsInRequest).toContain('feature-branch'));
    });
  });

  describe('Folder suggestions', () => {
    it('should not request folder suggestions for a branch that does not exist yet', async () => {
      mockComboboxRect();
      jest.mocked(useGetRepositoryFolders).mockClear();

      const { user } = setup({
        isNew: true,
        repository: mockRepo.github,
        formDefaultValues: { ref: 'dashboard/2026-01-01-abc123' },
      });

      // Refs are loaded once a known remote branch shows up in the dropdown
      await user.click(screen.getByRole('combobox', { name: /branch/i }));
      expect(await screen.findByRole('option', { name: /develop/ })).toBeInTheDocument();

      const calls = jest.mocked(useGetRepositoryFolders).mock.calls;
      expect(calls.length).toBeGreaterThan(0);
      for (const [args] of calls) {
        expect(args.ref).toBeUndefined();
      }
    });

    it('should request folder suggestions at the selected branch once it is a known ref', async () => {
      jest.mocked(useGetRepositoryFolders).mockClear();

      setup({
        isNew: true,
        repository: mockRepo.github,
        formDefaultValues: { ref: 'develop' },
      });

      await waitFor(() => {
        expect(jest.mocked(useGetRepositoryFolders)).toHaveBeenLastCalledWith(
          expect.objectContaining({ repositoryName: 'test-repo', ref: 'develop' })
        );
      });
    });

    it('should not reuse the previous repository branches after switching to a write-only repository', async () => {
      jest.mocked(useGetRepositoryFolders).mockClear();
      // Save As keeps a dirty ref across folder changes, so the branch picked in the first repository stays.
      const Form = ({ repository }: { repository: RepositoryView }) => {
        const methods = useForm<ProvisionedDashboardFormData>({ defaultValues: { path: '', ref: 'develop' } });
        return (
          <FormProvider {...methods}>
            <ResourceEditFormSharedFields
              kind={CORE_KINDS.dashboard}
              canPushToConfiguredBranch
              isNew
              repository={repository}
            />
          </FormProvider>
        );
      };

      const { rerender } = render(<Form repository={mockRepo.github} />);
      await waitFor(() => {
        expect(jest.mocked(useGetRepositoryFolders)).toHaveBeenLastCalledWith(
          expect.objectContaining({ repositoryName: 'test-repo', ref: 'develop' })
        );
      });

      rerender(<Form repository={{ ...mockRepo.github, name: 'write-only-repo', workflows: ['write'] }} />);
      expect(jest.mocked(useGetRepositoryFolders)).toHaveBeenLastCalledWith(
        expect.objectContaining({ repositoryName: 'write-only-repo', ref: undefined })
      );
    });
  });
});
