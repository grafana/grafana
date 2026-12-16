# Deriving colors in CSS

Prefer native CSS color functions for values used in CSS declarations when the supported browsers can express the operation.
For example, use `rgb(from var(--divider-color) r g b / 0.25)` to set a divider color's alpha to 25%.
This replaces the source color's alpha, including when the source is already translucent.
