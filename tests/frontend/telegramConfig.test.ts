import {
  fetchTelegramConfig,
  parseTelegramPublicConfig,
} from "../../frontend/src/telegram/config";

interface Call {
  url: string;
  init: RequestInit;
}

function fakeFetch(respond: (call: Call) => Response | Promise<Response>): {
  fetch: typeof fetch;
  calls: Call[];
} {
  const calls: Call[] = [];
  const fetchFake = (async (
    url: string | URL | Request,
    init?: RequestInit,
  ) => {
    const call: Call = {
      url: String(url),
      init: init ?? {},
    };
    calls.push(call);
    return respond(call);
  }) as typeof fetch;
  return { fetch: fetchFake, calls };
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: {
      "Content-Type": "application/json",
      "Cache-Control": "no-store",
    },
  });

describe("fetchTelegramConfig", () => {
  it("requests GET /api/config without cache and parses enabled config", async () => {
    const { fetch, calls } = fakeFetch(() =>
      json({
        telegram: {
          bot_username: "Big2_Table_Bot",
          app_short_name: "Big2_Play",
          extra_ignored: "unused",
        },
      }),
    );

    const config = await fetchTelegramConfig({ fetch });

    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/config");
    expect(calls[0].init.method).toBe("GET");
    expect(calls[0].init.cache).toBe("no-store");
    expect(config).toStrictEqual({
      botUsername: "Big2_Table_Bot",
      appShortName: "Big2_Play",
    });
  });

  it("returns null when Telegram is disabled", async () => {
    const { fetch } = fakeFetch(() => json({ telegram: null }));

    await expect(fetchTelegramConfig({ fetch })).resolves.toBeNull();
  });

  it.each<[string, () => Response]>([
    ["HTTP 500", () => json({ telegram: null }, 500)],
    ["non-JSON body", () => new Response("<html>", { status: 200 })],
    ["array body", () => json([])],
    [
      "missing app_short_name",
      () => json({ telegram: { bot_username: "Big2_Bot" } }),
    ],
    [
      "empty bot_username",
      () => json({ telegram: { bot_username: "", app_short_name: "big2" } }),
    ],
    [
      "whitespace identifier",
      () =>
        json({
          telegram: { bot_username: "Big2 Bot", app_short_name: "big2" },
        }),
    ],
    [
      "URL delimiter in bot_username",
      () =>
        json({
          telegram: { bot_username: "Big2/Bot?x=1", app_short_name: "big2" },
        }),
    ],
    [
      "URL delimiter in app_short_name",
      () =>
        json({
          telegram: { bot_username: "Big2_Bot", app_short_name: "../evil#x" },
        }),
    ],
    [
      "non-string field",
      () => json({ telegram: { bot_username: 123, app_short_name: "big2" } }),
    ],
  ])("returns null for %s", async (_name, respond) => {
    const { fetch } = fakeFetch(respond);

    await expect(fetchTelegramConfig({ fetch })).resolves.toBeNull();
  });

  it("returns null on network error without retrying", async () => {
    const { fetch, calls } = fakeFetch(() => {
      throw new TypeError("Failed to fetch");
    });

    await expect(fetchTelegramConfig({ fetch })).resolves.toBeNull();
    expect(calls).toHaveLength(1);
  });

  it("aborts and returns null on timeout", async () => {
    let signal: AbortSignal | null | undefined;
    const { fetch, calls } = fakeFetch(
      (call) =>
        new Promise<Response>((_resolve, reject) => {
          signal = call.init.signal;
          signal?.addEventListener("abort", () =>
            reject(new DOMException("aborted", "AbortError")),
          );
        }),
    );

    await expect(
      fetchTelegramConfig({ fetch, timeoutMs: 20 }),
    ).resolves.toBeNull();
    expect(signal?.aborted).toBe(true);
    expect(calls).toHaveLength(1);
  });
});

describe("parseTelegramPublicConfig", () => {
  it("returns null for primitive and missing values", () => {
    expect(parseTelegramPublicConfig(null)).toBeNull();
    expect(parseTelegramPublicConfig("text")).toBeNull();
    expect(parseTelegramPublicConfig({})).toBeNull();
  });
});
