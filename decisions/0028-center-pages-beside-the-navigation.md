---
status: accepted
date: 2026-12-31
---

# Center pages beside the navigation

## Context

On wide screens a list can stretch across the window while a form leaves most of the space on its right. Collapsing the navigation changes the available width.

## Options

- Keep the left-aligned frames from 0018, full width or 48rem.
- Center each page in the space beside the navigation and limit its width.

## Decision

Use one shared page frame from `@ostendorf-cloud/ui` per view. Center it in the available space, up to 1280px wide. Settings and account use the 880px settings frame.

Keep the rest of [0018](0018-each-kind-of-element-in-the-web-app-has-one-form.md). The back link stays above the title, the primary action beside it, then the introduction and filters. Rules 2 through 8 still govern lists and cards, badges and formatting, buttons, dialogs and forms, page states, the top row and charts.

## Consequences

- Detail pages use the same outer width as lists. Text and fields can stay narrower inside the frame.
- The shared settings and account pages supply their own frame.
- Check both side gaps with the navigation open and collapsed.
