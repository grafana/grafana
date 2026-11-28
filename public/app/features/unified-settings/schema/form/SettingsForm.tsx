import { css } from '@emotion/css';
import { type ReactNode, useId } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { Icon, Text, useStyles2 } from '@grafana/ui';

import { type SettingsModel, type SettingsSection } from '../model';
import { isFieldVisible } from '../validation';

import { SettingsFieldRow } from './SettingsFieldRow';
import { sectionDomId } from './ids';
import { type FieldRenderContext } from './types';

interface Props {
  model: SettingsModel;
  ctx: FieldRenderContext;
  openSections: Record<string, boolean>;
  onToggleSection: (id: string) => void;
}

/** Sections and their visible fields. Controlled: all state lives in `ctx` and `openSections`. */
export function SettingsForm({ model, ctx, openSections, onToggleSection }: Props) {
  const styles = useStyles2(getStyles);
  return (
    <div className={styles.sections}>
      {model.sections.map((section) => {
        const fields = section.fields.filter((field) => isFieldVisible(field, ctx.values));
        if (fields.length === 0) {
          return null;
        }
        return (
          <FormSection
            key={section.id}
            section={section}
            open={section.collapsed ? Boolean(openSections[section.id]) : true}
            // A lone field titled like its section would repeat itself (judged on all fields, so the heading never flickers)
            showHeading={
              section.collapsed || section.fields.length !== 1 || !sameTitle(section.fields[0].title, section.title)
            }
            onToggle={() => onToggleSection(section.id)}
          >
            {fields.map((field) => (
              <SettingsFieldRow key={field.key} field={field} ctx={ctx} />
            ))}
          </FormSection>
        );
      })}
    </div>
  );
}

interface SectionProps {
  section: SettingsSection;
  open: boolean;
  showHeading: boolean;
  onToggle: () => void;
  children: ReactNode;
}

function sameTitle(a: string, b: string): boolean {
  return a.trim().toLowerCase() === b.trim().toLowerCase();
}

function FormSection({ section, open, showHeading, onToggle, children }: SectionProps) {
  const styles = useStyles2(getStyles);
  const uid = useId();
  const headingId = `${uid}-heading`;
  const bodyId = `${uid}-body`;

  return (
    <section
      id={section.title ? sectionDomId(section.id) : undefined}
      aria-labelledby={section.title && showHeading ? headingId : undefined}
      className={styles.section}
    >
      {section.title && (showHeading || section.description) && (
        <div className={styles.header}>
          {showHeading && (
            <h2 id={headingId} className={styles.heading}>
              {section.collapsed ? (
                <button
                  type="button"
                  className={styles.toggle}
                  aria-expanded={open}
                  aria-controls={open ? bodyId : undefined}
                  onClick={onToggle}
                >
                  <Icon name={open ? 'angle-down' : 'angle-right'} />
                  <Text element="span" variant="h4">
                    {section.title}
                  </Text>
                </button>
              ) : (
                <Text element="span" variant="h4">
                  {section.title}
                </Text>
              )}
            </h2>
          )}
          {section.description && <p className={styles.sectionDescription}>{section.description}</p>}
        </div>
      )}
      {open && (
        <div id={bodyId} className={styles.body}>
          {children}
        </div>
      )}
    </section>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  sections: css({ display: 'flex', flexDirection: 'column', gap: theme.spacing(4) }),
  section: css({
    scrollMarginTop: theme.spacing(10),
    paddingBottom: theme.spacing(1),
    borderBottom: `1px solid ${theme.colors.border.weak}`,
    '&:last-child': { borderBottom: 'none' },
  }),
  header: css({ marginBottom: theme.spacing(2) }),
  heading: css({ margin: 0 }),
  toggle: css({
    all: 'unset',
    display: 'inline-flex',
    alignItems: 'center',
    gap: theme.spacing(1),
    cursor: 'pointer',
    borderRadius: theme.shape.radius.default,
    '&:focus-visible': {
      outline: `2px solid ${theme.colors.primary.border}`,
      outlineOffset: 2,
    },
  }),
  sectionDescription: css({
    margin: theme.spacing(0.5, 0, 0),
    color: theme.colors.text.secondary,
  }),
  body: css({ display: 'flex', flexDirection: 'column' }),
});
