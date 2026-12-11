import { Suspense, lazy } from 'react';

import { Spinner } from '@grafana/ui';

import { type NewFolderFormExposedComponentProps } from './NewFolderFormExposedComponent';

// the registry is built during app init, so split the form out of the entry chunk.
const NewFolderFormExposedComponent = lazy(() =>
  import(/* webpackChunkName: "NewFolderFormExposedComponent" */ './NewFolderFormExposedComponent').then((module) => ({
    default: module.NewFolderFormExposedComponent,
  }))
);

const noop = () => {};

/**
 * exposed component (stable): grafana/new-folder-form/v1
 *
 * treat its props and user-visible behavior as a stable contract. breaking changes go in a new
 * versioned component registered as grafana/new-folder-form/v2.
 *
 * props are partial because the registry types every exposed component as `ComponentType<{}>`. a host
 * that names no folder creates at the root, and one that gives no `onDismiss` just gets a form that stays open.
 */
export function NewFolderFormExposedComponentLazy({
  parentFolderUid,
  onDismiss = noop,
  onCreated,
}: Partial<NewFolderFormExposedComponentProps>) {
  return (
    <Suspense fallback={<Spinner />}>
      {/* Remount for a new parent, so nothing typed or looked up for the previous one carries over. */}
      <NewFolderFormExposedComponent
        key={parentFolderUid}
        parentFolderUid={parentFolderUid}
        onDismiss={onDismiss}
        onCreated={onCreated}
      />
    </Suspense>
  );
}
