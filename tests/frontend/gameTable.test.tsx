// @vitest-environment jsdom
import { render, screen } from "@testing-library/react";
import { cardLabel, faceDownLabel } from "../../frontend/src/cards/cards";
import type {
  Card,
  GameState,
  Member,
  Rank,
  Suit,
} from "../../frontend/src/protocol/types";
import GameTable from "../../frontend/src/table/GameTable";

const c = (rank: Rank, suit: Suit): Card => ({ rank, suit });

const members: Member[] = ["Ann", "Bob", "Cy", "Dee"].map((name, seat) => ({
  player_id: `00000000-0000-4000-8000-00000000000${seat}`,
  display_name: name,
  ready: true,
  connected: name !== "Cy",
}));

const hand = [c(1, 1), c(10, 3), c(13, 4)];
const trick = [c(6, 1), c(6, 2)];

// Local seat is 1 (Bob), so Cy is right, Dee is top and Ann is left. Dee made
// the pair of eights; it is Ann's turn; Cy has passed and is offline.
const game: GameState = {
  game_id: "11111111-1111-4111-8111-111111111111",
  game_revision: 9,
  seat: 1,
  hand,
  hand_counts: [12, 3, 7, 1],
  rules: { allow_triplets: false },
  turn: 0,
  current_play: { type: 2, cards: trick },
  last_player: 3,
  opening: false,
  passed: [false, false, true, false],
  pass_count: 1,
  complete: false,
  winner: -1,
};

describe("GameTable", () => {
  it("names each opponent seat, shows the trick caption, and renders only the hand and trick as card faces", () => {
    render(<GameTable game={game} members={members} />);

    for (const name of [
      "Ann, 12 cards, their turn",
      "Cy, 7 cards, passed, offline",
      "Dee, 1 card",
    ]) {
      expect(screen.getByRole("group", { name })).toBeTruthy();
    }
    expect(screen.getByRole("status").textContent).toBe("Dee played");

    // Seat cards are aria-hidden, so include hidden images or a leaked
    // opponent card face would never reach the check.
    const labels = screen
      .getAllByRole("img", { hidden: true })
      .map((image) => image.getAttribute("aria-label"));
    expect(labels.filter((label) => label === faceDownLabel)).toHaveLength(3);
    const faceUp = labels.filter((label) => label !== faceDownLabel);
    expect(faceUp.sort()).toEqual([...hand, ...trick].map(cardLabel).sort());
  });
});
