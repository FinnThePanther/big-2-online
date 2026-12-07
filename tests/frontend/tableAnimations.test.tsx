// @vitest-environment jsdom
// DEV-159 acceptance contract: card and turn animation on the game table.
//
// Motion runs on real components here; nothing in motion/react is replaced —
// the mock below is a pass-through wrapper that only records the props each
// motion element last rendered with, so layoutId pairing, enter flags, exit
// targets and reduced-motion durations are observable without a layout engine.
// getBoundingClientRect is stubbed where a flight path is measured, so the
// seat anchors (the [data-anchor] elements) have real geometry to fly from.
import { act, render, screen, within } from "@testing-library/react";
import type { ReactNode } from "react";
import userEvent from "@testing-library/user-event";
import { createAppearanceController } from "../../frontend/src/appearance/controller";
import MotionPreferences from "../../frontend/src/appearance/MotionPreferences";
import { cardLabel } from "../../frontend/src/cards/cards";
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

// The last props each mounted motion element rendered with, by element.
const { motionElementProps } = vi.hoisted(() => ({
  // Element -> holder whose .props is refreshed on every render, so props set
  // in effects after mount (e.g. measured flight offsets) are observable too.
  motionElementProps: new WeakMap<
    Element,
    { props: Record<string, unknown> }
  >(),
}));

// The motion/react specifier does not resolve from tests/frontend (outside the
// frontend package), so the mock targets the file it resolves to inside
// frontend/node_modules. Any component importing motion/react gets this spy.
vi.mock(
  "../../frontend/node_modules/motion/dist/es/react.mjs",
  async (importOriginal) => {
    const mod = await importOriginal<Record<string, unknown>>();
    const { createElement, forwardRef, useRef } = await import("react");
    const tags = new Set(["div", "span", "button"]);
    const cache = new Map<PropertyKey, unknown>();
    const motion = new Proxy(mod.motion as object, {
      get(target, prop, receiver) {
        if (cache.has(prop)) {
          return cache.get(prop);
        }
        const original = Reflect.get(target, prop, receiver);
        let wrapped = original;
        if (tags.has(String(prop)) && original) {
          wrapped = forwardRef(function recordedMotion(
            props: Record<string, unknown>,
            ref: unknown,
          ) {
            const holderRef = useRef({ props });
            holderRef.current.props = props;
            const assign = (element: Element | null) => {
              if (element) {
                motionElementProps.set(element, holderRef.current);
              }
              if (typeof ref === "function") {
                return (ref as (element: Element | null) => void)(element);
              }
              if (ref) {
                (ref as { current: Element | null }).current = element;
              }
            };
            return createElement(original as never, { ...props, ref: assign });
          });
        }
        cache.set(prop, wrapped);
        return wrapped;
      },
    });
    return { ...mod, motion };
  },
);

interface MotionRecord {
  layoutId?: string;
  initial?: unknown;
  animate?: Record<string, unknown>;
  transition?: {
    duration?: number;
    delay?: number;
    layout?: { duration?: number };
    x?: { duration?: number };
    y?: { duration?: number };
    scale?: { duration?: number };
  };
}

function propsOf(element: Element | null): MotionRecord {
  if (!element) {
    throw new Error("expected a mounted element");
  }
  const holder = motionElementProps.get(element);
  if (!holder) {
    throw new Error("expected a motion element");
  }
  return holder.props as MotionRecord;
}

// Seat geometry: each [data-anchor] anchor gets a distinct rect; every other
// element shares the trick's rect so flight offsets are non-zero and signed.
const anchorRects: Record<string, { x: number; y: number }> = {
  left: { x: 60, y: 320 },
  top: { x: 560, y: 40 },
  right: { x: 940, y: 320 },
  self: { x: 500, y: 700 },
};
const trickRect = { x: 500, y: 380 };
const anchorCenter = (place: string) => {
  const rect = anchorRects[place];
  return { x: rect.x + 30, y: rect.y + 42 };
};
const trickCenter = { x: trickRect.x + 30, y: trickRect.y + 42 };

function stubGeometry() {
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(
    function (this: Element): DOMRect {
      const anchor = (this as HTMLElement).dataset?.anchor;
      const base = anchorRects[anchor ?? ""] ?? trickRect;
      const rect = {
        x: base.x,
        y: base.y,
        top: base.y,
        left: base.x,
        width: 60,
        height: 84,
        right: base.x + 60,
        bottom: base.y + 84,
      };
      return { ...rect, toJSON: () => rect } as DOMRect;
    },
  );
}

const c = (rank: Rank, suit: Suit): Card => ({ rank, suit });
const single = (card: Card) => ({ type: 1 as const, cards: [card] });
const noPlay = { type: 0 as const, cards: [] };

// Local seat 1 (Bob): seat 2 sits left, seat 3 top, seat 0 right.
const members: Member[] = ["Ann", "Bob", "Cy", "Dee"].map((name, seat) => ({
  player_id: `00000000-0000-4000-8000-00000000000${seat}`,
  display_name: name,
  ready: true,
  connected: true,
  kind: "human",
  difficulty: null,
  stand_in: false,
}));

const base: GameState = {
  game_id: "11111111-1111-4111-8111-111111111111",
  game_revision: 5,
  seat: 1,
  hand: [c(1, 1), c(10, 3), c(13, 4)],
  hand_counts: [10, 3, 9, 8],
  rules: { allow_triplets: false },
  turn: 1,
  current_play: noPlay,
  last_player: -1,
  opening: false,
  passed: [false, false, false, false],
  pass_count: 0,
  complete: false,
  winner: -1,
  placements: [],
};
const state = (overrides: Partial<GameState> = {}): GameState => ({
  ...base,
  ...overrides,
});

// Stands in for the network only, as in gameTable.test.tsx. The snapshot room
// follows state events, and `emit` delivers an event to subscribers.
function fakeClient(initial: GameState) {
  let room: RoomState = {
    room_code: "ABCDEF",
    host_id: members[0].player_id,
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
  const emit = (next: GameState, type: "state_updated" | "state_snapshot") =>
    act(() => {
      room = { ...room, room_revision: room.room_revision + 1, game: next };
      for (const listener of [...listeners]) {
        listener({
          version: 3,
          type,
          state: room,
        });
      }
    });
  return { client, sent, emit };
}

const controllers: { stop(): void }[] = [];
function reducedMotionTree(child: ReactNode) {
  const media = (matches: boolean, query: string) =>
    ({
      matches,
      media: query,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
      onchange: null,
      dispatchEvent: () => false,
    }) as MediaQueryList;
  const controller = createAppearanceController({
    matchMedia: (query: string) =>
      media(/prefers-reduced-motion/.test(query), query),
  });
  controller.start();
  controllers.push(controller);
  return <MotionPreferences controller={controller}>{child}</MotionPreferences>;
}
afterEach(() => {
  for (const controller of controllers.splice(0)) {
    controller.stop();
  }
  vi.restoreAllMocks();
});

function renderTable(initial: GameState, reduce = false) {
  const fake = fakeClient(initial);
  const wrap = (node: ReactNode) => (reduce ? reducedMotionTree(node) : node);
  const table = (next: GameState) => (
    <GameTable game={next} members={members} client={fake.client} connected />
  );
  const view = render(wrap(table(initial)));
  return {
    ...fake,
    // Mirrors the app: the snapshot follows the state event, then the new
    // game state is rendered through the real GameTable.
    show: (next: GameState) => {
      fake.emit(next, "state_updated");
      view.rerender(wrap(table(next)));
    },
  };
}

const handCardButton = (card: Card) =>
  screen.getByRole("button", { name: cardLabel(card) });
const liveTrickCards = () => [
  ...document.querySelectorAll(".trick-cards .trick-card"),
];
const exitTrickCards = () => [
  ...document.querySelectorAll(".trick-exit .trick-card"),
];
const badgeProps = (selector: string) => {
  const badges = [...document.querySelectorAll(selector)];
  expect(badges.length).toBeGreaterThan(0);
  return badges.map(propsOf);
};
// Every badge and turn ring that is on screen right now.
const enteringProps = () =>
  badgeProps(".badge-state, .seat-ring").map((props) => props.initial);

describe("DEV-159: card and turn animations", () => {
  it("a local play keeps spatial continuity: the trick card carries the hand card's layout id and is not flown from a seat", () => {
    stubGeometry();
    const played = c(10, 3);
    const { show } = renderTable(state({ turn: 1 }));
    const handLayoutId = propsOf(handCardButton(played)).layoutId;
    const handElement = document.querySelector(".hand");

    show(
      state({
        game_revision: 6,
        hand: [c(1, 1), c(13, 4)],
        hand_counts: [10, 2, 9, 8],
        turn: 2,
        current_play: single(played),
        last_player: 1,
      }),
    );

    const [trickCard] = liveTrickCards();
    expect(trickCard).toBeTruthy();
    expect(propsOf(trickCard).layoutId).toBe(handLayoutId);
    // The same epoch keeps the shared layout id valid: the hand is not remounted.
    expect(document.querySelector(".hand")).toBe(handElement);
    // The inner card is not posed at a seat: a local play flies via layout id.
    expect(propsOf(trickCard.firstElementChild).animate).toBeUndefined();
    expect((propsOf(trickCard).transition?.layout?.duration ?? 0) > 0).toBe(
      true,
    );
    expect(
      screen.queryByRole("button", { name: cardLabel(played) }),
    ).toBeNull();
  });

  it("an opponent play enters the trick from that seat's anchor on a non-zero duration path", () => {
    stubGeometry();
    const { show } = renderTable(state({ turn: 2 }));

    show(
      state({
        game_revision: 6,
        hand_counts: [10, 3, 8, 8],
        turn: 3,
        current_play: single(c(9, 1)),
        last_player: 2,
      }),
    );

    // Seat 2 is on the left; its seat back is the anchor the card flies from.
    const seat = screen.getByRole("group", { name: /^Cy,/ });
    expect(seat.querySelector('[data-anchor="left"]')).toBeTruthy();
    const [trickCard] = liveTrickCards();
    const inner = trickCard.firstElementChild;
    const animate = propsOf(inner).animate as {
      x: number[];
      y: number[];
      scale: number[];
    };
    const from = anchorCenter("left");
    expect(animate.x[1]).toBe(0);
    expect(animate.y[1]).toBe(0);
    expect(animate.x[0]).toBeCloseTo(from.x - trickCenter.x);
    expect(animate.y[0]).toBeCloseTo(from.y - trickCenter.y);
    expect(animate.x[0]).toBeLessThan(0);
    expect(propsOf(inner).transition?.x?.duration).toBeGreaterThan(0);
  });

  it("a pass pops the passed badge in on the animated step", () => {
    const { show } = renderTable(
      state({ turn: 2, current_play: single(c(5, 2)), last_player: 1 }),
    );

    show(
      state({
        game_revision: 6,
        turn: 3,
        current_play: single(c(5, 2)),
        last_player: 1,
        passed: [false, false, true, false],
        pass_count: 1,
      }),
    );

    const seat = screen.getByRole("group", { name: /^Cy,.*passed/ });
    const badge = seat.querySelector(".badge-passed");
    expect(propsOf(badge).initial).toEqual({ opacity: 0, scale: 0.8 });
  });

  it("mounts an already-passed badge statically when the state arrives as a snap", () => {
    renderTable(
      state({
        game_revision: 6,
        turn: 3,
        current_play: single(c(5, 2)),
        last_player: 1,
        passed: [false, false, true, false],
        pass_count: 1,
      }),
    );

    for (const initial of enteringProps()) {
      expect(initial).toBe(false);
    }
  });

  it("a trick reset slides the cleared cards out toward the winning seat", () => {
    stubGeometry();
    const { show } = renderTable(
      state({
        turn: 1,
        current_play: single(c(5, 2)),
        last_player: 2,
        passed: [true, false, false, true],
        pass_count: 2,
      }),
    );

    show(
      state({
        game_revision: 6,
        turn: 2,
        current_play: noPlay,
        passed: [false, false, false, false],
        pass_count: 0,
      }),
    );

    const [exitCard] = exitTrickCards();
    expect(exitCard).toBeTruthy();
    const animate = propsOf(exitCard).animate as {
      opacity: number;
      x?: number;
      y?: number;
    };
    expect(animate.opacity).toBe(0);
    // Seat 2 (the winner) anchors on the left.
    const from = anchorCenter("left");
    expect(animate.x).toBeCloseTo(from.x - trickCenter.x);
    expect(animate.y).toBeCloseTo(from.y - trickCenter.y);
    expect(animate.x).toBeLessThan(0);
    expect(propsOf(exitCard).transition?.duration).toBeGreaterThan(0);
    expect(exitCard.getAttribute("aria-hidden")).toBe("true");
  });

  it("the winning play animates the result ring and trick-result text in", () => {
    const { show } = renderTable(
      state({
        turn: 2,
        current_play: single(c(5, 2)),
        last_player: 1,
        hand_counts: [10, 3, 1, 8],
      }),
    );

    // Seat 2 plays out and wins: an animated +1 play step that completes the game.
    show(
      state({
        game_revision: 6,
        turn: -1,
        current_play: single(c(9, 1)),
        last_player: 2,
        hand_counts: [10, 3, 0, 8],
        complete: true,
        winner: 2,
      }),
    );

    expect(screen.getByText("Cy wins")).toBeTruthy();
    // The result ring and result text enter like badges do: a non-false initial.
    const ring = document.querySelector(".seat-ring-result");
    expect(propsOf(ring).initial).toEqual({ opacity: 0, scale: 0.9 });
    const result = document.querySelector(".trick-result");
    expect(propsOf(result).initial).toEqual({ opacity: 0, scale: 0.9 });
  });

  it("staggers the deal-in of a fresh revision-1 game", () => {
    renderTable(
      state({
        game_revision: 1,
        opening: true,
        turn: 0,
        hand: [c(1, 1), c(5, 2), c(13, 4)],
      }),
    );

    const buttons = within(
      screen.getByRole("group", { name: "Your hand" }),
    ).getAllByRole("button");
    const delays = buttons.map(
      (button) => propsOf(button.firstElementChild).transition?.delay ?? -1,
    );
    for (const button of buttons) {
      expect(propsOf(button.firstElementChild).initial).toEqual({
        y: "110%",
        opacity: 0,
      });
    }
    // Strictly increasing per slot: card N waits N * stagger.
    for (let i = 0; i < delays.length; i++) {
      expect(delays[i]).toBeCloseTo(i * 0.02);
    }
  });

  it("deals in instantly under reduced motion: no rise, no stagger", () => {
    renderTable(
      state({
        game_revision: 1,
        opening: true,
        turn: 0,
        hand: [c(1, 1), c(5, 2), c(13, 4)],
      }),
      true,
    );

    const buttons = within(
      screen.getByRole("group", { name: "Your hand" }),
    ).getAllByRole("button");
    for (const button of buttons) {
      const props = propsOf(button.firstElementChild);
      expect(props.initial).toBe(false);
      expect(props.transition?.delay ?? 0).toBe(0);
      expect(props.transition?.y?.duration).toBe(0);
    }
  });

  describe("snap correctness", () => {
    // A jump of two revisions, a different game id, and a non-sequential
    // (lower) revision all land as snaps: newest state, no motion leftovers.
    const jumps: [string, GameState][] = [
      [
        "a multi-revision jump",
        state({
          game_revision: 7,
          hand_counts: [10, 3, 8, 8],
          turn: 3,
          current_play: single(c(9, 1)),
          last_player: 2,
          passed: [false, false, true, false],
          pass_count: 1,
        }),
      ],
      [
        "a different game id at a later revision",
        state({
          game_id: "22222222-2222-4222-8222-222222222222",
          game_revision: 6,
          current_play: single(c(9, 1)),
          last_player: 0,
        }),
      ],
      [
        "a lower revision",
        state({
          game_revision: 4,
          current_play: single(c(9, 1)),
          last_player: 0,
          passed: [false, false, true, false],
          pass_count: 1,
        }),
      ],
    ];

    it.each(jumps)(
      "renders the newest state with no enter/deal/exit artifacts after %s",
      (_name, next) => {
        const { show } = renderTable(
          state({ turn: 2, current_play: single(c(5, 2)), last_player: 1 }),
        );
        const handElement = document.querySelector(".hand");

        show(next);

        // The newest state is on screen...
        expect(screen.getByRole("status").textContent).toContain("played");
        // ...with no lingering exit copies...
        expect(exitTrickCards()).toHaveLength(0);
        // ...no badge or ring enter on the snap step...
        for (const initial of enteringProps()) {
          expect(initial).toBe(false);
        }
        // ...no deal rise...
        const buttons = within(
          screen.getByRole("group", { name: "Your hand" }),
        ).getAllByRole("button");
        for (const button of buttons) {
          expect(propsOf(button.firstElementChild).initial).toBe(false);
        }
        // ...and the motion containers remounted, so nothing flies from the old board.
        expect(document.querySelector(".hand")).not.toBe(handElement);
      },
    );

    it("settles to a snap when the page returns from hidden mid-animation", () => {
      let visibility = "visible";
      Object.defineProperty(document, "visibilityState", {
        configurable: true,
        get: () => visibility,
      });
      const { show } = renderTable(state({ turn: 2 }));
      const badgeBefore = () => document.querySelector(".badge-turn");
      show(
        state({
          game_revision: 6,
          hand_counts: [10, 3, 8, 8],
          turn: 3,
          current_play: single(c(9, 1)),
          last_player: 2,
        }),
      );
      const entering = badgeBefore();
      expect(propsOf(entering).initial).not.toBe(false);

      visibility = "hidden";
      act(() => {
        document.dispatchEvent(new Event("visibilitychange"));
      });
      visibility = "visible";
      act(() => {
        document.dispatchEvent(new Event("visibilitychange"));
      });

      // The running motion is ended: the ring remounts without an enter.
      const settled = document.querySelector(".badge-turn");
      expect(settled).not.toBe(entering);
      expect(propsOf(settled).initial).toBe(false);
    });
  });

  describe("reduced motion", () => {
    it("collapses the reset: no lingering exit copies fly to the winner", () => {
      stubGeometry();
      const { show } = renderTable(
        state({
          turn: 1,
          current_play: single(c(5, 2)),
          last_player: 2,
          passed: [true, false, false, true],
          pass_count: 2,
        }),
        true,
      );

      show(
        state({
          game_revision: 6,
          turn: 2,
          current_play: noPlay,
          passed: [false, false, false, false],
          pass_count: 0,
        }),
      );

      expect(exitTrickCards()).toHaveLength(0);
      expect(screen.getByRole("status").textContent).toContain("lead");
    });

    it("collapses opponent plays: no flight from the seat, layout duration 0", () => {
      stubGeometry();
      const { show } = renderTable(state({ turn: 2 }), true);

      show(
        state({
          game_revision: 6,
          hand_counts: [10, 3, 8, 8],
          turn: 3,
          current_play: single(c(9, 1)),
          last_player: 2,
        }),
      );

      const [trickCard] = liveTrickCards();
      const inner = trickCard.firstElementChild;
      const animate = propsOf(inner).animate as Record<string, number>;
      // The card is in place, not posed at the seat.
      expect(animate).toMatchObject({ x: 0, y: 0, scale: 1 });
      expect(propsOf(inner).transition?.x?.duration).toBe(0);
      expect(propsOf(inner).transition?.y?.duration).toBe(0);
      expect(propsOf(trickCard).transition?.layout?.duration).toBe(0);
      const buttons = within(
        screen.getByRole("group", { name: "Your hand" }),
      ).getAllByRole("button");
      for (const button of buttons) {
        expect(propsOf(button).transition?.layout?.duration).toBe(0);
      }
    });

    it("suppresses badge and ring enters on a pass step", () => {
      const { show } = renderTable(
        state({ turn: 2, current_play: single(c(5, 2)), last_player: 1 }),
        true,
      );

      show(
        state({
          game_revision: 6,
          turn: 3,
          current_play: single(c(5, 2)),
          last_player: 1,
          passed: [false, false, true, false],
          pass_count: 1,
        }),
      );

      // Contract item 7: under reduced motion, no badge/ring enters.
      for (const initial of enteringProps()) {
        expect(initial).toBe(false);
      }
    });

    it("suppresses result ring and trick-result enters on the winning play", () => {
      const { show } = renderTable(
        state({
          turn: 2,
          current_play: single(c(5, 2)),
          last_player: 1,
          hand_counts: [10, 3, 1, 8],
        }),
        true,
      );

      show(
        state({
          game_revision: 6,
          turn: -1,
          current_play: single(c(9, 1)),
          last_player: 2,
          hand_counts: [10, 3, 0, 8],
          complete: true,
          winner: 2,
        }),
      );

      // Contract item 7 covers the result surface too: no enters under reduce.
      for (const element of document.querySelectorAll(
        ".seat-ring-result, .trick-result",
      )) {
        expect(propsOf(element).initial).toBe(false);
      }
    });
  });

  it("sends a pass immediately during an animated play step; the command is not gated on motion", () => {
    const { sent, show } = renderTable(
      state({ turn: 0, current_play: noPlay, last_player: -1 }),
    );
    show(
      state({
        game_revision: 6,
        hand_counts: [9, 3, 9, 8],
        turn: 1,
        current_play: single(c(4, 3)),
        last_player: 0,
      }),
    );

    act(() => {
      screen.getByRole("button", { name: "Pass" }).click();
    });

    expect(sent).toEqual([
      {
        type: "pass",
        game_id: base.game_id,
        expected_game_revision: 6,
      },
    ]);
  });

  it("sends a play immediately while a trick-exit copy is still on screen", () => {
    const { sent, show } = renderTable(
      state({
        turn: 1,
        current_play: single(c(5, 2)),
        last_player: 1,
        passed: [false, false, true, true],
        pass_count: 2,
      }),
    );
    show(
      state({
        game_revision: 6,
        turn: 1,
        current_play: noPlay,
        passed: [false, false, false, false],
        pass_count: 0,
      }),
    );
    // The exit copy has not finished (jsdom never completes the animation).
    expect(exitTrickCards().length).toBeGreaterThan(0);

    act(() => handCardButton(c(13, 4)).click());
    act(() => {
      screen.getByRole("button", { name: "Play" }).click();
    });

    expect(sent).toEqual([
      {
        type: "play",
        game_id: base.game_id,
        expected_game_revision: 6,
        cards: [c(13, 4)],
      },
    ]);
  });

  it("selecting a card lifts it immediately: aria-pressed and the selected card face, with nothing sent", async () => {
    const user = userEvent.setup();
    const { sent } = renderTable(state({ turn: 1 }));
    const tile = handCardButton(c(13, 4));

    await user.click(tile);

    expect(tile.getAttribute("aria-pressed")).toBe("true");
    expect(tile.querySelector(".playing-card-selected")).toBeTruthy();
    expect(sent).toEqual([]);

    await user.click(tile);
    expect(tile.getAttribute("aria-pressed")).toBe("false");
  });
});

describe("DEV-159 invariants: no sound, no haptics, no drag", () => {
  // Raw frontend sources, inlined by Vite — the test file stays outside the
  // frontend package so node:fs is unavailable to it.
  const sources = Object.entries(
    import.meta.glob("../../frontend/src/**/*.{ts,tsx}", {
      query: "?raw",
      import: "default",
      eager: true,
    }) as Record<string, string>,
  );
  expect(sources.length).toBeGreaterThan(0);

  it("no audio elements, WebAudio, or haptics anywhere in the frontend", () => {
    const forbidden =
      /<audio\b|AudioContext|webkitAudioContext|new Audio\(|\.vibrate\(|Vibration/;
    for (const [path, source] of sources) {
      expect(
        forbidden.test(source),
        `${path} must not add sound or haptics`,
      ).toBe(false);
    }
  });

  it("no drag interaction handlers in the frontend", () => {
    const forbidden =
      /\bdraggable\b(?!\s*=\s*\{?\s*false\s*\}?)|onDrag(Start|End|Over|Leave|Drop)?\s*=|whileDrag|useDragControls|dragListener|dragControls|\bdrag(Direction|Constraints|Elastic)?\s*=/;
    for (const [path, source] of sources) {
      expect(forbidden.test(source), `${path} must not add drag handlers`).toBe(
        false,
      );
    }
  });
});
