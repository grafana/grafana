import { useEffect, useMemo, useState } from 'react';

import { type SettingsDestination, type SettingsSchemaItem } from '../types';

import { getLoadedSettingsSchemas, loadSettingsSchemas } from './api';
import { buildDestinations } from './destinations';
import { SETTINGS_MANIFEST } from './manifest';

interface SettingsDestinations {
  loading: boolean;
  destinations: SettingsDestination[];
  schemas: SettingsSchemaItem[];
}

/**
 * The destinations and schemas behind the hub's pages. Already loaded when the nav was built; a boot that
 * could not load them leaves the first page to request them.
 */
export function useSettingsDestinations(): SettingsDestinations {
  const [schemas, setSchemas] = useState(getLoadedSettingsSchemas);

  useEffect(() => {
    if (schemas === undefined) {
      loadSettingsSchemas().then(setSchemas);
    }
  }, [schemas]);

  return useMemo(
    () => ({
      loading: schemas === undefined,
      schemas: schemas ?? [],
      destinations: buildDestinations({ manifest: SETTINGS_MANIFEST, schemas: schemas ?? [] }),
    }),
    [schemas]
  );
}
