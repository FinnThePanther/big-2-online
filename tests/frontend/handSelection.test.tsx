// @vitest-environment jsdom
import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { cardLabel } from "../../frontend/src/cards/cards";
import Hand from "../../frontend/src/hand/Hand";
import { useHandSelection } from "../../frontend/src/hand/useHandSelection";
import type { Card, Rank, Suit } from "../../frontend/src/protocol/types";

const c = (rank: Rank, suit: Suit): Card => ({ rank, suit });

interface Game {
  game_id: string;
  hand: readonly Card[];
}

// Drives the real hook and the real Hand together, like RoomScreen will.
// `selected` exposes the hook's selectedCards; `log` records the selectedKeys
// of every render so a stale one-render selection is observable.
function Harness({ game, log }: { game: Game; log?: string[][] }) {
  const { selectedKeys, selectedCards, toggle } = useHandSelection(game);
  log?.push([...selectedKeys]);
  return (
    <>
      <Hand cards={game.hand} selectedKeys={selectedKeys} onToggle={toggle} />
      <output aria-label="Selected">
        {selectedCards.map(cardLabel).join(", ")}
      </output>
    </>
  );
}

const threeDiamonds = c(1, 1);
const queenHearts = c(10, 3);
const aceDiamonds = c(12, 1);
const twoSpades = c(13, 4);
// Deal order; the sorted order is 3D, QH, AD, 2S.
const dealt = [twoSpades, queenHearts, threeDiamonds, aceDiamonds];
const clone = (cards: readonly Card[]) => cards.map((card) => ({ ...card }));

const button = (card: Card) =>
  screen.getByRole("button", { name: cardLabel(card) });
const pressed = (card: Card) => button(card).getAttribute("aria-pressed");
// Position of each labelled button within the hand group, in DOM order.
const domOrder = (labels: string[]) => {
  const group = screen.getByRole("group", { name: "Your hand" });
  const buttons = within(group).getAllByRole("button");
  return labels.map((name) =>
    buttons.indexOf(screen.getByRole("button", { name })),
  );
};

describe("hand selection", () => {
  it("toggles on tap, keeps hand order, and reports selected cards in hand order", async () => {
    const user = userEvent.setup();
    render(<Harness game={{ game_id: "g1", hand: dealt }} />);
    const sortedNames = [
      "3 of diamonds",
      "Queen of hearts",
      "Ace of diamonds",
      "2 of spades",
    ];
    expect(domOrder(sortedNames)).toEqual([0, 1, 2, 3]);
    expect(pressed(queenHearts)).toBe("false");

    await user.click(button(twoSpades));
    await user.click(button(threeDiamonds));
    expect(pressed(twoSpades)).toBe("true");
    expect(pressed(threeDiamonds)).toBe("true");
    expect(pressed(queenHearts)).toBe("false");
    expect(screen.getByLabelText("Selected").textContent).toBe(
      "3 of diamonds, 2 of spades",
    );
    expect(domOrder(sortedNames)).toEqual([0, 1, 2, 3]);

    await user.click(button(twoSpades));
    expect(pressed(twoSpades)).toBe("false");
    expect(pressed(threeDiamonds)).toBe("true");
  });

  it("keeps the selection across a new hand array of the same cards", async () => {
    const user = userEvent.setup();
    const { rerender } = render(
      <Harness game={{ game_id: "g1", hand: dealt }} />,
    );
    await user.click(button(queenHearts));

    rerender(
      <Harness game={{ game_id: "g1", hand: clone(dealt).reverse() }} />,
    );

    expect(pressed(queenHearts)).toBe("true");
    expect(pressed(aceDiamonds)).toBe("false");
  });

  it("drops a selected card that leaves the hand and does not restore it when it returns", async () => {
    const user = userEvent.setup();
    const { rerender } = render(
      <Harness game={{ game_id: "g1", hand: dealt }} />,
    );
    await user.click(button(queenHearts));
    await user.click(button(aceDiamonds));
    const withoutQueen = dealt.filter((card) => card !== queenHearts);

    rerender(<Harness game={{ game_id: "g1", hand: withoutQueen }} />);
    expect(
      screen.queryByRole("button", { name: "Queen of hearts" }),
    ).toBeNull();
    expect(pressed(aceDiamonds)).toBe("true");
    expect(screen.getByLabelText("Selected").textContent).toBe(
      "Ace of diamonds",
    );

    // Only a pruned stored key lets the card come back unselected.
    rerender(<Harness game={{ game_id: "g1", hand: dealt }} />);
    expect(pressed(queenHearts)).toBe("false");
    expect(pressed(aceDiamonds)).toBe("true");
  });

  it("clears the selection when game_id changes, with no render showing the old one", async () => {
    const user = userEvent.setup();
    const log: string[][] = [];
    const { rerender } = render(
      <Harness game={{ game_id: "g1", hand: dealt }} log={log} />,
    );
    await user.click(button(queenHearts));
    expect(log.at(-1)).toEqual(["10-3"]);
    const before = log.length;

    rerender(<Harness game={{ game_id: "g2", hand: dealt }} log={log} />);

    expect(pressed(queenHearts)).toBe("false");
    expect(screen.getByLabelText("Selected").textContent).toBe("");
    expect(log.length).toBeGreaterThan(before);
    expect(log.slice(before).every((keys) => keys.length === 0)).toBe(true);
  });

  it("keeps the same button elements across selection changes and card removal", async () => {
    const user = userEvent.setup();
    const { rerender } = render(
      <Harness game={{ game_id: "g1", hand: dealt }} />,
    );
    const original = new Map(dealt.map((card) => [card, button(card)]));

    await user.click(button(queenHearts));
    for (const card of dealt) expect(button(card)).toBe(original.get(card));

    const remaining = dealt.filter((card) => card !== aceDiamonds);
    rerender(<Harness game={{ game_id: "g1", hand: remaining }} />);
    for (const card of remaining) expect(button(card)).toBe(original.get(card));
  });

  it("applies every tap processed in one batch, not just the last", () => {
    render(<Harness game={{ game_id: "g1", hand: dealt }} />);

    act(() => {
      button(queenHearts).click();
      button(aceDiamonds).click();
    });
    expect(pressed(queenHearts)).toBe("true");
    expect(pressed(aceDiamonds)).toBe("true");

    act(() => {
      button(queenHearts).click();
      button(queenHearts).click();
    });
    expect(pressed(queenHearts)).toBe("true");
    expect(pressed(aceDiamonds)).toBe("true");
  });

  it('labels an empty hand "Your hand, 0 cards" with no buttons', () => {
    render(<Harness game={{ game_id: "g1", hand: [] }} />);

    const group = screen.getByRole("group", { name: "Your hand, 0 cards" });
    expect(within(group).queryAllByRole("button")).toHaveLength(0);
  });
});
