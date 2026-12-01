import { type NotebookCellItem } from '../NotebookCellItem';

import { NotebookCommentButton } from './NotebookCommentButton';

interface Props {
  cell: NotebookCellItem;
}

/**
 * Where a notebook puts the comments of a cell: the right gutter beside it, which the comment boxes float
 * beside and which holds the button for a first comment. Comments anchor to the cell's element name, the
 * key it is stored under in the notebook's `elements`: a client mints it when the cell is created and never
 * reuses it, so a cell can be commented on before it has been saved.
 */
export function NotebookCellComments({ cell }: Props) {
  const { elementName } = cell.useState();

  return <NotebookCommentButton anchorId={elementName} />;
}
