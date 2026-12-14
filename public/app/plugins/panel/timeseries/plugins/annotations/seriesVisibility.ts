import { type DataFrame, type Field } from '@grafana/data';

/** tag -> label name it can stand for -> whether any series with that label value is visible */
type TagIndex = Map<string, Map<string, boolean>>;

/**
 * Drops annotations that only refer to series hidden from the visualization. An annotation refers to a series
 * when one of its tags is a label value of that series, written as `value`, `name:value` or `name=value`.
 * Annotations that refer to no series, such as deployment markers, are always kept.
 */
export function filterAnnotationsBySeriesVisibility(
  annotations: DataFrame[] | undefined,
  series: DataFrame[] | null | undefined
): DataFrame[] | undefined {
  const fields = series?.flatMap((frame) => frame.fields) ?? [];

  if (!annotations || !fields.some(isHidden)) {
    return annotations;
  }

  const tagIndex = indexLabelsByTag(fields);

  return annotations.map((frame) => {
    // exemplars are filtered by their own plugin, and xymark annotations are not tied to series
    const tags = frame.name === 'exemplar' || frame.name === 'xymark' ? undefined : getTags(frame);

    if (!tags) {
      return frame;
    }

    const keep: number[] = [];

    for (let row = 0; row < frame.length; row++) {
      if (!refersOnlyToHiddenSeries(tags[row], tagIndex)) {
        keep.push(row);
      }
    }

    return keep.length === frame.length ? frame : pickRows(frame, keep);
  });
}

const isHidden = (field: Field) => field.config.custom?.hideFrom?.viz === true;

const getTags = (frame: DataFrame): unknown[] | undefined =>
  frame.fields.find((field) => field.name === 'tags')?.values;

function indexLabelsByTag(fields: Field[]): TagIndex {
  const index: TagIndex = new Map();

  for (const field of fields) {
    for (const [name, value] of Object.entries(field.labels ?? {})) {
      for (const tag of [value, `${name}:${value}`, `${name}=${value}`]) {
        const names = index.get(tag) ?? new Map<string, boolean>();
        names.set(name, names.get(name) === true || !isHidden(field));
        index.set(tag, names);
      }
    }
  }

  return index;
}

// Checked per label name, so that a tag matching a label shared by every series (such as an environment)
// does not keep the annotation of a hidden series on screen.
function refersOnlyToHiddenSeries(tags: unknown, index: TagIndex): boolean {
  // data sources do not guarantee the shape of the tags field
  if (!Array.isArray(tags)) {
    return false;
  }

  const visibleByName = new Map<string, boolean>();

  for (const tag of tags) {
    for (const [name, visible] of index.get(tag) ?? []) {
      visibleByName.set(name, visibleByName.get(name) === true || visible);
    }
  }

  return [...visibleByName.values()].includes(false);
}

function pickRows(frame: DataFrame, rows: number[]): DataFrame {
  return {
    ...frame,
    length: rows.length,
    fields: frame.fields.map((field) => {
      const { getLinks } = field;

      return {
        ...field,
        values: rows.map((row) => field.values[row]),
        // link suppliers index into the unfiltered frame
        getLinks:
          getLinks &&
          ((config) =>
            getLinks({
              ...config,
              valueRowIndex: config.valueRowIndex === undefined ? undefined : rows[config.valueRowIndex],
            })),
      };
    }),
  };
}
