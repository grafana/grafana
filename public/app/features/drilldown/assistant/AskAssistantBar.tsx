import { css } from '@emotion/css';
import { useState } from 'react';

import { useAssistant } from '@grafana/assistant';
import { type GrafanaTheme2 } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { Button, Icon, Input, useStyles2 } from '@grafana/ui';

import { type KgEntity } from '../kg/kgTypes';

import { buildAskRequest } from './buildAskRequest';
import { type AnalysisWindow } from './buildAssistantContext';

export interface AskAssistantBarProps {
  /** The services the page lists, most urgent first. */
  entities: readonly KgEntity[];
  /** Every service the search returned, which the counts sent to the Assistant come from. */
  allEntities: readonly KgEntity[];
  /** False when the search returned only part of the services. */
  complete: boolean;
  range: AnalysisWindow;
}

/**
 * A question box that hands the question, with a snapshot of the page, to the Grafana Assistant. It renders
 * nothing when the Assistant is not available.
 */
export function AskAssistantBar({ entities, allEntities, complete, range }: AskAssistantBarProps) {
  const styles = useStyles2(getStyles);
  const [typed, setTyped] = useState('');
  const { isAvailable, openAssistant } = useAssistant();

  if (!isAvailable || !openAssistant) {
    return null;
  }

  const ask = () => {
    openAssistant(buildAskRequest({ typed, entities, all: allEntities, complete, range }));
    setTyped('');
  };

  return (
    <div className={styles.bar}>
      <Icon name="ai-sparkle" className={styles.icon} />
      <Input
        className={styles.input}
        value={typed}
        aria-label={t('drilldown.ask.input-label', 'Ask the Assistant')}
        placeholder={t('drilldown.ask.placeholder', "Ask the Assistant, for example 'Why is payments erroring?'")}
        onChange={(event) => setTyped(event.currentTarget.value)}
        onKeyDown={(event) => {
          if (event.key === 'Enter') {
            ask();
          }
        }}
      />
      <Button icon="comment-alt" variant="primary" onClick={ask}>
        <Trans i18nKey="drilldown.ask.button">Ask</Trans>
      </Button>
    </div>
  );
}

function getStyles(theme: GrafanaTheme2) {
  return {
    bar: css({
      display: 'flex',
      alignItems: 'center',
      gap: theme.spacing(1),
    }),
    icon: css({
      color: theme.colors.text.secondary,
      flexShrink: 0,
    }),
    input: css({
      flex: 1,
    }),
  };
}
