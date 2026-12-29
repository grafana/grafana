import { useState } from 'react';

import { type RunAction, useAction } from '../RequestState/useAction';

/** The query that reads the record, as RTK Query returns it. */
interface StoredRecord {
  refetch: () => { unwrap: () => Promise<unknown> };
  isFetching: boolean;
}

/**
 * Saves edits to a record and reads it again after each, so that a row closes on what the server stored.
 * A failed read fails the save: the row stays open rather than show a value that the next save would send back.
 */
export function useStoredAction(record: StoredRecord) {
  const { run, error } = useAction();
  const [saves, setSaves] = useState(0);

  const save: RunAction = (write) => {
    setSaves((count) => count + 1);
    return run(write.then(() => record.refetch().unwrap())).finally(() => setSaves((count) => count - 1));
  };

  return {
    save,
    /** For actions that leave the record as it is, so that their failure shows in the same place. */
    run,
    error,
    /** Holds back the next save while the record is not current: built from it, a save would send old values. */
    busy: saves > 0 || record.isFetching,
  };
}
