import { useEffect, useMemo, useRef, useState } from 'react';

import { getLocale, type DataFrame, type PanelProps } from '@grafana/data';
import { t } from '@grafana/i18n';
import { getTemplateSrv } from '@grafana/runtime';

import { defaultOptions, RenderMode, TextMode } from '../panelcfg.gen';

import { BeforeRenderError } from './beforeRenderError';
import { snapshotDisplay } from './handlebars';
import { MAX_RENDERED_ROWS } from './limits';
import { type openGuest } from './quickjsGuest';
import { type QuickJSOptions } from './quickjsOptions';
import {
  escapeCommentedTemplates,
  hasRenderableData,
  renderContent,
  type RenderedContent,
  type RowWindow,
} from './renderContent';
import { createRowInteractions } from './rowInteractions';
import { randomId } from './sandboxProtocol';
import { getInterpolateFormat } from './utils';

const MAX_FRAME_FIELD_VALUES = 50_000;

type Guest = Awaited<ReturnType<typeof openGuest>>;

export function useGuestRender(
  props: PanelProps<QuickJSOptions>,
  series: DataFrame[],
  rowWindow?: RowWindow,
  editing = false
): RenderedContent | undefined {
  const { options, timeZone, timeRange, replaceVariables, renderCounter } = props;
  const { mode, content = defaultOptions.content, beforeRender, afterRender, renderMode } = options;
  const enabled = mode !== TextMode.Code;
  const guest = useRef<Promise<Guest> | undefined>(undefined);
  const key = useMemo(
    () => ({ enabled, content, beforeRender, afterRender, inputScope: afterRender ? randomId() : undefined }),
    [enabled, content, beforeRender, afterRender]
  );
  const [result, setResult] = useState<{ key: typeof key; output: RenderedContent }>();

  useEffect(() => {
    return () => {
      const pending = guest.current;
      guest.current = undefined;
      void pending?.then(
        (instance) => instance.dispose(),
        () => {}
      );
    };
  }, [key]);

  useEffect(() => {
    if (!key.enabled) {
      return;
    }
    let cancelled = false;
    let fallback: Guest | undefined;
    async function render() {
      const { openGuest } = await import('./quickjsGuest');
      if (cancelled) {
        return;
      }
      const source = escapeCommentedTemplates(key.content ?? '');
      const pending = (guest.current ??= openGuest(source, key.beforeRender ?? '', key.afterRender));
      const renderPass = (instance: Guest, interactive = Boolean(key.afterRender)): RenderedContent => {
        const variables = Object.create(null);
        for (const { name } of getTemplateSrv().getVariables()) {
          const token = '${' + name + '}';
          const values: string[] = [];
          replaceVariables(token, {}, (value: string | string[]) => {
            values.push(...(Array.isArray(value) ? value : [value]));
            return '';
          });
          variables[name] = { values, text: replaceVariables(token) };
        }
        const perRow = renderMode === RenderMode.PerRow && hasRenderableData(series);
        const limit = perRow ? (rowWindow?.count ?? MAX_RENDERED_ROWS) : MAX_RENDERED_ROWS;
        if (series.some((frame) => frame.fields.length * Math.min(frame.length, limit) > MAX_FRAME_FIELD_VALUES)) {
          throw new Error('QuickJS input exceeds 50,000 field values');
        }
        instance.begin();
        const panelData = {
          browserTimeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
          timeZone,
          timeRange: { from: timeRange.from.toISOString(), to: timeRange.to.toISOString() },
        };
        let rowIndex = 0;
        const output = renderContent(
          {
            mode,
            format: getInterpolateFormat(mode),
            content: content ?? '',
            renderMode,
            series,
            rowWindow,
            separateRows: interactive,
            guest: (row) => {
              const rows = perRow ? [row] : Array.isArray(row.data) ? row.data : [];
              const display = rows.map(snapshotDisplay);
              return instance.render({
                row: perRow ? row : { data: rows },
                display,
                interactionRow: interactive ? rowIndex++ : undefined,
                panelData,
                variables,
                locale: getLocale(),
                perRow,
                frame: series[0] && { name: series[0].name, refId: series[0].refId, length: series[0].length },
              });
            },
          },
          replaceVariables,
          false
        );
        if (!interactive) {
          return output;
        }
        const html = output.rows ?? [output.content];
        const interactions = createRowInteractions(
          html,
          () => !cancelled && instance.alive,
          (command) => {
            instance.begin();
            return instance.render(command);
          },
          (reason) => {
            const message =
              reason === 'markup'
                ? t(
                    'textng.after-render.invalid-controls',
                    'Check the interaction markup. Each row supports uniquely named, labeled inputs and one text or disclosure target.'
                  )
                : t(
                    'textng.after-render.failed',
                    'After-render script failed. Interactions are unavailable for this render.'
                  );
            setResult((current) =>
              current?.key === key
                ? { ...current, output: { ...current.output, afterRenderWarning: message } }
                : current
            );
          },
          renderMode === RenderMode.PerRow ? undefined : key.inputScope
        );
        return { ...output, interactions };
      };
      try {
        const instance = await pending;
        if (!cancelled) {
          setResult({ key, output: renderPass(instance) });
        }
      } catch (error) {
        if (cancelled) {
          return;
        }
        if (!key.beforeRender || !(error instanceof BeforeRenderError)) {
          throw error;
        }
        // Setup can mutate globals and register helpers before throwing, even on a later row.
        // Discard the whole pass and retry every visible row in a fresh, script-free VM.
        guest.current = undefined;
        void pending.then(
          (instance) => instance.dispose(),
          () => {}
        );
        const warning = error.message;
        try {
          fallback = await openGuest(source, '', key.afterRender);
          if (cancelled) {
            fallback.dispose();
            return;
          }
          setResult({ key, output: { ...renderPass(fallback), beforeRenderWarning: warning } });
        } catch (fallbackError) {
          if (!cancelled) {
            setResult({ key, output: { content: '', beforeRenderWarning: warning, error: String(fallbackError) } });
          }
        }
      }
    }
    void render().catch((error) => {
      if (!cancelled) {
        setResult({ key, output: { content: '', error: String(error) } });
      }
    });
    return () => {
      cancelled = true;
      fallback?.dispose();
    };
  }, [key, mode, content, renderMode, series, rowWindow, timeZone, timeRange, replaceVariables, renderCounter]);
  if (!enabled) {
    return undefined;
  }
  if (result?.key === key) {
    return result.output;
  }
  return { content: editing ? (result?.output.content ?? '') : '' };
}
