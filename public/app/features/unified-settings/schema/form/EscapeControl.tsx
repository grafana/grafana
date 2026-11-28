import { t } from '@grafana/i18n';
import { usePluginComponent } from '@grafana/runtime';
import { Alert, ErrorBoundary, LoadingPlaceholder } from '@grafana/ui';

/** Props of the exposed component behind `x-grafana-escape`. The plugin owns everything inside. */
export interface EscapeComponentProps {
  value: unknown;
  onChange: (value: unknown) => void;
  disabled?: boolean;
}

interface Props extends EscapeComponentProps {
  component: string;
  title: string;
}

function ExposedControl({ component, title, ...props }: Props) {
  const { component: Exposed, isLoading } = usePluginComponent<EscapeComponentProps>(component);

  if (isLoading) {
    return <LoadingPlaceholder text={t('unified-settings.escape.loading', 'Loading control…')} />;
  }
  if (!Exposed) {
    return (
      <Alert severity="warning" title={t('unified-settings.escape.missing', 'This setting cannot be shown')}>
        {t(
          'unified-settings.escape.missing-body',
          '{{title}} is edited with a control from another plugin that is not available. Other settings are not affected.',
          { title }
        )}
      </Alert>
    );
  }
  return <Exposed {...props} />;
}

/** Hosts a plugin supplied control. A crash in plugin code is contained here and the rest of the form keeps working. */
export function EscapeControl(props: Props) {
  return (
    <ErrorBoundary boundaryName="unified-settings-escape">
      {({ error }) =>
        error ? (
          <Alert severity="warning" title={t('unified-settings.escape.failed', 'This setting cannot be shown')}>
            {t(
              'unified-settings.escape.failed-body',
              'The control for {{title}} stopped working. Other settings are not affected; reload the page to try again.',
              { title: props.title }
            )}
          </Alert>
        ) : (
          <ExposedControl {...props} />
        )
      }
    </ErrorBoundary>
  );
}
