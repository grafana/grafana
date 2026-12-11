import { type EditorProps } from '../QueryEditor';

import { QueryContentEditor } from './QueryContentEditor';

export const CSVContentEditor = ({ onChange, query }: EditorProps) => {
  const onSaveCSV = (csvContent: string) => {
    onChange({ ...query, csvContent });
  };

  return (
    <QueryContentEditor
      value={query.csvContent ?? ''}
      onCommit={onSaveCSV}
      aria-label="CSV content"
      basicSetup={{ lineNumbers: true, foldGutter: false, autocompletion: false, closeBrackets: false }}
    />
  );
};
