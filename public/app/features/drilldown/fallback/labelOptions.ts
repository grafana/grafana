import { type ComboboxOption } from '@grafana/ui';

import { type Signal } from '../datasources/dataSources';

import { SERVICE_LABELS } from './labelMap';

/** The most label names listed while the user types. A data source can hold thousands. */
export const MAX_LABEL_OPTIONS = 100;

/**
 * The labels a picker offers for a signal. With no text it offers the labels that can hold a service name, those the data
 * source has first, and says of the others that the data source does not have them. With text it offers the data
 * source's own label names that contain it, the candidates first, so a label the table does not know can be found.
 * Without the data source's names, which could not be read, it offers the candidates that contain the text. The user can
 * still type any label.
 *
 * `absent` is the description of a candidate that the data source does not hold.
 */
export function labelOptions(
  signal: Signal,
  names: readonly string[] | undefined,
  input: string,
  absent: string
): Array<ComboboxOption<string>> {
  const needle = input.trim().toLowerCase();
  const matches = (name: string) => needle === '' || name.toLowerCase().includes(needle);
  const candidates = SERVICE_LABELS[signal].filter(matches);

  if (names === undefined) {
    return candidates.map((value) => ({ value }));
  }

  const held = new Set(names);
  const present = candidates.filter((value) => held.has(value)).map((value) => ({ value }));
  const missing = candidates.filter((value) => !held.has(value)).map((value) => ({ value, description: absent }));
  const others =
    needle === ''
      ? []
      : names
          .filter((name) => matches(name) && !candidates.includes(name))
          .slice(0, MAX_LABEL_OPTIONS)
          .map((value) => ({ value }));

  return [...present, ...others, ...missing];
}
