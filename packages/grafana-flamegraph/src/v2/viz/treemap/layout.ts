import { type LevelItem } from '../../../FlameGraph/dataTransform';

export interface Rect {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface TreeMapCell {
  item: LevelItem;
  rect: Rect;
  // Depth below the drill root (0 = the drill root itself).
  depth: number;
  // Whether this cell's children were laid out as nested cells (so it is not itself painted as a leaf tile).
  subdivided: boolean;
  // Whether the item has children at all (drillable even when not subdivided here).
  hasChildren: boolean;
}

export interface TreeMapLayoutOptions {
  // Stop subdividing once a cell's smaller side is below this (keeps tiles readable; drill in for more).
  minSubdivideSize: number;
  // Safety cap on nesting depth.
  maxDepth: number;
}

/**
 * Lay out a node's subtree as a nested squarified treemap. Cells are produced parent-first; a renderer paints only
 * the leaves (cells with `subdivided === false`), so the result is a clean mosaic with structure implied by
 * clustering rather than drawn frames.
 */
export function layoutTreemap(root: LevelItem, rect: Rect, options: TreeMapLayoutOptions): TreeMapCell[] {
  const cells: TreeMapCell[] = [];
  layoutNode(root, rect, 0, options, cells);
  return cells;
}

function layoutNode(
  item: LevelItem,
  rect: Rect,
  depth: number,
  options: TreeMapLayoutOptions,
  out: TreeMapCell[]
): void {
  const hasChildren = item.children.length > 0;
  const subdivided =
    hasChildren && depth < options.maxDepth && Math.min(rect.width, rect.height) >= options.minSubdivideSize;

  out.push({ item, rect, depth, subdivided, hasChildren });

  if (!subdivided) {
    return;
  }

  for (const child of squarify(item.children, rect)) {
    layoutNode(child.item, child.rect, depth + 1, options, out);
  }
}

interface SquarifyItem {
  item: LevelItem;
  area: number;
}

/**
 * Squarified row packing (Bruls, Huizing, van Wijk): lay children into rows along the rectangle's shorter side,
 * breaking a row when adding the next child would worsen the worst aspect ratio, so cells stay close to square.
 */
export function squarify(children: LevelItem[], rect: Rect): Array<{ item: LevelItem; rect: Rect }> {
  const out: Array<{ item: LevelItem; rect: Rect }> = [];
  const total = children.reduce((sum, c) => sum + c.value, 0);
  if (total <= 0 || rect.width <= 0 || rect.height <= 0) {
    return out;
  }

  const areaPerValue = (rect.width * rect.height) / total;
  const items: SquarifyItem[] = children
    .map((item) => ({ item, area: item.value * areaPerValue }))
    .filter((i) => i.area > 0)
    .sort((a, b) => b.area - a.area);

  let free: Rect = { ...rect };
  let row: SquarifyItem[] = [];
  let i = 0;

  while (i < items.length) {
    const side = Math.min(free.width, free.height);
    const next = items[i];
    const currentWorst = row.length ? worstAspectRatio(row, side) : Infinity;
    if (worstAspectRatio([...row, next], side) <= currentWorst) {
      row.push(next);
      i++;
    } else {
      free = placeRow(row, free, out);
      row = [];
    }
  }
  if (row.length) {
    placeRow(row, free, out);
  }

  return out;
}

function worstAspectRatio(row: SquarifyItem[], side: number): number {
  let sum = 0;
  let max = 0;
  let min = Infinity;
  for (const r of row) {
    sum += r.area;
    max = Math.max(max, r.area);
    min = Math.min(min, r.area);
  }
  const sum2 = sum * sum;
  const side2 = side * side;
  return Math.max((side2 * max) / sum2, sum2 / (side2 * min));
}

function placeRow(row: SquarifyItem[], free: Rect, out: Array<{ item: LevelItem; rect: Rect }>): Rect {
  const rowArea = row.reduce((sum, r) => sum + r.area, 0);

  if (free.width >= free.height) {
    const colWidth = rowArea / free.height;
    let y = free.y;
    for (const r of row) {
      const cellHeight = r.area / colWidth;
      out.push({ item: r.item, rect: { x: free.x, y, width: colWidth, height: cellHeight } });
      y += cellHeight;
    }
    return { x: free.x + colWidth, y: free.y, width: free.width - colWidth, height: free.height };
  }

  const rowHeight = rowArea / free.width;
  let x = free.x;
  for (const r of row) {
    const cellWidth = r.area / rowHeight;
    out.push({ item: r.item, rect: { x, y: free.y, width: cellWidth, height: rowHeight } });
    x += cellWidth;
  }
  return { x: free.x, y: free.y + rowHeight, width: free.width, height: free.height - rowHeight };
}
