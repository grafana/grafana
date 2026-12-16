import { DeletedRulesView } from '../deleted-rules/DeletedRulesView';

import { useDeletedAlertRules } from './useDeletedAlertRules';

export function AlertRulesDeletedView() {
  const list = useDeletedAlertRules();
  return <DeletedRulesView kind="alert" list={list} />;
}
