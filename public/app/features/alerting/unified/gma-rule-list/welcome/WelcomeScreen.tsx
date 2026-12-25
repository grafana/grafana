import { css } from '@emotion/css';
import { useCallback, useEffect, useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { reportInteraction } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient, useUserStorage } from '@grafana/runtime/internal';
import { Button, IconButton, LinkButton, Stack, useStyles2 } from '@grafana/ui';
import { ModalBase } from '@grafana/ui/internal';
import { SplashScreenNav } from 'app/core/components/SplashScreenModal/SplashScreenNav';
import { SplashScreenSlide } from 'app/core/components/SplashScreenModal/SplashScreenSlide';
import { type SplashFeature, getSplashScreenConfig } from 'app/core/components/SplashScreenModal/splashContent';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import { canImportRulesToGMA } from '../../components/import-to-gma/useCanImportToGMA';
import { useDataSourcesForRules } from '../../hooks/useDataSourcesForRules';
import { useRouteProxyActive } from '../../plugin-proxy/withRouteProxy';
import { SupportedPlugin } from '../../types/pluginBridges';
import { ALERTING_PATHS } from '../../utils/navigation';

import dataSourceRulesImage from './images/data-source-rules.svg';
import foldersImage from './images/folders.svg';
import intervalsImage from './images/intervals.svg';
import introImage from './images/intro.svg';
import pagesImage from './images/pages.svg';
import ruleSequencesImage from './images/rule-sequences.svg';
import savedSearchesImage from './images/saved-searches.svg';

// shortcut: placeholder until the blog post is published, swap in its URL then.
const BLOG_POST_URL = 'https://grafana.com/blog/';

const RULE_SEQUENCES_DOCS_URL = 'https://grafana.com/docs/grafana/latest/alerting/alerting-rules/rule-sequences/';

const DISMISSED_KEY = 'gmaOnlyListWelcomeDismissed';

type WelcomeButton =
  | 'get_started'
  | 'read_whats_new'
  | 'read_rule_sequences_docs'
  | 'import_data_source_rules'
  | 'install_plugin';

/** Shown once per user on the GMA-only Alert rules and Recording rules pages. */
export function WelcomeScreen() {
  const { shouldShow, dismiss, markSeen } = useShouldShowWelcome();
  const { items: externalSources, isLoading } = useDataSourcesForRules();
  const pluginActive = useRouteProxyActive();
  const [activeIndex, setActiveIndex] = useState(0);
  const styles = useStyles2(getStyles);

  if (!shouldShow || isLoading) {
    return null;
  }

  const slides = getSlides(externalSources.length > 0);
  const total = slides.length;
  const activeSlide = slides[activeIndex];
  const goToPrev = () => setActiveIndex((i) => (i - 1 + total) % total);
  const goToNext = () => setActiveIndex((i) => (i + 1) % total);

  const onClose = () => {
    trackWelcomeDismissed(activeSlide.id);
    dismiss();
  };
  const onButton = (button: WelcomeButton) => {
    trackWelcomeButtonClicked(button, activeSlide.id);
    // Docs links open a new tab, so the screen stays open here; it still counts as seen.
    button === 'read_whats_new' || button === 'read_rule_sequences_docs' ? markSeen() : dismiss();
  };

  const onDataSourceRulesSlide = activeSlide.id === 'data-source-rules';
  const showImport = onDataSourceRulesSlide && canImportRulesToGMA();
  const showInstall =
    onDataSourceRulesSlide && !pluginActive && contextSrv.hasPermission(AccessControlAction.PluginsInstall);

  const footer = (
    <Stack direction="column" gap={2} flex={1}>
      <SplashScreenNav
        activeIndex={activeIndex}
        total={total}
        onPrev={goToPrev}
        onNext={goToNext}
        onGoTo={setActiveIndex}
      />
      <Stack direction="row" gap={1} justifyContent="flex-end">
        {showImport && (
          <LinkButton
            href={ALERTING_PATHS.IMPORT_DATASOURCE_MANAGED_RULES}
            variant="secondary"
            onClick={() => onButton('import_data_source_rules')}
          >
            <Trans i18nKey="alerting.gma-rule-list.welcome.import">Import to Grafana</Trans>
          </LinkButton>
        )}
        {showInstall && (
          <LinkButton
            href={`/plugins/${SupportedPlugin.PrometheusAlerting}`}
            variant="secondary"
            onClick={() => onButton('install_plugin')}
          >
            <Trans i18nKey="alerting.gma-rule-list.welcome.install-plugin">Install the plugin</Trans>
          </LinkButton>
        )}
        {activeSlide.id === 'rule-sequences' && (
          <LinkButton
            href={RULE_SEQUENCES_DOCS_URL}
            target="_blank"
            rel="noopener noreferrer"
            icon="external-link-alt"
            variant="secondary"
            fill="outline"
            onClick={() => onButton('read_rule_sequences_docs')}
          >
            <Trans i18nKey="alerting.gma-rule-list.welcome.rule-sequences.docs">Read the docs</Trans>
          </LinkButton>
        )}
        {!showImport && !showInstall && activeSlide.id !== 'rule-sequences' && (
          <LinkButton
            href={BLOG_POST_URL}
            target="_blank"
            rel="noopener noreferrer"
            icon="external-link-alt"
            variant="secondary"
            fill="outline"
            onClick={() => onButton('read_whats_new')}
          >
            <Trans i18nKey="alerting.gma-rule-list.welcome.read-whats-new">Read what&apos;s new</Trans>
          </LinkButton>
        )}
        <Button onClick={() => onButton('get_started')}>
          <Trans i18nKey="alerting.gma-rule-list.welcome.get-started">Get started</Trans>
        </Button>
      </Stack>
    </Stack>
  );

  return (
    <ModalBase
      isOpen
      onDismiss={onClose}
      aria-label={t('alerting.gma-rule-list.welcome.aria-label', "What's new in the alert rule list")}
      className={styles.modal}
    >
      {/* eslint-disable-next-line jsx-a11y/no-static-element-interactions */}
      <div
        className={styles.container}
        onKeyDown={(e) => {
          if (e.key === 'ArrowLeft') {
            goToPrev();
          } else if (e.key === 'ArrowRight') {
            goToNext();
          }
        }}
      >
        <IconButton
          name="times"
          size="lg"
          onClick={onClose}
          aria-label={t('alerting.gma-rule-list.welcome.close', 'Close')}
          className={styles.closeButton}
        />
        <SplashScreenSlide feature={activeSlide} footer={footer} />
      </div>
    </ModalBase>
  );
}

function useShouldShowWelcome() {
  const [shouldShow, setShouldShow] = useState(false);
  const storage = useUserStorage('alerting');
  const splashStorage = useUserStorage('grafana-splash-screen');

  useEffect(() => {
    const splashEnabled = getFeatureFlagClient().getBooleanValue(FlagKeys.SplashScreen, false);
    Promise.all([storage.getItem(DISMISSED_KEY), splashEnabled ? splashStorage.getItem('dismissedVersion') : null])
      .then(([dismissed, splashDismissedVersion]) => {
        // Grafana's own splash shows on this visit unless its current version was dismissed; ours waits for the next.
        const splashShowing = splashEnabled && splashDismissedVersion !== getSplashScreenConfig().version;
        setShouldShow(dismissed !== 'true' && !splashShowing);
      })
      // Without storage the dismissal can't be kept, so showing it would repeat on every visit.
      .catch(() => {});
  }, [storage, splashStorage]);

  const markSeen = useCallback(() => storage.setItem(DISMISSED_KEY, 'true'), [storage]);
  const dismiss = useCallback(() => {
    markSeen();
    setShouldShow(false);
  }, [markSeen]);

  return { shouldShow, dismiss, markSeen };
}

function getSlides(hasExternalSources: boolean): SplashFeature[] {
  const badgeText = t('alerting.gma-rule-list.welcome.badge', 'NEW ALERTING RULE LIST');
  const slides: SplashFeature[] = [
    {
      id: 'intro',
      icon: 'list-ui-alt',
      badgeText,
      accentColor: 'dark-orange',
      title: t('alerting.gma-rule-list.welcome.intro.title', 'Meet the new alert rule list'),
      subtitle: t(
        'alerting.gma-rule-list.welcome.intro.subtitle',
        'Alert rules and recording rules now have a list built for Grafana-managed rules'
      ),
      bullets: [
        t(
          'alerting.gma-rule-list.welcome.intro.bullet-features',
          'Browse by folder, filter your search, and save searches you use often'
        ),
        t('alerting.gma-rule-list.welcome.intro.bullet-next', 'The next slides explain what changed'),
      ],
      heroImageUrl: introImage,
    },
    {
      id: 'intervals',
      icon: 'clock-nine',
      badgeText,
      accentColor: 'primary',
      title: t('alerting.gma-rule-list.welcome.intervals.title', 'Evaluation groups are gone'),
      subtitle: t('alerting.gma-rule-list.welcome.intervals.subtitle', 'Each rule now has its own evaluation interval'),
      bullets: [
        t(
          'alerting.gma-rule-list.welcome.intervals.bullet-kept',
          'Every rule keeps the interval of the group it was in'
        ),
        t(
          'alerting.gma-rule-list.welcome.intervals.bullet-legacy',
          'Admins can turn groups into folders on the Legacy groups tab'
        ),
      ],
      heroImageUrl: intervalsImage,
    },
    {
      id: 'folders',
      icon: 'folder-open',
      badgeText,
      accentColor: 'success',
      title: t('alerting.gma-rule-list.welcome.folders.title', 'Browse your rules by folder'),
      subtitle: t(
        'alerting.gma-rule-list.welcome.folders.subtitle',
        'Folders are now the way to organize and find your rules'
      ),
      bullets: [
        t('alerting.gma-rule-list.welcome.folders.bullet-open', 'Open a folder to see its rules and subfolders'),
        t('alerting.gma-rule-list.welcome.folders.bullet-list', 'Switch to the list view to search across all folders'),
      ],
      heroImageUrl: foldersImage,
    },
    {
      id: 'pages',
      icon: 'list-ul',
      badgeText,
      accentColor: 'dark-purple',
      title: t('alerting.gma-rule-list.welcome.pages.title', 'One page each for alert rules and recording rules'),
      subtitle: t(
        'alerting.gma-rule-list.welcome.pages.subtitle',
        'Alert rules and recording rules no longer share a list'
      ),
      bullets: [t('alerting.gma-rule-list.welcome.pages.bullet-filters', 'Each page has its own search and filters')],
      heroImageUrl: pagesImage,
    },
    {
      id: 'rule-sequences',
      icon: 'multi-step',
      badgeText: t('alerting.gma-rule-list.welcome.rule-sequences.badge', 'NEW FEATURE · PUBLIC PREVIEW'),
      accentColor: 'success',
      title: t('alerting.gma-rule-list.welcome.rule-sequences.title', 'Rule sequences'),
      subtitle: t(
        'alerting.gma-rule-list.welcome.rule-sequences.subtitle',
        'A sequence evaluates rules that build on each other, in a set order, on one interval'
      ),
      bullets: [
        t(
          'alerting.gma-rule-list.welcome.rule-sequences.bullet-order',
          'Recording rules run first, then the alert rules that query their results'
        ),
        t(
          'alerting.gma-rule-list.welcome.rule-sequences.bullet-interval',
          "The sequence's interval replaces the interval of each rule in it"
        ),
        t(
          'alerting.gma-rule-list.welcome.rule-sequences.bullet-list',
          'Set them up with the API or Terraform, then find them in the list'
        ),
      ],
      heroImageUrl: ruleSequencesImage,
    },
    {
      id: 'saved-searches',
      icon: 'search',
      badgeText,
      accentColor: 'dark-orange',
      title: t('alerting.gma-rule-list.welcome.saved-searches.title', 'Your saved searches carry over'),
      subtitle: t(
        'alerting.gma-rule-list.welcome.saved-searches.subtitle',
        'Compatible saved searches are copied to the new pages'
      ),
      bullets: [
        t(
          'alerting.gma-rule-list.welcome.saved-searches.bullet-match',
          'Each search lands on the page for the kind of rule it finds'
        ),
      ],
      heroImageUrl: savedSearchesImage,
    },
  ];

  if (hasExternalSources) {
    // Missing rules are the change users notice first, so it comes right after the intro.
    slides.splice(1, 0, {
      id: 'data-source-rules',
      icon: 'eye-slash',
      badgeText,
      accentColor: 'primary',
      title: t(
        'alerting.gma-rule-list.welcome.data-source-rules.title',
        'Data source-managed rules are no longer supported'
      ),
      subtitle: t(
        'alerting.gma-rule-list.welcome.data-source-rules.subtitle',
        "Your data sources keep running them, but you can't view or edit them here"
      ),
      bullets: [
        t(
          'alerting.gma-rule-list.welcome.data-source-rules.bullet-import',
          'Import them to Grafana to manage them here'
        ),
        t(
          'alerting.gma-rule-list.welcome.data-source-rules.bullet-plugin',
          'Or install the Prometheus Alerting plugin to see them'
        ),
      ],
      heroImageUrl: dataSourceRulesImage,
    });
  }

  return slides;
}

function trackWelcomeDismissed(slide: string) {
  reportInteraction('grafana_alerting_gma_welcome_dismissed', { slide });
}

function trackWelcomeButtonClicked(button: WelcomeButton, slide: string) {
  reportInteraction('grafana_alerting_gma_welcome_button_clicked', { button, slide });
}

const getStyles = (theme: GrafanaTheme2) => ({
  modal: css({
    width: '860px',
    maxWidth: '95vw',
    height: '440px',
    maxHeight: '85vh',
    padding: 0,
    overflow: 'hidden',
  }),
  container: css({
    position: 'relative',
    height: '100%',
  }),
  closeButton: css({
    position: 'absolute',
    top: theme.spacing(1),
    right: theme.spacing(1),
    zIndex: 1,
    color: theme.colors.text.secondary,
  }),
});
