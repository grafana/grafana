import { generatedAPI } from '@grafana/api-clients/rtkq/dashboard/v2beta1';
import { t } from '@grafana/i18n';
import { handleError } from 'app/api/utils';
import { createSuccessNotification } from 'app/core/copy/appNotification';
import { notifyApp } from 'app/core/reducers/appNotification';

const variableListTag = { type: 'Variable' as const, id: 'LIST' };

const preferencesListTag = { type: 'DashboardPreferences' as const, id: 'LIST' };
// One tag for every merged query: a write to any tier can change the cascade for any folder below it.
const preferencesMergedTag = { type: 'DashboardPreferences' as const, id: 'MERGED' };
const preferencesTag = (name: string) => ({ type: 'DashboardPreferences' as const, id: name });
const preferencesWriteTags = (name: string) => [preferencesTag(name), preferencesListTag, preferencesMergedTag];

const notifyPreferencesWrite = async (
  queryFulfilled: Promise<unknown>,
  dispatch: Parameters<typeof handleError>[1],
  messages: { success: string; error: string }
) => {
  try {
    await queryFulfilled;
    dispatch(notifyApp(createSuccessNotification(messages.success)));
  } catch (e) {
    handleError(e, dispatch, messages.error);
  }
};

const notifyPreferencesSaved = (queryFulfilled: Promise<unknown>, dispatch: Parameters<typeof handleError>[1]) =>
  notifyPreferencesWrite(queryFulfilled, dispatch, {
    success: t('dashboard-preferences.api.save-success', 'Dashboard preferences saved'),
    error: t('dashboard-preferences.api.save-error', 'Failed to save dashboard preferences'),
  });

export const dashboardAPIv2beta1 = generatedAPI.enhanceEndpoints({
  endpoints: {
    getDashboardPreferences: {
      // Provided on error too: a tier that doesn't exist yet is a 404, and a later PATCH creates it.
      providesTags: (_result, _error, arg) => [preferencesTag(arg.name)],
    },
    listDashboardPreferences: {
      providesTags: (result) =>
        result
          ? [
              preferencesListTag,
              ...result.items.flatMap((item) => (item.metadata.name ? [preferencesTag(item.metadata.name)] : [])),
            ]
          : [preferencesListTag],
    },
    getMergedDashboardPreferences: {
      providesTags: [preferencesMergedTag],
    },
    createDashboardPreferences: {
      // A nameless create is the org tier, which the server names "namespace".
      invalidatesTags: (result, error) => (error ? [] : preferencesWriteTags(result?.metadata.name ?? 'namespace')),
      onQueryStarted: async (_, { queryFulfilled, dispatch }) => notifyPreferencesSaved(queryFulfilled, dispatch),
    },
    replaceDashboardPreferences: {
      invalidatesTags: (_result, error, arg) => (error ? [] : preferencesWriteTags(arg.name)),
      onQueryStarted: async (_, { queryFulfilled, dispatch }) => notifyPreferencesSaved(queryFulfilled, dispatch),
    },
    updateDashboardPreferences: {
      invalidatesTags: (_result, error, arg) => (error ? [] : preferencesWriteTags(arg.name)),
      onQueryStarted: async (_, { queryFulfilled, dispatch }) => notifyPreferencesSaved(queryFulfilled, dispatch),
    },
    deleteDashboardPreferences: {
      invalidatesTags: (_result, error, arg) => (error ? [] : preferencesWriteTags(arg.name)),
      onQueryStarted: async (_, { queryFulfilled, dispatch }) =>
        notifyPreferencesWrite(queryFulfilled, dispatch, {
          success: t('dashboard-preferences.api.delete-success', 'Dashboard preferences cleared'),
          error: t('dashboard-preferences.api.delete-error', 'Failed to clear dashboard preferences'),
        }),
    },
    getVariable: {
      providesTags: (result, error, arg) => (result ? [{ type: 'Variable', id: arg.name }] : []),
    },
    listVariable: {
      providesTags: (result) =>
        result
          ? [
              variableListTag,
              ...result.items
                .map((variable) => ({ type: 'Variable' as const, id: variable.metadata?.name }))
                .filter((tag) => tag.id != null),
            ]
          : [variableListTag],
    },
    createVariable: {
      invalidatesTags: (_result, error) => (error ? [] : [variableListTag]),
      onQueryStarted: async (_, { queryFulfilled, dispatch }) => {
        try {
          const { data } = await queryFulfilled;
          dispatch(
            generatedAPI.util.updateQueryData('listVariable', {}, (list) => {
              list.items = [...(list.items || []), data];
            })
          );
          dispatch(
            notifyApp(
              createSuccessNotification(
                t('global-variables.details.create-success', 'Global variable successfully created')
              )
            )
          );
        } catch (e) {
          handleError(e, dispatch, t('global-variables.details.create-error', 'Failed to create global variable'));
        }
      },
    },
    updateVariable: (endpointDefinition) => {
      const originalQuery = endpointDefinition.query;
      if (originalQuery) {
        endpointDefinition.query = (requestOptions) => ({
          ...originalQuery(requestOptions),
          headers: {
            'Content-Type': 'application/merge-patch+json',
          },
        });
      }
      endpointDefinition.invalidatesTags = (_result, error, arg) =>
        error ? [] : [{ type: 'Variable', id: arg.name }, variableListTag];
      endpointDefinition.onQueryStarted = async (_, { queryFulfilled, dispatch }) => {
        try {
          await queryFulfilled;
          dispatch(
            notifyApp(
              createSuccessNotification(
                t('global-variables.details.update-success', 'Global variable successfully updated')
              )
            )
          );
        } catch (e) {
          handleError(e, dispatch, t('global-variables.details.update-error', 'Failed to update global variable'));
        }
      };
    },
    replaceVariable: {
      invalidatesTags: (_result, error, arg) => (error ? [] : [{ type: 'Variable', id: arg.name }, variableListTag]),
    },
    deleteVariable: {
      invalidatesTags: (_result, error) => (error ? [] : [variableListTag]),
      onQueryStarted: async (_, { queryFulfilled, dispatch }) => {
        try {
          await queryFulfilled;
          dispatch(
            notifyApp(
              createSuccessNotification(
                t('global-variables.details.delete-success', 'Global variable successfully deleted')
              )
            )
          );
        } catch (e) {
          handleError(e, dispatch, t('global-variables.details.delete-error', 'Failed to delete global variable'));
        }
      },
    },
  },
});

export const {
  useListVariableQuery,
  useLazyListVariableQuery,
  useGetVariableQuery,
  useCreateVariableMutation,
  useUpdateVariableMutation,
  useDeleteVariableMutation,
  useReplaceVariableMutation,
  // The generated notebook mutations invalidate the coarse 'Notebook' tag, which covers both
  // this endpoint and the hand-written search query in the notebooks feature — that query
  // tags itself into the same namespace so create/delete refetch it too.
  useListNotebookQuery,
  useCreateNotebookMutation,
  // Lazy because exporting a list row has to fetch that one notebook's spec on demand rather than
  // every row's up front.
  useLazyGetNotebookQuery,
  useDeleteNotebookMutation,
  useGetDashboardPreferencesQuery,
  useListDashboardPreferencesQuery,
  useGetMergedDashboardPreferencesQuery,
  useLazyGetMergedDashboardPreferencesQuery,
  useCreateDashboardPreferencesMutation,
  useReplaceDashboardPreferencesMutation,
  useUpdateDashboardPreferencesMutation,
  useDeleteDashboardPreferencesMutation,
} = dashboardAPIv2beta1;

// eslint-disable-next-line no-barrel-files/no-barrel-files
export type {
  Variable,
  VariableList,
  VariableSpec,
  ListVariableApiResponse,
  CreateVariableApiArg,
  UpdateVariableApiArg,
  Notebook,
  NotebookList,
  NotebookSpec,
  DashboardPreferences,
  DashboardPreferencesSpec,
  DashboardPreferencesDashboardDefaults,
  DashboardPreferencesList,
  DashboardPreferencesMerged,
  DashboardPreferencesMergedSource,
  GetMergedDashboardPreferencesApiArg,
} from '@grafana/api-clients/rtkq/dashboard/v2beta1';
