import { t } from '@grafana/i18n';
import { Dropdown, Menu } from '@grafana/ui';

import MoreButton from '../../components/MoreButton';
import { grafanaRulesNav } from '../../utils/navigation';
import { type RuleKind } from '../shared/ruleKind';

export function ExportNewRuleMenu({ kind }: { kind: RuleKind }) {
  return (
    <Dropdown
      overlay={
        <Menu>
          <Menu.Item
            label={t('alerting.gma-rule-list.header.export-rule-definition', 'Export rule definition')}
            icon="file-export"
            url={grafanaRulesNav.exportNewRuleLink(kind)}
          />
        </Menu>
      }
    >
      <MoreButton />
    </Dropdown>
  );
}
