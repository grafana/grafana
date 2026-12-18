import { type ReactNode } from 'react';

import { t } from '@grafana/i18n';
import { usePluginComponent } from '@grafana/runtime';
import { useFlagProvisioningPdc } from '@grafana/runtime/internal';

interface PrivateNetworkPickerProps {
  value?: string;
  onChange: (networkId?: string) => void;
  usage?: 'data-source' | 'mcp-server';
  label?: ReactNode;
  description?: ReactNode;
  placeholder?: string;
}

interface Props {
  value?: string;
  onChange: (networkId?: string) => void;
}

export function PDCNetworkField(props: Props) {
  const enabled = useFlagProvisioningPdc();
  return enabled ? <PDCNetworkPicker {...props} /> : null;
}

function PDCNetworkPicker({ value, onChange }: Props) {
  const { component: Picker } = usePluginComponent<PrivateNetworkPickerProps>(
    'grafana-pdc-app/private-network-picker/v1'
  );

  if (!Picker) {
    return null;
  }

  return (
    <Picker
      value={value}
      onChange={onChange}
      usage="mcp-server"
      label={t('provisioning.pdc-network-field.label', 'PDC network (optional)')}
      description={t(
        'provisioning.pdc-network-field.description',
        'If your Git server is not publicly accessible, use Private data source connect (PDC) to reach it through your network.'
      )}
      placeholder={t('provisioning.pdc-network-field.placeholder', 'No PDC network, connect directly')}
    />
  );
}
