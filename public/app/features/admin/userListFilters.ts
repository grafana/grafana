import type { ComponentType } from 'react';

import type { UserFilter } from 'app/types/user';

export interface FilterProps {
  filters: UserFilter[];
  onChange: (filter: UserFilter) => void;
  className?: string;
}

// Lives apart from UserListAdminPage so that registering a filter does not load the page and its imports.
export const extraFilters: Array<ComponentType<FilterProps>> = [];
export const addExtraFilters = (filter: ComponentType<FilterProps>) => {
  extraFilters.push(filter);
};
