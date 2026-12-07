// @vitest-environment jsdom
import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import EntryScreen from "../../frontend/src/app/EntryScreen";
import fixtures from "../protocol/fixtures.json";

const NameError =
  "Enter a name of 1 to 32 characters with no control characters.";

interface Call {
  url: string;
  body: Record<string, unknown>;
}

const json = (body: unknown, status: number) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

// The registration boundary: records each request and answers with `respond`.
function stubFetch(respond: (call: Call) => Promise<Response> | Response) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string | URL | Request, init?: RequestInit) => {
      const call = { url: String(url), body: JSON.parse(String(init?.body)) };
      calls.push(call);
      return respond(call);
    }),
  );
  return calls;
}

const sessionFor = (call: Call) => ({
  ...fixtures.registration_responses.create_practice_room,
  command_id: call.body.command_id,
});

function mount() {
  const onRegistered = vi.fn();
  render(<EntryScreen initialRoomCode="" onRegistered={onRegistered} />);
  const practice = screen.getByRole("group", { name: "Practice" });
  return {
    onRegistered,
    practice,
    playVsBots: within(practice).getByRole("button", { name: "Play vs bots" }),
    name: screen.getByLabelText("Display name") as HTMLInputElement,
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("Practice group on the entry screen", () => {
  it("offers Easy as the selected difficulty and refuses an invalid name without sending", async () => {
    const calls = stubFetch(() => json({}, 500));
    const entry = mount();

    const picker = within(entry.practice).getByRole("group", {
      name: "Bot difficulty",
    });
    expect(
      within(picker)
        .getByRole("button", { name: "Easy" })
        .getAttribute("aria-pressed"),
    ).toBe("true");

    await userEvent.click(entry.playVsBots);

    expect((await screen.findByRole("alert")).textContent).toBe(NameError);
    expect(calls).toHaveLength(0);
    expect(entry.onRegistered).not.toHaveBeenCalled();
  });

  it("offers Easy then Hard, defaulting to Easy, and sends the chosen difficulty with create_practice_room", async () => {
    const calls = stubFetch(() => json({}, 500));
    const entry = mount();
    await userEvent.type(entry.name, "Ada");

    const picker = within(entry.practice).getByRole("group", {
      name: "Bot difficulty",
    });
    const buttons = within(picker).getAllByRole("button");
    expect(buttons.map((b) => b.textContent)).toEqual(["Easy", "Hard"]);
    expect(buttons.map((b) => b.getAttribute("aria-pressed"))).toEqual([
      "true",
      "false",
    ]);
    await userEvent.click(buttons[1]);
    expect(buttons.map((b) => b.getAttribute("aria-pressed"))).toEqual([
      "false",
      "true",
    ]);

    await userEvent.click(entry.playVsBots);

    expect(calls).toHaveLength(1);
    expect(calls[0].body).toEqual(
      expect.objectContaining({
        type: "create_practice_room",
        difficulty: "hard",
      }),
    );
  });

  it("sends one trimmed create_practice_room request ignoring the room code, disables the form while pending, then reports the session", async () => {
    let answer!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => (answer = resolve));
    const calls = stubFetch(() => pending);
    const entry = mount();
    await userEvent.type(entry.name, "  Ada  ");
    await userEvent.type(screen.getByLabelText(/Room code/), "zz-junk");

    await userEvent.click(entry.playVsBots);

    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/rooms/practice");
    expect(calls[0].body).toEqual({
      version: 3,
      type: "create_practice_room",
      command_id: expect.any(String),
      display_name: "Ada",
      difficulty: "easy",
    });
    screen.getByText("Working…");
    for (const control of screen.getAllByRole("button")) {
      expect((control as HTMLButtonElement).disabled).toBe(true);
    }
    expect(entry.name.disabled).toBe(true);
    expect(entry.onRegistered).not.toHaveBeenCalled();

    await act(async () => answer(json(sessionFor(calls[0]), 201)));

    const { session_token, room_code, player_id } =
      fixtures.registration_responses.create_practice_room;
    expect(entry.onRegistered).toHaveBeenCalledExactlyOnceWith({
      session_token,
      room_code,
      player_id,
    });
    expect(calls).toHaveLength(1);
  });

  // The messages Create room shows for the same failures.
  it.each([
    [
      "a server failure",
      () =>
        json(
          {
            ...fixtures.events.registration_rejected,
            error: { code: "internal_error", message: "x", reason: null },
          },
          500,
        ),
      "Something went wrong. Try again.",
    ],
    [
      "a rejected name",
      () =>
        json(
          {
            ...fixtures.events.registration_rejected,
            error: { code: "invalid_message", message: "x", reason: null },
          },
          400,
        ),
      NameError,
    ],
  ])("shows the Create room message for %s", async (_name, respond, text) => {
    const calls = stubFetch(respond);
    const entry = mount();
    await userEvent.type(entry.name, "Ada");

    await userEvent.click(entry.playVsBots);

    expect((await screen.findByRole("alert")).textContent).toBe(text);
    expect(calls).toHaveLength(1);
    expect(entry.onRegistered).not.toHaveBeenCalled();
    expect(entry.playVsBots.hasAttribute("disabled")).toBe(false);
  });
});
