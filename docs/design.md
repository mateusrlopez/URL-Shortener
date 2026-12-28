# Design

How the web app looks and behaves. What each screen must do is in the [requirements](requirements.md), and the tools are in [ADR 0010](adr/0010-api-contract-frontend.md).

**Status:** decided by Mateus on 2026-12-24, and reviewed by them the same day over mockups of the account, the links and one link, then of every account screen, then of the links, and then of the metrics

**Values:** Mateus settled the colors, sizes and corners under [Colors](#colors) and [Type and shape](#type-and-shape) in slice 59, seeing the running app, and in that review. Any new value must follow the quality rules.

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
6. Every field has a visible label. Its error appears below it, with a warning icon, takes the place of the hint, and says how to fix it.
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
| `notice-info` | `#372e35` | Fill of an information notice |
| `notice-success` | `#43283a` | Fill of a success notice, and of the address just created |
| `notice-error` | `#442822` | Fill of an error notice and of the toast |

## Type and shape

- **Figtree**, with its file and its license (OFL) in the repository. The app never calls a font service.
- Digits in tables, rankings and chart labels have equal width (`tabular-nums`).
- Content is centered, and cards have a border, not a shadow.
- Body text of 16 px, secondary text of 14 px and never below 13 px.
- Two texts stand out, and no other uses their sizes: the address just created, of 40 px (28 px on the narrow screen), and the sentence that opens a link, of 32 px (28 px).
- Line heights are whole pixels. A fraction makes the browser round the icon, the shape and the text of one row to different sides.
- The header fills the window. Content is at most 960 px wide, and a single centered card at most 480 px. That card sits at the top of the page, so that it does not move when a notice or an error appears.
- Corners of 12 px on cards and dialogs, and of 8 px on controls and notices.
- Fields fill the width of their form. From `sm:` up, buttons have the width of their text, except in a single centered card. On the narrow screen the button of a form fills the width.

## Components

The first ones were built in slice 59, and slices 60 to 62 add the rest. They live in `web/src/components/ui/`. A feature uses them instead of creating its own version.

| Component | Behavior |
|---|---|
| Button | Main, secondary and danger, each with an in-progress state |
| Icon button | Only the icon, with no visible fill or border, in an area of at least 40 x 40 px. It has an accessible name and the same visible focus as the rest |
| Icon | One handmade set of inline SVG, in the color of the text except where this document says otherwise, each centered in its box |
| Field | Label, hint and error, linked to the input for screen readers |
| Password field | A Field with an icon button inside it that shows or hides what was typed, hidden at first. What was typed never runs under the icon. The icon is in `muted`. Used wherever a password is set or changed, not in the login |
| Card | Groups a form or a list |
| Status | Shape and name: filled dot for active, ring for expired, dash for deactivated |
| Notice | Information, success or error, each with its own fill and icon and with no border, so that it never looks like a field. The icon is in `muted`, `accent-strong` or `danger`, in that order, and centered on the whole message. It holds only its message, never a question or a link. The exception is the address just created: its notice has "Copy address" and no icon. Announced to screen readers |
| Toast | For the failure of an action that has no place on the page, such as the logout. At the top of the window and centered, over the header and the content. Announced, and closed by the person |
| Dialog | Native `<dialog>`. Starts with the focus on the safe option, and Esc cancels. While the action runs, neither Esc nor the safe option closes it, because the request was already sent |
| Copy button | With text, or only the icon in a list. Confirms on the button itself, where the icon becomes a check for a moment. If copying fails, it says so |
| Toggle | Options side by side, of which the chosen one is filled with the color of the text. The group has an accessible name |
| Loading, empty and error states | The empty state says what to do next, and the error offers a retry. When they fill a page, they are larger and centered in it, the error with a warning icon |

## Screens

| Address | Screen | Built in |
|---|---|---|
| `/` | Links: creation form, with the list below | 61 |
| `/links/{id}` | One link: summary, actions and metrics | 61, 62 |
| `/login`, `/signup`, `/forgot-password` | One centered card each | 60 |
| `/verify-email`, `/reset-password` | Opened from an email | 60 |
| `/account` | Email, verification status, name change and password change | 60, 34 |

There is no landing page. Without a session, `/`, `/links/{id}` and `/account` lead to the login, which returns to the requested page. The header shows the name of the account, which opens `/account`, and the logout, or the login without a session, both as icon buttons. The login page does not show the login icon, and while the session is not known the header shows only "URL Shortener".

The name in the header is the first and the last one, as in "Mariana Costa". When both, with the space between them, have more than 24 characters, or more than 18 on the narrow screen, the last name becomes its first letter, in uppercase and with a point: "Maria Fernanda A." What still does not fit is cut with an ellipsis. Screen readers always get the full name, and there is no tooltip.

Sign-up asks for the first and the last name, before the email, each with the full width of the form, one below the other. `/account` changes them, in a card of its own, with "Save name": the header changes at once, and the session goes on. After saving, a success notice above the fields says "Name saved.". It stays while the fields are edited and while another save is on its way: it goes on if that save succeeds, the error notice takes its place if it fails, and it leaves when the form refuses a field. "Save name" stays active when nothing changed. Their errors are "Enter your first name.", "Enter your last name.", "Use at least one letter.", "Use at most 50 characters." and "Use only letters, spaces, hyphens and apostrophes."

Sign-up, reset and password change ask for the new password twice, and say next to the second field when they differ. Only the first is sent.

In the login, "Forgot your password?" is right below the password field and its error, aligned to the left, and only "Create an account" stays under the divider.

A used or expired verification email is an information notice, never says that the account is verified, and has "Already verified? Log in" under the divider, which leads to the account with a session.

### Pages outside the app

Whoever opens a short address that does not lead anywhere gets a page of the server, not of the app. So does whoever reaches an address that NGINX refuses. These pages have the look of "Page not found" in the app: the header, and the warning icon, the title and one sentence centered in the rest of the window, with the same colors, sizes and font.

| Page | Text | When |
|---|---|---|
| Link not found | There is no link at this address. | Any address of the domain of the links that is not one of a link |
| Link expired | This link has expired and no longer redirects. | AC-RED-05 |
| Link deactivated | This link was deactivated and no longer redirects. | AC-RED-06 |
| Temporarily unavailable | The link could not be opened. Try again in a moment. | The link could not be read, or no instance answers |
| Page not found | There is nothing at this address. | Another domain, or an address that NGINX refuses on the domain of the app |

- "URL Shortener" in the header is only text, and there is no button: who arrives is a visitor of the link, and the home page would lead them to a login.
- They load nothing but the font, which NGINX serves on the same domain. Without it, the text shows in the font of the system.
- Any address under `/api`, on either domain, keeps the answers of the API, which the app reads. A malformed request that NGINX refuses by itself keeps the page of NGINX.

### Words

- "Link" is only a short link. What is sent to confirm an account is a "verification email", and sending it again says "Verification email sent again." Without a session, it says "If this address is waiting for verification, we sent it a new verification email.", because the address may have nothing to receive.
- An error says what failed and what it means for the person. A failed logout says "Could not log out. You are still logged in."

### Emails

Each email opens with "Hi {first name}," and a blank line.

### Links

- The form shows the destination. "Add alias or expiration" reveals the other two fields, which then stay open, and the button moves below them. Spaces at the ends of the destination are removed before it is sent.
- The hint of the destination says that it cannot be changed later. Once an address is typed, the hint also shows it in full, with its domain in bold: "Goes to https://**cafe.example**/menus. It cannot be changed later." It wraps and is never cut.
- The hint of the alias shows the end of the address, in lowercase: "Your address will end in **/a/winter-menu**. It cannot be changed later." An alias that is not available is an error of its field.
- Expiration is typed in local time. Its hint names the time zone and gives the same instant in UTC. When the form is sent, an instant that is not in the future, the present one included, is an error of the field: "Choose a date and time in the future." Nothing is sent, and the server checks too.
- Dates are shown in UTC, with the day first and the month in words: "24 Dec 2026" in the list, "24 December 2026 at 14:05 UTC" on the page of the link.
- After creation, the short address appears in a success notice, as the largest text of the screen, with "Copy address" as the main button, which receives the focus. The form empties, and the link becomes the first of the list.
- A short address breaks first after `/a/`, or after the host for a key, so that the alias or the key stays whole when it fits in one line. Only one that does not fit breaks inside, and it is never cut. This holds in the success notice, in the rows and on the page of the link, and what is selected and copied by hand has no extra character.
- When the outcome of a creation is unknown (no answer, a page of NGINX, a time limit, an internal error of the server), the notice says "Could not confirm that the link was created. Check your links before trying again." A refusal of the API (validation, alias, limit, session, origin) keeps its own message.
- An unverified account sees a notice in place of the form, with "Resend email" below it, and no list.
- Each row has the short address, the destination and the dates on the left, one below the other, the dates in the smallest text: "Created 24 Dec 2026". An active link that expires adds that date, "Created 18 Dec 2026, expires 31 Jan 2027", and an expired one says when it did, "Created 9 Dec 2026, expired 24 Dec 2026". A deactivated one says when it was, "Created 20 Nov 2026, deactivated 2 Dec 2026", and shows no expiration. On the narrow screen, a line with two dates that does not fit breaks between them. The short address is shown without its scheme, and copied in full, and that of an expired or deactivated link is in `muted`. On the right are the status and "Copy" as an icon, the only action. The row leads to the link.
- From `sm:` up, the status has a column of fixed width, so that shapes, names and icons line up from row to row, and all of them sit on the vertical center of the row.
- On the narrow screen the status goes below the dates, aligned to the left, and the text uses the whole width up to the copy icon. The destination is cut with an ellipsis and shown without `https://`, to fit more of it.
- "Load more" brings the next page.

### One link

- In order: "Your links" with an arrow to the left, in `muted` and at least 40 px tall, which leads to `/`; then the short address, of 24 px with a line of 32 px at both widths, with its status, the opening sentence, "Copy address" and "Deactivate", then the destination, the creation and the expiration, and the metrics. Slice 61 builds it without the sentence and the metrics, which slice 62 adds in their places. A deactivated link has its deactivation below the creation, "Deactivated" with "2 December 2026 at 16:40 UTC", and shows no expiration.
- The opening sentence sums up the visits, as in "4,812 visits since 3 November, the last one today at 14:32 UTC". With one visit, it says "1 visit since 3 November: it was on 13 December at 09:05 UTC", or "it was today at" and "it was yesterday at". It uses the whole width of the content before it breaks. A link with no visits says "No visits since 3 November." and shows no metrics.
- "Deactivate" exists only here, and only for an active link. Its dialog names the address that stops working, and says that it is permanent and may take up to 5 s. For an alias, it also says that anyone can use it in a new link after 90 days. When the deactivation fails, the dialog grows upwards only, and its buttons stay where they were. With no room above, it fits in the window and scrolls inside.
- "Last 30 days" is a separate section with its own total, so that it is never confused with the total since creation: "1,948 visits from 25 November to 24 December, in UTC." It holds the chart and the rankings. With no visits in those days, one sentence replaces both.
- The metrics, in order: chart, rankings, individual visits. If one of them fails, the others stay on the screen.
- The numbers of the page are those of the moment each part was read: nothing refreshes by time, and reloading the page reads them again.
- Each ranking has the name, the bar and the count on one line, with no percentage. The bar compares with the largest of its own list, and a list of 10 says "Top 10". A long name wraps and is never cut.
- Visits without a value are "No referrer", "Unknown browser", "Unknown system" and "Unknown device", in `muted`.
- "Individual visits" is a section of its own, outside the last 30 days. It says that part of each IP address is hidden, and that visits are kept for about 30 days. On the narrow screen its time column stays in place while the rest scrolls.

### Chart

- Bars in `accent`, by day or by hour, with few grid lines and the axis starting at zero.
- By day, it shows the 30 days. By hour, it shows one day at a time, with 24 bars, opens on the latest day, and moves to the previous and the next one within the 30 days.
- The value of each bar appears above the chart on hover, touch and keyboard focus, and never covers a bar. Screen readers get the day or the hour of each bar with its count. There is no table of the same data.
- A day or an hour in progress says "so far". The hours of today that have not come are marked "Not yet", never as zero.
- By hour, a day without visits keeps its arrows and says "No visits on 12 December." in the chart.
- Times are in UTC, and the screen says so.
