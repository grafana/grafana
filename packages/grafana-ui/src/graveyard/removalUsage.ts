import { useEffect } from 'react';

import { type PluginMeta, usePluginContext } from '@grafana/data';

type RemovalApi =
  | 'CanvasPanel'
  | 'GraphNG'
  | 'TimeSeries'
  | 'useGraphNGContext'
  | 'preparePlotFrame'
  | 'buildScaleKey'
  | 'ZoomPlugin'
  | 'TooltipPlugin'
  | 'TimeRangeProvider'
  | 'TableInputCSV'
  | 'RadialGauge';

type Reporter = (api: RemovalApi, meta?: PluginMeta) => void;
let reporter: Reporter | undefined;

export function setRemovalUsageReporter(value: Reporter | undefined) {
  reporter = value;
}

export function reportRemovalUsage(api: RemovalApi, meta?: PluginMeta) {
  try {
    reporter?.(api, meta);
  } catch {
    // Telemetry failures must not interrupt plugin execution.
  }
}

export function useRemovalUsage(api: RemovalApi) {
  const meta = usePluginContext()?.meta;
  useEffect(() => reportRemovalUsage(api, meta), [api, meta]);
}
