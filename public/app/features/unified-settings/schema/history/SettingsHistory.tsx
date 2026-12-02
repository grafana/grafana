import { css } from '@emotion/css';
import { Fragment, useState } from 'react';
import { useAsyncRetry } from 'react-use';

import { dateTimeFormat, dateTimeFormatTimeAgo, type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { getBackendSrv } from '@grafana/runtime';
import {
  listPluginSettingsHistory,
  type PluginSettingsObject,
  updatePluginSettingsObject,
} from '@grafana/runtime/internal';
import {
  Alert,
  Avatar,
  Badge,
  Button,
  ConfirmModal,
  Drawer,
  LoadingPlaceholder,
  RadioButtonGroup,
  Stack,
  Text,
  Tooltip,
  useStyles2,
} from '@grafana/ui';
import { getAPINamespace } from 'app/api/utils';
import { MonacoDiffEditor } from 'app/core/components/MonacoDiffEditor/MonacoDiffEditor';
import { useAppNotification } from 'app/core/copy/appNotification';
import { AnnoKeyUpdatedBy } from 'app/features/apiserver/types';

import { formatSettingValue } from '../../bundle/import';
import { saveFailureSummary, type SaveSummary } from '../form/SettingsEditor';
import { type SettingsModel } from '../model';
import { mapServerErrors } from '../validation';

import {
  authorOf,
  changeLabel,
  type IdentityDisplay,
  planRevert,
  type RevertPlan,
  type SettingsVersion,
  type ValueChange,
  versionLog,
} from './history';

interface Props {
  pluginId: string;
  model: SettingsModel;
  /** The form has unsaved edits, which a revert would drop */
  dirty: boolean;
  /** A rejection the server did not explain field by field */
  describeError: (err: unknown) => string;
  onReverted: (settings: PluginSettingsObject) => void;
}

export function SettingsHistory(props: Props) {
  const [open, setOpen] = useState(false);

  return (
    <>
      <Button variant="secondary" icon="history" onClick={() => setOpen(true)}>
        {t('unified-settings.history.button', 'History')}
      </Button>
      {open && <HistoryDrawer {...props} onClose={() => setOpen(false)} />}
    </>
  );
}

async function loadHistory(pluginId: string) {
  const versions = await listPluginSettingsHistory(pluginId);
  const keys = versions.map((version) => version.annotations[AnnoKeyUpdatedBy]).filter(Boolean);
  // One lookup for every author; the ones it cannot resolve are shown by key
  const { display } = await getBackendSrv()
    .get<{ display: IdentityDisplay[] | null }>(
      `/apis/iam.grafana.app/v0alpha1/namespaces/${getAPINamespace()}/display`,
      { key: keys },
      undefined,
      { showErrorAlert: false }
    )
    .catch(() => ({ display: null }));
  return { versions, display };
}

interface Review {
  plan: RevertPlan;
  /** Why the server would reject the revert; it cannot be confirmed then */
  problems?: SaveSummary;
}

function HistoryDrawer({
  pluginId,
  model,
  dirty,
  describeError,
  onReverted,
  onClose,
}: Props & { onClose: () => void }) {
  const styles = useStyles2(getStyles);
  const notify = useAppNotification();
  const history = useAsyncRetry(() => loadHistory(pluginId), [pluginId]);
  const [selected, setSelected] = useState<number>();
  const [review, setReview] = useState<Review>();

  const current = history.value?.versions[0];
  const display = history.value?.display ?? [];
  const rows = versionLog(model, history.value?.versions ?? []);

  const reject = (err: unknown, plan: RevertPlan) => {
    const mapped = mapServerErrors(err, model);
    // Someone saved since the history was read: the user picks again from the fresh one
    if (mapped.conflict) {
      history.retry();
    }
    setReview({ plan, problems: saveFailureSummary(model, mapped, mapped.message ?? describeError(err)) });
  };

  // The dry run answers with schema and lock errors without storing anything
  const checkRevert = async (plan: RevertPlan) => {
    try {
      await updatePluginSettingsObject(
        pluginId,
        { jsonData: plan.jsonData },
        { dryRun: true, resourceVersion: plan.resourceVersion }
      );
      setReview({ plan });
    } catch (err) {
      reject(err, plan);
    }
  };

  const revert = async (plan: RevertPlan) => {
    const note = t('unified-settings.history.reverted', 'Reverted to version {{version}}', { version: plan.version });
    try {
      const { settings } = await updatePluginSettingsObject(
        pluginId,
        { jsonData: plan.jsonData },
        { resourceVersion: plan.resourceVersion, message: note }
      );
      setReview(undefined);
      if (settings) {
        onReverted(settings);
      }
      notify.success(note);
      history.retry();
    } catch (err) {
      reject(err, plan);
    }
  };

  return (
    <>
      <Drawer title={t('unified-settings.history.title', 'Settings history')} onClose={onClose} size="lg">
        {history.error ? (
          <Alert
            severity="error"
            title={t('unified-settings.history.load-failed', 'The history could not be loaded')}
          />
        ) : !history.value ? (
          <LoadingPlaceholder text={t('unified-settings.history.loading', 'Loading history…')} />
        ) : (
          <table className={styles.table}>
            <thead>
              <tr>
                <th scope="col">{t('unified-settings.history.column-version', 'Version')}</th>
                <th scope="col">{t('unified-settings.history.column-who', 'Who')}</th>
                <th scope="col">{t('unified-settings.history.column-when', 'When')}</th>
                <th scope="col">{t('unified-settings.history.column-changed', 'What changed')}</th>
                <th scope="col">{t('unified-settings.history.column-note', 'Note')}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row, index) => {
                const open = row.version === selected;
                const author = row.updatedBy ? authorOf(row.updatedBy, display) : undefined;
                return (
                  <Fragment key={row.version}>
                    <tr className={open ? styles.open : undefined}>
                      <td>
                        <Stack alignItems="center" gap={1}>
                          <Button size="sm" fill="text" onClick={() => setSelected(open ? undefined : row.version)}>
                            {t('unified-settings.history.version', 'Version {{version}}', { version: row.version })}
                          </Button>
                          {index === 0 && (
                            <Badge color="blue" text={t('unified-settings.history.current', 'Current')} />
                          )}
                        </Stack>
                      </td>
                      <td>
                        {author && (
                          <Stack alignItems="center" gap={1}>
                            {author.avatarUrl && <Avatar src={author.avatarUrl} alt="" width={2} height={2} />}
                            {author.name}
                          </Stack>
                        )}
                      </td>
                      <td>
                        {row.updatedTimestamp && (
                          <Tooltip content={dateTimeFormat(row.updatedTimestamp)}>
                            <time dateTime={row.updatedTimestamp}>{dateTimeFormatTimeAgo(row.updatedTimestamp)}</time>
                          </Tooltip>
                        )}
                      </td>
                      <td>{row.changed.join(', ')}</td>
                      <td>{row.message}</td>
                    </tr>
                    {open && current && (
                      <tr className={styles.open}>
                        <td colSpan={5}>
                          <VersionDetails
                            model={model}
                            current={current}
                            row={row}
                            plan={planRevert(model, current, row)}
                            dirty={dirty}
                            onRevert={checkRevert}
                          />
                        </td>
                      </tr>
                    )}
                  </Fragment>
                );
              })}
            </tbody>
          </table>
        )}
      </Drawer>
      {review && (
        <RevertModal model={model} review={review} onConfirm={revert} onDismiss={() => setReview(undefined)} />
      )}
    </>
  );
}

interface DetailsProps {
  model: SettingsModel;
  current: PluginSettingsObject;
  row: SettingsVersion;
  plan: RevertPlan;
  dirty: boolean;
  onRevert: (plan: RevertPlan) => void;
}

function VersionDetails({ model, current, row, plan, dirty, onRevert }: DetailsProps) {
  const [json, setJson] = useState(false);

  return (
    <Stack direction="column" gap={1.5}>
      <RadioButtonGroup
        size="sm"
        options={[
          { label: t('unified-settings.history.view-fields', 'Fields'), value: false },
          { label: t('unified-settings.history.view-json', 'JSON'), value: true },
        ]}
        value={json}
        onChange={setJson}
      />
      {json ? (
        <MonacoDiffEditor
          original={JSON.stringify(current.jsonData, null, 2)}
          modified={JSON.stringify(row.jsonData, null, 2)}
          language="json"
          height="40vh"
        />
      ) : plan.changes.length === 0 && plan.kept.length === 0 ? (
        <Text>{t('unified-settings.history.same', 'Same as the current settings.')}</Text>
      ) : (
        <>
          <ChangeList model={model} changes={plan.changes} />
          <ChangeList
            model={model}
            changes={plan.kept}
            note={t('unified-settings.history.kept', 'Managed by {{manager}}, kept as is', { manager: plan.manager })}
          />
        </>
      )}
      <Stack alignItems="center" gap={1}>
        <Button icon="history" disabled={dirty || plan.changes.length === 0} onClick={() => onRevert(plan)}>
          {t('unified-settings.history.revert', 'Revert to this version')}
        </Button>
        {dirty && (
          <Text color="secondary">{t('unified-settings.history.unsaved', 'Save or discard your changes first')}</Text>
        )}
      </Stack>
    </Stack>
  );
}

/** "Behavior › Retries: 2 → 5", from the current value to the version's */
function ChangeList({ model, changes, note }: { model: SettingsModel; changes: ValueChange[]; note?: string }) {
  const styles = useStyles2(getStyles);
  const show = (value: unknown) =>
    value === undefined ? t('unified-settings.history.unset', '(not set)') : formatSettingValue(value);

  return (
    <ul className={styles.changes}>
      {changes.map((change) => (
        <li key={change.field.key}>
          {changeLabel(model, change)}: <code className={styles.value}>{show(change.from)}</code> →{' '}
          <code className={styles.value}>{show(change.to)}</code>
          {note && (
            <>
              {' '}
              <Badge color="blue" icon="lock" text={note} />
            </>
          )}
        </li>
      ))}
    </ul>
  );
}

interface RevertModalProps {
  model: SettingsModel;
  review: Review;
  onConfirm: (plan: RevertPlan) => Promise<void>;
  onDismiss: () => void;
}

function RevertModal({ model, review: { plan, problems }, onConfirm, onDismiss }: RevertModalProps) {
  const styles = useStyles2(getStyles);

  return (
    <ConfirmModal
      isOpen
      title={t('unified-settings.history.confirm-title', 'Revert to version {{version}}?', { version: plan.version })}
      body={
        <Stack direction="column" gap={2}>
          {problems && (
            <Alert severity="error" title={problems.title}>
              <ul className={styles.changes}>
                {problems.details.map((detail) => (
                  <li key={detail}>{detail}</li>
                ))}
              </ul>
            </Alert>
          )}
          <div>
            <Text>{t('unified-settings.history.confirm-changes', 'These values change:')}</Text>
            <ChangeList model={model} changes={plan.changes} />
          </div>
          {plan.kept.length > 0 && (
            <Text color="secondary">
              {t('unified-settings.history.confirm-kept', 'Managed by {{manager}}, kept as is: {{fields}}', {
                manager: plan.manager,
                fields: plan.kept.map((change) => changeLabel(model, change)).join(', '),
              })}
            </Text>
          )}
        </Stack>
      }
      confirmText={t('unified-settings.history.confirm', 'Revert')}
      // Undefined, not false, lets the dialog disable Revert while the write runs
      disabled={problems ? true : undefined}
      onConfirm={() => onConfirm(plan)}
      onDismiss={onDismiss}
    />
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  table: css({
    width: '100%',
    borderCollapse: 'collapse',
    'th, td': {
      padding: theme.spacing(1),
      textAlign: 'left',
      verticalAlign: 'middle',
      borderBottom: `1px solid ${theme.colors.border.weak}`,
    },
    th: {
      color: theme.colors.text.secondary,
      fontWeight: theme.typography.fontWeightMedium,
    },
  }),
  open: css({ background: theme.colors.background.secondary }),
  changes: css({ margin: 0, paddingLeft: theme.spacing(2) }),
  value: css({ wordBreak: 'break-all' }),
});
