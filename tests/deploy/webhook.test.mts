import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  constantTimeSecretEqual,
  guardTelegramWebhookRequest,
  isTelegramWebhookPath,
  TELEGRAM_WEBHOOK_PATH,
  TELEGRAM_WEBHOOK_SECRET_HEADER,
} from "../../deploy/src/webhook.ts";

describe("isTelegramWebhookPath", () => {
  it("matches exact and percent-encoded webhook paths only", () => {
    assert.equal(isTelegramWebhookPath("/api/telegram/webhook"), true);
    assert.equal(isTelegramWebhookPath("/api/telegram/%77ebhook"), true);
    assert.equal(isTelegramWebhookPath("/api/telegram/rooms"), false);
    assert.equal(isTelegramWebhookPath("/api/telegram/%E0%A4%A"), false);
  });
});

describe("constantTimeSecretEqual", () => {
  it("matches identical secrets and rejects mismatches of same or different lengths", async () => {
    assert.equal(
      await constantTimeSecretEqual("whsec_1234", "whsec_1234"),
      true,
    );
    assert.equal(
      await constantTimeSecretEqual("whsec_1234", "whsec_1235"),
      false,
    );
    assert.equal(
      await constantTimeSecretEqual("short", "much_longer_secret"),
      false,
    );
    assert.equal(await constantTimeSecretEqual("", "whsec_1234"), false);
  });
});

describe("guardTelegramWebhookRequest", () => {
  const url = `https://big-2.finnthepanther.com${TELEGRAM_WEBHOOK_PATH}`;
  const secret = "whsec_A1b2C3-d4E5f6";

  it("rejects non-POST methods with 405", async () => {
    const res = await guardTelegramWebhookRequest(
      new Request(url, { method: "GET" }),
      secret,
    );
    assert.ok(res);
    assert.equal(res.status, 405);
    assert.equal(res.headers.get("Allow"), "POST");
    assert.equal(res.headers.get("Cache-Control"), "no-store");
  });

  it("returns 503 when TELEGRAM_WEBHOOK_SECRET is unset or empty", async () => {
    for (const configured of [undefined, ""]) {
      const res = await guardTelegramWebhookRequest(
        new Request(url, {
          method: "POST",
          headers: { [TELEGRAM_WEBHOOK_SECRET_HEADER]: secret },
        }),
        configured,
      );
      assert.ok(res);
      assert.equal(res.status, 503);
      assert.equal(res.headers.get("Cache-Control"), "no-store");
    }
  });

  it("returns 401 when secret header is missing or does not match", async () => {
    for (const headers of [
      {},
      { [TELEGRAM_WEBHOOK_SECRET_HEADER]: "" },
      { [TELEGRAM_WEBHOOK_SECRET_HEADER]: "wrong" },
      { [TELEGRAM_WEBHOOK_SECRET_HEADER]: "whsec_A1b2C3-d4E5f7" },
    ]) {
      const res = await guardTelegramWebhookRequest(
        new Request(url, { method: "POST", headers }),
        secret,
      );
      assert.ok(res);
      assert.equal(res.status, 401);
      assert.equal(res.headers.get("Cache-Control"), "no-store");
    }

    const duplicateHeaders = new Headers();
    duplicateHeaders.append(TELEGRAM_WEBHOOK_SECRET_HEADER, secret);
    duplicateHeaders.append(TELEGRAM_WEBHOOK_SECRET_HEADER, secret);
    const dupRes = await guardTelegramWebhookRequest(
      new Request(url, { method: "POST", headers: duplicateHeaders }),
      secret,
    );
    assert.ok(dupRes);
    assert.equal(dupRes.status, 401);
  });

  it("allows POST requests with a matching secret header", async () => {
    const res = await guardTelegramWebhookRequest(
      new Request(url, {
        method: "POST",
        headers: {
          [TELEGRAM_WEBHOOK_SECRET_HEADER]: secret,
          Origin: "https://evil.example",
        },
      }),
      secret,
    );
    assert.equal(res, null);
  });
});
