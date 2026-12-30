import { useMemo } from 'react';
import { useLocation } from 'react-router-dom-v5-compat';

import { type NavModelItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';
import { useSelector } from 'app/types/store';

import { isGranted } from '../hooks/abilities/abilityUtils';
import { useGlobalAlertGroupAbility } from '../hooks/abilities/alertmanager/useAlertGroupAbility';
import { AlertGroupAction } from '../hooks/abilities/types';
import { ALERTING_PATHS, NAV_IDS } from '../utils/navigation';

/**
 * Check if user has permission to view alerts
 * Checks both internal and external permissions to match backend behavior
 */
function canViewAlerts(): boolean {
  return (
    contextSrv.hasPermission(AccessControlAction.AlertingRuleRead) ||
    contextSrv.hasPermission(AccessControlAction.AlertingRuleExternalRead)
  );
}

/**
 * Returns the correct navigation settings for Alert activity pages.
 *
 * Alert activity pages appear as tabs under "Alert activity", so we build a tabbed navigation structure.
 */
export function useAlertActivityNav() {
  const location = useLocation();
  const navIndex = useSelector((state) => state.navIndex);

  const alertActivityNav = navIndex[NAV_IDS.ALERT_ACTIVITY];

  const canViewActiveNotifications = isGranted(useGlobalAlertGroupAbility(AlertGroupAction.View));

  // Build tabs based on permissions - memoized to avoid recreating on every render
  const tabs = useMemo(() => {
    if (!alertActivityNav) {
      return [];
    }

    const tabItems: NavModelItem[] = [];

    if (canViewAlerts()) {
      tabItems.push({
        id: 'alert-activity-alerts',
        text: t('alerting.navigation.alerts', 'Alerts'),
        url: ALERTING_PATHS.ALERTS,
        active: location.pathname === ALERTING_PATHS.ALERTS,
        parentItem: alertActivityNav,
      });
    }

    if (canViewActiveNotifications) {
      tabItems.push({
        id: 'alert-activity-notifications',
        text: t('alerting.navigation.active-notifications', 'Active notifications'),
        url: ALERTING_PATHS.ALERT_GROUPS,
        active: location.pathname === ALERTING_PATHS.ALERT_GROUPS,
        parentItem: alertActivityNav,
      });
    }

    return tabItems;
  }, [location.pathname, alertActivityNav, canViewActiveNotifications]);

  if (!alertActivityNav) {
    // Fallback if the nav item doesn't exist (e.g. alertingTriage is off)
    return {
      navId: 'alert-alerts',
    };
  }

  // Create pageNav that represents the Alert activity page with tabs as children
  // Don't show tabs bar if only one tab exists (avoids wasting vertical space)
  const pageNav: NavModelItem = {
    ...alertActivityNav,
    children: tabs.length > 1 ? tabs : undefined,
  };

  return {
    navId: NAV_IDS.ALERT_ACTIVITY,
    pageNav,
  };
}

/**
 * Return type for navigation hooks
 */
interface NavHookResult {
  navId: string;
  pageNav?: NavModelItem;
}

/**
 * Factory function to create navigation hooks for alert activity pages.
 * This allows us to have consistent navigation behavior across all alert activity pages.
 */
function createNavHook(legacyNavId: string) {
  return function useNavHook(): NavHookResult {
    const alertActivityNav = useAlertActivityNav();

    // When the alert-activity nav item doesn't exist (e.g. alertingTriage is off), the hook
    // falls back to 'alert-alerts'. For pages whose own navId is not
    // 'alert-alerts' (e.g. groups), we should use their own navId.
    if (alertActivityNav.navId === 'alert-alerts' && legacyNavId !== 'alert-alerts') {
      return { navId: legacyNavId };
    }
    return alertActivityNav;
  };
}

/**
 * Navigation hook for Alerts page (Triage)
 */
export const useAlertsNav = createNavHook('alert-alerts');

/**
 * Navigation hook for Active Notifications page (Alert Groups)
 */
export const useAlertGroupsNav = createNavHook('groups');
