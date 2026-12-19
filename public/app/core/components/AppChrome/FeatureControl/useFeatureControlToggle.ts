import { t } from '@grafana/i18n';
import { getPreviewAssetsFolder } from 'app/core/utils/previewAssets';

import { useFeatureControlContext } from './FeatureControlProvider';

/**
 * What any control that opens the feature control panel needs: whether it is open, whether something is
 * overridden (so the control should stand out), the label to announce, and how to toggle it.
 * Callers still check `isAccessible` themselves, so the code of a control stays out of the main bundle.
 */
export function useFeatureControlToggle() {
  const { isOpen, setIsOpen, overrides } = useFeatureControlContext();

  return {
    isOpen,
    isActive: overrides.length > 0 || Boolean(getPreviewAssetsFolder()),
    label: t('feature-control.button.aria-label', 'Feature control'),
    tooltip: isOpen
      ? t('feature-control.button.close-tooltip', 'Close feature control')
      : t('feature-control.button.open-tooltip', 'Open feature control'),
    toggle: () => setIsOpen(!isOpen),
  };
}
