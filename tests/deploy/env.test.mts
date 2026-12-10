import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { buildContainerEnv } from "../../deploy/src/env.ts";

describe("buildContainerEnv", () => {
  it("forwards only WS_ALLOWED_ORIGINS in standalone mode", () => {
    const result = buildContainerEnv({
      WS_ALLOWED_ORIGINS: "https://big-2.finnthepanther.com",
    });

    assert.deepEqual(result, {
      WS_ALLOWED_ORIGINS: "https://big-2.finnthepanther.com",
    });
  });

  it("omits empty-string Telegram variables", () => {
    const result = buildContainerEnv({
      WS_ALLOWED_ORIGINS: "https://big-2.finnthepanther.com",
      TELEGRAM_BOT_TOKEN: "",
      TELEGRAM_BOT_USERNAME: "",
      TELEGRAM_APP_SHORT_NAME: "",
      TELEGRAM_WEBHOOK_SECRET: "",
    });

    assert.deepEqual(result, {
      WS_ALLOWED_ORIGINS: "https://big-2.finnthepanther.com",
    });
  });

  it("forwards all four Telegram variables when set", () => {
    const result = buildContainerEnv({
      WS_ALLOWED_ORIGINS: "https://big-2.finnthepanther.com",
      TELEGRAM_BOT_TOKEN: "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11",
      TELEGRAM_BOT_USERNAME: "Big2_Table_Bot",
      TELEGRAM_APP_SHORT_NAME: "Big2_Play",
      TELEGRAM_WEBHOOK_SECRET: "whsec_A1b2C3-d4E5f6",
    });

    assert.deepEqual(result, {
      WS_ALLOWED_ORIGINS: "https://big-2.finnthepanther.com",
      TELEGRAM_BOT_TOKEN: "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11",
      TELEGRAM_BOT_USERNAME: "Big2_Table_Bot",
      TELEGRAM_APP_SHORT_NAME: "Big2_Play",
      TELEGRAM_WEBHOOK_SECRET: "whsec_A1b2C3-d4E5f6",
    });
  });

  it("preserves partial Telegram subsets so backend startup fails fast", () => {
    const result = buildContainerEnv({
      WS_ALLOWED_ORIGINS: "https://big-2.finnthepanther.com",
      TELEGRAM_BOT_USERNAME: "Big2_Table_Bot",
      TELEGRAM_APP_SHORT_NAME: "Big2_Play",
    });

    assert.deepEqual(result, {
      WS_ALLOWED_ORIGINS: "https://big-2.finnthepanther.com",
      TELEGRAM_BOT_USERNAME: "Big2_Table_Bot",
      TELEGRAM_APP_SHORT_NAME: "Big2_Play",
    });
  });
});
