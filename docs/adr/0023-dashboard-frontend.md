# 23. Dashboard frontend

## Status

Accepted

## Context

One page, maintained by Go developers, shipped inside the binary. It should follow the practices of the team's other web projects (rpg-folio): the web platform instead of a framework, accessibility as a floor.

## Decision

- No framework and no build step: native ES modules, custom elements, `<template>`, native CSS nesting and container queries.
- Colours as `oklch` tokens on `:root`, light and dark through `prefers-color-scheme`.
- Types with JSDoc, checked by the editor.
- Files in `web/dashboard/`, embedded with `go:embed`; the binary stays self-contained.
- Relative URLs only (ADR 0014).
- Accessibility: keyboard only works, focus always visible, the live feed in an `aria-live="polite"` region, `prefers-reduced-motion` respected.
- Tooling with pnpm, development only: ESLint, Prettier, and a Playwright smoke test against the real server with a fake store. CI runs all three.

## Consequences

- No `node_modules` in the binary and no build to forget: what is in the repository is what is served.
- Only browsers with these features are supported (current Chrome, Firefox, Safari).
- Node is needed only to lint and test the page.
