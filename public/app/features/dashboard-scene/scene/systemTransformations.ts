import {
  type CustomTransformOperator,
  type DataTransformerConfig,
  type ResolvedSystemTransformations,
} from '@grafana/data';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import {
  type ResolvedSystemTransformations as ResolvedSceneTransformations,
  type SystemTransformation,
  type VizPanel,
} from '@grafana/scenes';

/**
 * Stable identity for "nothing to run"
 */
export const NO_SYSTEM_TRANSFORMATIONS: Readonly<ResolvedSystemTransformations> = {
  prepend: [],
  append: [],
};

export function pluginTransformationsEnabled(): boolean {
  return getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaPanelPluginTransformations, false);
}

/**
 * What the plugin registered, out of the system transformations the panel's transformer `resolved`.
 *
 * Leaves out viewer changes such as a hidden table column. Those run in the append stage too, but the plugin did not
 * register them and the user can remove them.
 */
export function getPluginTransformations(
  panel: VizPanel,
  resolved: ResolvedSceneTransformations
): ResolvedSystemTransformations {
  const viewerOperators = getViewerOperators(panel);

  return {
    prepend: resolved.prepend.map(asRegistered),
    append: resolved.append
      .map(asRegistered)
      .filter((transformation) => typeof transformation !== 'function' || !viewerOperators.has(transformation)),
  };
}

/** A panel does not consult its plugin when there are no frames, so what it still returns is only the viewer's. */
function getViewerOperators(panel: VizPanel): Set<CustomTransformOperator> {
  const { append = [] } = panel.getSystemTransformations({ series: [] });

  return new Set(append.flatMap((transformation) => ('operator' in transformation ? [transformation.operator] : [])));
}

/**
 * Scenes normalizes a custom operator into `{ operator, topic }` so it can tag it with an origin.
 * Readers want it back the way the plugin wrote it.
 */
function asRegistered(transformation: SystemTransformation): DataTransformerConfig | CustomTransformOperator {
  return 'operator' in transformation ? transformation.operator : transformation;
}
