import { css, cx } from '@emotion/css';
import { useCallback, useEffect, useLayoutEffect, useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { type VizPanel } from '@grafana/scenes';
import { Icon, Text, Tooltip, useStyles2, useTheme2 } from '@grafana/ui';
import { areOptionEditorsPreloaded, preloadOptionEditors } from 'app/core/components/OptionsUI/registry';

import { PanelStylesGrid, usePanelStylePresets } from '../panel-edit/PanelStylesSection';
import { DashboardInteractions } from '../utils/interactions';
import { getPanelIdForVizPanel } from '../utils/utils-panels';

import { QuickEditCard } from './QuickEditCard';
import { getQuickEditsMode, type QuickEdits, type ResolvedQuickEdit } from './useQuickEdits';

interface Props {
  panel: VizPanel;
  quickEdits: QuickEdits;
  /** The panel's element, which cards are placed beside. */
  getPanelElement: () => Element | null;
  /** The element holding the buttons, which cards treat as part of themselves. */
  bar: Element | null;
  /** Called as a card opens and closes, so the surface holding the buttons can stay put while one is open. */
  onCardOpenChange?: (open: boolean) => void;
  /** Called when a card is closed from its close button or Escape, which ends the quick edit. */
  onCardDismiss?: () => void;
  buttonClassName?: string;
}

/** One icon button per quick edit; a button opens its card, and pressing it again closes it. */
export function QuickEditButtons({
  panel,
  quickEdits,
  getPanelElement,
  bar,
  onCardOpenChange,
  onCardDismiss,
  buttonClassName,
}: Props) {
  const [openId, setOpenId] = useState<string | null>(null);
  const editorsLoaded = useOptionEditorsLoaded();
  const { edits, applyPreset } = quickEdits;
  const open = edits.find((edit) => edit.quickEdit.id === openId);
  // The open quick edit can drop out, e.g. when a change leaves it nothing to offer, which takes its card with it.
  // Forget it, so its card doesn't reopen by itself if it comes back.
  if (openId !== null && !open) {
    setOpenId(null);
  }

  // Follows whether a card is showing rather than each open and close, so a card that goes with its quick edit lets
  // go too. In a layout effect, so the surface holds before the card takes focus away from it in its own effect.
  const isCardOpen = open !== undefined;
  useLayoutEffect(() => {
    onCardOpenChange?.(isCardOpen);
  }, [isCardOpen, onCardOpenChange]);

  const close = useCallback(() => setOpenId(null), []);

  const toggle = (edit: ResolvedQuickEdit) => {
    const next = openId === edit.quickEdit.id ? null : edit.quickEdit.id;
    setOpenId(next);
    if (next) {
      DashboardInteractions.panelQuickEditOpened({
        quick_edit: next,
        panel_type: panel.state.pluginId,
        panel_id: getPanelIdForVizPanel(panel),
        mode: getQuickEditsMode(panel),
      });
    }
  };

  return (
    <>
      {edits.map((edit) => (
        <QuickEditButton
          key={edit.quickEdit.id}
          edit={edit}
          active={open === edit}
          className={buttonClassName}
          onClick={() => toggle(edit)}
        />
      ))}
      {open && editorsLoaded && (
        <QuickEditCard
          // Remounted for each quick edit, so the card takes focus and pulses again when another one opens.
          key={open.quickEdit.id}
          title={open.quickEdit.title}
          icon={open.quickEdit.icon}
          panel={getPanelElement()}
          bar={bar}
          onClose={close}
          onDismiss={onCardDismiss}
        >
          {open.quickEdit.presets ? (
            <QuickEditPresets panel={panel} onApplyPreset={applyPreset} />
          ) : (
            <div>{open.items.map((item) => item.renderElement())}</div>
          )}
        </QuickEditCard>
      )}
    </>
  );
}

/**
 * Whether the option editors' code has loaded, which starts as the buttons show. A card waits for it, so it is placed
 * at its full size rather than at the size it has while its editors are still loading, and moved as they arrive.
 */
function useOptionEditorsLoaded() {
  const [loaded, setLoaded] = useState(areOptionEditorsPreloaded);
  useEffect(() => {
    if (loaded) {
      return;
    }
    let mounted = true;
    const done = () => {
      if (mounted) {
        setLoaded(true);
      }
    };
    // A chunk that fails to load is reported by the editor that needs it, so the card still opens.
    preloadOptionEditors().then(done, done);
    return () => {
      mounted = false;
    };
  }, [loaded]);
  return loaded;
}

/** The preset cards without the full editor's collapsible section, as the card gives them their heading. */
function QuickEditPresets({ panel, onApplyPreset }: { panel: VizPanel; onApplyPreset: QuickEdits['applyPreset'] }) {
  const available = usePanelStylePresets(panel);
  if (!available) {
    return (
      <Text element="p" variant="bodySmall" color="secondary">
        {t('dashboard.quick-edits.presets-unavailable', "No styles to show for this panel's data")}
      </Text>
    );
  }
  return <PanelStylesGrid panel={panel} onApplyPreset={onApplyPreset} {...available} />;
}

interface ButtonProps {
  edit: ResolvedQuickEdit;
  active: boolean;
  className?: string;
  onClick: () => void;
}

/** An icon with the quick edit's name and current value in its tooltip; colours show as swatches under it. */
function QuickEditButton({ edit, active, className, onClick }: ButtonProps) {
  const styles = useStyles2(getStyles);
  const theme = useTheme2();
  const { quickEdit, summary } = edit;
  const label = summary ? `${quickEdit.title}: ${summary.text}` : quickEdit.title;

  return (
    <Tooltip content={label} placement="top">
      <button
        type="button"
        className={cx(styles.button, className, active && styles.active)}
        aria-label={label}
        aria-pressed={active}
        onClick={onClick}
      >
        <Icon name={quickEdit.icon} />
        {summary?.swatches && (
          <span className={styles.swatches} aria-hidden>
            {summary.swatches.map((color, index) => (
              <span
                key={index}
                className={styles.swatch}
                style={{ background: theme.visualization.getColorByName(color) }}
              />
            ))}
          </span>
        )}
      </button>
    </Tooltip>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  // Sized like the popover's other actions, so the popover keeps its height whichever set it shows.
  button: css({
    position: 'relative',
    display: 'inline-flex',
    alignItems: 'center',
    justifyContent: 'center',
    width: 16,
    height: 16,
    padding: 0,
    border: 'none',
    background: 'transparent',
    color: theme.colors.text.primary,
    cursor: 'pointer',
    '&:hover': {
      color: theme.colors.text.maxContrast,
    },
    '&:focus-visible': {
      outline: `2px solid ${theme.colors.primary.main}`,
      outlineOffset: 2,
      borderRadius: theme.shape.radius.default,
    },
  }),
  // Primary text can be neutral in a theme; the accent always marks the open card, also while hovered.
  active: css({
    '&, &:hover': {
      color: theme.colors.accent.text,
    },
  }),
  swatches: css({
    position: 'absolute',
    bottom: -4,
    left: '50%',
    transform: 'translateX(-50%)',
    display: 'inline-flex',
    gap: 1,
  }),
  swatch: css({
    width: 4,
    height: 4,
    borderRadius: theme.shape.radius.circle,
  }),
});
