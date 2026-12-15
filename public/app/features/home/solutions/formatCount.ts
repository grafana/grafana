import { formattedValueToString, getValueFormat } from '@grafana/data';

const short = getValueFormat('short');

/** A count as a card shows it: shortened with a unit suffix once it is long, e.g. "4.2 K". */
export function formatCount(count: number): string {
  return formattedValueToString(short(count));
}
