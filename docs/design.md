# Design

How the web app looks and behaves. What each screen must do is in the [requirements](requirements.md), and the tools are in [ADR 0010](adr/0010-api-contract-frontend.md).

**Status:** decided by Mateus on 2026-12-24

**Values:** Mateus settled the colors, sizes and corners under [Colors](#colors) and [Type and shape](#type-and-shape) in slice 59, seeing the running app. Any new value must follow the quality rules.

## Direction

Quiet and direct: a centered column, one thing at a time, and data summed up in plain sentences before the details. When in doubt, remove.

- **Dark theme only.** There is no light theme and no control to change it.
- **Handmade components**, with Tailwind on native HTML elements. No component library. If a screen needs something the platform does not offer, stop and ask.
- **Charts use Recharts**, added in slice 62. Rankings are plain lists.

## Quality rules

The reviewer checks each one against the running app, on the narrow screen first.

1. **Mobile-first.** Every screen is designed and built for 360 px first. Styles without a breakpoint describe the narrow screen, and `sm:` and up only add to it. No `max-*` breakpoints.
2. From 360 px up, the page never scrolls sideways. Only the table of visits scrolls, inside its own area.
3. Everything works with the keyboard alone, and the focus is always visible.
4. Text has a contrast of at least 4.5:1. Icons, field borders and chart bars have at least 3:1.
5. No information depends on color alone. A status always has its name.
6. Every field has a visible label. Its error appears next to it and says how to fix it.
7. Buttons and fields are at least 40 px tall.
8. Every screen with data defines its loading, empty and error states. A button in progress does not accept a second click.
9. Motion is rare and disappears when the system asks for reduced motion.
10. **A permanent action is never one click away.** It asks for confirmation and says what will happen.

## Colors

Defined once in the Tailwind theme and used by role. Screens never use a raw color or a color from the default Tailwind palette.

| Role | Value | Use |
|---|---|---|
| `background` | `#1b161a` | Page |
| `surface` | `#252024` | Cards, fields, dialogs |
| `line` | `#4c414a` | Dividers and card borders, decorative only |
| `field` | `#85767f` | Borders of fields and secondary buttons |
| `text` | `#f0e9ee` | Main text |
| `muted` | `#aea0aa` | Labels and secondary text |
| `accent` | `#d65f90` | Main button, chart and ranking bars |
| `on-accent` | `#25101a` | Text on `accent` |
| `accent-strong` | `#ec8fb3` | Highlighted text, active status and focus ring |
| `danger` | `#ff7a59` | Errors and the button that confirms a permanent action |

## Type and shape

- **Figtree**, with its file and its license (OFL) in the repository. The app never calls a font service.
- Digits in tables, rankings and chart labels have equal width (`tabular-nums`).
- Content is centered, and cards have a border, not a shadow.
- Body text of 16 px, secondary text of 14 px and never below 13 px, content at most 960 px wide, single cards at most 480 px wide, and a header that fills the window, and corners of 12 px.

## Components

Built in slice 59, in `web/src/ui/`. A feature uses them instead of creating its own version.

| Component | Behavior |
|---|---|
| Button | Main, secondary and danger, each with an in-progress state |
| Field | Label, hint and error, linked to the input for screen readers |
| Password field | A Field with a button that shows or hides what was typed, hidden at first. Used wherever a password is set or changed, not in the login |
| Icon | One set of inline SVG, handmade, in the color of the text. A button with only an icon has an accessible name and a tooltip |
| Card | Groups a form or a list |
| Status | Shape and name: filled dot for active, ring for expired, dash for deactivated |
| Notice | Information, success or error, announced to screen readers |
| Toast | For the failure of an action that has no place on the page, such as the logout. Over the content, announced, and closed by the person |
| Dialog | Native `<dialog>`. Starts with the focus on the safe option, and Esc cancels. While the action runs, neither Esc nor the safe option closes it, because the request was already sent |
| Copy button | Confirms on the button itself. If copying fails, it says so |
| Loading, empty and error states | The empty state says what to do next, and the error offers a retry. When they fill a page, they are larger and centered in it, the error with a warning icon |

## Screens

| Address | Screen | Built in |
|---|---|---|
| `/` | Links: creation form, with the list below | 61 |
| `/links/{id}` | One link: summary, actions and metrics | 61, 62 |
| `/login`, `/signup`, `/forgot-password` | One centered card each | 60 |
| `/verify-email`, `/reset-password` | Opened from an email | 60 |
| `/account` | Email, verification status and password change | 60 |

Sign-up, reset and password change ask for the new password twice, and say next to the second field when they differ. Only the first is sent.

There is no landing page. Without a session, `/`, `/links/{id}` and `/account` lead to the login, which returns to the requested page. The header shows the email, which opens `/account`, and the logout.

### Links

- The form shows the destination. "Add alias or expiration" reveals the other two fields, and stays open when one of them has an error.
- After creation, the short address appears highlighted, with "Copy address".
- An unverified account sees a notice with "Resend email" in place of the form.
- Each row shows the short address, destination, status and creation date, with "Copy" as its only action. The row leads to the link.
- "Load more" brings the next page.

### One link

- It opens with a sentence, such as "4,812 visits since 3 November, the last one today at 14:32 UTC". A link with no visits has its own sentence.
- "Deactivate" exists only here. Its dialog says that it is permanent and may take up to 5 s.
- "Last 30 days" is a separate section with its own total, so that it is never confused with the total since creation.
- In order: chart, rankings, individual visits. If one of them fails, the others stay on the screen.

### Chart

- Bars in `accent`, by day or by hour, with few grid lines and the axis starting at zero.
- The value of each bar appears on hover, touch and keyboard focus. The same data is available as a table.
- With no visits, a sentence replaces the chart.
- Times are in UTC, and the screen says so.
