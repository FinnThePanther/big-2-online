// @vitest-environment jsdom
// DEV-161 acceptance tests — hand organization: sort by rank or suit.
//
// Assumed API (documented for the implementer; the same tolerant-lookup
// pattern as inviteLink.test.tsx's inviteFromSearch — the implementer may
// conform to this shape or minimally rename it):
//
//   1. `sortHand(cards, mode)` grows an optional second parameter,
//      mode: "rank" | "suit" defaulting to "rank", so `sortHand(cards)`
//      keeps today's contract. "rank" = rank ascending then suit ascending
//      (the unchanged wire order); "suit" = suit ascending (diamonds, clubs,
//      hearts, spades) then rank ascending within each suit — a total order
//      on a single 52-card deck with no unresolved ties.
//   2. A sort-mode control rendered in the same mounted tree as <Hand>
//      (inside the component or adjacent to its region): a
//      role="radiogroup" or role="group" whose accessible name matches
//      /sort/i and that contains options accessible-named /rank/i and
//      /suit/i — OR two standalone toggle buttons accessible-named /rank/i
//      and /suit/i. probeSurface() accepts either surface.
//   3. The chosen mode persists via window.localStorage. No key name is
//      pinned — the tests discover the written key(s) from the storage
//      delta after a switch, so a single-key or a shared-blob shape both
//      conform. Absent or malformed storage -> rank default; blocked
//      storage -> no crash, rank default.
//
//   Manual drag reorder is out of scope (deferred by the issue).

import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { cardLabel } from "../../frontend/src/cards/cards";
import Hand from "../../frontend/src/hand/Hand";
import { sortHand } from "../../frontend/src/hand/model";
import { useHandSelection } from "../../frontend/src/hand/useHandSelection";
import type { Card, Rank, Suit } from "../../frontend/src/protocol/types";
import { FaultyStorage } from "./fakeStorage";

// The assumed signature — keeps the file type-clean before implementation;
// a conforming implementation needs no cast at all.
type SortHand = (cards: readonly Card[], mode?: "rank" | "suit") => Card[];
const sortHandMode = sortHand as unknown as SortHand;

const c = (rank: Rank, suit: Suit): Card => ({ rank, suit });

// Same 13-card deal as handModel.test.ts. Wire enums from
// docs/protocol.md: rank 1 = 3 ... 13 = 2; suit 1 = diamonds, 2 = clubs,
// 3 = hearts, 4 = spades.
const dealt: Card[] = [
  c(13, 4), // 2 of spades
  c(10, 3), // Queen of hearts
  c(1, 4), // 3 of spades
  c(12, 1), // Ace of diamonds
  c(6, 1), // 8 of diamonds
  c(11, 2), // King of clubs
  c(1, 1), // 3 of diamonds
  c(8, 4), // 10 of spades
  c(13, 1), // 2 of diamonds
  c(3, 2), // 5 of clubs
  c(10, 1), // Queen of diamonds
  c(9, 2), // Jack of clubs
  c(5, 3), // 7 of hearts
];
// rank ascending, suit ascending on ties — identical to handModel's pinned
// expectation (the unchanged behavior).
const rankSorted: Card[] = [
  c(1, 1),
  c(1, 4),
  c(3, 2),
  c(5, 3),
  c(6, 1),
  c(8, 4),
  c(9, 2),
  c(10, 1),
  c(10, 3),
  c(11, 2),
  c(12, 1),
  c(13, 1),
  c(13, 4),
];
// suit ascending (D, C, H, S), rank ascending within each suit.
const suitSorted: Card[] = [
  c(1, 1),
  c(6, 1),
  c(10, 1),
  c(12, 1),
  c(13, 1), // 3D 8D QD AD 2D
  c(3, 2),
  c(9, 2),
  c(11, 2), // 5C JC KC
  c(5, 3),
  c(10, 3), // 7H QH
  c(1, 4),
  c(8, 4),
  c(13, 4), // 3S 10S 2S
];

const rankNames = rankSorted.map(cardLabel);
const suitNames = suitSorted.map(cardLabel);
const cardNameSet = new Set(rankNames);

// ---------------------------------------------------------------------------
// Control probe — accepts the documented radiogroup/group surface or two
// standalone Rank/Suit toggles, inside or adjacent to the hand region.
// ---------------------------------------------------------------------------

const OPTION_ROLES = [
  "radio",
  "button",
  "checkbox",
  "switch",
  "option",
  "tab",
  "menuitemradio",
  "menuitemcheckbox",
];

interface SortSurface {
  kind: "group" | "buttons";
  scope: HTMLElement;
  rankTarget: HTMLElement;
  suitTarget: HTMLElement;
}

const firstNamed = (scope: HTMLElement, roles: string[], re: RegExp) => {
  for (const role of roles) {
    const el = within(scope).queryAllByRole(role, { name: re })[0];
    if (el) return el;
  }
  return null;
};

function probeSurface(): SortSurface | null {
  const body = within(document.body);
  const groups = [
    ...body.queryAllByRole("radiogroup", { name: /sort/i }),
    ...body.queryAllByRole("group", { name: /sort/i }),
  ];
  for (const group of groups) {
    const rankTarget = firstNamed(group, OPTION_ROLES, /rank/i);
    const suitTarget = firstNamed(group, OPTION_ROLES, /suit/i);
    if (rankTarget && suitTarget) {
      return { kind: "group", scope: group, rankTarget, suitTarget };
    }
  }
  const rankTarget = firstNamed(document.body, ["button"], /rank/i);
  const suitTarget = firstNamed(document.body, ["button"], /suit/i);
  if (rankTarget && suitTarget) {
    return {
      kind: "buttons",
      scope: document.body,
      rankTarget,
      suitTarget,
    };
  }
  return null;
}

const surfaceOrFail = () => {
  const surface = probeSurface();
  expect(
    surface,
    "a /sort/i control with Rank and Suit options must render with the hand",
  ).not.toBeNull();
  return surface!;
};

// ---------------------------------------------------------------------------
// Hand rendering helpers
// ---------------------------------------------------------------------------

const renderHand = (
  cards: readonly Card[] = dealt,
  selected = new Set<string>(),
) => render(<Hand cards={cards} selectedKeys={selected} onToggle={() => {}} />);

// Drives the real selection hook like GameTable does, so pressed state is
// owned by the same mechanism production uses.
function Harness({
  game,
}: {
  game: { game_id: string; hand: readonly Card[] };
}) {
  const { selectedKeys, toggle } = useHandSelection(game);
  return (
    <Hand cards={game.hand} selectedKeys={selectedKeys} onToggle={toggle} />
  );
}

const handGroup = () => screen.getByRole("group", { name: /your hand/i });

// Accessible names of the card buttons in hand-region DOM order. Control
// elements inside or next to the group are not card-labelled and drop out.
const cardNamesInHand = () =>
  within(handGroup())
    .getAllByRole("button")
    .map((b) => b.getAttribute("aria-label") ?? "")
    .filter((name) => cardNameSet.has(name));

const cardButton = (card: Card) =>
  screen.getByRole("button", { name: cardLabel(card) });
const pressed = (card: Card) => cardButton(card).getAttribute("aria-pressed");

const storageKeys = () => {
  const keys: string[] = [];
  for (let i = 0; i < window.localStorage.length; i++) {
    const key = window.localStorage.key(i);
    if (key !== null) keys.push(key);
  }
  return keys;
};

beforeEach(() => {
  window.localStorage.clear();
});
afterEach(() => {
  vi.restoreAllMocks();
  window.localStorage.clear();
});

// ---------------------------------------------------------------------------
// Model-level assumed-API surface (AC2, AC3)
// ---------------------------------------------------------------------------

describe("sortHand mode parameter (assumed API)", () => {
  it("sortHand(cards) keeps the unchanged rank-then-suit order (AC2 guard)", () => {
    const input = [...dealt];

    const result = sortHand(input);

    expect(result).toEqual(rankSorted);
    expect(result).not.toBe(input);
    expect(input).toEqual(dealt);
  });

  it('sortHand(cards, "rank") equals the unchanged order (AC2)', () => {
    expect(sortHandMode(dealt, "rank")).toEqual(rankSorted);
  });

  it('sortHand(cards, "suit") groups by suit then rank within (AC3)', () => {
    expect(sortHandMode(dealt, "suit")).toEqual(suitSorted);
  });
});

// ---------------------------------------------------------------------------
// The control surface (AC1, AC6) and ordering behavior (AC2, AC3)
// ---------------------------------------------------------------------------

describe("the sort-mode control on the hand (AC1, AC6)", () => {
  it("renders a /sort/i-labelled group with Rank and Suit options — or standalone Rank/Suit toggles", () => {
    renderHand();

    const surface = surfaceOrFail();

    expect(surface.rankTarget).toBeTruthy();
    expect(surface.suitTarget).toBeTruthy();
  });

  it("exposes accessible names for both mode options (AC6)", () => {
    renderHand();
    const surface = surfaceOrFail();

    // Re-query by accessible name so a mislabelled control fails here and
    // not inside a behavioral case.
    for (const re of [/rank/i, /suit/i]) {
      const hits = OPTION_ROLES.flatMap((role) =>
        within(surface.scope).queryAllByRole(role, { name: re }),
      );
      expect(
        hits,
        `an option accessible-named ${re} inside the sort control`,
      ).not.toHaveLength(0);
    }
  });

  it("defaults to the unchanged rank ordering (AC2)", () => {
    renderHand();

    expect(cardNamesInHand()).toEqual(rankNames);
  });
});

describe("switching between rank and suit order (AC1, AC3)", () => {
  it("switches to suit grouping, rank ascending within each suit", async () => {
    const user = userEvent.setup();
    renderHand();

    await user.click(surfaceOrFail().suitTarget);

    expect(cardNamesInHand()).toEqual(suitNames);
  });

  it("switches back to the unchanged rank ordering", async () => {
    const user = userEvent.setup();
    renderHand();
    const surface = surfaceOrFail();

    await user.click(surface.suitTarget);
    expect(cardNamesInHand()).toEqual(suitNames);
    await user.click(surface.rankTarget);
    expect(cardNamesInHand()).toEqual(rankNames);
  });
});

describe("selection across a mode switch (AC4)", () => {
  it("keeps the same cards selected after switching to suit and back", async () => {
    const user = userEvent.setup();
    render(<Harness game={{ game_id: "g1", hand: dealt }} />);
    const picks = [c(10, 3), c(1, 1)]; // Queen of hearts, 3 of diamonds
    for (const card of picks) {
      await user.click(cardButton(card));
      expect(pressed(card)).toBe("true");
    }

    const surface = surfaceOrFail();
    await user.click(surface.suitTarget);

    expect(cardNamesInHand()).toEqual(suitNames);
    for (const card of picks) expect(pressed(card)).toBe("true");
    expect(pressed(c(13, 4))).toBe("false");

    await user.click(surface.rankTarget);

    expect(cardNamesInHand()).toEqual(rankNames);
    for (const card of picks) expect(pressed(card)).toBe("true");
  });
});

// ---------------------------------------------------------------------------
// Preference persistence (AC5)
// ---------------------------------------------------------------------------

describe("sort-mode preference persistence (AC5)", () => {
  it("persists the chosen mode so a remounted hand reads it back", async () => {
    const user = userEvent.setup();
    const first = renderHand();
    const surface = surfaceOrFail();

    await user.click(surface.suitTarget);
    expect(cardNamesInHand()).toEqual(suitNames);
    // The switch must actually reach storage — not just component state.
    expect(
      storageKeys().length,
      "the mode switch must write a preference to localStorage",
    ).toBeGreaterThan(0);
    first.unmount();

    renderHand(); // fresh mount; no key-prop reliance
    expect(cardNamesInHand()).toEqual(suitNames);
  });

  it("defaults to rank order when no preference is stored", () => {
    renderHand();

    expect(cardNamesInHand()).toEqual(rankNames);
  });

  it.each(["{broken", '"diagonal"', '{"version":99,"order":"diagonal"}'])(
    "malformed stored value %s falls back to rank order",
    async (junk) => {
      const user = userEvent.setup();
      const first = renderHand();
      const surface = surfaceOrFail();

      await user.click(surface.suitTarget);
      const keys = storageKeys();
      expect(
        keys.length,
        "the mode switch must write a preference to localStorage",
      ).toBeGreaterThan(0);
      first.unmount();
      for (const key of keys) window.localStorage.setItem(key, junk);

      renderHand();
      expect(cardNamesInHand()).toEqual(rankNames);
    },
  );

  it.each([
    { name: "getItem", faults: ["getItem"] },
    { name: "setItem", faults: ["setItem"] },
    { name: "getItem+setItem", faults: ["getItem", "setItem"] },
  ] as const)(
    "blocked storage ($name) does not crash and defaults to rank order",
    ({ faults }) => {
      vi.spyOn(window, "localStorage", "get").mockReturnValue(
        new FaultyStorage([...faults]),
      );

      expect(() => renderHand()).not.toThrow();
      expect(cardNamesInHand()).toEqual(rankNames);
    },
  );
});
