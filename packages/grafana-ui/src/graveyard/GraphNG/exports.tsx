import { type ReactNode } from 'react';

import { reportRemovalUsage, useRemovalUsage } from '../removalUsage';

import { GraphNG as BaseGraphNG } from './GraphNG';
import * as utils from './utils';

function GraphUsage({ children }: { children: ReactNode }) {
  useRemovalUsage('GraphNG');
  return <>{children}</>;
}

/** @deprecated Subclassing preserves the GraphNG instance exposed through plugin refs. */
export class GraphNG extends BaseGraphNG {
  override render() {
    return <GraphUsage>{super.render()}</GraphUsage>;
  }
}

export function preparePlotFrame(...args: Parameters<typeof utils.preparePlotFrame>) {
  reportRemovalUsage('preparePlotFrame');
  return utils.preparePlotFrame(...args);
}

export function buildScaleKey(...args: Parameters<typeof utils.buildScaleKey>) {
  reportRemovalUsage('buildScaleKey');
  return utils.buildScaleKey(...args);
}
