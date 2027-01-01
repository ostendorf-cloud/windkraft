---
status: superseded
superseded_by: 0028
date: 2026-12-25
---

# Each kind of element in the web app has one form

## Context

The pages of `apps/app` show the same kind of element in different ways:

1. Page frame: Projects, Runners and Hosts have the primary button beside the title, Tasks in the filter row. Overview, Settings and the session and workflow details build their own title. Task details are narrow and centered, Settings is narrow and left.
2. Lists: Tasks, Inbox, Sessions and Projects use rows, Incoming, Releases, Runners and Hosts use cards. At 390 px the Sessions title gets a few letters per line and the page scrolls sideways.
3. Badges and dates: Sessions shows "40 seconds ago", Releases "Dec 22, 2026", Activity "12/24/26".
4. Buttons: "New runner" beside "Add host", "Save" beside "Save the default".
5. Dialogs: Cancel is left in a confirm dialog and right in a form dialog. "Cancel the task" is not red in the light theme.
6. States: Tasks shows an error with a title and an icon, Overview and Settings without. Board and Usage load as the same five bars.
7. The line at the top: it sits above every page and takes three rows at 390 px.
8. Charts: the account chart of Overview cuts off its axis numbers. Usage writes "13.7M", Overview writes the full number.

## Options

- Keep each page as it is.
- Unify by kind, with the tokens, accent color and font that exist.
- A new design.

For the line at the top: keep it, one quiet row (sketch A), limits in the sidebar (sketch B), or one chip only for a paused or low limit (sketch C).

## Decision

Unify by kind.

| Kind | Form | Where |
|---|---|---|
| 1 Page frame | Title with the primary button beside it, then intro, then filters. Back link above the title of a detail page. Two widths, both left: full for lists and charts, 48rem for reading and forms. | `ViewFrame` in `apps/app`, rule in skill `web-app` |
| 2 Lists, rows, cards | One item per row: title, one line below, badges and time at the end, under the text on a phone. One button per row, the rest in a menu. Cards only for runners, hosts, accounts, releases and charts. Tables only for numbers in columns. | `apps/app` with `UiItem`, `UiCard`, `UiTable` |
| 3 Badges, colors, dates, numbers | State is a badge: red only if a person must act or something is broken, otherwise outline. Origin and labels are gray, priority is text. Lists show relative time, details the date and time with a four-digit year. UTC is named. One color per state, also in charts. | `useFormat` and tokens in `apps/app` |
| 4 Buttons | Verb and object (skill `ui-text`): "Create" for what windkraft makes, "Add" for what exists outside it, "Delete" destroys, "Remove" takes out of a list. One filled button per page or form. | `apps/app` |
| 5 Dialogs and forms | Every dialog is a form or a confirm dialog. Cancel comes before the action, on a phone below it. A destructive action is red in both themes. No description that repeats the title. | footer and red action in `@ostendorf-cloud/ui`, the rest in `apps/app` |
| 6 Empty, loading, error | The four states of skill `web-app`, also for a section of a page: error with icon, sentence and retry. Empty with the next step. Skeleton in the shape of the content. | `apps/app` with `UiEmpty`, `UiAlert`, `UiSkeleton` |
| 7 The line at the top | Sketch A: one quiet row without a border, small and muted. A phone header shows only the number of items that need a person, so it stays visible, and the worst limit. An orchestrator that does not react stays in the row, on a phone as a notice on the page. | `apps/app` |
| 8 Charts | Card with title, one sentence, chart, legend. Short numbers, no cut off labels, one height. Drawn with the chart component of the library (skill `ui-components`). | `UiChartContainer` from `@ostendorf-cloud/ui` |

## Consequences

- Each kind is one pull request.
- A new page uses the shared components.
- Kind 5 needs a release of `@ostendorf-cloud/ui` first. Kind 8 replaces the SVG charts of `apps/app`.
