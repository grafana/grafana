import { useEffect, useMemo, useState } from 'react';

import { type SettingsDestination } from '../types';

import { getLoadedSettingsSummaries, loadSettingsSummaries } from './api';
import { buildDestinations } from './destinations';
import { SETTINGS_MANIFEST } from './manifest';

interface SettingsDestinations {
  loading: boolean;
  destinations: SettingsDestination[];
}

/**
 * The destinations behind the hub's pages. Already loaded when the nav was built; a boot that could not load
 * them leaves the first page to request them.
 */
export function useSettingsDestinations(): SettingsDestinations {
  const [summaries, setSummaries] = useState(getLoadedSettingsSummaries);

  useEffect(() => {
    if (summaries === undefined) {
      loadSettingsSummaries().then(setSummaries);
    }
  }, [summaries]);

  return useMemo(
    () => ({
      loading: summaries === undefined,
      destinations: buildDestinations({ manifest: SETTINGS_MANIFEST, schemas: summaries ?? [] }),
    }),
    [summaries]
  );
}
