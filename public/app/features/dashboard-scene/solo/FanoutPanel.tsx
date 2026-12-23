import { useMemo, type CSSProperties } from 'react';

import {
  type PanelData,
  type DataFrame,
  type GrafanaTheme2,
  FieldColorModeId,
  getFrameDisplayName,
  fieldColorModeRegistry,
} from '@grafana/data';
import { SceneDataNode, type VizConfig, type VizPanel } from '@grafana/scenes';
import { VizPanel as VizPanelReact } from '@grafana/scenes-react';
import { useTheme2, Spinner, type ElementSelectionContextState, ElementSelectionContext } from '@grafana/ui';

import { bySeriesMode, getLabelFromMode } from './ViewPanelSidePane';

export function FanoutPanel({
  panel,
  panelDataIn,
  fanoutMode,
}: {
  panel: VizPanel;
  panelDataIn: PanelData;
  fanoutMode: string;
}) {
  const theme = useTheme2();
  const viz: VizConfig = {
    pluginId: panel.state.pluginId,
    pluginVersion: panel.state.pluginVersion ?? '0.0.0',
    options: {
      ...panel.state.options,
    },
    fieldConfig: panel.state.fieldConfig,
  };

  const selectionContext: ElementSelectionContextState = useMemo(() => {
    return {
      enabled: false,
      selected: [],
      onSelect: () => {},
      onClear: () => {},
    };
  }, []);

  if (!panelDataIn) {
    return <Spinner />;
  }

  const groups = groupDataByMode(panel, panelDataIn, fanoutMode, theme);

  const style: CSSProperties = {
    display: 'grid',
    flexGrow: 1,
    gridTemplateColumns: `repeat(auto-fit, minmax(100%, 1fr))`,
    gridAutoRows: `minmax(250px, auto)`,
    columnGap: theme.spacing(1),
    rowGap: theme.spacing(1),
    // Composer places picks and pins on this box, so it holds all its charts instead of letting them overflow it,
    // and still fills the panel when they fit. Without flexShrink, a column flex parent (the dashboard body in panel
    // view) shrinks it back to its minHeight. Without the width, a row flex parent sizes it to its widest legend.
    height: 'max-content',
    minHeight: '100%',
    flexShrink: 0,
    width: '100%',
  };

  return (
    <ElementSelectionContext.Provider value={selectionContext}>
      {/* The expanded panel's own root is not rendered while it fans out: the grid takes its key, so lookups of
          the panel's root (Composer's pins and highlights, and the panels a region covers) find the charts. */}
      <div style={style} data-viz-panel-key={panel.state.key}>
        {groups.map((group, index) => {
          const dataNode = new SceneDataNode({
            data: {
              ...panelDataIn,
              series: group.frames,
            },
          });
          return <VizPanelReact key={index} title={group.name} viz={viz} dataProvider={dataNode} />;
        })}
      </div>
    </ElementSelectionContext.Provider>
  );
}

interface SplitGroup {
  name: string;
  frames: DataFrame[];
}

function groupDataByMode(panel: VizPanel, data: PanelData, mode: string, theme: GrafanaTheme2): SplitGroup[] {
  const fieldConfig = panel.state.fieldConfig.defaults;

  if (mode === bySeriesMode) {
    return data.series.map((frame, index) => {
      const valueField = frame.fields.find((f) => f.type === 'number');
      if (valueField) {
        const mode =
          fieldColorModeRegistry.getIfExists(valueField.config.color?.mode) ??
          fieldColorModeRegistry.getIfExists(fieldConfig.color?.mode) ??
          fieldColorModeRegistry.get(FieldColorModeId.PaletteClassic);

        if (!mode.isByValue) {
          valueField.state = { ...valueField.state, seriesIndex: index };
          valueField.config = {
            ...valueField.config,
            color: {
              mode: FieldColorModeId.Fixed,
              fixedColor: mode.getCalculator(valueField, theme)(0, 0),
            },
          };
        }
      }

      return {
        name: getFrameDisplayName(frame, 0),
        frames: [frame],
      };
    });
  }

  const label = getLabelFromMode(mode);
  return groupDataFramesByLabel(data, label);
}

export function groupDataFramesByLabel(data: PanelData, label: string): SplitGroup[] {
  const groups: Record<string, DataFrame[]> = {};

  for (const frame of data.series) {
    const labelsField = frame.fields.find((f) => f.labels);
    const labels = labelsField?.labels ?? {};

    let groupKey = Object.entries(labels)
      .filter(([key]) => key === label)
      .map(([key, value]) => `${key}=${value}`)
      .join(',');

    if (!groupKey) {
      groupKey = '__missing_label__';
    }

    if (!groups[groupKey]) {
      groups[groupKey] = [];
    }
    groups[groupKey].push(frame);
  }

  return Object.entries(groups).map(([name, frames]) => ({
    name,
    frames,
  }));
}
