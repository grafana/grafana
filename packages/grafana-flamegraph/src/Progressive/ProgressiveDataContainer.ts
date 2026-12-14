import { type DataFrame, type Field, FieldType, type GrafanaTheme2 } from '@grafana/data';

import {
  type CollapseConfig,
  CollapsedMap,
  CollapsedMapBuilder,
  FlameGraphDataContainer,
  type LevelItem,
  type Options,
} from '../FlameGraph/dataTransform';

import { type FunctionChain, type NodeRef, type ProgressiveModel, type TreeKind } from './ProgressiveModel';
import { TRUNCATED_LABEL, type TreeNode } from './tree';
import { type FunctionsResponse } from './types';

type RowTree = { tree: TreeKind; chain?: FunctionChain };

class RowsBuilder {
  labels: string[] = [];
  levels: number[] = [];
  values: number[] = [];
  selfs: number[] = [];
  valuesRight: number[] = [];
  selfsRight: number[] = [];
  nodes: Array<TreeNode | undefined> = [];
  markerOf: Array<TreeNode | undefined> = [];
  unresolved: boolean[] = [];
  trees: RowTree[] = [];
  items: LevelItem[] = [];

  constructor(private isDiff: boolean) {}

  appendTree(root: TreeNode, rowTree: RowTree): LevelItem[][] {
    const levels: LevelItem[][] = [];
    const stack: Array<{ node: TreeNode | undefined; markerOf?: TreeNode; parent?: LevelItem; start: number }> = [
      { node: root, start: 0 },
    ];

    while (stack.length) {
      const { node, markerOf, parent, start } = stack.pop()!;
      const level = parent ? parent.level + 1 : 0;
      const row = this.labels.length;

      let left: number;
      let right: number;
      let selfLeft: number;
      let selfRight: number;
      if (node) {
        left = node.total;
        right = node.totalRight;
        selfLeft = node.self;
        selfRight = node.selfRight;
      } else {
        [left, right] = markerOf!.remainder();
        selfLeft = left;
        selfRight = right;
      }

      this.labels.push(node ? node.name : TRUNCATED_LABEL);
      this.levels.push(level);
      this.values.push(left);
      this.selfs.push(selfLeft);
      this.valuesRight.push(right);
      this.selfsRight.push(selfRight);
      this.nodes.push(node);
      this.markerOf.push(markerOf);
      this.unresolved.push(Boolean(node?.hasUnresolvedChildren()));
      this.trees.push(rowTree);

      const item: LevelItem = {
        start,
        value: this.isDiff ? left + right : left,
        valueRight: this.isDiff ? right : undefined,
        itemIndexes: [row],
        children: [],
        parents: parent ? [parent] : undefined,
        level,
      };
      this.items.push(item);
      parent?.children.push(item);
      (levels[level] ??= []).push(item);

      if (!node) {
        continue;
      }

      const entries: Array<{ node: TreeNode | undefined; markerOf?: TreeNode; parent: LevelItem; start: number }> = [];
      let offset = start;
      for (const child of node.children) {
        entries.push({ node: child, parent: item, start: offset });
        offset += this.isDiff ? child.total + child.totalRight : child.total;
      }
      if (!node.covered) {
        const [remainderLeft, remainderRight] = node.remainder();
        if (remainderLeft > 0 || remainderRight > 0) {
          entries.push({ node: undefined, markerOf: node, parent: item, start: offset });
        }
      }
      for (let i = entries.length - 1; i >= 0; i--) {
        stack.push(entries[i]);
      }
    }

    return levels;
  }
}

export class ProgressiveDataContainer extends FlameGraphDataContainer {
  readonly model: ProgressiveModel;
  readonly revision: number;
  readonly theme: GrafanaTheme2;

  private rows: RowsBuilder;
  private mainLevels: LevelItem[][];
  private mainLabels: Record<string, LevelItem[]>;
  private chainLevels = new Map<string, [LevelItem[][], LevelItem[][]]>();
  private labels: string[];
  private collapsed: CollapsedMap | undefined;
  private nodeRows: Int32Array | undefined;
  private markerRows: Int32Array | undefined;

  static build(model: ProgressiveModel, options: Options, theme: GrafanaTheme2) {
    const rows = new RowsBuilder(model.isDiff);
    const mainLevels = rows.appendTree(model.root, { tree: 'root' });
    const mainLength = rows.labels.length;

    const chainLevels = new Map<string, [LevelItem[][], LevelItem[][]]>();
    for (const chain of model.getChains()) {
      if (chain.status !== 'ready' || chain.empty) {
        continue;
      }
      const callees = rows.appendTree(chain.callees, { tree: 'callees', chain });
      const callers = invertLevels(rows.appendTree(chain.callers, { tree: 'callers', chain }));
      chainLevels.set(chain.name, [callers, callees]);
    }

    const frame = buildFrame(model, rows, mainLength);
    return new ProgressiveDataContainer(frame, options, theme, model, rows, mainLevels, chainLevels);
  }

  private constructor(
    frame: DataFrame,
    options: Options,
    theme: GrafanaTheme2,
    model: ProgressiveModel,
    rows: RowsBuilder,
    mainLevels: LevelItem[][],
    chainLevels: Map<string, [LevelItem[][], LevelItem[][]]>
  ) {
    super(frame, options, theme);
    this.model = model;
    this.revision = model.revision;
    this.theme = theme;
    this.rows = rows;
    this.mainLevels = mainLevels;
    this.chainLevels = chainLevels;

    this.mainLabels = Object.create(null);
    const labels = new Set<string>();
    for (let row = 0; row < rows.labels.length; row++) {
      if (!rows.nodes[row]) {
        continue;
      }
      const label = rows.labels[row];
      labels.add(label);
      if (row < frame.length) {
        (this.mainLabels[label] ??= []).push(rows.items[row]);
      }
    }
    for (const table of Object.values(model.getFunctions() ?? {})) {
      for (const f of table?.functions ?? []) {
        labels.add(f.name);
      }
    }
    this.labels = [...labels];
  }

  isRevisionOf(other: FlameGraphDataContainer | undefined): other is ProgressiveDataContainer {
    return other instanceof ProgressiveDataContainer && other.model === this.model;
  }

  getLevels() {
    return this.mainLevels;
  }

  getNodesWithLabel(label: string) {
    return this.mainLabels[label];
  }

  getUniqueLabels() {
    return this.labels;
  }

  getCollapsedMap() {
    if (!this.collapsed) {
      const builder = new CollapsedMapBuilder(this.options.collapsingThreshold);
      if (this.options.collapsing) {
        for (let row = 1; row < this.data.length; row++) {
          const item = this.rows.items[row];
          if (this.rows.nodes[row] && item.parents) {
            builder.addItem(item, item.parents[0]);
          }
        }
      }
      this.collapsed = builder.getCollapsedMap();
    }
    return this.collapsed;
  }

  getSandwichLevels(label: string): [LevelItem[][], LevelItem[][]] {
    return this.getLoadedSandwichLevels(label) ?? super.getSandwichLevels(label);
  }

  getLoadedSandwichLevels(label: string): [LevelItem[][], LevelItem[][]] | undefined {
    const chain = this.model.getChain(label);
    if (chain?.status !== 'ready') {
      return undefined;
    }
    return this.chainLevels.get(label) ?? [[], []];
  }

  getFunctionTable(): FunctionsResponse | undefined {
    return this.model.getFunctions();
  }

  functionsPending(): boolean {
    return this.model.functionsPending();
  }

  isUnresolvedRow(index: number) {
    return index < this.rows.nodes.length && !this.rows.nodes[index];
  }

  hasUnresolvedChildren(index: number) {
    return Boolean(this.rows.unresolved[index]);
  }

  getKey(index: number): string | undefined {
    const node = this.rows.nodes[index];
    if (node) {
      return `n${node.id}`;
    }
    const markerOf = this.rows.markerOf[index];
    return markerOf ? `m${markerOf.id}` : undefined;
  }

  getIndex(key: string): number | undefined {
    const id = Number(key.slice(1));
    switch (key[0]) {
      case 'n':
        return this.nodeRow(id);
      case 'm':
        return this.markerRow(id);
    }
    return undefined;
  }

  getItem(index: number): LevelItem | undefined {
    return this.rows.items[index];
  }

  findItem(previous: ProgressiveDataContainer, item: LevelItem): LevelItem | undefined {
    const found = this.findRow(previous, item.itemIndexes[0]);
    return found === undefined ? undefined : this.rows.items[found];
  }

  private findRow(previous: ProgressiveDataContainer, index: number): number | undefined {
    const found = this.sameRow(previous, index);
    const markerOf = previous.rows.markerOf[index];
    return found === undefined && markerOf ? this.nodeRow(markerOf.id) : found;
  }

  private sameRow(other: ProgressiveDataContainer, index: number): number | undefined {
    const node = other.rows.nodes[index];
    if (node) {
      return this.nodeRow(node.id);
    }
    const markerOf = other.rows.markerOf[index];
    return markerOf ? this.markerRow(markerOf.id) : undefined;
  }

  private nodeRow(id: number): number | undefined {
    this.indexRows();
    const row = this.nodeRows![id];
    return row ? row - 1 : undefined;
  }

  private markerRow(id: number): number | undefined {
    this.indexRows();
    const row = this.markerRows![id];
    return row ? row - 1 : undefined;
  }

  private indexRows() {
    if (this.nodeRows) {
      return;
    }
    const { nodes, markerOf } = this.rows;
    let maxId = 0;
    for (let row = 0; row < nodes.length; row++) {
      maxId = Math.max(maxId, nodes[row]?.id ?? markerOf[row]!.id);
    }
    this.nodeRows = new Int32Array(maxId + 1);
    this.markerRows = new Int32Array(maxId + 1);
    for (let row = 0; row < nodes.length; row++) {
      const node = nodes[row];
      if (node) {
        this.nodeRows[node.id] = row + 1;
      } else {
        this.markerRows[markerOf[row]!.id] = row + 1;
      }
    }
  }

  getTreeTotal(item: LevelItem): number {
    const rowTree = this.rows.trees[item.itemIndexes[0]];
    if (rowTree?.chain) {
      const callees = this.chainLevels.get(rowTree.chain.name)?.[1];
      return callees?.[0]?.[0]?.value ?? 0;
    }
    return this.mainLevels[0]?.[0]?.value ?? 0;
  }

  carryCollapsedState(previous: ProgressiveDataContainer, previousMap: CollapsedMap): CollapsedMap {
    const current = this.getCollapsedMap();
    const map = new Map<LevelItem, CollapseConfig>();
    const done = new Set<CollapseConfig>();
    for (const config of current.values()) {
      if (done.has(config)) {
        continue;
      }
      done.add(config);
      const first = config.items[0];
      const previousIndex = previous.sameRow(this, first.itemIndexes[0]);
      const previousItem = previousIndex === undefined ? undefined : previous.getItem(previousIndex);
      const previousConfig = previousItem ? previousMap.get(previousItem) : undefined;
      const next = previousConfig ? { ...config, collapsed: previousConfig.collapsed } : config;
      for (const item of config.items) {
        map.set(item, next);
      }
    }
    return new CollapsedMap(map);
  }

  reportUnresolved(viewKey: string, rows: Array<{ index: number; weight: number }>) {
    const items = [];
    for (const { index, weight } of rows) {
      const ref = this.getRef(index);
      if (ref) {
        items.push({ ...ref, weight });
      }
    }
    this.model.setDemand(viewKey, items);
  }

  loadChildren(index: number, signal?: AbortSignal): Promise<boolean> {
    const ref = this.getRef(index);
    return ref ? this.model.load(ref, signal) : Promise.resolve(false);
  }

  retry(index: number) {
    const ref = this.getRef(index);
    if (ref) {
      this.model.retry(ref);
    }
  }

  private getRef(index: number): NodeRef | undefined {
    const node = this.rows.nodes[index] ?? this.rows.markerOf[index];
    const rowTree = this.rows.trees[index];
    return node && rowTree ? { node, tree: rowTree.tree, chain: rowTree.chain } : undefined;
  }
}

export function findClosestItem(
  previous: FlameGraphDataContainer,
  item: LevelItem,
  current: FlameGraphDataContainer
): LevelItem | undefined {
  const path: string[] = [];
  let node = item;
  while (node.parents?.length) {
    path.push(previous.getLabel(node.itemIndexes[0]));
    node = node.parents[0];
  }
  if (node !== previous.getLevels()[0]?.[0]) {
    return undefined;
  }

  let found = current.getLevels()[0]?.[0];
  for (let i = path.length - 1; found && i >= 0; i--) {
    const child = found.children.find((c) => current.getLabel(c.itemIndexes[0]) === path[i]);
    if (!child) {
      break;
    }
    found = child;
  }
  return found;
}

function invertLevels(levels: LevelItem[][]): LevelItem[][] {
  const last = levels.length - 1;
  for (const level of levels) {
    for (const item of level) {
      const callers = item.children;
      item.children = item.parents ?? [];
      item.parents = callers;
      item.level = last - item.level;
    }
  }
  return levels.reverse();
}

function buildFrame(model: ProgressiveModel, rows: RowsBuilder, length: number): DataFrame {
  const seed = model.seed;
  const fields: Field[] = [
    { name: 'label', type: FieldType.string, config: {}, values: rows.labels },
    { name: 'level', type: FieldType.number, config: {}, values: rows.levels },
    { name: 'value', type: FieldType.number, config: seed.valueField.config, values: rows.values },
    { name: 'self', type: FieldType.number, config: seed.selfField.config, values: rows.selfs },
  ];
  if (model.isDiff) {
    fields.push(
      {
        name: 'valueRight',
        type: FieldType.number,
        config: seed.valueRightField?.config ?? seed.valueField.config,
        values: rows.valuesRight,
      },
      {
        name: 'selfRight',
        type: FieldType.number,
        config: seed.selfRightField?.config ?? seed.selfField.config,
        values: rows.selfsRight,
      }
    );
  }
  return { name: model.data.name, refId: model.data.refId, meta: model.data.meta, fields, length };
}
