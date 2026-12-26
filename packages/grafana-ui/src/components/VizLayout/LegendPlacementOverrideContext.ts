import { createContext } from 'react';

import { type LegendPlacement } from '@grafana/schema';

export const LegendPlacementOverrideContext = createContext<LegendPlacement | undefined>(undefined);
