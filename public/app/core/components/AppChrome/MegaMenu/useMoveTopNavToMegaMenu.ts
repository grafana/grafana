import { useFlagGrafanaMoveTopNavToMegaMenu, useFlagGrafanaNavigationAdminSubNav } from '@grafana/runtime/internal';

/** Admin needs its sub navigation before it can be a single link in the mega menu footer. */
export function useMoveTopNavToMegaMenu() {
  const moveTopNavToMegaMenu = useFlagGrafanaMoveTopNavToMegaMenu();
  const adminSubNav = useFlagGrafanaNavigationAdminSubNav();
  return moveTopNavToMegaMenu && adminSubNav;
}
