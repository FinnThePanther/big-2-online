import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import PlayingCard from "../../frontend/src/cards/PlayingCard";
import {
  cardBackUrl,
  cardFaceUrl,
  cardLabel,
  faceDownLabel,
} from "../../frontend/src/cards/cards";
import type { Card, Rank, Suit } from "../../frontend/src/protocol/types";

// Hand-written from docs/protocol.md "Numeric enum mappings" and the
// generator naming in frontend/src/assets/cards/README.md. Deliberately not
// derived from production code.
const ranks: ReadonlyArray<[Rank, string, string]> = [
  // wire rank, label word, generator rank character
  [1, "3", "3"],
  [2, "4", "4"],
  [3, "5", "5"],
  [4, "6", "6"],
  [5, "7", "7"],
  [6, "8", "8"],
  [7, "9", "9"],
  [8, "10", "T"],
  [9, "Jack", "J"],
  [10, "Queen", "Q"],
  [11, "King", "K"],
  [12, "Ace", "A"],
  [13, "2", "2"],
];
const suits: ReadonlyArray<[Suit, string, string]> = [
  // wire suit, label word, generator suit character
  [1, "diamonds", "D"],
  [2, "clubs", "C"],
  [3, "hearts", "H"],
  [4, "spades", "S"],
];

interface Expected {
  card: Card;
  label: string;
  stem: string;
}
const expected: Expected[] = ranks.flatMap(([rank, word, rankChar]) =>
  suits.map(([suit, suitWord, suitChar]) => ({
    card: { rank, suit },
    label: `${word} of ${suitWord}`,
    stem: `${rankChar}${suitChar}`,
  })),
);

function basename(url: string): string {
  return url.split(/[?#]/)[0].split("/").pop() ?? "";
}

describe("card assets and labels", () => {
  it("covers every wire card", () => {
    expect(expected).toHaveLength(52);
  });

  it.each(expected)(
    "maps $card to label $label and face $stem",
    ({ card, label, stem }) => {
      expect(cardLabel(card)).toBe(label);
      expect(basename(cardFaceUrl(card)).startsWith(stem)).toBe(true);
      expect(cardFaceUrl(card)).not.toBe(cardBackUrl);
    },
  );

  it("gives all 52 cards distinct face assets", () => {
    const urls = expected.map(({ card }) => cardFaceUrl(card));
    expect(new Set(urls).size).toBe(52);
  });
});

describe("PlayingCard markup", () => {
  it("renders a themed rounded face-down card without leaking card identity", () => {
    const html = renderToStaticMarkup(
      createElement(PlayingCard, { faceDown: true }),
    );

    expect(faceDownLabel).toBe("Face-down card");
    expect(html).toContain('role="img"');
    expect(html).toContain(`aria-label="${faceDownLabel}"`);
    const svg = html.match(/<svg\b[^>]*>/)?.[0];
    expect(svg).toBeDefined();
    expect(svg).toContain('class="playing-card-back"');
    expect(svg).toContain('aria-hidden="true"');
    expect(svg).toContain('focusable="false"');
    expect(svg).toContain('viewBox="-120 -168 240 336"');
    expect(svg).toContain('preserveAspectRatio="none"');
    const rectangles = html.match(/<rect\b[^>]*>/g) ?? [];
    expect(rectangles).toHaveLength(1);
    expect(rectangles[0]).not.toMatch(/\b(?:fill|stroke|style)=/);
    for (const attribute of [
      'width="239"',
      'height="335"',
      'x="-119.5"',
      'y="-167.5"',
      'rx="12"',
      'ry="12"',
    ]) {
      expect(rectangles[0]).toContain(attribute);
    }
    expect(html).not.toContain("<img");
    for (const { card } of expected) {
      expect(html).not.toContain(cardFaceUrl(card));
    }
    expect(html).not.toMatch(/\b(ace|king|queen|jack)\b/i);
    expect(html).not.toMatch(/\b(diamonds|clubs|hearts|spades)\b/i);
  });

  it("renders a face-up card with its label and a decorative image", () => {
    const card: Card = { rank: 10, suit: 3 };
    const html = renderToStaticMarkup(createElement(PlayingCard, { card }));

    expect(html).toContain('role="img"');
    expect(html).toContain('aria-label="Queen of hearts"');
    expect(html).toContain(cardFaceUrl(card));
    expect(html).toMatch(/<img[^>]*\balt=""/);
  });
});
