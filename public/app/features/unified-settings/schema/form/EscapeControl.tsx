import { useCallback, useEffect, useRef } from 'react';

import { type SettingsFieldComponentProps } from '@grafana/data';
import { t } from '@grafana/i18n';
import { usePluginComponent } from '@grafana/runtime';
import { Alert, ErrorBoundary, LoadingPlaceholder } from '@grafana/ui';

interface Props extends SettingsFieldComponentProps {
  component: string;
  title: string;
}

/** Plugin text shown on the page and in the error summary; anything longer is not a message any more */
const MAX_MESSAGE_LENGTH = 500;

function ExposedControl({ component, title, onValidate, ...props }: Props) {
  const { component: Exposed, isLoading } = usePluginComponent<SettingsFieldComponentProps>(component);

  // A message from a component that is gone (unmounted, hidden by a condition, crashed) would block Save for good,
  // so it is cleared then, and later calls from that component are ignored.
  const mounted = useRef(false);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      onValidate(undefined);
    };
  }, [onValidate]);
  const validate = useCallback(
    (message: string | undefined) => {
      if (mounted.current) {
        onValidate(
          typeof message === 'string' && message.trim() !== '' ? message.slice(0, MAX_MESSAGE_LENGTH) : undefined
        );
      }
    },
    [onValidate]
  );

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
  return <Exposed {...props} onValidate={validate} />;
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
