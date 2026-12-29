import {
  type CustomTransformOperator,
  type DataTransformerConfig,
  type ResolvedSystemTransformations,
} from '@grafana/data';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import {
  type ResolvedSystemTransformations as ResolvedSceneTransformations,
  type SceneDataTransformer,
  type SystemTransformation,
  VizPanel,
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

/** Keyed on what scenes returned, which is memoized per pass — see {@link getResolvedSystemTransformations}. */
const unwrappedByResolved = new WeakMap<ResolvedSceneTransformations, ResolvedSystemTransformations>();

/**
 * The system transformations the panel's pipeline is currently running, in the shape the plugin registered them.
 *
 * Leaves out viewer changes such as a hidden table column. Those run in the append stage too, but the plugin did not
 * register them and the user can remove them.
 */
export function getResolvedSystemTransformations(transformer: SceneDataTransformer): ResolvedSystemTransformations {
  const resolved = transformer.getResolvedSystemTransformations();
  const unwrapped = unwrappedByResolved.get(resolved);

  if (unwrapped) {
    return unwrapped;
  }

  const viewerOperators = getViewerOperators(transformer);
  const prepend = resolved.prepend.map(asRegistered);
  const append = resolved.append
    .map(asRegistered)
    .filter((transformation) => typeof transformation !== 'function' || !viewerOperators.has(transformation));

  const result = prepend.length === 0 && append.length === 0 ? NO_SYSTEM_TRANSFORMATIONS : { prepend, append };

  unwrappedByResolved.set(resolved, result);

  return result;
}

/** A panel does not consult its plugin when there are no frames, so what it still returns is only the viewer's. */
function getViewerOperators(transformer: SceneDataTransformer): Set<CustomTransformOperator> {
  const panel = transformer.parent;
  const { append = [] } = panel instanceof VizPanel ? panel.getSystemTransformations({ series: [] }) : {};

  return new Set(append.flatMap((transformation) => ('operator' in transformation ? [transformation.operator] : [])));
}

/**
 * Scenes normalizes a custom operator into `{ operator, topic }` so it can tag it with an origin.
 * Readers want it back the way the plugin wrote it.
 */
function asRegistered(transformation: SystemTransformation): DataTransformerConfig | CustomTransformOperator {
  return 'operator' in transformation ? transformation.operator : transformation;
}
