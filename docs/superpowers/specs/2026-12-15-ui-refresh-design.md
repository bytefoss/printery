# OnlinePrinter: UI refresh design

Date: 2026-12-15. Status: approved look, approach chosen by the owner. Lands before Milestone 2.

## Intent

After testing Milestone 1 on a real printer, the owner found the UI plain ("boring"). The app will be
published, so its screens are also its first impression in the README and on first-run setup. Every
later milestone adds screens, so the look is settled now and later screens are built in it.

The owner first saw colourful directions (gradient, pastel blocks, dark neon) and rejected them as too
colourful. The chosen look is **quiet and neutral, in the style of shadcn/ui**, in light and dark, and
it must work properly as a web app on desktop, not only on phones.

## Goals

- Look: shadcn "zinc" style. Greys and white (near-black in dark), thin borders, rounded corners,
  small muted secondary text, Lucide line icons. Colour only where it carries meaning: status dots
  and errors. The primary button is the one strong element (near-black in light, near-white in dark).
- Light and dark follow the system setting (as today).
- Phone: a top bar per screen and a bottom tab bar with icons (Print, Jobs, Printers).
- Desktop (≥ 768 px): a left sidebar with the app name, the three sections with icons, and the
  signed-in user with sign-out at the bottom; content in a centred column with page title,
  one-line description and the page's main action on the right. Printers as a two-column card grid.
  Jobs as a table (file, printer, status, when, actions); on phones the same jobs as cards.
- Every existing screen and dialog restyled: first-run setup, login, Print (with print options),
  Jobs, Printers, add-printer and rename dialogs, loading and error states.

## Non-goals

- No new features or behaviour changes; the API is untouched.
- No user-selectable theme or brand-colour setting.
- No animation beyond simple hover/focus transitions.

## Anti-goals (failure even if it looks nice)

- Losing accessibility: WCAG AA contrast in both themes, keyboard use, visible focus, 44 px tap
  targets, native `<dialog>` behaviour, `prefers-reduced-motion` respected.
- A heavier app: no CSS framework, no component library, no web font. The bundle stays near today's
  ~80 KB (JS 80 KB, CSS 4 KB before gzip); a modest CSS increase is fine.
- Breaking the web tests' meaning: tests may change selectors, not lose coverage.

## Approaches considered

- **A. Own CSS in the shadcn style (chosen).** shadcn's tokens and look written into `app.css`, a few
  small Svelte components, Lucide icons copied in. No dependencies, small bundle, screens keep their
  structure and tests. Trade-off: hand-styled, not pixel-identical to shadcn.
- B. shadcn-svelte (Tailwind + Bits UI). Exact look and ready-made components for M2, but adds
  Tailwind and several libraries, rewrites every screen's markup and most tests, and is a community
  port. Rejected for weight and churn; still possible later if M2 needs heavy components.
- C. Tailwind utilities only. Adds a build tool and class soup but still hand-builds components.
  Rejected: A plus a dependency.

## Decided

- Approach A.
- Design tokens (CSS custom properties), shadcn zinc values:
  - Light: background `#ffffff`, foreground `#09090b`, muted `#f4f4f5`, muted text `#52525b`,
    border `#e4e4e7`, primary `#18181b`, on-primary `#fafafa`.
  - Dark: background `#09090b`, foreground `#fafafa`, muted `#27272a`, muted text `#a1a1aa`,
    border `#27272a`, primary `#fafafa`, on-primary `#18181b`.
  - Status (dot colours, light / dark): ready/done green `#15803d` / `#4ade80`; printing/queued
    blue `#1d4ed8` / `#93c5fd`; failed and errors red `#dc2626` / `#f87171`; offline/cancelled
    grey = muted text. (The mockup showed failed in amber; red is my call, to match error text.)
  - Radius 8 px for controls, 10 px for cards and dialogs. Base font size 16 px on phones (no iOS
    zoom on inputs), denser 14 px body text allowed on desktop.
- Status badges: outlined pill with a coloured dot and a text label (colour never the only signal).
- Font: each device's system font stack; no Inter.
- Icons: about 10 Lucide icons (printer, arrow-up / upload, list, plus, pencil, trash, x,
  rotate-ccw for reprint, log-out, file) copied as inline SVG into one `Icon` component. Lucide is
  ISC-licensed: add its notice (README credits or a NOTICE file).
- Reference mockups: `.superpowers/brainstorm/293-1797348395/content/style-shadcn.html`
  (local, not committed): desktop light with sidebar, phone light and dark.

## Left to the builder

- Exact component split (e.g. `Button`, `Card`, `Badge`, `Icon`, page header) and file layout.
- Spacing scale, shadows (none or one subtle level), hover states.
- How the Jobs page switches between table and cards (CSS only or a media query store).
- Copy tweaks such as page descriptions, within the existing wording style.
- Where the Lucide licence notice goes.
