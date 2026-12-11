import { useCallback, useMemo } from 'react';

import { t } from '@grafana/i18n';
import { Combobox, type ComboboxOption } from '@grafana/ui';

import { owningTeams } from './owners';
import { useTeamScope } from './teamScope';
import { useViewHomepageAs } from './useViewedTeam';
import { getYourTeamsOption } from './yourTeamsOption';

/**
 * Picks the team the homepage is viewed as, among the teams the Knowledge Graph says own
 * something. Renders nothing unless the homepage keeps to teams.
 */
export function ViewedTeamPicker() {
  const teamScope = useTeamScope();
  const viewHomepageAs = useViewHomepageAs();
  const owners = teamScope.status === 'on' ? teamScope.owners : null;
  const team = owners?.team ?? null;
  const datasource = owners?.datasource;

  // An async Combobox takes the whole option to show a label, and a new object on every render
  // reads as a new selection. Built from the name alone, so a linked-to team shows before the list loads.
  const value = useMemo(() => (team === null ? getYourTeamsOption() : { label: team, value: team }), [team]);

  const loadOptions = useCallback(
    async (input: string): Promise<Array<ComboboxOption<string>>> => {
      const teams = datasource ? await owningTeams(datasource) : [];
      const query = input.toLowerCase();
      const matching = teams
        .filter(({ name, displayName = '' }) => `${name}\n${displayName}`.toLowerCase().includes(query))
        // Listed by name: it is what the link and the team labels hold.
        .map(({ name, displayName }) => ({ label: name, value: name, description: displayName }));
      // The way back to the user's own teams only belongs on the unfiltered list.
      return input ? matching : [getYourTeamsOption(), ...matching];
    },
    [datasource]
  );

  if (!owners) {
    return null;
  }

  return (
    <Combobox
      options={loadOptions}
      value={value}
      onChange={(option) => {
        // Picking the viewed team again must not add a history entry.
        if (option.value !== value.value) {
          viewHomepageAs(option.value || null);
        }
      }}
      prefixIcon="users-alt"
      width="auto"
      minWidth={20}
      maxWidth={40}
      aria-label={t('home.viewed-team.label', 'View the homepage as a team')}
    />
  );
}
