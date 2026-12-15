import { t } from '@grafana/i18n';
import { type ComboboxOption } from '@grafana/ui';

/**
 * The option that stands for the signed-in user's own teams. Its value is '' wherever it is
 * offered: the default scope of a list's filter, and no team to view the homepage as.
 */
export const getYourTeamsOption = (): ComboboxOption<string> => ({
  label: t('home.alerts-incidents.team-filter-your-teams', 'Your teams'),
  value: '',
});
