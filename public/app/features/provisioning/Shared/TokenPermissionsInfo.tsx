import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { Stack, Text, TextLink, useStyles2 } from '@grafana/ui';

import { type InstructionAvailability } from '../Wizard/types';
import { getServerOrigin } from '../utils/git';

export function TokenPermissionsInfo({ type, url }: { type: InstructionAvailability; url?: string }) {
  const styles = useStyles2(getStyles);
  const { tokenText, createTokenLink, createTokenButtonText, note } = connectStepInstruction({
    type,
    serverUrl: getServerOrigin(url),
  });

  return (
    <div className={styles.container}>
      <Stack gap={0.5} wrap={'wrap'}>
        <Trans i18nKey="provisioning.token-permissions-info.go-to">Go to</Trans>
        {createTokenLink ? (
          <TextLink external href={createTokenLink}>
            {tokenText}
          </TextLink>
        ) : (
          <strong>&nbsp;{tokenText}</strong>
        )}
        <Trans i18nKey="provisioning.token-permissions-info.and-click">and click</Trans>
        <strong>&quot;{createTokenButtonText}&quot;.</strong>
        <Trans i18nKey="provisioning.token-permissions-info.make-sure">Create a token with these permissions</Trans>:
      </Stack>

      <ul className={styles.permissionsList}>
        {getPermissionsForProvider(type).map((permission) => (
          <AccessLevelField key={permission.name} label={permission.name} access={permission.access} />
        ))}
      </ul>
      {note && (
        <Text color="secondary" variant="bodySmall">
          {note}
        </Text>
      )}
    </div>
  );
}

function getStyles(theme: GrafanaTheme2) {
  return {
    container: css({
      marginBottom: theme.spacing(1),
      position: 'relative',
      width: '100%',
      display: 'flex',
      flexDirection: 'column',
      flex: '1 1 0',
      padding: theme.spacing(theme.components.panel.padding),
    }),
    permissionsList: css({
      marginTop: theme.spacing(2),
      marginBottom: theme.spacing(1),
      paddingLeft: theme.spacing(3),

      li: css({
        marginBottom: theme.spacing(1),
      }),
    }),
    accessLevel: css({
      fontFamily: theme.typography.fontFamilyMonospace,
      background: theme.colors.background.secondary,
      borderRadius: theme.shape.radius.default,
      padding: theme.spacing(0.25, 0.5),
    }),
  };
}

type Permission = {
  name: string;
  access: string;
};

function getPermissionsForProvider(type: InstructionAvailability): Permission[] {
  switch (type) {
    case 'github':
    case 'githubEnterprise':
      // GitHub UI is English only, so these strings are not translated
      return [
        { name: 'Contents', access: 'Read and write' },
        { name: 'Metadata', access: 'Read only' },
        { name: 'Pull requests', access: 'Read and write' },
        { name: 'Webhooks', access: 'Read and write' },
        { name: 'Administration', access: 'Read-only' },
      ];
    case 'gitlab':
      // Fine-grained personal access tokens name each resource and action.
      // Code: Read does not allow git clone or push; those need Download and Push.
      return [
        {
          name: t('provisioning.gitlab.permissions.code-label', 'Code'),
          access: t('provisioning.gitlab.permissions.code-download-push', 'Download, Push'),
        },
        {
          name: t('provisioning.gitlab.permissions.project-label', 'Project'),
          access: t('provisioning.gitlab.permissions.project-read', 'Read'),
        },
        {
          name: t('provisioning.gitlab.permissions.webhook-label', 'Webhook'),
          access: t('provisioning.gitlab.permissions.webhook-manage', 'Create, Read, Update, Delete'),
        },
        {
          name: t('provisioning.gitlab.permissions.repository-label', 'Repository'),
          access: t('provisioning.gitlab.permissions.repository-read', 'Read'),
        },
        {
          name: t('provisioning.gitlab.permissions.work-item-label', 'Work Item'),
          access: t('provisioning.gitlab.permissions.work-item-create', 'Create'),
        },
      ];
    case 'bitbucket':
      return [
        {
          name: t('provisioning.bitbucket.permissions.repository-label', 'Repositories'),
          access: t('provisioning.bitbucket.permissions.repository-read-write-admin', 'Read, and write'),
        },
        {
          name: t('provisioning.bitbucket.permissions.pull-requests-label', 'Pull requests'),
          access: t('provisioning.bitbucket.permissions.pull-requests-read-write', 'Read and write'),
        },
        {
          name: t('provisioning.bitbucket.permissions.webhooks-label', 'Webhooks'),
          access: t('provisioning.bitbucket.permissions.webhooks-read-write-delete', 'Read, write, and delete'),
        },
      ];
    default:
      return [];
  }
}

function AccessLevelField({ label, access }: { label: string; access: string }) {
  const styles = useStyles2(getStyles);
  return (
    <li>
      {label}: <span className={styles.accessLevel}>{access}</span>
    </li>
  );
}

function connectStepInstruction({ type, serverUrl }: { type: InstructionAvailability; serverUrl?: string }): {
  createTokenLink: string;
  tokenText: string;
  createTokenButtonText: string;
  note?: string;
} {
  switch (type) {
    case 'bitbucket':
      return {
        createTokenLink: 'https://id.atlassian.com/manage-profile/security/api-tokens',
        tokenText: t('provisioning.token-permissions-info.bitbucket.token-text', 'Bitbucket API tokens'),
        createTokenButtonText: t(
          'provisioning.token-permissions-info.bitbucket.create-token-button',
          'Create API Token with scopes'
        ),
      };
    case 'gitlab':
      return {
        createTokenLink: 'https://gitlab.com/-/user_settings/personal_access_tokens',
        tokenText: t('provisioning.token-permissions-info.gitlab.token-text', 'GitLab Personal Access Token'),
        createTokenButtonText: t(
          'provisioning.token-permissions-info.gitlab.fine-grained-token-button',
          'Fine-grained token'
        ),
        note: t(
          'provisioning.token-permissions-info.gitlab.include-project',
          "Under Group and project access, include the project you're connecting. Legacy, project, and group access tokens use the api, read_user, and write_repository scopes."
        ),
      };
    case 'githubEnterprise':
      // GitHub Enterprise hosts the token settings on its own server, derived from the repository URL.
      // GitHub UI is English only, so these strings are not translated.
      return {
        createTokenButtonText: 'Fine-grained token',
        createTokenLink: serverUrl ? `${serverUrl}/settings/personal-access-tokens/new` : '',
        tokenText: 'Settings -> Personal Access Tokens',
      };
    case 'github':
    default:
      // GitHub UI is English only, so these strings are not translated
      return {
        createTokenLink: 'https://github.com/settings/personal-access-tokens/new',
        tokenText: 'GitHub Personal Access Token',
        createTokenButtonText: 'Fine-grained token',
      };
  }
}
