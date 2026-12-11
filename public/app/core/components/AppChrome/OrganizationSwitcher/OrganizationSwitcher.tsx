import type { SelectableValue } from '@grafana/data';
import { Box } from '@grafana/ui';
import { type UserOrg } from 'app/types/user';

import { OrganizationSelect } from './OrganizationSelect';
import { useOrganizations } from './useOrganizations';

export function OrganizationSwitcher({ children, undocked }: { children?: React.ReactNode; undocked?: boolean }) {
  const { orgs, switchOrganization } = useOrganizations();
  const onSelectChange = async (option: SelectableValue<UserOrg>) => {
    if (option.value) {
      await switchOrganization(option.value);
    }
  };

  if (orgs?.length <= 1) {
    return children;
  }

  const switcher = <OrganizationSelect orgs={orgs} onSelectChange={onSelectChange} />;

  if (undocked) {
    return (
      <Box paddingX={1} paddingTop={0.5} paddingBottom={1} display="flex" alignItems="center" gap={1}>
        {switcher}
      </Box>
    );
  }

  return switcher;
}
