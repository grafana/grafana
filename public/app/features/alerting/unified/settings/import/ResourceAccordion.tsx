import { css, cx } from '@emotion/css';
import { type ReactNode, useState } from 'react';

import { type GrafanaTheme2, type IconName } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { Button, Icon, LinkButton, Stack, Text, useStyles2 } from '@grafana/ui';

export interface AccordionSection {
  key: string;
  icon: IconName;
  label: string;
  count: number;
  content: ReactNode;
}

interface ResourceRowProps {
  label: string;
  meta?: ReactNode;
  href?: string;
  /** Mark the row as a sub-policy of the row above it. */
  indented?: boolean;
}

export function ResourceRow({ label, meta, href, indented }: ResourceRowProps) {
  const styles = useStyles2(getStyles);
  return (
    <div className={cx(styles.row, indented && styles.childRow)}>
      <span className={styles.mono}>{label}</span>
      {meta && <span className={styles.meta}>{meta}</span>}
      <span className={styles.spacer} />
      {href && (
        <LinkButton href={href} variant="secondary" size="sm" icon="eye">
          {t('alerting.settings.import.view', 'View')}
        </LinkButton>
      )}
    </div>
  );
}

interface InhibitionRuleRowProps {
  source: string;
  target: string;
  equalLabels?: string[];
}

export function InhibitionRuleRow({ source, target, equalLabels }: InhibitionRuleRowProps) {
  const styles = useStyles2(getStyles);
  return (
    <div className={styles.row}>
      <span className={styles.mono}>{source || t('alerting.settings.import.any', 'any')}</span>
      <Icon name="arrow-right" size="sm" />
      <span className={styles.mono}>{target || t('alerting.settings.import.any', 'any')}</span>
      {equalLabels?.length ? (
        <span className={styles.meta}>
          <Trans i18nKey="alerting.settings.import.inhibition-equal" values={{ labels: equalLabels.join(', ') }}>
            equal: {'{{labels}}'}
          </Trans>
        </span>
      ) : null}
    </div>
  );
}

export function ResourceAccordion({ sections }: { sections: AccordionSection[] }) {
  const styles = useStyles2(getStyles);
  const [openKeys, setOpenKeys] = useState<Set<string>>(new Set());

  const allOpen = sections.length > 0 && sections.every((section) => openKeys.has(section.key));

  const toggleAll = () => {
    setOpenKeys(allOpen ? new Set() : new Set(sections.map((section) => section.key)));
  };

  const toggle = (key: string) => {
    setOpenKeys((previous) => {
      const next = new Set(previous);
      if (next.has(key)) {
        next.delete(key);
      } else {
        next.add(key);
      }
      return next;
    });
  };

  return (
    <Stack direction="column" gap={1}>
      <div className={styles.resourcesHeader}>
        <Text variant="bodySmall" color="secondary" weight="medium">
          <Trans i18nKey="alerting.settings.import.resources">Resources</Trans>
        </Text>
        <Button
          variant="secondary"
          fill="outline"
          size="sm"
          icon={allOpen ? 'angle-up' : 'angle-down'}
          onClick={toggleAll}
        >
          {allOpen ? (
            <Trans i18nKey="alerting.settings.import.collapse-all">Collapse all</Trans>
          ) : (
            <Trans i18nKey="alerting.settings.import.expand-all">Expand all</Trans>
          )}
        </Button>
      </div>

      {sections.map((section) => {
        const isOpen = openKeys.has(section.key);
        const headerId = `staged-section-${section.key}-header`;
        const contentId = `staged-section-${section.key}-content`;
        return (
          <div key={section.key} className={styles.section}>
            <button
              type="button"
              id={headerId}
              className={styles.sectionHeader}
              aria-expanded={isOpen}
              aria-controls={contentId}
              onClick={() => toggle(section.key)}
            >
              <Icon name={section.icon} size="sm" />
              <Text variant="bodySmall" weight="medium">
                {section.label}
              </Text>
              <span className={styles.count}>{section.count}</span>
              <span className={styles.spacer} />
              <Icon name={isOpen ? 'angle-down' : 'angle-right'} />
            </button>
            {isOpen && (
              <div id={contentId} role="region" aria-labelledby={headerId} className={styles.sectionContent}>
                {section.content}
              </div>
            )}
          </div>
        );
      })}
    </Stack>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  resourcesHeader: css({
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'space-between',
    marginTop: theme.spacing(1),
  }),
  section: css({
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
    overflow: 'hidden',
  }),
  sectionHeader: css({
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(1),
    width: '100%',
    padding: theme.spacing(1, 1.5),
    background: theme.colors.background.secondary,
    border: 'none',
    cursor: 'pointer',
    textAlign: 'left',
    color: theme.colors.text.primary,
  }),
  sectionContent: css({
    display: 'flex',
    flexDirection: 'column',
    borderTop: `1px solid ${theme.colors.border.weak}`,
  }),
  row: css({
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(1),
    padding: theme.spacing(1, 1.5),
    borderTop: `1px solid ${theme.colors.border.weak}`,
    '&:first-child': {
      borderTop: 'none',
    },
  }),
  childRow: css({
    position: 'relative',
    paddingLeft: theme.spacing(4),
    '&::before': {
      content: '""',
      position: 'absolute',
      left: theme.spacing(2),
      top: 0,
      bottom: 0,
      borderLeft: `1px solid ${theme.colors.border.weak}`,
    },
    '&::after': {
      content: '""',
      position: 'absolute',
      left: theme.spacing(2),
      top: '50%',
      width: theme.spacing(1),
      borderTop: `1px solid ${theme.colors.border.weak}`,
    },
  }),
  mono: css({
    fontFamily: theme.typography.fontFamilyMonospace,
    fontSize: theme.typography.bodySmall.fontSize,
    color: theme.colors.text.primary,
  }),
  meta: css({
    fontFamily: theme.typography.fontFamilyMonospace,
    fontSize: theme.typography.bodySmall.fontSize,
    color: theme.colors.text.secondary,
  }),
  count: css({
    fontFamily: theme.typography.fontFamilyMonospace,
    fontSize: theme.typography.bodySmall.fontSize,
    color: theme.colors.text.secondary,
  }),
  spacer: css({
    flex: 1,
  }),
});
