import { type ReactNode } from 'react';
import { type DefaultValues, FormProvider, useForm, useFormContext } from 'react-hook-form';
import { render, screen, waitFor } from 'test/test-utils';

import { useConnectionStatus } from '../hooks/useConnectionStatus';
import { setupProvisioningMswServer } from '../mocks/server';

import { AuthTypeStep } from './AuthTypeStep';
import { type WizardFormData } from './types';

setupProvisioningMswServer();

jest.mock('../hooks/useConnectionStatus', () => ({
  useConnectionStatus: jest.fn(() => ({ isConnected: true })),
}));

const mockUseConnectionStatus = jest.mocked(useConnectionStatus);

jest.mock('./AppConnectionFields', () => {
  const React = jest.requireActual('react');
  return {
    AppConnectionFields: ({ onAuthorizingChange }: { onAuthorizingChange: (isAuthorizing: boolean) => void }) => {
      React.useEffect(() => {
        onAuthorizingChange(true);
      }, [onAuthorizingChange]);
      return React.createElement('div', null, 'GitHub App configuration');
    },
  };
});

jest.mock('./components/RepositoryField', () => {
  const React = jest.requireActual('react');
  return {
    RepositoryField: () => React.createElement('div', null, 'Repository URL'),
  };
});

jest.mock('./components/RepositoryTokenInput', () => {
  const React = jest.requireActual('react');
  return {
    RepositoryTokenInput: () => React.createElement('div', null, 'Token input'),
  };
});

function FormWrapper({
  children,
  defaultValues,
}: {
  children: ReactNode;
  defaultValues?: DefaultValues<WizardFormData>;
}) {
  const methods = useForm<WizardFormData>({
    defaultValues: {
      repository: { type: 'github' },
      githubAuthType: 'github-app',
      githubAppMode: 'existing',
      githubApp: { connectionName: 'github-app' },
      ...defaultValues,
    },
  });

  return <FormProvider {...methods}>{children}</FormProvider>;
}

function WebhookDisabledValue() {
  const { watch } = useFormContext<WizardFormData>();
  return <div data-testid="webhook-disabled">{String(Boolean(watch('repository.webhook.disabled')))}</div>;
}

function mockSelectedConnection(webhookDisabled: boolean, name = 'github-app') {
  mockUseConnectionStatus.mockReturnValue({
    isConnected: true,
    connection: { metadata: { name }, spec: { type: 'github', webhook: { disabled: webhookDisabled } } },
  } as ReturnType<typeof useConnectionStatus>);
}

function SwitchAuthButtons() {
  const { setValue } = useFormContext<WizardFormData>();
  return (
    <>
      <button onClick={() => setValue('githubAuthType', 'pat')}>Switch to PAT</button>
      <button onClick={() => setValue('githubApp.connectionName', 'other-app')}>Switch connection</button>
    </>
  );
}

describe('AuthTypeStep', () => {
  it('shows GitHub App configuration before the repository URL', async () => {
    render(
      <FormWrapper>
        <AuthTypeStep onGitHubAppSubmit={jest.fn()} />
      </FormWrapper>
    );

    const githubAppConfiguration = await screen.findByText('GitHub App configuration');
    const repositoryUrl = screen.getByText('Repository URL');

    expect(
      githubAppConfiguration.compareDocumentPosition(repositoryUrl) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy();
  });

  it('shows the repository URL before the token input for PAT auth', async () => {
    render(
      <FormWrapper defaultValues={{ githubAuthType: 'pat' }}>
        <AuthTypeStep onGitHubAppSubmit={jest.fn()} />
      </FormWrapper>
    );

    const repositoryUrl = await screen.findByText('Repository URL');
    const tokenInput = screen.getByText('Token input');

    expect(repositoryUrl.compareDocumentPosition(tokenInput) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('locks the authentication method radios while a connection authorization is pending', async () => {
    render(
      <FormWrapper>
        <AuthTypeStep onGitHubAppSubmit={jest.fn()} />
      </FormWrapper>
    );

    // The PAT radio renders before settings resolve; wait for the authorizing signal to propagate.
    await waitFor(() => {
      expect(screen.getByRole('radio', { name: /Connect with Personal Access Token/ })).toBeDisabled();
    });
    expect(screen.getByRole('radio', { name: /Connect with GitHub App/ })).toBeDisabled();
    expect(screen.getByRole('radio', { name: /Connect with OAuth App/ })).toBeDisabled();
  });

  describe('connection webhook setting', () => {
    afterEach(() => {
      mockUseConnectionStatus.mockReturnValue({ isConnected: true } as ReturnType<typeof useConnectionStatus>);
    });

    it('disables repository webhooks when the selected connection has webhooks disabled', async () => {
      mockSelectedConnection(true);

      render(
        <FormWrapper>
          <AuthTypeStep onGitHubAppSubmit={jest.fn()} />
          <WebhookDisabledValue />
        </FormWrapper>
      );

      await waitFor(() => {
        expect(screen.getByTestId('webhook-disabled')).toHaveTextContent('true');
      });
    });

    it('keeps repository webhooks enabled when the selected connection has webhooks enabled', async () => {
      mockSelectedConnection(false);

      render(
        <FormWrapper>
          <AuthTypeStep onGitHubAppSubmit={jest.fn()} />
          <WebhookDisabledValue />
        </FormWrapper>
      );

      await screen.findByText('GitHub App configuration');
      expect(screen.getByTestId('webhook-disabled')).toHaveTextContent('false');
    });

    it('re-enables repository webhooks after the selected connection enables webhooks', async () => {
      mockSelectedConnection(true);

      const { rerender } = render(
        <FormWrapper>
          <AuthTypeStep onGitHubAppSubmit={jest.fn()} />
          <WebhookDisabledValue />
        </FormWrapper>
      );

      await waitFor(() => {
        expect(screen.getByTestId('webhook-disabled')).toHaveTextContent('true');
      });

      mockSelectedConnection(false);
      rerender(
        <FormWrapper>
          <AuthTypeStep onGitHubAppSubmit={jest.fn()} />
          <WebhookDisabledValue />
        </FormWrapper>
      );

      await waitFor(() => {
        expect(screen.getByTestId('webhook-disabled')).toHaveTextContent('false');
      });
    });

    // useConnectionStatus keeps returning the previous connection while its query is skipped or
    // loading, so the mock keeps returning the webhook-disabled connection after the switch.
    it.each(['Switch to PAT', 'Switch connection'])(
      're-enables repository webhooks after "%s" while the previous connection is still cached',
      async (switchButton) => {
        mockSelectedConnection(true);

        const { user } = render(
          <FormWrapper>
            <AuthTypeStep onGitHubAppSubmit={jest.fn()} />
            <WebhookDisabledValue />
            <SwitchAuthButtons />
          </FormWrapper>
        );

        await waitFor(() => {
          expect(screen.getByTestId('webhook-disabled')).toHaveTextContent('true');
        });

        await user.click(screen.getByRole('button', { name: switchButton }));

        await waitFor(() => {
          expect(screen.getByTestId('webhook-disabled')).toHaveTextContent('false');
        });
      }
    );

    it('keeps webhooks disabled that the user turned off when no connection forced them', async () => {
      mockSelectedConnection(false);

      render(
        <FormWrapper defaultValues={{ repository: { type: 'github', webhook: { disabled: true } } }}>
          <AuthTypeStep onGitHubAppSubmit={jest.fn()} />
          <WebhookDisabledValue />
        </FormWrapper>
      );

      await screen.findByText('GitHub App configuration');
      expect(screen.getByTestId('webhook-disabled')).toHaveTextContent('true');
    });
  });
});
