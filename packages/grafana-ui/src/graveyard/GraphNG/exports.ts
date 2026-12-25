import { reportRemovalUsage } from '../removalUsage';

import * as utils from './utils';

export function preparePlotFrame(...args: Parameters<typeof utils.preparePlotFrame>) {
  reportRemovalUsage('preparePlotFrame');
  return utils.preparePlotFrame(...args);
}

export function buildScaleKey(...args: Parameters<typeof utils.buildScaleKey>) {
  reportRemovalUsage('buildScaleKey');
  return utils.buildScaleKey(...args);
}
