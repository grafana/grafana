import { css } from '@emotion/css';
import { useLayoutEffect, useRef, useReducer, useState, type CSSProperties } from 'react';
import * as React from 'react';
import { createPortal } from 'react-dom';
import type uPlot from 'uplot';

import { type GrafanaTheme2, type LinkModel } from '@grafana/data';
import { DashboardCursorSync } from '@grafana/schema';

import { useStyles2 } from '../../../themes/ThemeContext';
import { type RangeSelection1D, type RangeSelection2D, type OnSelectRangeCallback } from '../../PanelChrome';
import { getPortalContainer } from '../../Portal/Portal';
import { type AdHocFilterModel, VizTooltipWrapper } from '../../VizTooltip';
import { type UPlotConfigBuilder } from '../config/UPlotConfigBuilder';

import { CloseButton } from './CloseButton';

export const TOOLTIP_OFFSET = 10;

// todo: barchart? histogram?
export const enum TooltipHoverMode {
  // Single mode in TimeSeries, Candlestick, Trend, StateTimeline, Heatmap?
  xOne,
  // All mode in TimeSeries, Candlestick, Trend, StateTimeline, Heatmap?
  xAll,
  // Single mode in XYChart, Heatmap?
  xyOne,
}

type GetDataLinksCallback = (seriesIdx: number, dataIdx: number) => LinkModel[];
type GetAdHocFiltersCallback = (seriesIdx: number, dataIdx: number) => AdHocFilterModel[];

interface TooltipPlugin2Props {
  config: UPlotConfigBuilder;
  hoverMode: TooltipHoverMode;

  syncMode?: DashboardCursorSync;
  syncScope?: string;

  // x only
  queryZoom?: (range: { from: number; to: number }) => void;
  // y-only, via shiftKey
  clientZoom?: boolean;

  onSelectRange?: OnSelectRangeCallback;
  getDataLinks?: GetDataLinksCallback;
  getAdHocFilters?: GetAdHocFiltersCallback;

  render: (
    u: uPlot,
    dataIdxs: Array<number | null>,
    seriesIdx: number | null,
    isPinned: boolean,
    dismiss: () => void,
    // selected time range (for annotation triggering)
    timeRange: TimeRange2 | null,
    viaSync: boolean,
    dataLinks: LinkModel[],
    adHocFilters: AdHocFilterModel[]
  ) => React.ReactNode;

  maxWidth?: number;
}

interface TooltipContainerState {
  style: Partial<CSSProperties>;
  isHovering: boolean;
  isPinned: boolean;
  dismiss: () => void;
  contents?: React.ReactNode;
}

interface TooltipContainerSize {
  observer: ResizeObserver;
  width: number;
  height: number;
}

export interface TimeRange2 {
  from: number;
  to: number;
}

function mergeState(prevState: TooltipContainerState, nextState: Partial<TooltipContainerState>) {
  return {
    ...prevState,
    ...nextState,
    style: {
      ...prevState.style,
      ...nextState.style,
    },
  };
}

function initState(): TooltipContainerState {
  return {
    style: { transform: '', pointerEvents: 'none' },
    isHovering: false,
    isPinned: false,
    contents: null,
    dismiss: () => {},
  };
}

// min px width that triggers zoom
const MIN_ZOOM_DIST = 5;

const maybeZoomAction = (e?: MouseEvent | null) => e != null && !e.ctrlKey && !e.metaKey;

const getDataLinksFallback: GetDataLinksCallback = () => [];
const getAdHocFiltersFallback: GetAdHocFiltersCallback = () => [];

const userAgentIsMobile = /Android|iPhone|iPad/i.test(navigator.userAgent);

interface AxisPlacement {
  /** The tooltip ends at `shift` (left of or above the cursor) instead of starting there. */
  flipped: boolean;
  shift: number;
}

/**
 * Places the tooltip along one axis of the window. It opens after the cursor, flips before it when there is no room
 * after but room before, and keeps the side it is on while that still fits. When neither side has room, as with a
 * wide tooltip on a phone, it opens on the side with more room and slides back inside the window.
 */
function placeTooltipOnAxis(cursorPos: number, size: number, windowSize: number, flipped: boolean): AxisPlacement {
  const span = size + TOOLTIP_OFFSET;
  const overflowsAfter = cursorPos + span > windowSize;
  const fitsBefore = cursorPos - span >= 0;

  if (overflowsAfter && !fitsBefore) {
    const moreRoomAfter = windowSize - cursorPos >= cursorPos;
    return { flipped: false, shift: moreRoomAfter ? Math.max(0, windowSize - size) : 0 };
  }

  const opensBefore = fitsBefore && (flipped ? cursorPos + span >= windowSize : overflowsAfter);

  return opensBefore
    ? { flipped: true, shift: cursorPos - TOOLTIP_OFFSET }
    : { flipped: false, shift: cursorPos + TOOLTIP_OFFSET };
}

export const TooltipPlugin2 = ({
  config,
  hoverMode,
  render,
  clientZoom = false,
  queryZoom,
  onSelectRange,
  maxWidth,
  syncMode = DashboardCursorSync.Off,
  syncScope = 'global', // eventsScope
  getDataLinks = getDataLinksFallback,
  getAdHocFilters = getAdHocFiltersFallback,
}: TooltipPlugin2Props) => {
  const domRef = useRef<HTMLDivElement>(null);
  const [portalRoot, setPortalRoot] = useState(() => getPortalContainer());
  const [plotReady, setPlotReady] = useState(false);
  const plotRef = useRef<uPlot | null>(null);

  const [{ isHovering, isPinned, contents, style, dismiss }, setState] = useReducer(mergeState, null, initState);

  const sizeRef = useRef<TooltipContainerSize | undefined>(undefined);
  const styles = useStyles2(getStyles);

  const renderRef = useRef(render);
  useLayoutEffect(() => {
    renderRef.current = render;
  }, [render]);

  const getLinksRef = useRef(getDataLinks);
  useLayoutEffect(() => {
    getLinksRef.current = getDataLinks;
  }, [getDataLinks]);

  const getAdHocFiltersRef = useRef(getAdHocFilters);
  useLayoutEffect(() => {
    getAdHocFiltersRef.current = getAdHocFilters;
  }, [getAdHocFilters]);

  useLayoutEffect(() => {
    sizeRef.current?.observer.disconnect();

    sizeRef.current = {
      width: 0,
      height: 0,
      observer: new ResizeObserver((entries) => {
        let size = sizeRef.current!;

        for (const entry of entries) {
          if (entry.borderBoxSize?.length > 0) {
            size.width = entry.borderBoxSize[0].inlineSize;
            size.height = entry.borderBoxSize[0].blockSize;
          } else {
            size.width = entry.contentRect.width;
            size.height = entry.contentRect.height;
          }
        }

        // the size changes after placement, e.g. pinning adds the footer, which can push it off-screen
        _plot != null && updateTooltipPosition(_plot);
      }),
    };

    // React StrictMode runs this effect, cleans it up and runs it again with the same config. Everything it
    // registers must be undone in cleanup, or the plot ends up with a second, stale set of tooltip handlers.
    let disposed = false;
    // the plot whose cursor this effect locked when a pin took effect, released on cleanup
    let lockedPlot: uPlot | null = null;
    const removeHooks: Array<() => void> = [];
    const addHook = <T extends keyof uPlot.Hooks.Defs>(type: T, hook: NonNullable<uPlot.Hooks.Defs[T]>) => {
      // removeHook only reaches plots built after cleanup, since uPlot copies the hooks when it is constructed.
      // The disposed check covers a plot that outlives this effect.
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      const run = hook as (...args: unknown[]) => void;
      const guarded = (...args: unknown[]) => {
        if (!disposed) {
          run(...args);
        }
      };
      config.addHook(type, guarded);
      removeHooks.push(() => config.removeHook(type, guarded));
    };
    // listeners added to the plot's own elements in the init hook
    const plotListeners = new AbortController();
    const { signal } = plotListeners;

    let yZoomed = false;
    let yDrag = false;

    let _plot = plotRef.current;
    let _isHovering = isHovering;
    let _someSeriesIdx = false;
    let _isPinned = isPinned;
    let _style = style;

    let plotVisible = false;

    // The chart can render in another window than this one, such as a Document Picture-in-Picture window. Listen
    // and measure there once the plot exists and says where it is.
    let plotDocument = document;
    let plotWindow = window;

    const syncTooltip = syncMode === DashboardCursorSync.Tooltip;

    if (syncMode !== DashboardCursorSync.Off && config.scales[0].props.isTime) {
      config.setCursor({
        sync: {
          key: syncScope,
          scales: ['x', null],
        },
      });
    }

    const updateHovering = () => {
      if (viaSync) {
        _isHovering = plotVisible && _someSeriesIdx && syncTooltip;
      } else {
        _isHovering = closestSeriesIdx != null || (hoverMode === TooltipHoverMode.xAll && _someSeriesIdx);
      }
    };

    let flippedX = false;
    let flippedY = false;

    let selectedRange: TimeRange2 | null = null;
    let seriesIdxs: Array<number | null> = [];
    let closestSeriesIdx: number | null = null;
    let viaSync = false;
    let dataLinks: LinkModel[] = [];
    let adHocFilters: AdHocFilterModel[] = [];

    // for onceClick link rendering during mousemoves we use these pre-generated first links or actions
    // these will be wrong if the titles have interpolation using the hovered *value*
    // but this should be quite rare. we'll fix it if someone actually encounters this
    let persistentLinks: LinkModel[][] = [];

    let pendingRender = false;
    let pendingPinned = false;

    const scheduleRender = (setPinned = false) => {
      if (!pendingRender) {
        // defer unrender for 100ms to reduce flickering in small gaps
        if (!_isHovering) {
          setTimeout(_render, 100);
        } else {
          queueMicrotask(_render);
        }

        pendingRender = true;
      }

      if (setPinned) {
        pendingPinned = true;
      }
    };

    // in some ways this is similar to ClickOutsideWrapper.tsx
    const downEventOutside = (e: Event) => {
      if (e instanceof plotWindow.KeyboardEvent) {
        if (e.key === 'Escape') {
          e.preventDefault();
          e.stopPropagation();
          dismiss();
        }
        return;
      }

      // this tooltip is Portaled, but actions inside it create forms in Modals
      const isModalOrPortaled = '[role="dialog"], #grafana-portal-container';

      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      const target = e.target as HTMLElement;

      // in another window, the tooltip is not in the portal container
      if (target.closest(isModalOrPortaled) == null && !domRef.current?.contains(target)) {
        dismiss();
      }
    };

    const _render = () => {
      pendingRender = false;

      // a render scheduled before cleanup must not touch the plot or re-add document listeners
      if (disposed) {
        return;
      }

      if (pendingPinned) {
        _style = { pointerEvents: _isPinned ? 'all' : 'none' };

        // @ts-ignore
        _plot!.cursor._lock = _isPinned;
        lockedPlot = _isPinned ? _plot! : null;

        if (_isPinned) {
          plotDocument.addEventListener('mousedown', downEventOutside, true);
          plotDocument.addEventListener('keydown', downEventOutside, true);
        } else {
          plotDocument.removeEventListener('mousedown', downEventOutside, true);
          plotDocument.removeEventListener('keydown', downEventOutside, true);
        }

        pendingPinned = false;
      }

      let state: TooltipContainerState = {
        style: _style,
        isPinned: _isPinned,
        isHovering: _isHovering,
        contents:
          _isHovering || selectedRange != null
            ? renderRef.current(
                _plot!,
                seriesIdxs,
                closestSeriesIdx,
                _isPinned,
                dismiss,
                selectedRange,
                viaSync,
                _isPinned ? dataLinks : closestSeriesIdx != null ? persistentLinks[closestSeriesIdx] : [],
                _isPinned ? adHocFilters : []
              )
            : null,
        dismiss,
      };

      setState(state);

      // TODO: set u.over.style.cursor = 'pointer' if we hovered a oneClick point
      // else revert to default...but only when the new pointer is different from prev

      selectedRange = null;
    };

    const dismiss = () => {
      let prevIsPinned = _isPinned;
      _isPinned = false;
      _isHovering = false;
      _plot!.setCursor({ left: -10, top: -10 });
      dataLinks = [];
      adHocFilters = [];

      scheduleRender(prevIsPinned);
    };

    addHook('init', (u) => {
      plotRef.current = _plot = u;
      setPlotReady(true);

      if (u.root.ownerDocument !== plotDocument) {
        removeWindowListeners();
        plotDocument = u.root.ownerDocument;
        plotWindow = plotDocument.defaultView ?? window;
        addWindowListeners();
        updateWinSize();
        // this window's portal container is not visible from another window
        setPortalRoot(plotDocument.body);
      }

      // uPlot caches the plot's page position and only refreshes it on scroll, resize and mouseenter. A layout
      // shift without any of those (for example the filter bar growing a row after a click adds a filter) leaves
      // it stale, and uPlot then reads the next click as a drag and swallows it. Refresh it before uPlot's own
      // mousedown handler runs.
      u.root.addEventListener('mousedown', () => u.syncRect(true), { capture: true, signal });

      // detect shiftKey and mutate drag mode from x-only to y-only
      if (clientZoom) {
        u.over.addEventListener(
          'mousedown',
          (e) => {
            if (!maybeZoomAction(e)) {
              return;
            }

            if (e.button === 0 && e.shiftKey) {
              yDrag = true;

              u.cursor.drag!.x = false;
              u.cursor.drag!.y = true;

              // also on cleanup before mouseup, so the surviving plot leaves y-drag mode
              const finish = () => {
                signal.removeEventListener('abort', finish);
                u.cursor.drag!.x = true;
                u.cursor.drag!.y = false;
              };
              signal.addEventListener('abort', finish, { once: true });
              plotDocument.addEventListener('mouseup', finish, { capture: true, once: true, signal });
            }
          },
          { capture: true, signal }
        );
      }

      // add zoom-in cursor during drag-to-zoom interaction
      if (queryZoom != null || clientZoom) {
        u.over.addEventListener(
          'mousedown',
          (e) => {
            if (!maybeZoomAction(e)) {
              return;
            }

            if (e.button === 0) {
              u.over.classList.add('zoom-drag');

              // also on cleanup before mouseup, so the surviving plot drops the drag class
              const finish = () => {
                signal.removeEventListener('abort', finish);
                u.over.classList.remove('zoom-drag');

                if (signal.aborted) {
                  // the setSelect hook that hides the selection is gone, so hide what this drag leaves on mouseup
                  plotDocument.addEventListener(
                    'mouseup',
                    () => u.setSelect({ left: 0, width: 0, top: 0, height: 0 }, false),
                    { once: true }
                  );
                }
              };
              signal.addEventListener('abort', finish, { once: true });
              plotDocument.addEventListener('mouseup', finish, { capture: true, once: true, signal });
            }
          },
          { capture: true, signal }
        );
      }

      // reset a y zoom, or zoom the time range out
      if (clientZoom || queryZoom != null) {
        u.over.addEventListener(
          'dblclick',
          (e) => {
            if (!maybeZoomAction(e)) {
              return;
            }

            if (clientZoom && yZoomed) {
              for (let key in u.scales!) {
                if (key !== 'x') {
                  // @ts-ignore (this is not typed correctly in uPlot, assigning nulls means auto-scale / reset)
                  u.setScale(key, { min: null, max: null });
                }
              }

              yZoomed = false;
            } else if (queryZoom != null) {
              let xScale = u.scales.x;

              const frTs = xScale.min!;
              const toTs = xScale.max!;
              const pad = (toTs - frTs) / 2;

              queryZoom({ from: frTs - pad, to: toTs + pad });
            }
          },
          { signal }
        );
      }

      // this handles pinning, 0-width range selection, and one-click
      u.over.addEventListener(
        'click',
        (e) => {
          if (e.target === u.over) {
            if (e.ctrlKey || e.metaKey) {
              let xVal;

              const isXAxisHorizontal = u.scales.x.ori === 0;
              if (isXAxisHorizontal) {
                xVal = u.posToVal(u.cursor.left!, 'x');
              } else {
                xVal = u.posToVal(u.select.top + u.select.height, 'x');
              }

              selectedRange = {
                from: xVal,
                to: xVal,
              };

              scheduleRender(false);
            }
            // if tooltip visible, not pinned, and within proximity to a series/point
            else if (_isHovering && !_isPinned && closestSeriesIdx != null) {
              dataLinks = getLinksRef.current(closestSeriesIdx, seriesIdxs[closestSeriesIdx]!);
              adHocFilters = getAdHocFiltersRef.current(closestSeriesIdx, seriesIdxs[closestSeriesIdx]!);
              const oneClickLink = dataLinks.find((dataLink) => dataLink.oneClick === true);

              if (oneClickLink != null) {
                window.open(oneClickLink.href, oneClickLink.target ?? '_self');
              } else {
                setTimeout(() => {
                  _isPinned = true;
                  scheduleRender(true);
                }, 0);
              }
            }
          }
        },
        { signal }
      );
    });

    addHook('setSelect', (u) => {
      const isXAxisHorizontal = u.scales.x.ori === 0;

      if (!viaSync && (clientZoom || queryZoom != null)) {
        if (maybeZoomAction(u.cursor!.event)) {
          if (onSelectRange != null) {
            let selections: RangeSelection2D[] = [];

            const yDrag = Boolean(u.cursor!.drag!.y);
            const xDrag = Boolean(u.cursor!.drag!.x);

            let xSel = null;
            let ySels: RangeSelection1D[] = [];

            // get x selection
            if (xDrag) {
              xSel = {
                from: isXAxisHorizontal
                  ? u.posToVal(u.select.left!, 'x')
                  : u.posToVal(u.select.top + u.select.height, 'x'),
                to: isXAxisHorizontal
                  ? u.posToVal(u.select.left! + u.select.width, 'x')
                  : u.posToVal(u.select.top, 'x'),
              };
            }

            // get y selections
            if (yDrag) {
              config.scales.forEach((scale) => {
                const key = scale.props.scaleKey;

                if (key !== 'x') {
                  let ySel = {
                    from: isXAxisHorizontal
                      ? u.posToVal(u.select.top + u.select.height, key)
                      : u.posToVal(u.select.left + u.select.width, key),
                    to: isXAxisHorizontal ? u.posToVal(u.select.top, key) : u.posToVal(u.select.left, key),
                  };

                  ySels.push(ySel);
                }
              });
            }

            if (xDrag) {
              if (yDrag) {
                // x + y
                selections = ySels.map((ySel) => ({ x: xSel!, y: ySel }));
              } else {
                // x only
                selections = [{ x: xSel! }];
              }
            } else {
              if (yDrag) {
                // y only
                selections = ySels.map((ySel) => ({ y: ySel }));
              }
            }

            onSelectRange(selections);
          } else if (clientZoom && yDrag) {
            if (u.select.height >= MIN_ZOOM_DIST) {
              for (let key in u.scales!) {
                if (key !== 'x') {
                  const maxY = isXAxisHorizontal
                    ? u.posToVal(u.select.top, key)
                    : u.posToVal(u.select.left + u.select.width, key);
                  const minY = isXAxisHorizontal
                    ? u.posToVal(u.select.top + u.select.height, key)
                    : u.posToVal(u.select.left, key);

                  u.setScale(key, { min: minY, max: maxY });
                }
              }

              yZoomed = true;
            }

            yDrag = false;
          } else if (queryZoom != null) {
            if (u.select.width >= MIN_ZOOM_DIST) {
              const minX = isXAxisHorizontal
                ? u.posToVal(u.select.left, 'x')
                : u.posToVal(u.select.top + u.select.height, 'x');
              const maxX = isXAxisHorizontal
                ? u.posToVal(u.select.left + u.select.width, 'x')
                : u.posToVal(u.select.top, 'x');

              queryZoom({ from: minX, to: maxX });

              yZoomed = false;
            }
          }
        } else {
          selectedRange = {
            from: isXAxisHorizontal ? u.posToVal(u.select.left!, 'x') : u.posToVal(u.select.top + u.select.height, 'x'),
            to: isXAxisHorizontal ? u.posToVal(u.select.left! + u.select.width, 'x') : u.posToVal(u.select.top, 'x'),
          };

          scheduleRender(true);
        }
      }

      // manually hide selected region (since cursor.drag.setScale = false)
      u.setSelect({ left: 0, width: 0, top: 0, height: 0 }, false);
    });

    if (clientZoom || queryZoom != null) {
      // the double click is handled in init; this turns off uPlot's own handler. It stays stateless because
      // UPlotConfigBuilder.getConfig() caches the cursor, so a StrictMode replay keeps the first run's.
      config.setCursor({ bind: { dblclick: () => null } });
    }

    addHook('setData', (u) => {
      yZoomed = false;
      yDrag = false;

      if (_isPinned) {
        dismiss();
      }
    });

    // fires on series focus/proximity changes
    // e.g. to highlight the hovered/closest series
    // TODO: we only need this for multi/all mode?
    addHook('setSeries', (u, seriesIdx) => {
      closestSeriesIdx = seriesIdx;

      viaSync = u.cursor.event == null;
      updateHovering();
      scheduleRender();
    });

    // fires on data value hovers/unhovers
    addHook('setLegend', (u) => {
      seriesIdxs = _plot?.cursor!.idxs!.slice()!;
      _someSeriesIdx = seriesIdxs.some((v, i) => i > 0 && v != null);

      if (persistentLinks.length === 0) {
        persistentLinks = seriesIdxs.map((v, seriesIdx) => {
          if (seriesIdx > 0) {
            const links = getDataLinks(seriesIdx, seriesIdxs[seriesIdx]!);
            const oneClickLink = links.find((dataLink) => dataLink.oneClick === true);

            if (oneClickLink) {
              return [oneClickLink];
            }
          }

          return [];
        });
      }

      viaSync = u.cursor.event == null;
      let prevIsHovering = _isHovering;
      updateHovering();

      if (_isHovering || _isHovering !== prevIsHovering) {
        scheduleRender();
      }
    });

    const scrollbarWidth = 16;
    let winWid = 0;
    let winHgt = 0;

    const updateWinSize = () => {
      _isHovering && !_isPinned && dismiss();
      // uPlot refreshes its cached plot position on resizes of the window it was loaded in, not of this one
      plotWindow !== window && _plot?.syncRect(true);

      winWid = plotWindow.innerWidth - scrollbarWidth;
      winHgt = plotWindow.innerHeight - scrollbarWidth;
    };

    const updatePlotVisible = () => {
      plotVisible =
        _plot!.rect.bottom <= winHgt && _plot!.rect.top >= 0 && _plot!.rect.left >= 0 && _plot!.rect.right <= winWid;
    };

    updateWinSize();
    addHook('ready', updatePlotVisible);

    const updateTooltipPosition = (u: uPlot) => {
      if (!_isHovering) {
        return;
      }

      let { left = -10, top = -10 } = u.cursor;

      if (left >= 0 || top >= 0) {
        let clientX = u.rect.left + left;
        let clientY = u.rect.top + top;

        const { width, height } = sizeRef.current!;

        const x = placeTooltipOnAxis(clientX, width, winWid, flippedX);
        const y = placeTooltipOnAxis(clientY, height, winHgt, flippedY);

        flippedX = x.flipped;
        flippedY = y.flipped;

        const reflectX = flippedX ? 'translateX(-100%)' : '';
        const reflectY = flippedY ? 'translateY(-100%)' : '';

        // TODO: to a transition only when switching sides
        // transition: transform 100ms;

        const transform = `translateX(${x.shift}px) ${reflectX} translateY(${y.shift}px) ${reflectY}`;

        if (domRef.current != null) {
          domRef.current.style.transform = transform;
        } else {
          _style.transform = transform;
          scheduleRender();
        }
      }
    };

    // fires on mousemoves
    addHook('setCursor', (u) => {
      viaSync = u.cursor.event == null;
      updateTooltipPosition(u);
    });

    addHook('setSize', updateTooltipPosition);

    const onWinResize = () => {
      updateWinSize();
      _plot != null && updateTooltipPosition(_plot);
    };

    const onscroll = (e: Event) => {
      // uPlot refreshes its cached plot position on scrolls in the window it was loaded in, not in this one
      plotWindow !== window && _plot?.syncRect(true);
      updatePlotVisible();
      _isHovering && e.target instanceof plotWindow.Node && e.target.contains(_plot!.root) && dismiss();
    };

    const addWindowListeners = () => {
      plotWindow.addEventListener('resize', onWinResize);
      plotWindow.addEventListener('scroll', onscroll, true);
    };

    const removeWindowListeners = () => {
      plotWindow.removeEventListener('resize', onWinResize);
      plotWindow.removeEventListener('scroll', onscroll, true);
    };

    addWindowListeners();

    return () => {
      disposed = true;
      removeHooks.forEach((removeHook) => removeHook());
      plotListeners.abort();

      // a pinned tooltip locked the cursor; don't leave a surviving plot locked
      if (lockedPlot != null) {
        // @ts-ignore
        lockedPlot.cursor._lock = false;
        lockedPlot = null;
      }

      sizeRef.current?.observer.disconnect();

      removeWindowListeners();

      // in case this component unmounts while anchored (due to data auto-refresh + re-config)
      plotDocument.removeEventListener('mousedown', downEventOutside, true);
      plotDocument.removeEventListener('keydown', downEventOutside, true);
    };
  }, [config]);

  useLayoutEffect(() => {
    const size = sizeRef.current!;
    const _plot = plotRef.current;

    if (domRef.current != null) {
      size.observer.disconnect();
      size.observer.observe(domRef.current);

      // since the above observer is attached after container is in DOM, we need to manually update sizeRef
      // and re-trigger a cursor move to do initial positioning math
      const { width, height } = domRef.current.getBoundingClientRect();
      size.width = width;
      size.height = height;

      let event = _plot?.cursor.event;

      // if not viaSync, re-dispatch real event
      if (event != null) {
        // we expect to re-dispatch mousemove, but may have a different event type, so create a mousemove event and fire that instead
        // this doesn't work for every mobile device, so fall back to checking the useragent as well
        const isMobile = event.type !== 'mousemove' || userAgentIsMobile;

        if (isMobile) {
          event = new MouseEvent('mousemove', {
            view: window,
            bubbles: true,
            cancelable: true,
            clientX: event.clientX,
            clientY: event.clientY,
            screenX: event.screenX,
            screenY: event.screenY,
          });
        }

        // this works around the fact that uPlot does not unset cursor.event (for perf reasons)
        // so if the last real mouse event was mouseleave and you manually trigger u.setCursor()
        // it would end up re-dispatching mouseleave
        // its timeStamp counts from when its own window opened, which for a chart in another window is not this one
        const eventClock = (_plot?.root.ownerDocument.defaultView ?? window).performance;
        const isStaleEvent = isMobile ? false : eventClock.now() - event.timeStamp > 16;

        !isStaleEvent && _plot?.over.dispatchEvent(event);
      } else {
        _plot?.setCursor(
          {
            left: _plot.cursor.left!,
            top: _plot.cursor.top!,
          },
          true
        );
      }
    } else {
      size.width = 0;
      size.height = 0;
    }
  }, [isHovering]);

  if (plotReady && isHovering) {
    return createPortal(
      <div className={styles.tooltipWrapper} style={style} aria-live="polite" aria-atomic="true" ref={domRef}>
        {isPinned && <CloseButton onClick={dismiss} />}
        <VizTooltipWrapper maxWidth={maxWidth} scrollable={isPinned}>
          {contents}
        </VizTooltipWrapper>
      </div>,
      portalRoot
    );
  }

  return null;
};

const getStyles = (theme: GrafanaTheme2) => ({
  tooltipWrapper: css({
    top: 0,
    left: 0,
    zIndex: theme.zIndex.tooltip,
    whiteSpace: 'pre',
    position: 'fixed',
  }),
});
