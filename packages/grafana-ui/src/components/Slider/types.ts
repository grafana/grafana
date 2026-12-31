import { type SliderMarks } from '@grafana/data';

import { type Orientation } from '../../types/orientation';

interface CommonSliderProps {
  min: number;
  max: number;
  orientation?: Orientation;
  /** Set current positions of handle(s). If only 1 value supplied, only 1 handle displayed. */
  reverse?: boolean;
  step?: number;
  tooltipAlwaysVisible?: boolean;
  /** Marks on the slider. The key determines the position, and the value determines what will show. If you want to set the style of a specific mark point, the value should be an object which contains style and label properties. */
  marks?: SliderMarks;
  /** If the value is true, it means a continuous value interval, otherwise, it is a independent value. */
  included?: boolean;
  /** Controls visibility of the input field. Defaults to true. */
  showInput?: boolean;
  // No `data-*` index signature, although the sliders forward `data-*` attributes. JSX accepts them without one, and
  // an interface has no implicit index signature, so adding one would reject interface-typed props.
}
export interface SliderProps extends CommonSliderProps {
  value?: number;
  onChange?: (value: number) => void;
  onAfterChange?: (value?: number) => void;
  formatTooltipResult?: (value: number) => number;
  ariaLabelForHandle?: string;
  inputId?: string;
}

export interface RangeSliderG14Props extends CommonSliderProps {
  /** Initial handle positions for an uncontrolled slider. */
  defaultValue?: number[];
  ariaLabelForHandle?: string[];
  /** Controlled handle positions. Update through onChange to allow interaction. */
  value?: number[];
  onChange?: (value: number[]) => void;
  onAfterChange?: (value?: number[]) => void;
  formatTooltipResult?: (value: number) => number | string;
}

export interface RangeSliderProps extends Omit<RangeSliderG14Props, 'value'> {
  /**
   * @deprecated `value` is now `defaultValue`. A controlled version of `RangeSlider` will release as a breaking change in Grafana 14. It can be used temporarily until then via the unstable API (`import { RangeSliderG14 as RangeSlider } from '@grafana/ui/unstable';`)
   */
  value?: number[];
}
