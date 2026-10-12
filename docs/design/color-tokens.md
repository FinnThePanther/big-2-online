# Interface color tokens

The default green interface uses the CSS custom properties below. They are
available globally from `:root` in `frontend/src/index.css`, loaded by the app's
existing stylesheet import. Production screens and production components in
previews consume these roles.

| Token                             | Default                | Intended use                                         |
| --------------------------------- | ---------------------- | ---------------------------------------------------- |
| `--color-page-bg`                 | `#f4f6f1`              | Page background                                      |
| `--color-surface-bg`              | `#ffffff`              | Inputs and notice surfaces                           |
| `--color-text`                    | `#172a27`              | Main text                                            |
| `--color-text-muted`              | `#4a5f5b`              | Secondary text, neutral badges, disabled action text |
| `--color-border`                  | `#5d716d`              | Shared interface borders and dividers                |
| `--color-accent`                  | `#0b4f49`              | Buttons, pressed toggles, general accent badges      |
| `--color-on-accent`               | `#ffffff`              | Text on filled accent and turn backgrounds           |
| `--color-error`                   | `#a4262c`              | Invalid input and rejected-action feedback           |
| `--color-warning`                 | `#7a4a00`              | Reconnect, stale-state, and unsent-action feedback   |
| `--color-focus-ring`              | `#1d5fd1`              | Existing hand keyboard-focus ring                    |
| `--color-table-bg`                | `#dfe9e1`              | Table surface                                        |
| `--color-table-border`            | `#c3d4c8`              | Table surface border                                 |
| `--color-card-selection`          | `#0b4f49`              | Selected card outline                                |
| `--color-game-turn`               | `#0b4f49`              | Current-turn seat ring and filled turn badge         |
| `--color-game-ready`              | `#0b4f49`              | Ready badge and ready action border/text             |
| `--color-game-result`             | `#0b4f49`              | Winner seat ring and result feedback                 |
| `--color-game-placeholder-border` | `rgb(23 42 39 / 0.25)` | Empty trick placeholder border                       |

Selection, turn, ready, and result roles are independent even though their
current defaults match the accent. Filled turn badges use `--color-on-accent`
for text. Error and warning roles retain distinct meanings. Existing labels,
icons, outlines, selection lift, transparency, and opacity supplement color,
following [principles.md](principles.md) and [game-feel.md](game-feel.md).

## Boundaries

Use semantic token references for explicit production interface colors in CSS
and inline styles. `inherit`, `currentColor`, `transparent`, and `none` remain
valid. Keep existing browser-default control focus and checkbox styling; these
tokens add no new hover, active, or focus states.

SVG card faces and backs, suit colors, icons, development-only preview controls,
and HTML/PWA metadata retain their existing colors. Icons using `currentColor`
inherit the surrounding interface color. This contract defines one default
palette; additional palettes and appearance preferences belong to later work.

## Verification

`tests/frontend/colorTokens.test.ts`, included in `make verify`, checks the 17
global defaults, undefined token references (including references with
fallbacks), and literal colors outside token definitions. It recursively audits
production CSS and TS/TSX sources with the exclusions above. The source guard
covers ordinary CSS declarations and literal inline style values, including
conditional literals; it does not evaluate computed strings, resolve imported
style objects, or implement the full CSS grammar.

Review the main screens and representative selected, focused, disabled, turn,
ready, result, error, reconnect, and update states at 390 × 844 against the
previous appearance and the shared design rules.
