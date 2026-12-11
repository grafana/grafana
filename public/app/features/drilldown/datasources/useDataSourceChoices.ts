import { useMemo } from 'react';

import { useQueryParams } from 'app/core/hooks/useQueryParams';

import { chosenDataSources, type DataSourceChoices } from './dataSources';

/** The data sources the URL names. The object keeps its identity while the data sources stay the same. */
export function useDataSourceChoices(): DataSourceChoices {
  const [queryParams] = useQueryParams();
  const key = JSON.stringify(chosenDataSources(queryParams));
  return useMemo((): DataSourceChoices => JSON.parse(key), [key]);
}
