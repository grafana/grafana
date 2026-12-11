import { generatedAPI } from '@grafana/api-clients/rtkq/dashboard/v2beta1';

export const dashboardAPIv2beta1 = generatedAPI;

export const {
  // The generated notebook mutations invalidate the coarse 'Notebook' tag, which covers both
  // this endpoint and the hand-written search query in the notebooks feature — that query
  // tags itself into the same namespace so create/delete refetch it too.
  useListNotebookQuery,
  useCreateNotebookMutation,
  // Lazy because exporting a list row has to fetch that one notebook's spec on demand rather than
  // every row's up front.
  useLazyGetNotebookQuery,
  useDeleteNotebookMutation,
} = dashboardAPIv2beta1;

// eslint-disable-next-line no-barrel-files/no-barrel-files
export type { Notebook, NotebookList, NotebookSpec } from '@grafana/api-clients/rtkq/dashboard/v2beta1';
