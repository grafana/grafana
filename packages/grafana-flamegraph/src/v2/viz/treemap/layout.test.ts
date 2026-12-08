import { type LevelItem } from '../../../FlameGraph/dataTransform';

import { type Rect, layoutTreemap, squarify } from './layout';

function node(value: number, children: LevelItem[] = []): LevelItem {
  return { start: 0, value, itemIndexes: [0], children, level: 0 };
}

const RECT: Rect = { x: 0, y: 0, width: 600, height: 400 };

function within(rect: Rect, outer: Rect): boolean {
  return (
    rect.x >= outer.x - 0.01 &&
    rect.y >= outer.y - 0.01 &&
    rect.x + rect.width <= outer.x + outer.width + 0.01 &&
    rect.y + rect.height <= outer.y + outer.height + 0.01
  );
}

describe('squarify', () => {
  it('fills the rectangle with areas proportional to value', () => {
    const cells = squarify([node(50), node(30), node(20)], RECT);

    expect(cells).toHaveLength(3);

    const rectArea = RECT.width * RECT.height;
    const totalCellArea = cells.reduce((s, c) => s + c.rect.width * c.rect.height, 0);
    expect(totalCellArea).toBeCloseTo(rectArea, 0);

    for (const c of cells) {
      expect(within(c.rect, RECT)).toBe(true);
    }

    const area = (v: number) => {
      const c = cells.find((cell) => cell.item.value === v)!;
      return c.rect.width * c.rect.height;
    };
    expect(area(50) / area(20)).toBeCloseTo(2.5, 1);
  });

  it('returns nothing for empty or zero-value input', () => {
    expect(squarify([], RECT)).toHaveLength(0);
    expect(squarify([node(0), node(0)], RECT)).toHaveLength(0);
  });
});

describe('layoutTreemap', () => {
  const options = { minSubdivideSize: 50, maxDepth: 3 };

  it('emits the root first, then subdivides large children within bounds', () => {
    const root = node(100, [node(70, [node(40), node(30)]), node(30)]);
    const cells = layoutTreemap(root, RECT, options);

    expect(cells[0].item).toBe(root);
    expect(cells[0].depth).toBe(0);
    expect(cells[0].subdivided).toBe(true);

    const big = cells.find((c) => c.depth === 1 && c.item.value === 70)!;
    expect(big.subdivided).toBe(true);
    expect(cells.some((c) => c.depth === 2 && c.item.value === 40)).toBe(true);

    for (const c of cells) {
      expect(within(c.rect, RECT)).toBe(true);
    }
  });

  it('stops subdividing past maxDepth', () => {
    const deep = node(100, [node(100, [node(100, [node(100, [node(100)])])])]);
    const cells = layoutTreemap(deep, RECT, { ...options, minSubdivideSize: 1 });
    expect(Math.max(...cells.map((c) => c.depth))).toBe(options.maxDepth);
  });

  it('does not subdivide cells below the minimum size', () => {
    const root = node(100, [node(1), node(1), node(98, [node(98)])]);
    const cells = layoutTreemap(root, { x: 0, y: 0, width: 80, height: 80 }, { ...options, minSubdivideSize: 50 });
    const tiny = cells.filter((c) => c.depth === 1 && c.item.value === 1);
    expect(tiny.every((c) => !c.subdivided)).toBe(true);
  });
});
