# Playing card assets

These 52 card faces and one card back are the V0 playing-card set.

## Source

- Generator: Adrian Kennard's SVG playing cards, https://www.me.uk/cards/ (customiser at https://www.me.uk/cards/makeadeck.cgi).
- Generator code: https://codeberg.org/RevK/SVG-playing-cards.
- Retrieved: 2026-10-05, using the customiser's "Download zip file of SVG for web use" output (`poker-AcePlain-BackPlain.zip`).

## License

The card artwork is released under the CC0 Public Domain licence. The generator page states: "No attribution required." The GPLv3 licence in the Codeberg repository applies to the generator code. It does not apply to these generated card files.

## Generator options

All other options were left at their defaults.

| Option           | Value                 |
| ---------------- | --------------------- |
| Size             | Poker (3mm corners)   |
| Ace of spades    | Plain                 |
| Ace text and QR  | Empty                 |
| Back             | Plain                 |
| Back background  | `#0b4f49`             |
| Front background | `#ffffff`             |
| Value            | Normal                |
| Index size       | Normal                |
| Pips             | Normal                |
| Pip colours      | `#000000` / `#ff0000` |

## Files

The files are copied unchanged from the generator output. Jokers and the second back (`1J.svg`, `2J.svg`, `2B.svg`) were not copied.

- Faces are named `<rank><suit>.svg`. The rank is one of `2`–`9`, `T` (10), `J`, `Q`, `K`, or `A`. The suit is one of `C`, `D`, `H`, or `S`.
- `1B.svg` is the card back.

Each card uses a `240 × 336` viewBox, a 5:7 aspect ratio.
