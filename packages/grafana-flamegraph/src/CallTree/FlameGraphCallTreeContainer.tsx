import { css } from '@emotion/css';
import { memo, useMemo, useState, useRef, useEffect, useCallback } from 'react';
import { useTable, useSortBy, useExpanded, type Column, type Row, type UseExpandedRowProps } from 'react-table';
import AutoSizer from 'react-virtualized-auto-sizer';

import { type GrafanaTheme2 } from '@grafana/data';
import { Button, Icon, IconButton, Tooltip, useStyles2, useTheme2 } from '@grafana/ui';

import { type GetExtraContextMenuButtonsFunction } from '../FlameGraph/FlameGraphContextMenu';
import { type FlameGraphDataContainer } from '../FlameGraph/dataTransform';
import { ProgressiveDataContainer } from '../Progressive/ProgressiveDataContainer';
import { ColorScheme, ColorSchemeDiff, type PaneView, type ViewMode } from '../types';

import { ActionsCell } from './ActionsCell';
import { CallTreeTable } from './CallTreeTable';
import { ColorBarCell } from './ColorBarCell';
import { DiffCell } from './DiffCell';
import { FunctionCellWithExpander } from './FunctionCellWithExpander';
import {
  buildAllCallTreeNodes,
  buildCallersTree,
  type CallTreeNode,
  type CallTreeOptions,
  getInitialExpandedState,
  getScrollLeftToReveal,
} from './utils';

type Props = {
  data: FlameGraphDataContainer;
  onSymbolClick: (symbol: string) => void;
  sandwichItem?: string;
  onSandwich: (str?: string) => void;
  onTableSort?: (sort: string) => void;
  search: string;
  onSearch?: (symbol: string) => void;
  focusedItemIndexes?: number[];
  setFocusedItemIndexes?: (itemIndexes: number[] | undefined) => void;
  getExtraContextMenuButtons?: GetExtraContextMenuButtonsFunction;
  viewMode?: ViewMode;
  paneView?: PaneView;
};

const SEARCH_MATCH_SCROLL_CONTEXT = 32;

function findCallTreeNode(nodes: CallTreeNode[], searchKey: string, byLabel: boolean): CallTreeNode | undefined {
  for (const node of nodes) {
    if (byLabel ? node.label === searchKey : node.id === searchKey) {
      return node;
    }
    if (node.children) {
      const found = findCallTreeNode(node.children, searchKey, byLabel);
      if (found) {
        return found;
      }
    }
  }
  return undefined;
}

const FlameGraphCallTreeContainer = memo(
  ({
    data,
    onSymbolClick,
    sandwichItem,
    onSandwich,
    search,
    onSearch,
    focusedItemIndexes,
    setFocusedItemIndexes,
    getExtraContextMenuButtons,
    viewMode,
    paneView,
  }: Props) => {
    const [isCompact, setIsCompact] = useState(false);
    const styles = useStyles2(getStyles);
    const theme = useTheme2();

    const scrollContainerRef = useRef<HTMLDivElement | null>(null);
    const lastScrolledMatchRef = useRef<string | undefined>(undefined);
    const tableInstanceRef = useRef<{
      toggleRowExpanded: (id: string[], value?: boolean) => void;
    }>({ toggleRowExpanded: () => {} });

    const progressive = data instanceof ProgressiveDataContainer ? data : undefined;
    const model = progressive?.model;

    const [pendingExpansions, setPendingExpansions] = useState<ReadonlySet<string>>(() => new Set());
    const failedExpansionsRef = useRef(new Set<string>());
    const loadsRef = useRef(new AbortController());
    const loadChildren = useCallback(
      (node: CallTreeNode) => {
        if (!progressive) {
          return;
        }
        const { signal } = loadsRef.current;
        failedExpansionsRef.current.delete(node.id);
        setPendingExpansions((pending) => new Set(pending).add(node.id));
        progressive.loadChildren(node.levelItem.itemIndexes[0], signal).then((loaded) => {
          if (!loaded && !signal.aborted) {
            failedExpansionsRef.current.add(node.id);
            setPendingExpansions((pending) => {
              const next = new Set(pending);
              next.delete(node.id);
              return next;
            });
          }
        });
      },
      [progressive]
    );

    const handleRowClick = useCallback(
      (row: Row<CallTreeNode>) => {
        const { toggleRowExpanded } = tableInstanceRef.current;
        if (row.original.children?.length) {
          const expand = !('isExpanded' in row && row.isExpanded);
          if (expand && row.original.unresolved) {
            loadChildren(row.original);
          } else {
            toggleRowExpanded([row.id], expand);
            let node = row.original;
            while (expand && node.children?.length === 1 && !node.children[0].unresolved) {
              node = node.children[0];
              toggleRowExpanded([node.id], true);
            }
          }
        }
        onSymbolClick(row.original.label);
      },
      [onSymbolClick, loadChildren]
    );

    const [focusedNodeId, setFocusedNodeId] = useState<string | undefined>(undefined);
    const [callersNodeLabel, setCallersNodeLabel] = useState<string | undefined>(undefined);

    useEffect(() => {
      if (sandwichItem !== undefined) {
        setCallersNodeLabel(sandwichItem);
        setFocusedNodeId(undefined);
      } else {
        setCallersNodeLabel(undefined);
      }
    }, [sandwichItem]);

    const searchQuery = search;
    const [currentMatchIndex, setCurrentMatchIndex] = useState<number>(0);

    const handleSetFocusMode = useCallback(
      (nodeIdOrLabel: string | undefined, isLabel = false, itemIndexes?: number[]) => {
        if (nodeIdOrLabel === undefined) {
          setFocusedNodeId(undefined);
          setFocusedItemIndexes?.(undefined);
        } else if (isLabel) {
          setFocusedNodeId(`label:${nodeIdOrLabel}`);
          setFocusedItemIndexes?.(itemIndexes);
        } else {
          setFocusedNodeId(nodeIdOrLabel);
          setFocusedItemIndexes?.(itemIndexes);
        }

        if (nodeIdOrLabel !== undefined) {
          setCallersNodeLabel(undefined);
        }
      },
      [setFocusedItemIndexes]
    );

    const handleSetCallersMode = useCallback(
      (label: string | undefined) => {
        setCallersNodeLabel(label);
        if (label !== undefined) {
          setFocusedNodeId(undefined);
        }
        onSandwich(label);
      },
      [onSandwich]
    );

    const treeOptions = useMemo((): CallTreeOptions | undefined => {
      if (!progressive) {
        return undefined;
      }
      return {
        getId: (item) => progressive.getKey(item.itemIndexes[0]),
        isUnresolved: (item) => progressive.hasUnresolvedChildren(item.itemIndexes[0]),
      };
    }, [progressive]);

    useEffect(() => {
      if (model && callersNodeLabel) {
        model.requestChain(callersNodeLabel);
      }
    }, [model, callersNodeLabel]);

    const allNodes = useMemo(() => buildAllCallTreeNodes(data, treeOptions), [data, treeOptions]);

    const { nodes, focusedNode, callersNode } = useMemo(() => {
      let nodesToUse = allNodes;
      let focusedNode: CallTreeNode | undefined;
      let callersTargetNode: CallTreeNode | undefined;

      if (focusedNodeId) {
        const isLabelSearch = focusedNodeId.startsWith('label:');
        const searchKey = isLabelSearch ? focusedNodeId.substring(6) : focusedNodeId;

        focusedNode = findCallTreeNode(allNodes, searchKey, isLabelSearch);
        if (focusedNode) {
          if (focusedNode.parentId) {
            const parent = findCallTreeNode(allNodes, focusedNode.parentId, false);
            if (parent) {
              const modifiedParent: CallTreeNode = {
                ...parent,
                children: [focusedNode],
                unresolved: false,
              };
              nodesToUse = [modifiedParent];
            } else {
              nodesToUse = [focusedNode];
            }
          } else {
            nodesToUse = [focusedNode];
          }
        }
      }

      if (callersNodeLabel) {
        const loaded = progressive?.getLoadedSandwichLevels(callersNodeLabel);
        const [callers] = loaded ?? data.getSandwichLevels(callersNodeLabel);

        if (callers.length > 0) {
          nodesToUse = buildCallersTree(callers, data, loaded ? treeOptions : undefined);
          callersTargetNode = nodesToUse.length > 0 ? nodesToUse[0] : undefined;
        } else {
          nodesToUse = [];
          callersTargetNode = undefined;
        }
      }

      return { nodes: nodesToUse, focusedNode: focusedNode, callersNode: callersTargetNode };
    }, [allNodes, data, progressive, treeOptions, focusedNodeId, callersNodeLabel]);

    const resolvedFocusNodeId = useMemo(() => {
      if (!focusedNodeId?.startsWith('label:')) {
        return undefined;
      }
      const searchKey = focusedNodeId.substring(6);
      return findCallTreeNode(allNodes, searchKey, true)?.id;
    }, [focusedNodeId, allNodes]);

    useEffect(() => {
      if (!focusedNodeId?.startsWith('label:') || !resolvedFocusNodeId) {
        return;
      }
      if (resolvedFocusNodeId !== focusedNodeId) {
        setFocusedNodeId(resolvedFocusNodeId);
      }
    }, [resolvedFocusNodeId, focusedNodeId]);

    const depthOffset = useMemo(() => {
      if (focusedNodeId && nodes.length > 0) {
        return nodes[0].depth;
      }
      return 0;
    }, [focusedNodeId, nodes]);

    const { searchNodes, searchError } = useMemo(() => {
      if (!searchQuery.trim()) {
        return { searchNodes: [], searchError: undefined };
      }

      const MAX_MATCHES = 50;
      const matches: Array<{ id: string; total: number }> = [];

      const regexChars = /[.*+?^${}()|[\]\\]/;
      let isRegexQuery = regexChars.test(searchQuery);
      let searchRegex: RegExp | null = null;
      let searchError: string | undefined;

      if (isRegexQuery) {
        try {
          searchRegex = new RegExp(searchQuery, 'i');
        } catch (e) {
          searchError = 'Invalid regex pattern';
          return { searchNodes: [], searchError };
        }
      }

      const searchFn = (nodesToSearch: CallTreeNode[]) => {
        for (const node of nodesToSearch) {
          if (matches.length >= MAX_MATCHES) {
            break;
          }

          let isMatch = false;
          if (searchRegex) {
            isMatch = searchRegex.test(node.label);
          } else {
            isMatch = node.label.toLowerCase().includes(searchQuery.toLowerCase());
          }

          if (isMatch) {
            matches.push({ id: node.id, total: node.total });
          }

          if (node.children && matches.length < MAX_MATCHES) {
            searchFn(node.children);
          }
        }
      };

      searchFn(nodes);
      matches.sort((a, b) => b.total - a.total);

      const matchIds = matches.map((m) => m.id);

      return { searchNodes: matchIds, searchError };
    }, [searchQuery, nodes]);

    useEffect(() => {
      if (!focusedItemIndexes || focusedItemIndexes.length === 0) {
        setFocusedNodeId(undefined);
        return;
      }

      const matchedNodeId = findNodeIdByItemIndexes(allNodes, focusedItemIndexes);
      if (matchedNodeId) {
        setFocusedNodeId(matchedNodeId);
      }
    }, [focusedItemIndexes, allNodes]);

    const searchResultKey = searchNodes.join(',');
    useEffect(() => {
      setCurrentMatchIndex(searchNodes.length > 0 ? 0 : -1);
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [searchResultKey]);

    const navigateToNextMatch = () => {
      if (searchNodes.length > 0) {
        setCurrentMatchIndex((prev) => (prev + 1) % searchNodes.length);
      }
    };

    const navigateToPrevMatch = () => {
      if (searchNodes.length > 0) {
        setCurrentMatchIndex((prev) => (prev - 1 + searchNodes.length) % searchNodes.length);
      }
    };

    const currentSearchMatchId = useMemo(() => {
      if (searchNodes.length > 0 && currentMatchIndex >= 0 && currentMatchIndex < searchNodes.length) {
        return searchNodes[currentMatchIndex];
      }
      return undefined;
    }, [searchNodes, currentMatchIndex]);

    const searchMatchRowRef = useCallback(
      (node: HTMLTableRowElement | null) => {
        if (node && currentSearchMatchId && currentSearchMatchId !== lastScrolledMatchRef.current) {
          lastScrolledMatchRef.current = currentSearchMatchId;
          requestAnimationFrame(() => {
            const container = scrollContainerRef.current;
            if (!container) {
              return;
            }
            const rowRect = node.getBoundingClientRect();
            const containerRect = container.getBoundingClientRect();
            const rowTopRelativeToContainer = rowRect.top - containerRect.top + container.scrollTop;
            const targetScrollTop = rowTopRelativeToContainer - container.clientHeight / 2 + rowRect.height / 2;
            const label = node.querySelector('[data-function-label]');
            const firstPinnedCell = Array.from(node.cells).find((cell) => cell.style.position === 'sticky');
            const targetScrollLeft = label
              ? getScrollLeftToReveal(
                  container.scrollLeft,
                  label.getBoundingClientRect(),
                  {
                    left: containerRect.left,
                    right: firstPinnedCell?.getBoundingClientRect().left ?? containerRect.right,
                  },
                  SEARCH_MATCH_SCROLL_CONTEXT
                )
              : container.scrollLeft;
            container.scrollTo({
              top: Math.max(0, targetScrollTop),
              left: targetScrollLeft,
              behavior: 'smooth',
            });
          });
        }
      },
      [currentSearchMatchId]
    );

    const expandedState = useMemo(() => {
      const baseExpanded = getInitialExpandedState(nodes, 1);

      const expandPathToNode = (nodes: CallTreeNode[], targetId: string): boolean => {
        for (const node of nodes) {
          if (node.id === targetId) {
            return true;
          }
          if (node.children && node.children.length > 0) {
            const foundInSubtree = expandPathToNode(node.children, targetId);
            if (foundInSubtree) {
              baseExpanded[node.id] = true;
              return true;
            }
          }
        }
        return false;
      };

      if (currentSearchMatchId) {
        expandPathToNode(nodes, currentSearchMatchId);
      }

      if (focusedNodeId && nodes.length > 0) {
        const rootNode = nodes[0];

        const isLabelSearch = focusedNodeId.startsWith('label:');
        const searchLabel = isLabelSearch ? focusedNodeId.substring(6) : undefined;

        if (rootNode.children && rootNode.children.length > 0) {
          baseExpanded[rootNode.id] = true;
        }

        const isRootTheFocusedNode = isLabelSearch ? rootNode.label === searchLabel : rootNode.id === focusedNodeId;

        if (!isRootTheFocusedNode && rootNode.children && rootNode.children.length > 0) {
          baseExpanded[rootNode.children[0].id] = true;
        }
      }

      if (callersNodeLabel && callersNode && nodes.length > 0) {
        expandPathToNode(nodes, callersNode.id);

        if (callersNode.children && callersNode.children.length > 0) {
          baseExpanded[callersNode.id] = true;
        }
      }

      return baseExpanded;
    }, [nodes, focusedNodeId, callersNodeLabel, callersNode, currentSearchMatchId]);

    const userExpandedRef = useRef<{ context: string; expanded: Record<string, boolean> } | undefined>(undefined);
    const expansionContext = `${focusedNodeId}\u0000${callersNodeLabel}\u0000${currentSearchMatchId}`;
    const expansionContextRef = useRef(expansionContext);
    expansionContextRef.current = expansionContext;

    const nodesById = useMemo(() => (progressive ? indexNodes(nodes) : undefined), [progressive, nodes]);

    const { initialExpanded, unresolvedExpansions } = useMemo(() => {
      if (!nodesById) {
        return { initialExpanded: expandedState, unresolvedExpansions: [] };
      }
      const initialExpanded: Record<string, boolean> = {};
      const unresolvedExpansions: string[] = [];
      const userExpanded =
        userExpandedRef.current?.context === expansionContext ? userExpandedRef.current.expanded : undefined;
      for (const [id, expanded] of Object.entries(userExpanded ?? expandedState)) {
        if (!expanded) {
          continue;
        }
        if (nodesById.get(id)?.unresolved) {
          unresolvedExpansions.push(id);
        } else {
          initialExpanded[id] = true;
        }
      }
      return { initialExpanded, unresolvedExpansions };
    }, [nodesById, expandedState, expansionContext]);

    const ACTIONS_WIDTH = 30;
    const COLOR_BAR_WIDTH = 200;
    const SELF_WIDTH = 150;
    const TOTAL_WIDTH = 150;
    const BASELINE_WIDTH = 100;
    const COMPARISON_WIDTH = 100;
    const DIFF_WIDTH = 100;
    const FUNCTION_MIN_WIDTH = 100;
    const FUNCTION_COMPACT_THRESHOLD = 550;

    const getFixedColumnsWidth = (isDiff: boolean, compactMode: boolean): number => {
      if (compactMode) {
        return isDiff ? ACTIONS_WIDTH + BASELINE_WIDTH + COMPARISON_WIDTH + DIFF_WIDTH : ACTIONS_WIDTH + TOTAL_WIDTH;
      }
      return isDiff
        ? ACTIONS_WIDTH + COLOR_BAR_WIDTH + BASELINE_WIDTH + COMPARISON_WIDTH + DIFF_WIDTH
        : ACTIONS_WIDTH + COLOR_BAR_WIDTH + SELF_WIDTH + TOTAL_WIDTH;
    };

    const isDiff = data.isDiffFlamegraph();

    const compactModeThreshold = getFixedColumnsWidth(isDiff, false) + FUNCTION_COMPACT_THRESHOLD;

    const getFunctionColumnWidth = (availableWidth: number, compactMode: boolean): number | undefined => {
      if (availableWidth <= 0) {
        return undefined;
      }
      const fixedWidth = getFixedColumnsWidth(isDiff, compactMode);
      return Math.max(availableWidth - fixedWidth, FUNCTION_MIN_WIDTH);
    };

    const commonColumns = useMemo<Array<Column<CallTreeNode>>>(() => {
      return [
        {
          Header: '',
          id: 'actions',
          Cell: ({ row }: { row: Row<CallTreeNode> }) => (
            <ActionsCell
              nodeId={row.original.id}
              label={row.original.label}
              itemIndexes={row.original.levelItem.itemIndexes}
              levelItem={row.original.levelItem}
              hasChildren={Boolean(row.original.children?.length)}
              depth={row.original.depth - depthOffset}
              parentId={row.original.parentId}
              onFocus={handleSetFocusMode}
              onShowCallers={handleSetCallersMode}
              onSearch={onSearch}
              focusedNodeId={focusedNodeId}
              callersNodeLabel={callersNodeLabel}
              isSearchMatch={searchNodes?.includes(row.original.id) ?? false}
              actionsCellClass={styles.actionsCell}
              getExtraContextMenuButtons={getExtraContextMenuButtons}
              data={data}
              viewMode={viewMode}
              paneView={paneView}
              search={search}
            />
          ),
          width: ACTIONS_WIDTH,
          minWidth: ACTIONS_WIDTH,
          disableSortBy: true,
        },
        {
          Header: 'Function',
          accessor: 'label',
          Cell: ({ row, value }: { row: Row<CallTreeNode>; value: string }) => (
            <FunctionCellWithExpander
              // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
              row={row as Row<CallTreeNode> & UseExpandedRowProps<CallTreeNode>}
              value={value}
              depth={row.original.depth - depthOffset}
              hasChildren={Boolean(row.original.children?.length)}
              onClick={handleRowClick}
              compact={isCompact}
            />
          ),
          minWidth: FUNCTION_MIN_WIDTH,
        },
      ];
    }, [
      callersNodeLabel,
      data,
      depthOffset,
      focusedNodeId,
      getExtraContextMenuButtons,
      handleSetCallersMode,
      handleRowClick,
      handleSetFocusMode,
      isCompact,
      onSearch,
      paneView,
      search,
      searchNodes,
      styles,
      viewMode,
    ]);

    const columns = useMemo<Array<Column<CallTreeNode>>>(() => {
      if (data.isDiffFlamegraph()) {
        const cols: Array<Column<CallTreeNode>> = [...commonColumns];

        if (!isCompact) {
          cols.push({
            Header: '',
            id: 'colorBar',
            Cell: ({ row }: { row: Row<CallTreeNode> }) => (
              <ColorBarCell
                node={row.original}
                data={data}
                colorScheme={ColorSchemeDiff.Default}
                theme={theme}
                focusedNode={focusedNode}
              />
            ),
            minWidth: COLOR_BAR_WIDTH,
            width: COLOR_BAR_WIDTH,
            disableSortBy: true,
          });
        }

        cols.push(
          {
            Header: 'Baseline',
            accessor: 'totalPercent',
            Cell: ({ value }: { value: number }) => `${value.toFixed(2)}%`,
            sortType: 'basic',
            width: BASELINE_WIDTH,
            minWidth: BASELINE_WIDTH,
          },
          {
            Header: 'Comparison',
            accessor: 'totalPercentRight',
            Cell: ({ value }: { value: number | undefined }) => (value !== undefined ? `${value.toFixed(2)}%` : '-'),
            sortType: 'basic',
            width: COMPARISON_WIDTH,
            minWidth: COMPARISON_WIDTH,
          },
          {
            Header: 'Diff %',
            accessor: 'diffPercent',
            Cell: ({ value }: { value: number | undefined }) => <DiffCell value={value} theme={theme} />,
            sortType: 'basic',
            width: DIFF_WIDTH,
            minWidth: DIFF_WIDTH,
          }
        );

        return cols;
      } else {
        const cols: Array<Column<CallTreeNode>> = [...commonColumns];

        if (!isCompact) {
          cols.push(
            {
              Header: '',
              id: 'colorBar',
              Cell: ({ row }: { row: Row<CallTreeNode> }) => (
                <ColorBarCell
                  node={row.original}
                  data={data}
                  colorScheme={ColorScheme.PackageBased}
                  theme={theme}
                  focusedNode={focusedNode}
                />
              ),
              minWidth: COLOR_BAR_WIDTH,
              width: COLOR_BAR_WIDTH,
              disableSortBy: true,
            },
            {
              Header: 'Self',
              accessor: 'self',
              Cell: ({ row }: { row: Row<CallTreeNode> }) => {
                const displaySelf = data.valueDisplayProcessor(row.original.self);
                const formattedValue = displaySelf.suffix ? displaySelf.text + displaySelf.suffix : displaySelf.text;
                return (
                  <div className={styles.valueCell}>
                    <span className={styles.valueNumber}>{formattedValue}</span>
                    <span className={styles.percentNumber}>{row.original.selfPercent.toFixed(2)}%</span>
                  </div>
                );
              },
              sortType: 'basic',
              minWidth: SELF_WIDTH,
              width: SELF_WIDTH,
            }
          );
        }

        cols.push({
          Header: 'Total',
          accessor: 'total',
          Cell: ({ row }: { row: Row<CallTreeNode> }) => {
            const displayValue = data.valueDisplayProcessor(row.original.total);
            const formattedValue = displayValue.suffix ? displayValue.text + displayValue.suffix : displayValue.text;
            return (
              <div className={styles.valueCell}>
                <span className={styles.valueNumber}>{formattedValue}</span>
                <span className={styles.percentNumber}>{row.original.totalPercent.toFixed(2)}%</span>
              </div>
            );
          },
          sortType: 'basic',
          minWidth: TOTAL_WIDTH,
          width: TOTAL_WIDTH,
        });

        return cols;
      }
    }, [commonColumns, data, isCompact, theme, styles, focusedNode]);

    // currentSearchMatchId is intentionally in the deps despite not being used in the body.
    // Creating a new array identity forces react-table (with autoResetExpanded: true) to
    // recalculate the expanded state from initialState, which includes the path to the
    // current search match.
    const tableNodes = useMemo(() => {
      return [...nodes];
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [nodes, currentSearchMatchId]);

    const tableInstance = useTable<CallTreeNode>(
      {
        columns,
        data: tableNodes,
        getSubRows: (row) => row.children || [],
        getRowId: (row) => row.id,
        initialState: {
          sortBy: [{ id: 'total', desc: true }],
          expanded: initialExpanded,
        },
        autoResetExpanded: true,
        autoResetSortBy: false,
        stateReducer: (newState, action) => {
          if (progressive && (action.type === 'toggleRowExpanded' || action.type === 'toggleAllRowsExpanded')) {
            userExpandedRef.current = { context: expansionContextRef.current, expanded: newState.expanded };
          }
          return newState;
        },
      },
      useSortBy,
      useExpanded
    );

    tableInstanceRef.current = tableInstance;

    const requestedExpansionsRef = useRef(new Set<string>());
    useEffect(() => {
      setPendingExpansions(new Set());
      failedExpansionsRef.current.clear();
      requestedExpansionsRef.current.clear();
      const loads = new AbortController();
      loadsRef.current = loads;
      return () => loads.abort();
    }, [expansionContext]);

    const focusToApply = useMemo(
      () => (focusedItemIndexes?.length ? findNodeIdByItemIndexes(allNodes, focusedItemIndexes) : undefined),
      [allNodes, focusedItemIndexes]
    );
    useEffect(() => {
      if (focusToApply && focusToApply !== focusedNodeId) {
        return;
      }
      const toLoad = [];
      for (const id of unresolvedExpansions) {
        const node = nodesById?.get(id);
        if (node && !requestedExpansionsRef.current.has(id) && !failedExpansionsRef.current.has(id)) {
          requestedExpansionsRef.current.add(id);
          toLoad.push(node);
        }
      }
      toLoad.sort((a, b) => a.depth - b.depth).forEach(loadChildren);
    }, [unresolvedExpansions, nodesById, loadChildren, focusToApply, focusedNodeId]);

    useEffect(() => {
      if (!pendingExpansions.size) {
        return;
      }
      const remaining = new Set(pendingExpansions);
      for (const id of pendingExpansions) {
        const node = nodesById?.get(id);
        if (!node || node.unresolved) {
          continue;
        }
        remaining.delete(id);
        for (const expandId of getExpansionChain(node)) {
          tableInstanceRef.current.toggleRowExpanded([expandId], true);
        }
      }
      if (remaining.size !== pendingExpansions.size) {
        setPendingExpansions(remaining);
      }
    }, [nodesById, pendingExpansions]);
    const { getTableProps, getTableBodyProps, headerGroups, rows, prepareRow } = tableInstance;

    return (
      <div className={styles.container} data-testid="callTree">
        <div className={styles.toolbar}>
          <div className={styles.toolbarLeft}>
            {searchQuery && (
              <div className={styles.searchContainer}>
                {searchNodes.length > 0 && (
                  <div className={styles.searchNavigation}>
                    <span className={styles.searchCounter}>
                      {currentMatchIndex + 1} of {searchNodes.length}
                      {searchNodes.length >= 50 && '+'}
                    </span>
                    <Button
                      icon="angle-up"
                      fill="text"
                      size="sm"
                      onClick={navigateToPrevMatch}
                      tooltip="Previous match"
                      aria-label="Previous match"
                    />
                    <Button
                      icon="angle-down"
                      fill="text"
                      size="sm"
                      onClick={navigateToNextMatch}
                      tooltip="Next match"
                      aria-label="Next match"
                    />
                  </div>
                )}
                {searchQuery && searchNodes.length === 0 && !searchError && (
                  <span className={styles.searchNoResults}>No matches found</span>
                )}
                {searchError && <span className={styles.searchError}>{searchError}</span>}
              </div>
            )}

            {focusedNode && (
              <Tooltip content={focusedNode.label} placement="top">
                <div className={styles.focusedItem}>
                  <Icon size="sm" name="compress-arrows" />
                  <span className={styles.focusedItemLabel}>
                    {focusedNode.label.substring(focusedNode.label.lastIndexOf('/') + 1)}
                  </span>
                  <IconButton
                    className={styles.modePillCloseButton}
                    name="times"
                    size="sm"
                    onClick={() => handleSetFocusMode(undefined)}
                    tooltip="Clear callees view"
                    aria-label="Clear callees view"
                  />
                </div>
              </Tooltip>
            )}

            {callersNode && (
              <Tooltip content={callersNodeLabel || ''} placement="top">
                <div className={styles.callersItem}>
                  <Icon size="sm" name="expand-arrows-alt" />
                  <span className={styles.callersItemLabel}>
                    {(callersNodeLabel || '').substring((callersNodeLabel || '').lastIndexOf('/') + 1)}
                  </span>
                  <IconButton
                    className={styles.modePillCloseButton}
                    name="times"
                    size="sm"
                    onClick={() => handleSetCallersMode(undefined)}
                    tooltip="Clear callers view"
                    aria-label="Clear callers view"
                  />
                </div>
              </Tooltip>
            )}
          </div>
        </div>

        <div style={{ flex: 1, minHeight: 0, overflow: 'hidden' }}>
          <AutoSizer>
            {({ width, height }) => (
              <CallTreeTable
                width={width}
                height={height}
                compactModeThreshold={compactModeThreshold}
                isCompact={isCompact}
                setIsCompact={setIsCompact}
                getFunctionColumnWidth={getFunctionColumnWidth}
                getTableProps={getTableProps}
                getTableBodyProps={getTableBodyProps}
                headerGroups={headerGroups}
                rows={rows}
                prepareRow={prepareRow}
                currentSearchMatchId={currentSearchMatchId}
                searchMatchRowRef={searchMatchRowRef}
                scrollContainerRef={scrollContainerRef}
                focusedNodeId={focusedNodeId}
                callersNodeLabel={callersNodeLabel}
                onRowClick={handleRowClick}
              />
            )}
          </AutoSizer>
        </div>
      </div>
    );
  }
);

FlameGraphCallTreeContainer.displayName = 'FlameGraphCallTreeContainer';

function findNodeIdByItemIndexes(nodes: CallTreeNode[], itemIndexes: number[]): string | undefined {
  for (const node of nodes) {
    const indexes = node.levelItem.itemIndexes;
    if (indexes.length === itemIndexes.length && indexes.every((value, i) => value === itemIndexes[i])) {
      return node.id;
    }
    if (node.children) {
      const found = findNodeIdByItemIndexes(node.children, itemIndexes);
      if (found) {
        return found;
      }
    }
  }
  return undefined;
}

function indexNodes(nodes: CallTreeNode[]): Map<string, CallTreeNode> {
  const byId = new Map<string, CallTreeNode>();
  const stack = [...nodes];
  while (stack.length) {
    const node = stack.pop()!;
    byId.set(node.id, node);
    if (node.children) {
      stack.push(...node.children);
    }
  }
  return byId;
}

function getExpansionChain(node: CallTreeNode): string[] {
  const ids = [node.id];
  let current = node;
  while (current.children?.length === 1 && !current.children[0].unresolved) {
    current = current.children[0];
    ids.push(current.id);
  }
  return ids;
}

export default FlameGraphCallTreeContainer;

function getStyles(theme: GrafanaTheme2) {
  return {
    container: css({
      width: '100%',
      height: '100%',
      backgroundColor: theme.colors.background.primary,
      borderStartStartRadius: theme.shape.radius.default,
      borderStartEndRadius: theme.shape.radius.default,
      display: 'flex',
      flexDirection: 'column',
    }),
    toolbar: css({
      display: 'flex',
      alignItems: 'center',
      paddingTop: theme.spacing(1),
      paddingBottom: theme.spacing(1),
      gap: theme.spacing(1),
      flexWrap: 'wrap',
      borderBottom: `1px solid ${theme.colors.border.weak}`,
      '&:not(:has(> :not(:empty)))': {
        display: 'none',
      },
    }),
    toolbarLeft: css({
      display: 'flex',
      alignItems: 'center',
      gap: theme.spacing(1),
    }),
    searchContainer: css({
      display: 'flex',
      alignItems: 'center',
      gap: theme.spacing(1),
      flexWrap: 'wrap',
    }),
    searchNavigation: css({
      display: 'flex',
      alignItems: 'center',
      gap: theme.spacing(0.5),
      padding: `0 ${theme.spacing(1)}`,
    }),
    searchCounter: css({
      fontSize: theme.typography.bodySmall.fontSize,
      color: theme.colors.text.secondary,
      whiteSpace: 'nowrap',
    }),
    searchNoResults: css({
      fontSize: theme.typography.bodySmall.fontSize,
      color: theme.colors.text.secondary,
      fontStyle: 'italic',
    }),
    searchError: css({
      fontSize: theme.typography.bodySmall.fontSize,
      color: theme.colors.error.text,
    }),
    actionsCell: css({
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'center',
      height: '20px',
    }),
    valueCell: css({
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'space-between',
      gap: '8px',
      fontVariantNumeric: 'tabular-nums',
      height: '20px',
    }),
    valueNumber: css({
      flex: '1 1 auto',
      textAlign: 'right',
      whiteSpace: 'nowrap',
      minWidth: '60px',
    }),
    percentNumber: css({
      flex: '0 0 60px',
      width: '60px',
      textAlign: 'right',
      color: theme.colors.text.secondary,
      whiteSpace: 'nowrap',
    }),
    focusedItem: css({
      display: 'inline-flex',
      alignItems: 'center',
      background: theme.colors.background.secondary,
      borderRadius: theme.shape.radius.sm,
      padding: theme.spacing(0.5, 1),
      fontSize: theme.typography.bodySmall.fontSize,
      fontWeight: theme.typography.fontWeightMedium,
      lineHeight: theme.typography.bodySmall.lineHeight,
      color: theme.colors.text.secondary,
    }),
    focusedItemLabel: css({
      maxWidth: '200px',
      overflow: 'hidden',
      textOverflow: 'ellipsis',
      whiteSpace: 'nowrap',
      marginLeft: theme.spacing(0.5),
    }),
    callersItem: css({
      display: 'inline-flex',
      alignItems: 'center',
      background: theme.colors.background.secondary,
      borderRadius: theme.shape.radius.sm,
      padding: theme.spacing(0.5, 1),
      fontSize: theme.typography.bodySmall.fontSize,
      fontWeight: theme.typography.fontWeightMedium,
      lineHeight: theme.typography.bodySmall.lineHeight,
      color: theme.colors.text.secondary,
    }),
    callersItemLabel: css({
      maxWidth: '200px',
      overflow: 'hidden',
      textOverflow: 'ellipsis',
      whiteSpace: 'nowrap',
      marginLeft: theme.spacing(0.5),
    }),
    modePillCloseButton: css({
      verticalAlign: 'text-bottom',
      margin: theme.spacing(0, 0.5),
    }),
  };
}
