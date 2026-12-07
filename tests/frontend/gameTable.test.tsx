// @vitest-environment jsdom
import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { cardLabel, faceDownLabel } from "../../frontend/src/cards/cards";
import type { GameClient } from "../../frontend/src/net/client";
import type {
  Card,
  GameState,
  Member,
  Rank,
  RoomState,
  ServerEvent,
  Suit,
} from "../../frontend/src/protocol/types";
import GameTable from "../../frontend/src/table/GameTable";

const c = (rank: Rank, suit: Suit): Card => ({ rank, suit });

const members: Member[] = ["Ann", "Bob", "Cy", "Dee"].map((name, seat) => ({
  player_id: `00000000-0000-4000-8000-00000000000${seat}`,
  display_name: name,
  ready: true,
  connected: name !== "Cy",
  kind: "human",
  difficulty: null,
  stand_in: false,
}));

const hand = [c(1, 1), c(10, 3), c(13, 4)];
const trick = [c(6, 1), c(6, 2)];

// Local seat is 1 (Bob), so Cy is left, Dee is top and Ann is right. Dee made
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
  placements: [],
};

// Stands in for the network only. The snapshot room follows state events, as
// the real client's does, and `emit` delivers an event to subscribers.
function fakeClient(initial: GameState, hostId = members[0].player_id) {
  let room: RoomState = {
    room_code: "ABCDEF",
    host_id: hostId,
    self_player_id: members[1].player_id,
    members,
    rules: initial.rules,
    started: true,
    room_revision: 3,
    game: initial,
  };
  const listeners = new Set<(event: ServerEvent | null) => void>();
  const sent: Parameters<GameClient["send"]>[0][] = [];
  const client: GameClient = {
    connect() {},
    close() {},
    reconnectNow() {},
    send(command) {
      sent.push(command);
      return `cmd-${sent.length}`;
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    getSnapshot: () => ({ status: "ready", room, close: null }),
  };
  const emit = (event: ServerEvent) =>
    act(() => {
      if (event.type !== "command_result" && event.type !== "heartbeat")
        room = event.state;
      for (const listener of [...listeners]) listener(event);
    });
  return { client, sent, emit };
}

function renderTable(overrides: Partial<GameState> = {}, connected = true) {
  const current = { ...game, ...overrides };
  const fake = fakeClient(current);
  const view = render(
    <GameTable
      game={current}
      members={members}
      client={fake.client}
      connected={connected}
    />,
  );
  const rerender = (next: boolean) =>
    view.rerender(
      <GameTable
        game={current}
        members={members}
        client={fake.client}
        connected={next}
      />,
    );
  return { ...fake, unmount: view.unmount, rerender };
}

describe("GameTable", () => {
  it("marks a stand-in seat as Bot playing and says so in the caption on its turn", () => {
    const standIn = members.map((member, seat) =>
      seat === 2 ? { ...member, stand_in: true } : member,
    );
    const onTurn = { ...game, turn: 2 };
    render(
      <GameTable
        game={onTurn}
        members={standIn}
        client={fakeClient(onTurn).client}
        connected
      />,
    );

    const seat = screen.getByRole("group", {
      name: /^Cy, .*bot playing/,
    });
    expect(within(seat).getByText("Bot playing")).toBeTruthy();
    expect(screen.getByRole("status").textContent).toBe("Bot playing for Cy");
  });

  it("names each opponent seat, shows the trick caption, and renders only the hand and trick as card faces", () => {
    render(
      <GameTable
        game={game}
        members={members}
        client={fakeClient(game).client}
        connected
      />,
    );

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

  it("keeps only the latest hand and trick tappable or exposed when a newer state lands mid-transition", () => {
    // Bob (the local seat) played the pair; Cy, Dee and Ann passed, so Ann's
    // pass ends the trick and Bob leads. Bob then plays a single before any
    // timer could finish the exit of the first trick.
    const prev: GameState = {
      ...game,
      turn: 0,
      last_player: 1,
      passed: [false, false, true, true],
      pass_count: 2,
    };
    const reset: GameState = {
      ...prev,
      game_revision: 10,
      turn: 1,
      current_play: { type: 0, cards: [] },
      passed: [false, false, false, false],
      pass_count: 0,
    };
    const latest: GameState = {
      ...reset,
      game_revision: 11,
      hand: [c(1, 1), c(13, 4)],
      hand_counts: [12, 2, 7, 1],
      turn: 2,
      current_play: { type: 1, cards: [c(10, 3)] },
    };
    const props = { members, client: fakeClient(prev).client, connected: true };
    const view = render(<GameTable game={prev} {...props} />);

    // Straight after the reset, the old trick is only an inert exit copy. The
    // exit animation cannot finish in jsdom, so no timer is needed here.
    view.rerender(<GameTable game={reset} {...props} />);
    for (const card of trick) {
      const name = cardLabel(card);
      expect(screen.queryAllByRole("img", { name })).toEqual([]);
      const copies = screen.queryAllByRole("img", { name, hidden: true });
      expect(copies.length).toBeGreaterThan(0);
      for (const image of copies) {
        const copy = image.closest<HTMLElement>(".trick-card")!;
        expect(copy.getAttribute("aria-hidden")).toBe("true");
        expect(copy.style.pointerEvents).toBe("none");
      }
    }

    // A newer state ends every copy at once and leaves only the latest cards.
    view.rerender(<GameTable game={latest} {...props} />);
    for (const card of trick) {
      expect(
        screen.queryAllByRole("img", { name: cardLabel(card), hidden: true }),
      ).toEqual([]);
    }
    const label = (image: HTMLElement) => image.getAttribute("aria-label");
    expect(screen.getAllByRole("img").map(label).sort()).toEqual(
      [...latest.hand, ...latest.current_play.cards].map(cardLabel).sort(),
    );
    expect(
      screen
        .getAllByRole("button")
        .filter((button) => button.hasAttribute("aria-pressed")),
    ).toHaveLength(latest.hand.length);
    for (const card of latest.hand) {
      expect(
        screen.getByRole("button", { name: cardLabel(card) }),
      ).toBeTruthy();
    }
    expect(
      screen.queryByRole("button", { name: cardLabel(c(10, 3)) }),
    ).toBeNull();
  });

  describe("play and pass controls", () => {
    // Local seat 1 holds the turn. The hand is dealt out of order so a send in
    // selection order would differ from hand sort order.
    const myTurn = { turn: 1, hand: [c(13, 4), c(1, 1), c(10, 3)] };
    const button = (name: string) =>
      screen.getByRole("button", { name }) as HTMLButtonElement;
    const card = (target: Card) => button(cardLabel(target));
    const pressed = (target: Card) => card(target).getAttribute("aria-pressed");

    it("sends one play for repeated taps, with the selected cards in hand order", async () => {
      const user = userEvent.setup();
      const { sent } = renderTable(myTurn);
      await user.click(card(c(13, 4)));
      await user.click(card(c(1, 1)));

      // One batch, so no re-render separates the taps from the pass.
      act(() => {
        button("Play").click();
        button("Play").click();
        button("Pass").click();
      });

      expect(sent).toEqual([
        {
          type: "play",
          game_id: game.game_id,
          expected_game_revision: game.game_revision,
          cards: [c(1, 1), c(13, 4)],
        },
      ]);
    });

    it("disables Play without a selection and Pass when leading an empty trick", async () => {
      const user = userEvent.setup();
      renderTable({ ...myTurn, current_play: { type: 0, cards: [] } });

      expect(button("Play").disabled).toBe(true);
      expect(button("Pass").disabled).toBe(true);
      await user.click(card(c(1, 1)));
      expect(button("Play").disabled).toBe(false);
    });

    it("disables both buttons when it is not the local turn, even with a card selected", async () => {
      const user = userEvent.setup();
      renderTable({ hand: myTurn.hand });

      await user.click(card(c(1, 1)));

      expect(button("Play").disabled).toBe(true);
      expect(button("Pass").disabled).toBe(true);
    });

    it("shows one disabled button in place of Play and Pass after the local player passes", () => {
      renderTable({ passed: [false, true, true, false] });

      expect(button("Passed until next round").disabled).toBe(true);
      expect(screen.queryByRole("button", { name: "Play" })).toBeNull();
      expect(screen.queryByRole("button", { name: "Pass" })).toBeNull();
    });

    it("keeps the selection and shows the reason after an invalid play is rejected", async () => {
      const user = userEvent.setup();
      const { sent, emit } = renderTable(myTurn);
      await user.click(card(c(10, 3)));
      await user.click(button("Play"));
      expect(button("Playing\u2026").disabled).toBe(true);

      emit({
        version: 3,
        type: "command_result",
        command_id: "cmd-1",
        status: "rejected",
        error: {
          code: "invalid_play",
          message: "server text",
          reason: "does_not_beat",
        },
        room_code: "ABCDEF",
        room_revision: 3,
        game_id: game.game_id,
        game_revision: game.game_revision,
      });

      expect(sent).toHaveLength(1);
      expect(pressed(c(10, 3))).toBe("true");
      expect(screen.getByRole("alert").textContent).toContain(
        "Not allowed. That doesn't beat Dee's play.",
      );
      expect(button("Play").disabled).toBe(false);

      // The synchronous send guard must reset, or a tap would do nothing.
      await user.click(button("Play"));
      expect(sent).toHaveLength(2);
      expect(sent[1]).toEqual(sent[0]);
    });

    it("disables Play and Pass while not connected but keeps card selection working and kept across the reconnect", async () => {
      const user = userEvent.setup();
      const { sent, rerender } = renderTable(myTurn);
      await user.click(card(c(10, 3)));
      expect(button("Play").disabled).toBe(false);
      expect(button("Pass").disabled).toBe(false);

      rerender(false);

      expect(button("Play").disabled).toBe(true);
      expect(button("Pass").disabled).toBe(true);
      await user.click(button("Play"));
      expect(pressed(c(10, 3))).toBe("true");
      await user.click(card(c(1, 1)));
      expect(pressed(c(1, 1))).toBe("true");
      expect(sent).toEqual([]);

      rerender(true);

      expect(button("Play").disabled).toBe(false);
      expect(button("Pass").disabled).toBe(false);
      expect(pressed(c(10, 3))).toBe("true");
      expect(pressed(c(1, 1))).toBe("true");
    });

    // The connected case is the control: it proves the notice can appear here.
    it.each([
      [true, true],
      [false, false],
    ])(
      "with connected %s, shows the 10s waiting notice: %s",
      (connected, shown) => {
        vi.useFakeTimers();
        try {
          const { rerender } = renderTable(myTurn);
          act(() => card(c(10, 3)).click());
          act(() => button("Play").click());
          rerender(connected);

          act(() => {
            vi.advanceTimersByTime(10_000);
          });

          expect(!!screen.queryByText(/Still waiting for the server/)).toBe(
            shown,
          );
        } finally {
          vi.useRealTimers();
        }
      },
    );
  });
});

describe("GameTable rematch", () => {
  // Dee won. Nobody is ready yet; Cy is still offline.
  const done: GameState = {
    ...game,
    turn: -1,
    complete: true,
    winner: 3,
    placements: [3, 0, 2, 1],
    hand_counts: [12, 3, 7, 0],
  };
  const withReady = (ready: readonly boolean[]): Member[] =>
    members.map((member, seat) => ({ ...member, ready: ready[seat] }));
  const unready = withReady([false, false, false, false]);
  const button = (name: string) =>
    screen.getByRole("button", { name }) as HTMLButtonElement;
  const handButtons = () =>
    screen
      .getAllByRole("button")
      .filter((candidate) => candidate.hasAttribute("aria-pressed"));

  // Mirrors the app: the client snapshot and the props both follow the event.
  function renderCompleted() {
    const fake = fakeClient(done);
    const view = render(
      <GameTable
        game={done}
        members={unready}
        client={fake.client}
        connected
      />,
    );
    const deliver = (
      type: "room_updated" | "game_started",
      next: GameState,
      nextMembers: Member[],
    ) => {
      fake.emit({
        version: 3,
        type,
        state: {
          room_code: "ABCDEF",
          host_id: members[0].player_id,
          self_player_id: members[1].player_id,
          members: nextMembers,
          rules: next.rules,
          started: true,
          room_revision: 4,
          game: next,
        },
      });
      view.rerender(
        <GameTable
          game={next}
          members={nextMembers}
          client={fake.client}
          connected
        />,
      );
    };
    return { ...fake, deliver };
  }

  it("shows the result and a disabled hand, then follows pending, accepted, ready and the new game", () => {
    const { sent, emit, deliver } = renderCompleted();

    expect(screen.getByText("Dee wins")).toBeTruthy();
    // The disabled hand has nothing to sort, so its chips give way (DEV-301).
    expect(screen.queryByRole("radiogroup", { name: "Sort hand" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Play" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Pass" })).toBeNull();
    for (const card of hand) {
      const tile = button(cardLabel(card));
      expect(tile.disabled).toBe(true);
      expect(tile.getAttribute("aria-pressed")).not.toBe("true");
    }
    expect(button("Rematch").disabled).toBe(false);

    // A double tap in one batch sends once, and the control shows the wait.
    act(() => {
      button("Rematch").click();
      button("Rematch").click();
    });
    expect(sent).toEqual([{ type: "request_rematch", game_id: done.game_id }]);
    expect(button("Waiting\u2026").disabled).toBe(true);

    // Acceptance alone is not readiness: the game revision never moves.
    emit({
      version: 3,
      type: "command_result",
      command_id: "cmd-1",
      status: "accepted",
      error: null,
      room_code: "ABCDEF",
      room_revision: 3,
      game_id: done.game_id,
      game_revision: done.game_revision,
    });
    expect(button("Waiting\u2026").disabled).toBe(true);

    deliver("room_updated", done, withReady([false, true, false, false]));
    expect(button("Ready \u2713").disabled).toBe(true);
    // The wait itself is over, not just relabelled.
    expect(
      document.querySelector(".table-actions")?.getAttribute("aria-busy"),
    ).toBe("false");
    expect(screen.getAllByText("Ready")).toHaveLength(1);
    act(() => button("Ready \u2713").click());
    expect(sent).toHaveLength(1);

    // Only a state with a new game id ends the completed view.
    const fresh: GameState = {
      ...game,
      game_id: "22222222-2222-4222-8222-222222222222",
      game_revision: 1,
      hand: [c(2, 2), c(5, 1)],
      hand_counts: [13, 13, 13, 13],
      turn: 0,
      current_play: { type: 0, cards: [] },
      last_player: -1,
      opening: true,
      passed: [false, false, false, false],
      pass_count: 0,
    };
    deliver("game_started", fresh, unready);

    expect(screen.queryByText("Dee wins")).toBeNull();
    expect(screen.getByRole("radiogroup", { name: "Sort hand" })).toBeTruthy();
    expect(screen.queryByText("Ready")).toBeNull();
    expect(screen.queryByRole("button", { name: "Rematch" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Ready \u2713" })).toBeNull();
    expect(button("Play")).toBeTruthy();
    expect(button("Pass")).toBeTruthy();
    expect(
      handButtons()
        .map((tile) => tile.getAttribute("aria-label"))
        .sort(),
    ).toEqual(fresh.hand.map(cardLabel).sort());
    for (const tile of handButtons()) {
      expect(tile.getAttribute("aria-pressed")).toBe("false");
    }
  });

  it("shows the reason and offers Rematch again when the request is rejected", () => {
    const { sent, emit } = renderCompleted();
    act(() => button("Rematch").click());
    expect(button("Waiting\u2026").disabled).toBe(true);

    emit({
      version: 3,
      type: "command_result",
      command_id: "cmd-1",
      status: "rejected",
      error: { code: "game_mismatch", message: "server text", reason: null },
      room_code: "ABCDEF",
      room_revision: 3,
      game_id: done.game_id,
      game_revision: done.game_revision,
    });

    expect(screen.getByRole("alert").textContent).toContain(
      "The table changed before that went through.",
    );
    expect(button("Rematch").disabled).toBe(false);
    act(() => button("Rematch").click());
    expect(sent).toHaveLength(2);
  });

  // DEV-155 AC7. The local player is Bob (seat 1); the client snapshot names the host.
  describe("Back to lobby", () => {
    const bob = members[1].player_id;
    const renderAs = (hostId: string, game: GameState, connected = true) => {
      const fake = fakeClient(game, hostId);
      const view = render(
        <GameTable
          game={game}
          members={unready}
          client={fake.client}
          connected={connected}
        />,
      );
      return {
        ...fake,
        rerender: (next: boolean) =>
          view.rerender(
            <GameTable
              game={game}
              members={unready}
              client={fake.client}
              connected={next}
            />,
          ),
      };
    };

    it.each([
      ["the host in a finished game", bob, done, true],
      ["a non-host in a finished game", members[0].player_id, done, false],
      ["the host in an unfinished game", bob, game, false],
    ])("shows the button to %s: %s", (_case, hostId, shown, visible) => {
      renderAs(hostId, shown);
      expect(!!screen.queryByRole("button", { name: "Back to lobby" })).toBe(
        visible,
      );
    });

    it("sits before Rematch, sends return_to_lobby once without confirmation, and is disabled while anything is pending or offline", () => {
      const { sent, emit, rerender } = renderAs(bob, done);
      const back = button("Back to lobby");
      expect(
        back.compareDocumentPosition(button("Rematch")) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
      expect(back.disabled).toBe(false);

      act(() => {
        back.click();
        back.click();
      });
      expect(sent).toEqual([
        { type: "return_to_lobby", game_id: done.game_id },
      ]);
      expect(back.disabled).toBe(true);

      // A refusal ends the wait: the host can try again, with the usual wording.
      emit({
        version: 3,
        type: "command_result",
        command_id: "cmd-1",
        status: "rejected",
        error: { code: "game_mismatch", message: "server text", reason: null },
        room_code: "ABCDEF",
        room_revision: 3,
        game_id: done.game_id,
        game_revision: done.game_revision,
      });
      expect(screen.getByRole("alert").textContent).toContain(
        "The table changed before that went through.",
      );
      expect(back.disabled).toBe(false);

      // Another pending command, then no connection.
      act(() => button("Rematch").click());
      expect(back.disabled).toBe(true);
      rerender(false);
      expect(back.disabled).toBe(true);
    });
  });

  // DEV-130 AC7-AC9. A solo room: Bob (seat 1, the local player and host) with
  // three bots. The client snapshot's host is Bob.
  describe("Bot difficulty", () => {
    type Level = "easy" | "hard";
    const bob = members[1].player_id;
    const botMember = (seat: number, difficulty: Level): Member => ({
      player_id: `bot-${seat}`,
      display_name: `Bot ${seat}`,
      ready: true,
      connected: true,
      kind: "bot",
      difficulty,
      stand_in: false,
    });
    // Bots in seats 0, 2 and 3, in that order.
    const soloMembers = (
      levels: readonly [Level, Level, Level],
      bobReady = false,
    ): Member[] => [
      botMember(0, levels[0]),
      { ...members[1], ready: bobReady, connected: true },
      botMember(2, levels[1]),
      botMember(3, levels[2]),
    ];
    const same = (level: Level) => soloMembers([level, level, level]);

    const renderSolo = (
      roomMembers: Member[],
      shown: GameState = done,
      connected = true,
    ) => {
      const fake = fakeClient(shown, bob);
      const props = { client: fake.client };
      const view = render(
        <GameTable
          game={shown}
          members={roomMembers}
          connected={connected}
          {...props}
        />,
      );
      return {
        ...fake,
        // Mirrors the app: the snapshot and the props follow the same state.
        show: (next: {
          game?: GameState;
          members?: Member[];
          connected?: boolean;
        }) =>
          view.rerender(
            <GameTable
              game={next.game ?? shown}
              members={next.members ?? roomMembers}
              connected={next.connected ?? connected}
              {...props}
            />,
          ),
      };
    };
    const picker = () =>
      screen.queryByRole("group", { name: "Bot difficulty" });
    const options = () =>
      within(picker() as HTMLElement).getAllByRole(
        "button",
      ) as HTMLButtonElement[];
    const pressed = () =>
      options()
        .filter((option) => option.getAttribute("aria-pressed") === "true")
        .map((option) => option.textContent);
    const choose = (name: string) =>
      act(() =>
        (
          within(picker() as HTMLElement).getByRole("button", {
            name,
          }) as HTMLButtonElement
        ).click(),
      );

    it.each([
      ["a finished solo game", same("easy"), done, true],
      ["an unfinished solo game", same("easy"), game, false],
      [
        "a finished game with a second human",
        [{ ...members[0], ready: false }, ...same("easy").slice(1)],
        done,
        false,
      ],
    ])("shows the picker in %s", (_case, roomMembers, shown, visible) => {
      renderSolo(roomMembers, shown);
      expect(picker() !== null).toBe(visible);
    });

    it("sits directly above the action row, with Back to lobby and Rematch still there", () => {
      renderSolo(same("easy"));
      expect(
        picker()!.compareDocumentPosition(button("Back to lobby")) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
      expect(
        picker()!.compareDocumentPosition(button("Rematch")) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
    });

    it.each([
      ["every bot easy", same("easy"), ["Easy"]],
      ["every bot hard", same("hard"), ["Hard"]],
      ["bots that differ", soloMembers(["easy", "hard", "easy"]), []],
    ])(
      "preselects the bots' difficulty for %s",
      (_c, roomMembers, expected) => {
        renderSolo(roomMembers);
        expect(options().map((option) => option.textContent)).toEqual([
          "Easy",
          "Hard",
        ]);
        expect(pressed()).toEqual(expected);
      },
    );

    it.each([
      ["leaves the selection alone", same("easy"), [], "request_rematch"],
      ["picks the other difficulty", same("easy"), ["Hard"], "hard"],
      [
        "returns to the bots' difficulty after trying the other",
        same("easy"),
        ["Hard", "Easy"],
        "request_rematch",
      ],
      [
        "keeps mixed bots when nothing is chosen",
        soloMembers(["easy", "hard", "easy"]),
        [],
        "request_rematch",
      ],
      [
        "sets mixed bots to a difficulty one of them already has",
        soloMembers(["easy", "hard", "easy"]),
        ["Easy"],
        "easy",
      ],
    ])(
      "Rematch that %s sends one command",
      (_case, roomMembers, taps, expected) => {
        const { sent } = renderSolo(roomMembers);
        for (const name of taps) choose(name);
        expect(sent).toEqual([]);

        act(() => {
          button("Rematch").click();
          button("Rematch").click();
        });

        expect(sent).toEqual([
          expected === "request_rematch"
            ? { type: "request_rematch", game_id: done.game_id }
            : {
                type: "rematch_with_difficulty",
                game_id: done.game_id,
                difficulty: expected,
              },
        ]);
      },
    );

    it.each([
      ["a command is pending", () => act(() => button("Rematch").click())],
      [
        "this player's rematch is recorded",
        (t: ReturnType<typeof renderSolo>) =>
          t.show({ members: soloMembers(["easy", "easy", "easy"], true) }),
      ],
      [
        "the connection is lost",
        (t: ReturnType<typeof renderSolo>) => t.show({ connected: false }),
      ],
    ])("is disabled while %s", (_case, trigger) => {
      const table = renderSolo(same("easy"));
      expect(options().every((option) => !option.disabled)).toBe(true);

      trigger(table);

      expect(options().every((option) => option.disabled)).toBe(true);
    });

    it("starts each finished game from the bots' difficulty, not from an earlier choice", () => {
      const table = renderSolo(same("easy"));
      choose("Hard");
      expect(pressed()).toEqual(["Hard"]);

      // The next game is dealt and the picker leaves; then it ends again with
      // the bots as they were.
      const next = { ...game, game_id: "22222222-2222-4222-8222-222222222222" };
      table.show({ game: next });
      expect(picker()).toBeNull();
      table.show({
        game: {
          ...next,
          turn: -1,
          complete: true,
          winner: 3,
          placements: [3, 0, 1, 2],
        },
      });

      expect(pressed()).toEqual(["Easy"]);
    });
  });

  it("tells the remaining players that a bot took a leaver's seat, in the alert line, until the table moves on", () => {
    const fake = fakeClient(game);
    const view = render(
      <GameTable
        game={game}
        members={members}
        client={fake.client}
        connected
      />,
    );
    const deliver = (
      type: "room_updated" | "state_updated",
      next: GameState,
      nextMembers: Member[],
    ) => {
      fake.emit({
        version: 3,
        type,
        state: {
          room_code: "ABCDEF",
          host_id: members[1].player_id,
          self_player_id: members[1].player_id,
          members: nextMembers,
          rules: next.rules,
          started: true,
          room_revision: 4,
          game: next,
        },
      });
      view.rerender(
        <GameTable
          game={next}
          members={nextMembers}
          client={fake.client}
          connected
        />,
      );
    };
    expect(screen.getByRole("alert").textContent).toBe("");

    // Ann (seat 0) leaves: the same game, with a bot in her member slot.
    const bot: Member = {
      player_id: "bot-0",
      display_name: "Bot Ace",
      ready: true,
      connected: false,
      kind: "bot",
      difficulty: "easy",
      stand_in: false,
    };
    const afterTakeover = [bot, ...members.slice(1)];
    deliver("room_updated", game, afterTakeover);

    const alert = screen.getByRole("alert");
    expect(alert.textContent).toContain("Ann left. Bot Ace took their seat.");
    expect(
      document.querySelector('[data-group="seat_taken"]')?.textContent,
    ).toContain("Ann left. Bot Ace took their seat.");

    // The bot's move is the next game revision, which clears the notice.
    deliver(
      "state_updated",
      { ...game, game_revision: game.game_revision + 1, turn: 1 },
      afterTakeover,
    );
    expect(screen.getByRole("alert").textContent).toBe("");
  });

  it("disables Rematch while not connected and enables it again on reconnect", () => {
    const fake = fakeClient(done);
    const props = { game: done, members: unready, client: fake.client };
    const view = render(<GameTable {...props} connected={false} />);

    expect(button("Rematch").disabled).toBe(true);
    act(() => button("Rematch").click());
    expect(fake.sent).toEqual([]);

    view.rerender(<GameTable {...props} connected />);

    expect(button("Rematch").disabled).toBe(false);
  });

  it("shows placement badges mid-game and a waiting control when the local player finishes early", () => {
    const midGame: GameState = {
      ...game,
      seat: 1,
      hand: [],
      hand_counts: [0, 0, 4, 5],
      turn: 2,
      placements: [0, 1],
      complete: false,
      winner: -1,
    };
    const fake = fakeClient(midGame);
    render(
      <GameTable
        game={midGame}
        members={members}
        client={fake.client}
        connected
      />,
    );

    expect(screen.getByRole("group", { name: "Ann, 1st" })).toBeTruthy();
    expect(button("Finished 2nd, waiting").disabled).toBe(true);
    expect(screen.queryByRole("button", { name: "Play" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Pass" })).toBeNull();
  });

  it("renders a prominent final rankings list in order when the game completes", () => {
    const finished: GameState = {
      ...done,
      hand_counts: [0, 4, 0, 0],
      placements: [3, 0, 2, 1],
    };
    const fake = fakeClient(finished);
    render(
      <GameTable
        game={finished}
        members={unready}
        client={fake.client}
        connected
      />,
    );

    const list = screen.getByRole("list", { name: "Final rankings" });
    const rows = within(list).getAllByRole("listitem");
    expect(rows.map((row) => row.textContent)).toEqual([
      "1stDee",
      "2ndAnn",
      "3rdCy",
      "4thYou4 left",
    ]);
  });
});
