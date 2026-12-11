import { Trans } from '@grafana/i18n';
import { TextLink } from '@grafana/ui';
import { LABEL_MANAGEMENT_APP_ID } from 'app/core/appPluginIds';

import { usePluginBridge } from '../../../hooks/usePluginBridge';

const LABEL_MANAGEMENT_PATH = `/a/${LABEL_MANAGEMENT_APP_ID}`;

/**
 * The label dropdown already offers the labels Label management curates, but nothing said where
 * they come from or where to add one for the whole organization. Names Label management, in the
 * "Need something else?" line other alerting forms use, where it's installed.
 */
export function LabelManagementLine() {
  const { installed } = usePluginBridge(LABEL_MANAGEMENT_APP_ID);
  if (!installed) {
    return null;
  }
  return (
    <>
      {' '}
      <Trans i18nKey="alerting.labels-sub-form.label-management">
        Need something else? Curate the labels everyone picks from in{' '}
        <TextLink href={LABEL_MANAGEMENT_PATH} inline variant="bodySmall">
          Label management
        </TextLink>
        .
      </Trans>
    </>
  );
}
