import { APIVersionResolver } from '../../../../utils/apiVersionResolver';
import { getAPIBaseURL } from '../../../../utils/utils';

export const FOLDER_API_GROUP = 'folder.grafana.app' as const;

export type FolderAPIVersion = 'v1' | 'v1beta1';

export const folderAPIVersionResolver = new APIVersionResolver<FolderAPIVersion>(FOLDER_API_GROUP, 'v1', 'v1beta1');

export async function getFolderAPIBaseURL(): Promise<string> {
  const version = await folderAPIVersionResolver.resolve();
  return getAPIBaseURL(FOLDER_API_GROUP, version);
}
