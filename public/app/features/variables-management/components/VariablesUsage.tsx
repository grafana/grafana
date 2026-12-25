import { compact, uniq } from 'lodash';

import { locationUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Alert, Box, type ConfirmModalProps, LoadingPlaceholder, Modal, Stack, Text, TextLink } from '@grafana/ui';
import { ConfirmContent } from '@grafana/ui/internal';
import { type Variable } from 'app/api/clients/dashboard/v2beta1';

import { useFolderTitles, useGetVariablesUsageQuery, type VariableUsageDashboards } from '../api';
import { getVariableFolderUid, getVariableSpecName } from '../utils';

interface VariablesUsageProps {
  variables: Variable[];
  targetFolderUid?: string;
}

export function useVariablesUsage(variables: Variable[]) {
  return useGetVariablesUsageQuery(compact(variables.map((variable) => variable.metadata.name)));
}

type ConfirmVariableChangeModalProps = VariablesUsageProps &
  Pick<ConfirmModalProps, 'title' | 'body' | 'confirmText' | 'confirmVariant' | 'onConfirm' | 'onDismiss'>;

export function ConfirmVariableChangeModal(props: ConfirmVariableChangeModalProps) {
  const { isFetching } = useVariablesUsage(props.variables);

  return (
    <Modal isOpen title={props.title} onDismiss={props.onDismiss}>
      <ConfirmContent
        body={props.body}
        description={<VariablesUsage variables={props.variables} targetFolderUid={props.targetFolderUid} />}
        confirmButtonLabel={props.confirmText}
        confirmButtonVariant={props.confirmVariant ?? 'destructive'}
        dismissButtonLabel={t('variables-management.move-modal.cancel', 'Cancel')}
        dismissButtonVariant="secondary"
        disabled={isFetching || undefined}
        onConfirm={props.onConfirm}
        onDismiss={props.onDismiss}
      />
    </Modal>
  );
}

export function VariablesUsage({ variables, targetFolderUid }: VariablesUsageProps) {
  const { data, isFetching } = useVariablesUsage(variables);
  const showNames = variables.length > 1;
  const folderTitles = useFolderTitles(showNames ? uniq(compact(variables.map(getVariableFolderUid))) : []);

  if (isFetching) {
    return <LoadingPlaceholder text={t('variables-management.usage.checking', 'Checking dashboards...')} />;
  }

  return (
    <Box paddingTop={2}>
      {targetFolderUid && (
        <Text element="p">
          {t('variables-management.usage.move', 'Dashboards outside the selected folder lose access after the move.')}
        </Text>
      )}
      {variables.map((variable) => {
        const folderUid = getVariableFolderUid(variable);
        const usage = data?.[variable.metadata.name ?? ''];
        return (
          <Box key={variable.metadata.name} marginBottom={2}>
            {showNames && (
              <Stack gap={1}>
                <Text weight="medium">{getVariableSpecName(variable)}</Text>
                {folderUid && <Text color="secondary">{folderTitles[folderUid]}</Text>}
              </Stack>
            )}
            {!usage && (
              <Alert
                severity="warning"
                title={t('variables-management.usage.unknown', "Couldn't check which dashboards use this variable")}
              />
            )}
            {usage?.usedBy.total === 0 && usage.mightBeUsedBy.total === 0 && (
              <Text>{t('variables-management.usage.unused', 'No dashboards use this variable.')}</Text>
            )}
            <DashboardList dashboards={usage?.usedBy} />
            <DashboardList
              dashboards={usage?.mightBeUsedBy}
              selectedOption={
                folderUid
                  ? t('dashboard.sidebar.cross-dashboard-variables.select-all-folder', 'All folder')
                  : t('dashboard.sidebar.cross-dashboard-variables.select-all-global', 'All global')
              }
            />
          </Box>
        );
      })}
    </Box>
  );
}

function DashboardList(props: { dashboards?: VariableUsageDashboards; selectedOption?: string }) {
  if (!props.dashboards?.total) {
    return null;
  }

  const { total, hidden, items } = props.dashboards;
  const unlisted = total - hidden - items.length;

  return (
    <>
      <Text>
        {props.selectedOption
          ? t('variables-management.usage.might-be-used-by', '', {
              count: total,
              option: props.selectedOption,
              defaultValue_one: 'Might be used by {{count}} dashboard through "{{option}}" or another variable:',
              defaultValue_other: 'Might be used by {{count}} dashboards through "{{option}}" or another variable:',
            })
          : t('variables-management.usage.used-by', '', {
              count: total,
              defaultValue_one: 'Used by {{count}} dashboard:',
              defaultValue_other: 'Used by {{count}} dashboards:',
            })}
      </Text>
      <Box element="ul" marginLeft={3} marginBottom={1}>
        {items.map(({ name, title }) => (
          <li key={name}>
            <TextLink external href={locationUtil.assureBaseUrl(`/d/${name}`)}>
              {title}
            </TextLink>
          </li>
        ))}
        {unlisted > 0 && (
          <li>{t('variables-management.usage.unlisted', 'Not listed: {{number}}', { number: unlisted })}</li>
        )}
        {hidden > 0 && (
          <li>{t('variables-management.usage.hidden', "You don't have access: {{number}}", { number: hidden })}</li>
        )}
      </Box>
    </>
  );
}
