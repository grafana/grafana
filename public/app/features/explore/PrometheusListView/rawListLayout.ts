const rawListItemColumnWidth = '80px';
const RAW_LIST_ITEM_SINGLE_VALUE_COLUMN_WIDTH = '128px';
export const rawListPaddingToHoldSpaceForCopyIcon = '25px';

export const getRawListItemColumnWidth = (totalNumberOfValues: number): string =>
  totalNumberOfValues === 1 ? RAW_LIST_ITEM_SINGLE_VALUE_COLUMN_WIDTH : rawListItemColumnWidth;
