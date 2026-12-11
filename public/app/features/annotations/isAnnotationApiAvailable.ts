import { getAPIGroup } from '@grafana/runtime';
import { ANNOTATION_API_GROUP } from 'app/api/clients/annotation/v0alpha1/types';

export async function isAnnotationApiAvailable(): Promise<boolean> {
  return (await getAPIGroup(ANNOTATION_API_GROUP)) !== undefined;
}
