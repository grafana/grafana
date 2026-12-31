import { useEffect, useState } from 'react';

import { getDatasourceAPIUidAsync } from '../utils/datasource';

export function useDatasourceAPIUid(dataSourceName: string | undefined) {
  const [lookup, setLookup] = useState<{
    name: string | undefined;
    result?: { uid: string } | { error: unknown };
  }>({ name: dataSourceName });

  if (lookup.name !== dataSourceName) {
    setLookup({ name: dataSourceName });
  }

  useEffect(() => {
    if (dataSourceName === undefined) {
      return;
    }

    let active = true;
    void getDatasourceAPIUidAsync(dataSourceName).then(
      (uid) => {
        if (active) {
          setLookup({ name: dataSourceName, result: { uid } });
        }
      },
      (error: unknown) => {
        if (active) {
          setLookup({ name: dataSourceName, result: { error } });
        }
      }
    );

    return () => {
      active = false;
    };
  }, [dataSourceName]);

  const result = lookup.name === dataSourceName ? lookup.result : undefined;
  return {
    uid: result && 'uid' in result ? result.uid : undefined,
    isLoading: dataSourceName !== undefined && result === undefined,
    error: result && 'error' in result ? result.error : undefined,
  };
}
