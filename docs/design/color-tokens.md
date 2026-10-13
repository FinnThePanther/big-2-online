# Interface color tokens

The interface offers Green, Blue, Purple, Red, Orange, and Monochrome palettes
with independent Light, Dark, and System appearance. A new app starts with Monochrome
and System; choices last for the open app, including screen changes and room
departure. Reload returns to the defaults. The shared header's Appearance button
opens a native modal dialog with labeled selectors that apply immediately. Close
and Escape return focus to the opener.

The seventeen semantic roles below are available globally. Monochrome Light is the baseline
in `:root` in `frontend/src/index.css`. The eleven complete overrides in
`frontend/src/appearance/palettes.css` use exact selectors combining
`data-palette` with `data-resolved-appearance`. Production screens and production
components in previews consume these roles. Green Light has an explicit override
with all original approved values; all twelve variants remain unchanged.

| Token                             | Default                | Intended use                                          |
| --------------------------------- | ---------------------- | ----------------------------------------------------- |
| `--color-page-bg`                 | `#f5f5f5`              | Page background                                       |
| `--color-surface-bg`              | `#ffffff`              | Inputs and notice surfaces                            |
| `--color-text`                    | `#171717`              | Main text                                             |
| `--color-text-muted`              | `#525252`              | Secondary text, neutral badges, disabled action text  |
| `--color-border`                  | `#737373`              | Shared interface borders, dividers, card-back outline |
| `--color-accent`                  | `#333333`              | Buttons, pressed toggles, accent badges, card backs   |
| `--color-on-accent`               | `#ffffff`              | Text on filled accent and turn backgrounds            |
| `--color-error`                   | `#a4262c`              | Invalid input and rejected-action feedback            |
| `--color-warning`                 | `#7a4a00`              | Reconnect, stale-state, and unsent-action feedback    |
| `--color-focus-ring`              | `#111111`              | Keyboard-focus ring                                   |
| `--color-table-bg`                | `#e5e5e5`              | Table surface                                         |
| `--color-table-border`            | `#d4d4d4`              | Table surface border                                  |
| `--color-card-selection`          | `#333333`              | Selected card outline                                 |
| `--color-game-turn`               | `#333333`              | Current-turn seat ring and filled turn badge          |
| `--color-game-ready`              | `#333333`              | Ready badge and ready action border/text              |
| `--color-game-result`             | `#333333`              | Winner seat ring and result feedback                  |
| `--color-game-placeholder-border` | `rgb(23 23 23 / 0.25)` | Empty trick placeholder border                        |

Selection, turn, ready, and result roles are independent even though their
Monochrome Light defaults match the accent. In every variant, turn, ready, and
result match its accent. Card selection uses the same palette's Light accent in
both appearances to stay visible against unchanged white card faces. Filled
turn badges use `--color-on-accent` for text. Error and warning roles retain distinct meanings. Existing labels,
icons, outlines, selection lift, transparency, and opacity supplement color,
following [principles.md](principles.md) and [game-feel.md](game-feel.md).

## Boundaries

Use semantic token references for explicit production interface colors in CSS
and inline styles. `inherit`, `currentColor`, `transparent`, and `none` remain
valid. Authored keyboard focus uses `--color-focus-ring` with a three-pixel
outline and two-pixel offset; the existing hand focus geometry and stacking
remain intact. Native controls adapt through CSS `color-scheme`, while keeping
platform control styling.

Rendered face-down cards use `--color-accent` fill and `--color-border` outline,
following the selected palette and appearance. The decorative inline SVG keeps
the original back's rounded geometry and 5:7 sizing without hidden card data.
Original card asset source files remain unchanged. Card faces, suit colors,
icons, development-only preview controls, and HTML/PWA metadata retain their
existing colors. Icons using `currentColor`
inherit the surrounding interface color. Monochrome uses grayscale authored
interface roles except the red error and amber warning roles. Preserve labels,
icons, border styles, and other non-color cues.

Appearance is document-level state, separate from room/client/session state.
`data-appearance` records the selected choice; `data-resolved-appearance` records
Light or Dark. System reads and follows `prefers-color-scheme: dark`, falling
back to Light when detection is unavailable. Explicit Light or Dark ignores
device changes. Initialization applies attributes before React renders; a narrow
CSS media-query fallback applies Monochrome Dark before the bundle runs when System
is dark. Native controls use the resolved `color-scheme`.

Preference persistence and reduced-motion settings belong to DEV-158. This
feature does not write storage or change gameplay, motion, card-face artwork,
original card assets, or metadata.

## Verification

`tests/frontend/colorTokens.test.ts`, included in `make verify`, checks the 17
global defaults and eleven complete approved overrides, valid references in all
twelve variants (including references with fallbacks), the narrow pre-startup
Monochrome Dark fallback, and literal colors outside approved token definitions. It
recursively audits production CSS and TS/TSX sources with the exclusions above. The source guard
covers ordinary CSS declarations and literal inline style values, including
conditional literals; it does not evaluate computed strings, resolve imported
style objects, or implement the full CSS grammar.

Normal authored text must reach 4.5:1 against its actual background. Relevant
authored control boundaries and focus, selection, turn, and result indicators
must reach 3:1 against adjacent backgrounds. Inactive controls and decorative
table/placeholder borders are exempt. Tests calculate the authored role pairs;
rendered review must assess actual use and adjacency.

Review the main screens and representative selected, focused, disabled, turn,
ready, result, error, reconnect, and update states at 390 × 844 against the
previous appearance and the shared design rules.

Review entry, lobby, active game, and completion in all twelve variants. Review
conflict, errors, reconnect, and update notices in both appearances, including
Monochrome. Check dark System startup, live device changes, explicit overrides,
keyboard navigation, native modal focus containment, and Escape dismissal.
Under the repository override, the user supplies rendered review observations;
screenshots are optional unless requested.
