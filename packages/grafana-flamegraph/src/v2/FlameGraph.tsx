import { css, cx } from '@emotion/css';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { type GrafanaTheme2, type SelectableValue } from '@grafana/data';
import { Button, ButtonGroup, Icon, RadioButtonGroup, useStyles2 } from '@grafana/ui';

import FlameGraphMetadata from '../FlameGraph/FlameGraphMetadata';
import { type CollapsedMap, type FlameGraphDataContainer, type LevelItem } from '../FlameGraph/dataTransform';
import { PIXELS_PER_LEVEL } from '../constants';
import { useColorScheme } from '../hooks';
import {
  type ClickedItemData,
  type ColorScheme,
  type ColorSchemeDiff,
  PaneView,
  type SymbolLabel,
  type TextAlign,
  ViewMode,
} from '../types';

import { ThemeBridge } from './core/ThemeBridge';
import { type Focus, useResolvedNavigation } from './core/navigation';
import { type ContextMenuExtension, type VisualizationProps } from './core/types';
import { useControllable } from './core/useControllable';
import { ColorSchemeButton } from './viz/flamegraph/ColorSchemeButton';
import FlameGraphCanvas from './viz/flamegraph/FlameGraphCanvas';

/** The built-in toolbar widgets a host can hide individually (e.g. when it supplies its own). */
export type FlameGraphControl = 'colorScheme' | 'align' | 'symbol' | 'collapse' | 'metadata';

export interface FlameGraphProps extends VisualizationProps {
  colorScheme?: ColorScheme | ColorSchemeDiff;
  onColorSchemeChange?: (scheme: ColorScheme | ColorSchemeDiff) => void;
  textAlign?: TextAlign;
  onTextAlignChange?: (align: TextAlign) => void;
  symbolLabel?: SymbolLabel;
  onSymbolLabelChange?: (label: SymbolLabel) => void;
  collapsed?: CollapsedMap;
  onCollapsedChange?: (next: CollapsedMap) => void;
  /**
   * Which built-in controls render. `true` (default) shows all; `false` renders a bare canvas (no toolbar, no
   * context menu); an object hides individual widgets, e.g. `{ collapse: false }` when the host supplies its own.
   * Hiding a widget does not change its value — pass the matching controlled prop to drive it.
   */
  controls?: boolean | Partial<Record<FlameGraphControl, boolean>>;
  contextMenuExtensions?: ContextMenuExtension;
}

const alignOptions: Array<SelectableValue<TextAlign>> = [
  { value: 'left', description: 'Align text left', icon: 'align-left', ariaLabel: 'Align text left' },
  { value: 'right', description: 'Align text right', icon: 'align-right', ariaLabel: 'Align text right' },
];

const symbolLabelOptions: Array<SelectableValue<SymbolLabel>> = [
  { value: 'full', label: 'Full', description: 'Show the import path', ariaLabel: 'Show full symbol' },
  { value: 'name', label: 'Name', description: 'Show function name', ariaLabel: 'Show function name' },
];

function isControlShown(
  controls: boolean | Partial<Record<FlameGraphControl, boolean>> | undefined,
  name: FlameGraphControl
): boolean {
  if (controls === undefined || controls === true) {
    return true;
  }
  if (controls === false) {
    return false;
  }
  return controls[name] ?? true;
}

export function FlameGraph(props: FlameGraphProps) {
  const {
    profile,
    navigation,
    onInteraction,
    theme,
    className,
    controls,
    contextMenuExtensions,
    collapsed: collapsedProp,
    onCollapsedChange,
    colorScheme: colorSchemeProp,
    onColorSchemeChange,
    textAlign: textAlignProp,
    onTextAlignChange,
    symbolLabel: symbolLabelProp,
    onSymbolLabelChange,
  } = props;
  const data = profile.container;
  const nav = useResolvedNavigation(profile, navigation);
  const styles = useStyles2(getStyles);

  const [autoScheme, setAutoScheme] = useColorScheme(data);
  const colorScheme = colorSchemeProp ?? autoScheme;
  const applyColorScheme = useCallback(
    (next: ColorScheme | ColorSchemeDiff) => {
      onColorSchemeChange?.(next);
      if (colorSchemeProp === undefined) {
        setAutoScheme(next);
      }
      onInteraction?.({ type: 'colorSchemeChanged', scheme: next });
    },
    [colorSchemeProp, onColorSchemeChange, setAutoScheme, onInteraction]
  );

  const [textAlign, setTextAlign] = useControllable<TextAlign>(textAlignProp, onTextAlignChange, 'left');
  const applyTextAlign = useCallback(
    (align: TextAlign) => {
      setTextAlign(align);
      onInteraction?.({ type: 'textAlignChanged', align });
    },
    [setTextAlign, onInteraction]
  );

  const [symbolLabel, setSymbolLabel] = useControllable<SymbolLabel>(symbolLabelProp, onSymbolLabelChange, 'full');
  const applySymbolLabel = useCallback(
    (label: SymbolLabel) => {
      setSymbolLabel(label);
      onInteraction?.({ type: 'symbolLabelChanged', symbolLabel: label });
    },
    [setSymbolLabel, onInteraction]
  );

  const [internalCollapsed, setInternalCollapsed] = useState(() => data.getCollapsedMap());
  const [prevData, setPrevData] = useState(data);
  if (prevData !== data) {
    setPrevData(data);
    setInternalCollapsed(data.getCollapsedMap());
  }
  const collapsedMap = collapsedProp ?? internalCollapsed;
  const applyCollapsed = useCallback(
    (next: CollapsedMap) => {
      onCollapsedChange?.(next);
      if (collapsedProp === undefined) {
        setInternalCollapsed(next);
      }
    },
    [collapsedProp, onCollapsedChange]
  );

  const [rangeMin, setRangeMin] = useState(0);
  const [rangeMax, setRangeMax] = useState(1);
  const [focusedItemData, setFocusedItemData] = useState<ClickedItemData | undefined>(undefined);

  // Set when this component drives the focus change, so the sync effect below does not clobber the range the canvas
  // just set. Mirrors the v1 pane's guard between its local focus state and the lifted focus indexes.
  const weSetFocusRef = useRef(false);

  useEffect(() => {
    if (weSetFocusRef.current) {
      weSetFocusRef.current = false;
      return;
    }
    const resolved = resolveFocus(data, nav.focus);
    setFocusedItemData(resolved.focusedItemData);
    setRangeMin(resolved.rangeMin);
    setRangeMax(resolved.rangeMax);
  }, [data, nav.focus]);

  const onItemFocused = useCallback(
    (clicked: ClickedItemData) => {
      setFocusedItemData(clicked);
      weSetFocusRef.current = true;
      nav.setFocus({ itemIndexes: clicked.item.itemIndexes, label: clicked.label });
      onInteraction?.({ type: 'focusChanged', label: clicked.label });
    },
    [nav, onInteraction]
  );

  const onSandwich = useCallback(
    (label: string) => {
      weSetFocusRef.current = true;
      setFocusedItemData(undefined);
      setRangeMin(0);
      setRangeMax(1);
      nav.setFocus(undefined);
      nav.setSandwich(label);
      onInteraction?.({ type: 'sandwichOpened', label });
    },
    [nav, onInteraction]
  );

  const onFocusPillClick = useCallback(() => {
    nav.setFocus(undefined);
  }, [nav]);

  const onSandwichPillClick = useCallback(() => {
    nav.setSandwich(undefined);
  }, [nav]);

  const { levels, levelsCallers, totalProfileTicks, totalProfileTicksRight, totalViewTicks } = useMemo(() => {
    let levels = data.getLevels();
    let totalProfileTicks = levels.length ? levels[0][0].value : 0;
    const totalProfileTicksRight = levels.length ? levels[0][0].valueRight : undefined;
    let totalViewTicks = totalProfileTicks;
    let levelsCallers: LevelItem[][] | undefined = undefined;

    if (nav.sandwich) {
      const [callers, callees] = data.getSandwichLevels(nav.sandwich);
      levels = callees;
      levelsCallers = callers;
      totalViewTicks = callees[0]?.[0]?.value ?? 0;
    }

    return { levels, levelsCallers, totalProfileTicks, totalProfileTicksRight, totalViewTicks };
  }, [data, nav.sandwich]);

  if (!levels?.length) {
    return null;
  }

  const showMetadata = isControlShown(controls, 'metadata');
  const showColorScheme = isControlShown(controls, 'colorScheme');
  const showCollapse = isControlShown(controls, 'collapse');
  const showAlign = isControlShown(controls, 'align');
  const showSymbol = isControlShown(controls, 'symbol');
  const showToolbar = showMetadata || showColorScheme || showCollapse || showAlign || showSymbol;
  const showContextMenu = controls !== false;

  const commonCanvasProps = {
    data,
    rangeMin,
    rangeMax,
    matchedLabels: nav.matches,
    setRangeMin,
    setRangeMax,
    onItemFocused,
    focusedItemData,
    textAlign,
    symbolLabel,
    onSandwich,
    sandwichItem: nav.sandwich,
    colorScheme,
    totalProfileTicks,
    totalProfileTicksRight,
    totalViewTicks,
    showContextMenu,
    collapsedMap,
    setCollapsedMap: applyCollapsed,
    collapsing: data.options.collapsing,
    getExtraContextMenuButtons: contextMenuExtensions,
    search: nav.search,
    viewMode: ViewMode.Single,
    paneView: PaneView.FlameGraph,
  };

  let canvas;
  if (levelsCallers?.length) {
    canvas = (
      <>
        <div className={styles.sandwichCanvasWrapper}>
          <div className={styles.sandwichMarker}>
            Callers
            <Icon className={styles.sandwichMarkerIcon} name={'arrow-down'} />
          </div>
          <FlameGraphCanvas
            {...commonCanvasProps}
            root={levelsCallers[levelsCallers.length - 1][0]}
            depth={levelsCallers.length}
            direction={'parents'}
            collapsing={false}
          />
        </div>
        <div className={styles.sandwichCanvasWrapper}>
          <div className={cx(styles.sandwichMarker, styles.sandwichMarkerCalees)}>
            <Icon className={styles.sandwichMarkerIcon} name={'arrow-up'} />
            Callees
          </div>
          <FlameGraphCanvas
            {...commonCanvasProps}
            root={levels[0][0]}
            depth={levels.length}
            direction={'children'}
            collapsing={false}
          />
        </div>
      </>
    );
  } else {
    canvas = (
      <FlameGraphCanvas {...commonCanvasProps} root={levels[0][0]} depth={levels.length} direction={'children'} />
    );
  }

  return (
    <ThemeBridge theme={theme}>
      <div className={cx(styles.wrapper, className)}>
        {showToolbar && (
          <div className={styles.toolbar}>
            {showMetadata ? (
              <FlameGraphMetadata
                data={data}
                focusedItem={focusedItemData}
                sandwichedLabel={nav.sandwich}
                totalTicks={totalViewTicks}
                totalProfileTicks={totalProfileTicks}
                onFocusPillClick={onFocusPillClick}
                onSandwichPillClick={onSandwichPillClick}
              />
            ) : (
              <div />
            )}
            <div className={styles.controls}>
              {showColorScheme && (
                <ColorSchemeButton
                  value={colorScheme}
                  onChange={applyColorScheme}
                  isDiffMode={data.isDiffFlamegraph()}
                />
              )}
              {showCollapse && (
                <ButtonGroup className={styles.buttonSpacing}>
                  <Button
                    variant={'secondary'}
                    fill={'outline'}
                    size={'sm'}
                    tooltip={'Expand all groups'}
                    aria-label={'Expand all groups'}
                    icon={'angle-double-down'}
                    onClick={() => applyCollapsed(collapsedMap.setAllCollapsedStatus(false))}
                  />
                  <Button
                    variant={'secondary'}
                    fill={'outline'}
                    size={'sm'}
                    tooltip={'Collapse all groups'}
                    aria-label={'Collapse all groups'}
                    icon={'angle-double-up'}
                    onClick={() => applyCollapsed(collapsedMap.setAllCollapsedStatus(true))}
                  />
                </ButtonGroup>
              )}
              {showAlign && (
                <RadioButtonGroup<TextAlign>
                  size="sm"
                  aria-label="Text alignment"
                  options={alignOptions}
                  value={textAlign}
                  onChange={applyTextAlign}
                />
              )}
              {showSymbol && (
                <RadioButtonGroup<SymbolLabel>
                  size="sm"
                  aria-label="Symbol label"
                  options={symbolLabelOptions}
                  value={symbolLabel}
                  onChange={applySymbolLabel}
                />
              )}
            </div>
          </div>
        )}
        {canvas}
      </div>
    </ThemeBridge>
  );
}

function sameIndexes(a: number[], b: number[]): boolean {
  return a.length === b.length && a.every((value, index) => value === b[index]);
}

function resolveFocus(
  data: FlameGraphDataContainer,
  focus: Focus | undefined
): { focusedItemData: ClickedItemData | undefined; rangeMin: number; rangeMax: number } {
  if (!focus) {
    return { focusedItemData: undefined, rangeMin: 0, rangeMax: 1 };
  }

  const levels = data.getLevels();
  const total = levels.length ? levels[0][0].value : 0;

  for (const level of levels) {
    for (const item of level) {
      if (sameIndexes(item.itemIndexes, focus.itemIndexes)) {
        return {
          focusedItemData: { label: focus.label, item, posX: 0, posY: 0 },
          rangeMin: total ? item.start / total : 0,
          rangeMax: total ? (item.start + item.value) / total : 1,
        };
      }
    }
  }

  return { focusedItemData: undefined, rangeMin: 0, rangeMax: 1 };
}

function getStyles(theme: GrafanaTheme2) {
  return {
    wrapper: css({
      label: 'v2FlameGraph',
      display: 'flex',
      flexDirection: 'column',
      width: '100%',
      height: '100%',
      minHeight: 0,
      overflow: 'auto',
    }),
    toolbar: css({
      label: 'toolbar',
      display: 'flex',
      justifyContent: 'space-between',
      alignItems: 'center',
      flexWrap: 'wrap',
      gap: theme.spacing(1),
    }),
    controls: css({
      label: 'controls',
      display: 'flex',
      alignItems: 'center',
      gap: theme.spacing(1),
    }),
    buttonSpacing: css({
      label: 'buttonSpacing',
      marginRight: theme.spacing(1),
    }),
    sandwichCanvasWrapper: css({
      label: 'sandwichCanvasWrapper',
      display: 'flex',
      marginBottom: `${PIXELS_PER_LEVEL}px`,
    }),
    sandwichMarker: css({
      label: 'sandwichMarker',
      writingMode: 'vertical-lr',
      transform: 'rotate(180deg)',
      overflow: 'hidden',
      whiteSpace: 'nowrap',
    }),
    sandwichMarkerCalees: css({
      label: 'sandwichMarkerCalees',
      textAlign: 'right',
    }),
    sandwichMarkerIcon: css({
      label: 'sandwichMarkerIcon',
      verticalAlign: 'baseline',
    }),
  };
}
