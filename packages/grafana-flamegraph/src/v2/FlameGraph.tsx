import { css, cx } from '@emotion/css';
import { useCallback, useEffect, useRef, useState } from 'react';

import FlameGraphVisualization from '../FlameGraph/FlameGraph';
import FlameGraphCanvas from '../FlameGraph/FlameGraphCanvas';
import { type FlameGraphDataContainer } from '../FlameGraph/dataTransform';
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

export interface FlameGraphProps extends VisualizationProps {
  colorScheme?: ColorScheme | ColorSchemeDiff;
  onColorSchemeChange?: (scheme: ColorScheme | ColorSchemeDiff) => void;
  textAlign?: TextAlign;
  onTextAlignChange?: (align: TextAlign) => void;
  symbolLabel?: SymbolLabel;
  onSymbolLabelChange?: (label: SymbolLabel) => void;
  /** Render the toolbar and context menu. Default true. When false, render the bare canvas only. */
  controls?: boolean;
  contextMenuExtensions?: ContextMenuExtension;
}

const wrapper = css({
  display: 'flex',
  flexDirection: 'column',
  width: '100%',
  height: '100%',
  minHeight: 0,
});

export function FlameGraph(props: FlameGraphProps) {
  const {
    profile,
    navigation,
    onInteraction,
    theme,
    className,
    controls = true,
    contextMenuExtensions,
    colorScheme: colorSchemeProp,
    onColorSchemeChange,
    textAlign: textAlignProp,
    onTextAlignChange,
    symbolLabel: symbolLabelProp,
    onSymbolLabelChange,
  } = props;
  const data = profile.container;
  const nav = useResolvedNavigation(profile, navigation);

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

  const [collapsedMap, setCollapsedMap] = useState(() => data.getCollapsedMap());
  const [prevData, setPrevData] = useState(data);
  if (prevData !== data) {
    setPrevData(data);
    setCollapsedMap(data.getCollapsedMap());
  }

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

  if (!controls) {
    const levels = data.getLevels();
    if (!levels.length) {
      return null;
    }
    const total = levels[0][0];
    return (
      <ThemeBridge theme={theme}>
        <div className={cx(wrapper, className)}>
          <FlameGraphCanvas
            data={data}
            rangeMin={rangeMin}
            rangeMax={rangeMax}
            matchedLabels={nav.matches}
            setRangeMin={setRangeMin}
            setRangeMax={setRangeMax}
            onItemFocused={onItemFocused}
            focusedItemData={focusedItemData}
            textAlign={textAlign}
            symbolLabel={symbolLabel}
            onSandwich={onSandwich}
            colorScheme={colorScheme}
            root={total}
            direction="children"
            depth={levels.length}
            totalProfileTicks={total.value}
            totalProfileTicksRight={total.valueRight}
            totalViewTicks={total.value}
            showFlameGraphOnly={true}
            collapsedMap={collapsedMap}
            setCollapsedMap={setCollapsedMap}
            collapsing={data.options.collapsing}
            viewMode={ViewMode.Single}
            paneView={PaneView.FlameGraph}
            search={nav.search}
            sandwichItem={nav.sandwich}
          />
        </div>
      </ThemeBridge>
    );
  }

  return (
    <ThemeBridge theme={theme}>
      <div className={cx(wrapper, className)}>
        <FlameGraphVisualization
          data={data}
          rangeMin={rangeMin}
          rangeMax={rangeMax}
          matchedLabels={nav.matches}
          setRangeMin={setRangeMin}
          setRangeMax={setRangeMax}
          onItemFocused={onItemFocused}
          focusedItemData={focusedItemData}
          textAlign={textAlign}
          symbolLabel={symbolLabel}
          onSandwich={onSandwich}
          sandwichItem={nav.sandwich}
          onFocusPillClick={onFocusPillClick}
          onSandwichPillClick={onSandwichPillClick}
          colorScheme={colorScheme}
          showFlameGraphOnly={false}
          getExtraContextMenuButtons={contextMenuExtensions}
          collapsing={data.options.collapsing}
          search={nav.search}
          collapsedMap={collapsedMap}
          setCollapsedMap={setCollapsedMap}
          viewMode={ViewMode.Single}
          paneView={PaneView.FlameGraph}
          onTextAlignChange={applyTextAlign}
          onSymbolLabelChange={applySymbolLabel}
          onColorSchemeChange={applyColorScheme}
          isDiffMode={data.isDiffFlamegraph()}
        />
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
