import { lastValueFrom } from 'rxjs';

import { getBackendSrv, isFetchError } from '@grafana/runtime';

import { type SettingsAction } from '../model';
import { isObject } from '../paths';

export interface ActionResult {
  status: 'running' | 'success' | 'error';
  message?: string;
  /** The form had unsaved edits when the action ran. The resource only sees saved settings. */
  unsaved?: boolean;
}

export function actionUrl(pluginId: string, action: SettingsAction): string {
  return `/api/plugins/${encodeURIComponent(pluginId)}/resources${action.request.path}`;
}

/** Calls the plugin resource behind `x-grafana-action` and reduces the outcome to a status and a short message. */
export async function runSettingsAction(
  pluginId: string,
  action: SettingsAction,
  unsaved: boolean
): Promise<ActionResult> {
  try {
    const { data } = await lastValueFrom(
      getBackendSrv().fetch<unknown>({
        url: actionUrl(pluginId, action),
        method: action.request.method,
        showErrorAlert: false,
        showSuccessAlert: false,
      })
    );
    return {
      status: 'success',
      message: isObject(data) && typeof data.message === 'string' ? data.message : undefined,
      unsaved,
    };
  } catch (err) {
    const message =
      isFetchError(err) && isObject(err.data) && typeof err.data.message === 'string'
        ? err.data.message
        : err instanceof Error
          ? err.message
          : undefined;
    return { status: 'error', message, unsaved };
  }
}
