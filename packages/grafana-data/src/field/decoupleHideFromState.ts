import { fieldMatchers } from '../transformations/matchers';
import { hasValidFieldMatcherOptions } from '../transformations/matchers/fieldMatcherOptions';
import { type DataFrame } from '../types/dataFrame';
import { type FieldConfigSource } from '../types/fieldOverrides';

/**
 *
 * moves each field's config.custom.hideFrom to field.state.hideFrom
 * and mutates original field.config.custom.hideFrom to one with explicit overrides only, (without the ad-hoc stateful __system override from legend toggle)
 */
export function decoupleHideFromState(frames: DataFrame[], fieldConfig: FieldConfigSource) {
  frames.forEach((frame) => {
    frame.fields.forEach((field) => {
      const hideFrom = {
        legend: false,
        tooltip: false,
        viz: false,
        ...fieldConfig.defaults.custom?.hideFrom,
      };

      // with ad hoc __system override applied. Fields are mutated below and panels can be handed the same
      // fields again (e.g. remounted with cached field config data), at which point config.custom.hideFrom
      // no longer carries the ad hoc override, so the state captured on the first pass has to win.
      const hideFromState = field.state?.hideFrom ?? field.config.custom?.hideFrom;

      fieldConfig.overrides.forEach((o) => {
        if ('__systemRef' in o) {
          return;
        }

        // Skip rules that applyFieldOverrides also skips, so a bad saved rule cannot throw here
        const info = fieldMatchers.getIfExists(o.matcher.id);
        if (!info || !hasValidFieldMatcherOptions(o.matcher.id, o.matcher.options)) {
          return;
        }

        if (info.get(o.matcher.options)(field, frame, frames)) {
          for (const p of o.properties) {
            if (p.id === 'custom.hideFrom') {
              Object.assign(hideFrom, p.value);
            }
          }
        }
      });

      field.state = {
        ...field.state,
        hideFrom: {
          ...hideFromState,
        },
      };

      // original with perm overrides
      field.config.custom = field.config.custom ?? {};
      field.config.custom.hideFrom = hideFrom;
    });
  });
}
