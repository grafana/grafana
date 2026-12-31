import { createContext, useContext } from 'react';

import { type TemplateGroupTemplateKind } from '@grafana/api-clients/rtkq/notifications.alerting/v1beta1';

export const IntegrationTemplateKindContext = createContext<TemplateGroupTemplateKind>('grafana');

export function useIntegrationTemplateKind() {
  return useContext(IntegrationTemplateKindContext);
}
