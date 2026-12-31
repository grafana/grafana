import { render, screen } from 'test/test-utils';

import { TokenPermissionsInfo } from './TokenPermissionsInfo';

describe('TokenPermissionsInfo', () => {
  it('lists the Administration: Read-only permission for GitHub', async () => {
    render(<TokenPermissionsInfo type="github" />);

    const row = await screen.findByText(/Administration/);
    expect(row).toHaveTextContent('Administration: Read-only');
  });

  it('lists fine-grained GitLab token permissions', async () => {
    render(<TokenPermissionsInfo type="gitlab" />);

    expect(await screen.findByRole('link', { name: 'GitLab Personal Access Token' })).toHaveAttribute(
      'href',
      'https://gitlab.com/-/user_settings/personal_access_tokens'
    );
    expect(screen.getByText(/Fine-grained token/)).toBeInTheDocument();
    expect(
      screen.getByText(
        "Under Group and project access, include the project you're connecting. Legacy, project, and group access tokens use the api, read_user, and write_repository scopes."
      )
    ).toBeInTheDocument();

    expect(screen.getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'Code: Download, Push',
      'Project: Read',
      'Webhook: Create, Read, Update, Delete',
      'Repository: Read',
      'Work Item: Create',
    ]);
    expect(screen.queryByText(/Administration/)).not.toBeInTheDocument();
  });

  it('lists the Webhooks: Read, write, and delete permission for Bitbucket', async () => {
    render(<TokenPermissionsInfo type="bitbucket" />);

    const row = await screen.findByText(/Webhooks/);
    expect(row).toHaveTextContent('Webhooks: Read, write, and delete');
  });
});
