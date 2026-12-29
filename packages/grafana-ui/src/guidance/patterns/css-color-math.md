# Deriving colors in CSS

Prefer native CSS color functions for values used in CSS declarations when the supported browsers can express the operation.

For example, use a theme color at 25% opacity for a background in an Emotion style.

```tsx
backgroundColor: `rgb(from ${theme.colors.primary.main} r g b / 0.25)`,
```

This replaces the source color's alpha, including when the source is already translucent.
