import { css } from '@emotion/css';
import { useBeforeUnload } from 'react-use';

import { type GrafanaTheme2 } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import {
  Alert,
  Box,
  Button,
  Divider,
  Drawer,
  LoadingPlaceholder,
  ScrollContainer,
  Stack,
  Text,
  TextLink,
  useStyles2,
} from '@grafana/ui';
import { Prompt } from 'app/core/components/FormPrompt/Prompt';
import { createSuccessNotification } from 'app/core/copy/appNotification';
import { notifyApp } from 'app/core/reducers/appNotification';
import { getMessageFromError } from 'app/core/utils/errors';
import { useDispatch } from 'app/types/store';
import { type GrafanaPromRuleDTO, type GrafanaPromRuleGroupDTO } from 'app/types/unified-alerting-dto';

import { RuleQualityRejectionAlert } from '../../components/rule-editor/RuleQualityRejection';
import { makeFolderAlertsLink, stringifyErrorLike } from '../../utils/misc';
import { parseRuleQualityRejection } from '../../utils/ruleQualityRejection';
import { formatPrometheusDuration } from '../../utils/time';
import { RuleRowList } from '../rule-row/RuleRowList';

import { LegacyGroupRuleRow } from './LegacyGroupRuleRow';
import { type ConversionFailure, useConvertGroup } from './convertGroup';
import { type NonConvertibleReason, usePrepareGroupConversion } from './usePrepareGroupConversion';

interface ConvertGroupDrawerProps {
  group: GrafanaPromRuleGroupDTO;
  /** Titles from the outermost folder down to the group's folder. */
  folderPath: string[];
  /** `groupChanged`: some rules left the group, so the list must reload. */
  onClose: (groupChanged: boolean) => void;
}

export function ConvertGroupDrawer({ group, folderPath, onClose }: ConvertGroupDrawerProps) {
  const dispatch = useDispatch();

  const interval = formatPrometheusDuration(group.interval * 1000);

  const { plan, checking, checkError } = usePrepareGroupConversion(group);
  const targetPath = [...folderPath, plan.subfolderTitle].join(' / ');
  const ready = !checking && !checkError;
  const groupEmpty = plan.convertible.length === 0 && plan.nonConvertible.length === 0;

  const { progress, convert } = useConvertGroup({
    group,
    plan,
    onDone: (movedCount, folderUid) => {
      const message = t('alerting.gma-rule-list.legacy-groups.converted', '', {
        count: movedCount,
        path: targetPath,
        interpolation: { escapeValue: false },
        defaultValue_one: 'Moved {{count}} rule to {{path}}',
        defaultValue_other: 'Moved {{count}} rules to {{path}}',
      });
      const link = (
        <TextLink href={makeFolderAlertsLink(folderUid, plan.subfolderTitle)}>
          <Trans i18nKey="alerting.gma-rule-list.legacy-groups.open-folder">Open folder</Trans>
        </TextLink>
      );
      dispatch(notifyApp(createSuccessNotification(message, '', undefined, link)));
      onClose(true);
    },
  });
  const running = progress.state === 'running';
  const leaveWarning = t('alerting.gma-rule-list.legacy-groups.leave-warning', 'Rules are still being moved.');
  useBeforeUnload(running, leaveWarning);

  // Reported only on close: reloading the list while open would replace the group and restart its checks.
  const close = () => onClose(progress.movedUids.length > 0);

  return (
    <Drawer
      size="md"
      title={t('alerting.gma-rule-list.legacy-groups.modal-title', 'Convert {{group}} to a subfolder', {
        group: group.name,
        interpolation: { escapeValue: false },
      })}
      onClose={running ? () => {} : close}
      closeOnMaskClick={!running}
      scrollableContent={false}
    >
      <Prompt when={running} message={leaveWarning} />
      <Stack direction="column" height="100%">
        {checking && (
          <LoadingPlaceholder text={t('alerting.gma-rule-list.legacy-groups.checking', 'Checking the rules...')} />
        )}
        {!checking && Boolean(checkError) && (
          <Alert
            severity="error"
            title={t('alerting.gma-rule-list.legacy-groups.check-error', 'Could not check the rules')}
          >
            {stringifyErrorLike(checkError)}
          </Alert>
        )}
        {ready && groupEmpty && (
          <Alert
            severity="info"
            title={t('alerting.gma-rule-list.legacy-groups.group-empty', 'This group has no rules any more')}
          />
        )}
        {ready && !groupEmpty && (
          <Box shrink={0} paddingBottom={2}>
            <Stack direction="column" gap={2}>
              {plan.reservedTitle ? (
                <Alert
                  severity="warning"
                  title={t('alerting.gma-rule-list.legacy-groups.reserved', 'This group can’t become a folder')}
                >
                  <Trans i18nKey="alerting.gma-rule-list.legacy-groups.reserved-body">
                    “General” is reserved for the root folder.
                  </Trans>
                </Alert>
              ) : (
                <TargetText
                  nothingMoves={plan.convertible.length === 0}
                  exists={Boolean(plan.existingSubfolderUid)}
                  path={targetPath}
                />
              )}
              <Text color="secondary">
                <Trans i18nKey="alerting.gma-rule-list.legacy-groups.interval" values={{ interval }}>
                  Each rule keeps the group’s evaluation interval of {'{{interval}}'}.
                </Trans>
              </Text>
              <Alert
                severity="warning"
                title={t('alerting.gma-rule-list.legacy-groups.no-undo', 'This can’t be undone')}
              >
                <Trans i18nKey="alerting.gma-rule-list.legacy-groups.consequences">
                  Rule UIDs and links stay the same. Alerts from moved rules carry the new folder in their
                  grafana_folder label, so notification policies, silences and grouping that match the old folder stop
                  matching them, and firing alerts may resolve and fire again.
                </Trans>
              </Alert>
              {progress.state === 'failed' && (
                <FailureAlert
                  failure={progress.failure}
                  moved={progress.movedUids.length}
                  total={plan.convertible.length}
                />
              )}
            </Stack>
          </Box>
        )}
        {/* Reversed: the buttons come before the rule links for keyboard users but are drawn below them. */}
        <Stack direction="column-reverse" grow={1} minHeight={0}>
          <Box shrink={0}>
            <Divider spacing={2} />
            <Stack justifyContent="flex-end" alignItems="center" gap={1}>
              {running && (
                <Text>
                  <Trans
                    i18nKey="alerting.gma-rule-list.legacy-groups.progress"
                    values={{ moved: progress.movedUids.length, total: plan.convertible.length }}
                  >
                    Moving rules: {'{{moved}}'} of {'{{total}}'} done
                  </Trans>
                </Text>
              )}
              <Button variant="secondary" fill="outline" onClick={close} disabled={running}>
                <Trans i18nKey="alerting.common.cancel">Cancel</Trans>
              </Button>
              <Button
                onClick={() => void convert()}
                disabled={
                  checking || Boolean(checkError) || plan.reservedTitle || plan.convertible.length === 0 || running
                }
                icon={running ? 'spinner' : undefined}
              >
                {progress.state === 'failed' ? (
                  <Trans i18nKey="alerting.gma-rule-list.legacy-groups.retry">Retry</Trans>
                ) : (
                  <Trans i18nKey="alerting.gma-rule-list.legacy-groups.convert">Convert</Trans>
                )}
              </Button>
            </Stack>
          </Box>
          <Box grow={1} minHeight={0}>
            {ready && !groupEmpty && (
              <ScrollContainer>
                <Stack direction="column" gap={2}>
                  <RuleSection
                    title={t('alerting.gma-rule-list.legacy-groups.moves', 'Moves ({{moveCount}})', {
                      moveCount: plan.convertible.length,
                    })}
                    rules={plan.convertible.map((rule) => ({ rule }))}
                    interval={interval}
                  />
                  {plan.nonConvertible.length > 0 && (
                    <RuleSection
                      title={t('alerting.gma-rule-list.legacy-groups.stays', 'Stays in the group ({{stayCount}})', {
                        stayCount: plan.nonConvertible.length,
                      })}
                      rules={plan.nonConvertible.map(({ rule, reason }) => ({
                        rule,
                        nonConvertibleReason: nonConvertibleReasonText(reason),
                      }))}
                      interval={interval}
                    />
                  )}
                </Stack>
              </ScrollContainer>
            )}
          </Box>
        </Stack>
      </Stack>
    </Drawer>
  );
}

interface TargetTextProps {
  nothingMoves: boolean;
  exists: boolean;
  path: string;
}

interface FailureAlertProps {
  failure: ConversionFailure;
  moved: number;
  total: number;
}

function FailureAlert({ failure, moved, total }: FailureAlertProps) {
  const title = t('alerting.gma-rule-list.legacy-groups.partial', '{{moved}} of {{total}} rules moved', {
    moved,
    total,
  });
  const rejection = failure.step === 'move-rule' ? parseRuleQualityRejection(failure.error) : undefined;
  if (rejection) {
    return (
      <Stack direction="column" gap={1}>
        <Alert severity="error" title={title} />
        <RuleQualityRejectionAlert rejection={rejection} />
      </Stack>
    );
  }
  return (
    <Alert severity="error" title={title}>
      {failureText(failure)}
    </Alert>
  );
}

function failureText(failure: ConversionFailure): string {
  switch (failure.step) {
    case 'create-folder':
      return t('alerting.gma-rule-list.legacy-groups.folder-failed', 'Couldn’t create the folder: {{message}}', {
        message: getMessageFromError(failure.error),
        interpolation: { escapeValue: false },
      });
    case 'rule-left-group':
      return t(
        'alerting.gma-rule-list.legacy-groups.rule-left-group',
        '{{rule}} was moved out of the group after this drawer opened, so it wasn’t moved. Close the drawer to see the group as it is now.',
        { rule: failure.rule.name, interpolation: { escapeValue: false } }
      );
    case 'move-rule':
      return t('alerting.gma-rule-list.legacy-groups.move-failed', 'Couldn’t move {{rule}}: {{message}}', {
        rule: failure.rule.name,
        message: getMessageFromError(failure.error),
        interpolation: { escapeValue: false },
      });
  }
}

function TargetText({ nothingMoves, exists, path }: TargetTextProps) {
  if (nothingMoves) {
    return (
      <Alert
        severity="info"
        title={t('alerting.gma-rule-list.legacy-groups.nothing-moves', 'None of these rules can move')}
      >
        <Trans i18nKey="alerting.gma-rule-list.legacy-groups.nothing-moves-body">
          Each rule below says why it stays in the group.
        </Trans>
      </Alert>
    );
  }
  if (exists) {
    return (
      <Alert
        severity="warning"
        title={t('alerting.gma-rule-list.legacy-groups.existing-folder-title', '{{path}} already exists', {
          path,
          interpolation: { escapeValue: false },
        })}
      >
        <Trans i18nKey="alerting.gma-rule-list.legacy-groups.existing-folder">
          The rules join whatever is already in that folder.
        </Trans>
      </Alert>
    );
  }
  return (
    <Text>
      <Trans i18nKey="alerting.gma-rule-list.legacy-groups.new-folder" values={{ path }}>
        Rules move into a new folder, <Text weight="bold">{'{{path}}'}</Text>.
      </Trans>
    </Text>
  );
}

interface RuleSectionProps {
  title: string;
  rules: Array<{ rule: GrafanaPromRuleDTO; nonConvertibleReason?: string }>;
  interval: string;
}

function RuleSection({ title, rules, interval }: RuleSectionProps) {
  const styles = useStyles2(getStyles);

  return (
    <Stack direction="column" gap={0.5}>
      <div className={styles.sectionTitle}>
        <Text weight="medium">{title}</Text>
      </div>
      <RuleRowList aria-label={title}>
        {rules.map(({ rule, nonConvertibleReason }) => (
          <LegacyGroupRuleRow
            key={rule.uid}
            rule={rule}
            interval={interval}
            nonConvertibleReason={nonConvertibleReason}
          />
        ))}
      </RuleRowList>
    </Stack>
  );
}

// Provisioned and plugin rules need no text: the row shows their origin badge.
function nonConvertibleReasonText(reason: NonConvertibleReason): string | undefined {
  switch (reason) {
    case 'provisioned':
    case 'plugin':
      return undefined;
    case 'imported':
      return t('alerting.gma-rule-list.legacy-groups.reason-imported', 'Evaluated in order with its imported group');
    case 'sequence':
      return t('alerting.gma-rule-list.legacy-groups.reason-sequence', 'In a rule sequence');
    case 'sequence-unknown':
      return t('alerting.gma-rule-list.legacy-groups.reason-sequence-unknown', 'Couldn’t check rule sequences');
    case 'permission':
      return t('alerting.gma-rule-list.legacy-groups.reason-permission', 'No permission to move');
  }
}

const getStyles = (theme: GrafanaTheme2) => ({
  // Sticky per section, so each heading takes over from the one above.
  sectionTitle: css({
    position: 'sticky',
    top: 0,
    zIndex: 1,
    paddingBottom: theme.spacing(0.5),
    background: theme.components.drawer?.background ?? theme.colors.background.primary,
  }),
});
