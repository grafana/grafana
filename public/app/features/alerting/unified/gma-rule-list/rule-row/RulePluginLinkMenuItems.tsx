import { type AlertRule, type RecordingRule } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { locationUtil } from '@grafana/data';
import { Menu } from '@grafana/ui';
import { useK8sRulePluginLinkExtension } from 'app/features/alerting/unified/plugins/useRulePluginLinkExtensions';

/** Actions the plugin that owns the rule adds to its menu. Render inside the Dropdown overlay so the hook only runs while the menu is open. */
export function RulePluginLinkMenuItems({ rule }: { rule: AlertRule | RecordingRule }) {
  const links = useK8sRulePluginLinkExtension(rule);
  if (links.length === 0) {
    return null;
  }

  return (
    <>
      <Menu.Divider />
      {links.map((link) => (
        <Menu.Item
          key={link.id}
          label={link.title}
          icon={link.icon}
          url={link.path && locationUtil.assureBaseUrl(link.path)}
          target={link.openInNewTab ? '_blank' : undefined}
          onClick={link.onClick}
        />
      ))}
    </>
  );
}
