import { type DataSourceComponentV1Props, type ExposedComponentDescriptor } from '@grafana/data';
import { Trans } from '@grafana/i18n';
import { useDataSourceInstanceSettings } from '@grafana/runtime';

import { useExposedComponentDescriptor } from './useExposedComponentDescriptors';
import { usePluginComponentFromDescriptor } from './usePluginComponentFromDescriptor';

interface DataSourceComponentPreviewProps extends DataSourceComponentV1Props {
  componentId: string;
}

interface ComponentPreviewProps {
  entry: ExposedComponentDescriptor;
  viewProps: DataSourceComponentV1Props;
}

function Loading() {
  return (
    <span role="status">
      <Trans i18nKey="plugins.catalog-preview.loading">Loading preview…</Trans>
    </span>
  );
}

function Unavailable() {
  return (
    <span>
      <Trans i18nKey="plugins.catalog-preview.unavailable">Component unavailable.</Trans>
    </span>
  );
}

export function DataSourceComponentPreview({ componentId, ...viewProps }: DataSourceComponentPreviewProps) {
  const { entry, loading, error } = useExposedComponentDescriptor(componentId);

  if (loading) {
    return <Loading />;
  }

  if (error || !entry || !viewProps.datasource.uid) {
    return <Unavailable />;
  }

  return <CheckDatasource key={entry.id} entry={entry} viewProps={viewProps} />;
}

function CheckDatasource({ entry, viewProps }: ComponentPreviewProps) {
  const { uid, type } = viewProps.datasource;
  const { settings, isLoading, error } = useDataSourceInstanceSettings(uid);

  if (isLoading) {
    return <Loading />;
  }

  if (error || !settings || settings.uid !== uid || settings.type !== entry.datasource || settings.type !== type) {
    return (
      <span>
        <Trans i18nKey="plugins.catalog-preview.invalid-datasource">Datasource unavailable or incompatible.</Trans>
      </span>
    );
  }

  return <ResolvedPreview entry={entry} viewProps={viewProps} />;
}

function ResolvedPreview({ entry, viewProps }: ComponentPreviewProps) {
  const { component: View, isLoading } = usePluginComponentFromDescriptor(entry);

  if (isLoading) {
    return <Loading />;
  }

  if (!View) {
    return <Unavailable />;
  }

  return <View {...viewProps} />;
}
