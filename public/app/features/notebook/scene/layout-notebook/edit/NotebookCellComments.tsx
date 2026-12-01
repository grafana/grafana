import { type NotebookCellItem } from '../NotebookCellItem';

import { NotebookCommentButton } from './NotebookCommentButton';

interface Props {
  cell: NotebookCellItem;
  onActiveChange?: (active: boolean) => void;
}

/**
 * Where a notebook puts the comment button: the right gutter beside each cell. The button itself is the
 * notebook's own (NotebookCommentButton); the provider and the box come from the shared comments UI.
 * Comments anchor to the cell's element name, the key it is stored under in the notebook's `elements`: a
 * client mints it when the cell is created and never reuses it, so a cell can be commented on before it
 * has been saved.
 */
export function NotebookCellComments({ cell, onActiveChange }: Props) {
  const { elementName } = cell.useState();

  return <NotebookCommentButton anchorId={elementName} onActiveChange={onActiveChange} />;
}
