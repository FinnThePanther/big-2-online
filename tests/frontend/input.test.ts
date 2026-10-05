import {
  normalizeDisplayName,
  normalizeRoomCode,
} from "../../frontend/src/registration/input";

describe("normalizeDisplayName", () => {
  // Boundaries count Unicode code points (the server's rule), not UTF-16 units,
  // so a paw emoji is one character even though it is two code units.
  it.each([
    ["trims surrounding whitespace", "  Ada  ", "Ada"],
    ["keeps inner whitespace", " Ada  Lovelace ", "Ada  Lovelace"],
    ["accepts the 1 code point minimum", "A", "A"],
    ["accepts 32 ASCII characters", "a".repeat(32), "a".repeat(32)],
    [
      "counts astral characters as one (32 of them)",
      "\u{1F43E}".repeat(32),
      "\u{1F43E}".repeat(32),
    ],
    [
      "counts the limit after trimming",
      `  ${"a".repeat(32)}  `,
      "a".repeat(32),
    ],
  ])("accepts: %s", (_name, raw, expected) => {
    expect(normalizeDisplayName(raw)).toBe(expected);
  });

  it.each([
    ["empty", ""],
    ["whitespace only", " \t "],
    ["33 ASCII characters", "a".repeat(33)],
    ["33 astral characters", "\u{1F43E}".repeat(33)],
    ["a C0 control character", "A\u0007B"],
    ["an inner newline", "A\nB"],
    ["a C1 control character", "A\u0085B"],
  ])("rejects: %s", (_name, raw) => {
    expect(normalizeDisplayName(raw)).toBeNull();
  });
});

describe("normalizeRoomCode", () => {
  it.each([
    [" abc234 ", "ABC234"],
    ["abcdef", "ABCDEF"],
    ["ABCDEF", "ABCDEF"],
    ["   ", ""],
  ])("normalizes %j to %j", (raw, expected) => {
    expect(normalizeRoomCode(raw)).toBe(expected);
  });
});
