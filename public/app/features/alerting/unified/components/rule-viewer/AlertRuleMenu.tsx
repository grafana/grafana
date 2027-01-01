import { type PropsOf } from '@emotion/react';
import { useState } from 'react';

import { useAssistant } from '@grafana/assistant';
import { AppEvents, locationUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { config } from '@grafana/runtime';
import { type Button, type ComponentSize, Dropdown, Menu } from '@grafana/ui';
import { appEvents } from 'app/core/app_events';
import MenuItemPauseRule from 'app/features/alerting/unified/components/MenuItemPauseRule';
import MoreButton from 'app/features/alerting/unified/components/MoreButton';
import { useRulePluginLinkExtension } from 'app/features/alerting/unified/plugins/useRulePluginLinkExtensions';
import {
  type EditableRuleIdentifier,
  type Rule,
  type RuleGroupIdentifierV2,
  type RuleIdentifier,
} from 'app/types/unified-alerting';
import { PromAlertingRuleState, type RulerRuleDTO } from 'app/types/unified-alerting-dto';

import { isGranted } from '../../hooks/abilities/abilityUtils';
import { useEnrichmentAbility } from '../../hooks/abilities/otherAbilities';
import {
  usePromRuleAdministrationAbility,
  usePromRuleExportAbility,
  usePromRuleSilenceAbility,
} from '../../hooks/abilities/rules/promRuleAbilities';
import { skipToken } from '../../hooks/abilities/rules/ruleAbilities.utils';
import {
  useRuleAdministrationAbility,
  useRuleExportAbility,
  useRuleSilenceAbility,
} from '../../hooks/abilities/rules/rulerRuleAbilities';
import { EnrichmentAction } from '../../hooks/abilities/types';
import { isLocalDevEnv, isOpenSourceEdition } from '../../utils/environment';
import { createShareLink } from '../../utils/misc';
import * as ruleId from '../../utils/rule-id';
import {
  getRuleUID,
  isEditableRuleIdentifier,
  isPausedRule,
  prometheusRuleType,
  rulerRuleType,
} from '../../utils/rules';
import { createRelativeUrl } from '../../utils/url';
import { AnalyzeRuleButton } from '../assistant/AnalizeRuleButton';
import { DeclareIncidentMenuItem } from '../bridges/DeclareIncidentButton';

interface Props {
  promRule?: Rule;
  rulerRule?: RulerRuleDTO;
  identifier: RuleIdentifier;
  groupIdentifier: RuleGroupIdentifierV2;
  handleSilence: () => void;
  handleManageEnrichments?: () => void;
  handleDelete: (identifier: EditableRuleIdentifier, groupIdentifier: RuleGroupIdentifierV2) => void;
  handleDuplicateRule: (identifier: RuleIdentifier) => void;
  onPauseChange?: () => void;
  buttonSize?: ComponentSize;
  fill?: PropsOf<typeof Button>['fill'];
}

type MenuItemsProps = Omit<Props, 'buttonSize' | 'fill'>;
type AbilityProps = Pick<Props, 'promRule' | 'rulerRule' | 'groupIdentifier'>;

function useMenuAbilities({ promRule, rulerRule, groupIdentifier }: AbilityProps) {
  // check all abilities and permissions using rulerRule
  const rulerAbilities = useRuleAdministrationAbility(rulerRule, groupIdentifier);
  const rulerSilenceAbility = useRuleSilenceAbility(rulerRule);
  const rulerExportAbility = useRuleExportAbility(rulerRule);

  // check all abilities and permissions using promRule (for list view without ruler)
  const grafanaPromRule = prometheusRuleType.grafana.rule(promRule) ? promRule : skipToken;
  const grafanaAbilities = usePromRuleAdministrationAbility(grafanaPromRule);
  const grafanaSilenceAbility = usePromRuleSilenceAbility(grafanaPromRule);
  const grafanaExportAbility = usePromRuleExportAbility(grafanaPromRule);

  return {
    canPause: isGranted(rulerAbilities.pause) || isGranted(grafanaAbilities.pause),
    canDelete: isGranted(rulerAbilities.delete) || isGranted(grafanaAbilities.delete),
    canDuplicate: isGranted(rulerAbilities.duplicate) || isGranted(grafanaAbilities.duplicate),
    canSilence: isGranted(rulerSilenceAbility) || isGranted(grafanaSilenceAbility),
    canExport: isGranted(rulerExportAbility) || isGranted(grafanaExportAbility),
  };
}

/**
 * Get a list of menu items + divider elements for rendering in an alert rule's
 * dropdown menu
 * If the consumer of this component comes from the alert list view, we need to use promRule to check abilities and permissions,
 * as we have removed all requests to the ruler API in the list view.
 */
const AlertRuleMenuItems = ({
  promRule,
  rulerRule,
  identifier,
  groupIdentifier,
  handleSilence,
  handleManageEnrichments,
  handleDelete,
  handleDuplicateRule,
  onPauseChange,
}: MenuItemsProps) => {
  const { canPause, canDelete, canDuplicate, canSilence, canExport } = useMenuAbilities({
    promRule,
    rulerRule,
    groupIdentifier,
  });

  const ruleExtensionLinks = useRulePluginLinkExtension(promRule, groupIdentifier);

  const extensionsAvailable = ruleExtensionLinks.length > 0;

  const enrichmentReadAbility = useEnrichmentAbility(EnrichmentAction.Read);

  /**
   * Since Incident isn't available as an open-source product we shouldn't show it for Open-Source licenced editions of Grafana.
   * We should show it in development mode
   */
  // @TODO Migrate "declare incident button" to plugin links extensions
  const shouldShowDeclareIncidentButton =
    (!isOpenSourceEdition() || isLocalDevEnv()) &&
    prometheusRuleType.alertingRule(promRule) &&
    promRule.state === PromAlertingRuleState.Firing;

  const { isAvailable: isAssistantAvailable } = useAssistant();
  const shouldShowAnalyzeRuleButton = isAssistantAvailable && prometheusRuleType.grafana.rule(promRule);

  const shareUrl = createShareLink(identifier);

  const showDivider =
    [canPause, canSilence, shouldShowDeclareIncidentButton, canDuplicate].some(Boolean) && [canExport].some(Boolean);

  // grab the UID from either rulerRule or promRule
  const ruleUid = getRuleUID(rulerRule ?? promRule);

  const isPaused =
    (rulerRuleType.grafana.rule(rulerRule) && isPausedRule(rulerRule)) ||
    (prometheusRuleType.grafana.rule(promRule) && promRule.isPaused);

  // todo: make this new menu item for enrichments an extension of the alertrulemenu items. For first iteration, we'll keep it here.
  const canManageEnrichments =
    ruleUid &&
    handleManageEnrichments &&
    config.featureToggles.alertingEnrichmentPerRule &&
    isGranted(enrichmentReadAbility);

  return (
    <>
      {canManageEnrichments && (
        <Menu.Item
          label={t('alerting.alert-menu.manage-enrichments', 'Manage enrichments')}
          icon="edit"
          onClick={handleManageEnrichments}
        />
      )}
      {canPause && ruleUid && groupIdentifier.groupOrigin === 'grafana' && (
        <MenuItemPauseRule
          uid={ruleUid}
          isPaused={isPaused}
          groupIdentifier={groupIdentifier}
          onPauseChange={onPauseChange}
        />
      )}
      {canSilence && (
        <Menu.Item
          label={t('alerting.alert-menu.silence-notifications', 'Silence notifications')}
          icon="bell-slash"
          onClick={handleSilence}
        />
      )}
      {/* TODO Migrate Declare Incident to plugin links extensions */}
      {shouldShowDeclareIncidentButton && <DeclareIncidentMenuItem title={promRule.name} url={''} />}
      {shouldShowAnalyzeRuleButton && <AnalyzeRuleButton promRule={promRule} />}
      {canDuplicate && (
        <Menu.Item
          label={t('alerting.alert-menu.duplicate', 'Duplicate')}
          icon="copy"
          onClick={() => handleDuplicateRule(identifier)}
        />
      )}
      {showDivider && <Menu.Divider />}
      {shareUrl && (
        <Menu.Item
          label={t('alerting.alert-menu.copy-link', 'Copy link')}
          icon="share-alt"
          onClick={() => copyToClipboard(shareUrl)}
        />
      )}
      {canExport && (
        <Menu.Item
          label={t('alerting.alert-menu.export', 'Export')}
          icon="download-alt"
          childItems={[<ExportMenuItem key="export-with-modifications" identifier={identifier} />]}
        />
      )}
      {extensionsAvailable && (
        <>
          <Menu.Divider />
          {ruleExtensionLinks.map((extension) => (
            <Menu.Item
              key={extension.id}
              label={extension.title}
              icon={extension.icon}
              url={extension.path && locationUtil.assureBaseUrl(extension.path)}
              target={extension.openInNewTab ? '_blank' : undefined}
              onClick={extension.onClick}
            />
          ))}
        </>
      )}
      {canDelete && (
        <>
          <Menu.Divider />
          <Menu.Item
            label={t('alerting.common.delete', 'Delete')}
            icon="trash-alt"
            destructive
            onClick={() => {
              // if the identifier is not for a editable rule I wonder how you even got here.
              if (isEditableRuleIdentifier(identifier)) {
                handleDelete(identifier, groupIdentifier);
              }
            }}
          />
        </>
      )}
    </>
  );
};

// Mounted once the More button is hovered or focused. The abilities are what the items wait on, so their data
// is loaded by the time the menu opens and it shows every item, with the first one focused.
const WarmMenuData = (abilityProps: AbilityProps) => {
  useMenuAbilities(abilityProps);
  return null;
};

// The hooks live in AlertRuleMenuItems, which Dropdown only mounts while the menu is open,
// so a closed menu stays cheap in lists with many rows.
const AlertRuleMenu = ({ buttonSize, fill, ...menuItemsProps }: Props) => {
  const [warm, setWarm] = useState(false);
  const startWarming = () => setWarm(true);

  return (
    <>
      {warm && <WarmMenuData {...menuItemsProps} />}
      <Dropdown
        overlay={
          <Menu>
            <AlertRuleMenuItems {...menuItemsProps} />
          </Menu>
        }
        placement="bottom"
      >
        <MoreButton size={buttonSize} fill={fill} onMouseEnter={startWarming} onFocus={startWarming} />
      </Dropdown>
    </>
  );
};

interface ExportMenuItemProps {
  identifier: RuleIdentifier;
}

const ExportMenuItem = ({ identifier }: ExportMenuItemProps) => {
  const returnTo = window.location.pathname + window.location.search;
  const url = createRelativeUrl(
    `/alerting/${encodeURIComponent(ruleId.stringifyIdentifier(identifier))}/modify-export`,
    {
      returnTo,
    }
  );

  return (
    <Menu.Item
      key="with-modifications"
      label={t('alerting.alert-menu.with-modifications', 'With modifications')}
      icon="file-edit-alt"
      url={url}
    />
  );
};

function copyToClipboard(text: string) {
  navigator.clipboard?.writeText(text).then(() => {
    appEvents.emit(AppEvents.alertSuccess, ['URL copied to clipboard']);
  });
}

export default AlertRuleMenu;
