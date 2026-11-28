import { lastValueFrom } from 'rxjs';

import { t } from '@grafana/i18n';
import { getBackendSrv, isFetchError } from '@grafana/runtime';
import { getPluginResourcesBaseUrl } from '@grafana/runtime/internal';

import { isSafeResourcePath, type SettingsAction } from '../model';
import { isObject } from '../paths';

export interface ActionResult {
  status: 'running' | 'success' | 'error';
  message?: string;
  /** The form had unsaved edits when the action ran. The resource only sees saved settings. */
  unsaved?: boolean;
}

/**
 * Throws unless the URL, as the browser resolves it, stays inside the plugin's own resources.
 * @param base - The plugin's resources base URL, from `getPluginResourcesBaseUrl`
 */
export function actionUrl(base: string, action: SettingsAction): string {
  const url = `${base}${action.request.path}`;
  if (
    !isSafeResourcePath(action.request.path) ||
    !new URL(url, window.location.origin).pathname.startsWith(`${base}/`)
  ) {
    throw new Error(
      t('unified-settings.action.refused', 'The action points outside the plugin resources and was not run.')
    );
  }
  return url;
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
        url: actionUrl(await getPluginResourcesBaseUrl(pluginId), action),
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
