import ts from "../../frontend/node_modules/typescript/lib/typescript.js";

// Defaults are hand-copied from the approved DEV-156 contract, not production.
const defaults: Record<string, string> = {
  "--color-page-bg": "#f4f6f1",
  "--color-surface-bg": "#ffffff",
  "--color-text": "#172a27",
  "--color-text-muted": "#4a5f5b",
  "--color-border": "#5d716d",
  "--color-accent": "#0b4f49",
  "--color-on-accent": "#ffffff",
  "--color-error": "#a4262c",
  "--color-warning": "#7a4a00",
  "--color-focus-ring": "#1d5fd1",
  "--color-table-bg": "#dfe9e1",
  "--color-table-border": "#c3d4c8",
  "--color-card-selection": "#0b4f49",
  "--color-game-turn": "#0b4f49",
  "--color-game-ready": "#0b4f49",
  "--color-game-result": "#0b4f49",
  "--color-game-placeholder-border": "rgb(23 42 39 / 0.25)",
};

type Source = { path: string; text: string };

function inScope(path: string): boolean {
  return (
    /\.(css|tsx?)$/.test(path) &&
    !/^(assets|icons)\//.test(path) &&
    !/Preview\.(tsx|css)$/.test(path) &&
    path !== "table/previewClient.ts"
  );
}

function colorProperty(property: string): boolean {
  const cssName = property.replace(
    /[A-Z]/g,
    (letter) => `-${letter.toLowerCase()}`,
  );
  return /^(?:--color-[\w-]+|color|background(?:-color|-image)?|border(?:-(?:top|right|bottom|left))?(?:-color)?|outline(?:-color)?|fill|stroke|(?:box|text)-shadow|(?:text-decoration|text-emphasis|caret|accent|column-rule)(?:-color)?)$/.test(
    cssName,
  );
}

function hasLiteralColor(property: string, value: string): boolean {
  // Ignore image URLs and textual CSS content; inspect color fallbacks too.
  const unquoted = value
    .replace(/url\([^)]*\)/gi, "")
    .replace(/(['"])(?:\\.|(?!\1).)*\1/g, "");
  if (
    /#[\da-f]{3,8}\b|\b(?:rgba?|hsla?|hwb|lab|lch|oklab|oklch|color|color-mix|light-dark)\(/i.test(
      unquoted,
    )
  ) {
    return true;
  }
  // Restrict color declarations to token references, neutral values, and the
  // existing border/shadow grammar. Unknown identifiers include named colors.
  const neutral =
    /^(?:var|inherit|currentcolor|transparent|none|solid|dashed|dotted|double|groove|ridge|inset|outset|hidden|important)$/;
  const words =
    unquoted
      .replace(/--[\w-]+/g, "")
      .replace(/-?(?:\d*\.)?\d+(?:[a-z]+|%)?/gi, "")
      .match(/[a-z][a-z-]*/gi) ?? [];
  return (
    colorProperty(property) &&
    words.some((word) => !neutral.test(word.toLowerCase()))
  );
}

// This is a bounded source guard: ordinary CSS declaration blocks and literal
// TS/TSX style properties (including conditional literals). It does not evaluate
// computed strings, resolve imported style objects, or implement CSS grammar.
function inspect(sources: Source[]): string[] {
  const production = sources.filter(({ path }) => inScope(path));
  const problems: string[] = [];
  const rootDefaults = new Map<string, string>();
  const declarations: { path: string; property: string; value: string }[] = [];

  for (const { path, text } of production) {
    if (path.endsWith(".css")) {
      const css = text.replace(/\/\*[\s\S]*?\*\//g, "");
      for (const [, selector, body] of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
        for (const [, property, value] of body.matchAll(
          /([\w-]+)\s*:\s*([^;]*)(?:;|$)/g,
        )) {
          const trimmed = value.trim();
          if (
            path === "index.css" &&
            selector.trim() === ":root" &&
            property.startsWith("--color-")
          ) {
            rootDefaults.set(property, trimmed);
          } else {
            declarations.push({ path, property, value: trimmed });
          }
        }
      }
    } else {
      const file = ts.createSourceFile(
        path,
        text,
        ts.ScriptTarget.Latest,
        true,
      );
      function visit(node: ts.Node) {
        if (ts.isPropertyAssignment(node)) {
          const property = node.name.getText(file).replace(/^['"]|['"]$/g, "");
          if (!colorProperty(property)) {
            ts.forEachChild(node, visit);
            return;
          }
          function literals(value: ts.Node) {
            if (ts.isStringLiteralLike(value)) {
              declarations.push({ path, property, value: value.text });
            } else if (!ts.isObjectLiteralExpression(value)) {
              ts.forEachChild(value, literals);
            }
          }
          literals(node.initializer);
        }
        ts.forEachChild(node, visit);
      }
      visit(file);
    }
  }

  for (const [name, value] of Object.entries(defaults)) {
    if (rootDefaults.get(name) !== value) {
      problems.push(`${name}: missing, empty, or changed global default`);
    }
  }
  for (const { path, property, value } of declarations) {
    for (const [, name] of value.matchAll(/var\(\s*(--[\w-]+)/g)) {
      if (
        (colorProperty(property) || name.startsWith("--color-")) &&
        !rootDefaults.get(name)
      ) {
        problems.push(`${path}: undefined ${name}`);
      }
    }
    if (hasLiteralColor(property, value)) {
      problems.push(`${path}: literal color in ${property}: ${value}`);
    }
  }
  return problems;
}

const validRoot = `:root {${Object.entries(defaults)
  .map(([name, value]) => `${name}: ${value};`)
  .join("\n")}}`;

describe("semantic interface color contract", () => {
  it("rejects missing defaults, undefined references, and production color literals", () => {
    const sourceRoot = decodeURIComponent(
      new URL("../../frontend/src/", import.meta.url).pathname,
    );
    const sources = ts.sys
      .readDirectory(sourceRoot, [".css", ".ts", ".tsx"])
      .map((path) => ({
        path: path.slice(sourceRoot.length),
        text: ts.sys.readFile(path) ?? "",
      }));

    expect(sources.some(({ path }) => path === "index.css")).toBe(true);
    expect(inspect(sources)).toEqual([]);
  });

  it.each([
    [
      "deleted default",
      validRoot.replace("--color-text: #172a27;", ""),
      "",
      /--color-text: missing/,
    ],
    [
      "empty default",
      validRoot.replace("#172a27", ""),
      "",
      /--color-text: missing/,
    ],
    [
      "changed default",
      validRoot.replace("#172a27", "#000000"),
      "",
      /--color-text: missing/,
    ],
    [
      "undefined reference",
      validRoot,
      ".x { color: var(--color-typo); }",
      /undefined --color-typo/,
    ],
    [
      "undefined reference with fallback",
      validRoot,
      ".x { color: var(--color-typo, var(--color-text)); }",
      /undefined --color-typo/,
    ],
    [
      "wrong-prefix color reference with fallback",
      validRoot,
      ".x { color: var(--colour-text, currentColor); }",
      /undefined --colour-text/,
    ],
    [
      "hex color",
      validRoot,
      ".x { border: 1px solid #123456; }",
      /literal color/,
    ],
    [
      "functional color",
      validRoot,
      ".x { background: rgb(1 2 3 / 0.5); }",
      /literal color/,
    ],
    [
      "named color fallback",
      validRoot,
      ".x { color: var(--color-text, red); }",
      /literal color/,
    ],
  ])("detects %s in controlled CSS", (_name, root, css, failure) => {
    expect(
      inspect([
        { path: "index.css", text: root as string },
        { path: "nested/New.css", text: css as string },
      ]).join("\n"),
    ).toMatch(failure as RegExp);
  });

  it("detects literal and undefined inline colors without confusing layout values", () => {
    const source = `const style = { border: '1px solid white', color: 'var(--color-typo, currentColor)', width: '1rem' }
      const view = <div style={{ backgroundColor: active ? '#123456' : 'transparent' }} />`;
    const problems = inspect([
      { path: "index.css", text: validRoot },
      { path: "nested/New.tsx", text: source },
    ]);
    expect(problems).toEqual([
      "nested/New.tsx: literal color in border: 1px solid white",
      "nested/New.tsx: undefined --color-typo",
      "nested/New.tsx: literal color in backgroundColor: #123456",
    ]);
  });

  it("permits neutral values, layout variables, defined references, and approved exclusions", () => {
    const css =
      ".x { color: inherit; fill: currentColor; background: transparent; outline: none; border: 0; width: var(--card-w); --card-w: 6rem; border-color: var(--color-border, var(--color-text)); }";
    const excluded = [
      "assets/Card.css",
      "icons/Mark.tsx",
      "cards/CardsPreview.css",
      "table/TablePreview.tsx",
      "table/previewClient.ts",
    ];
    expect(
      inspect([
        { path: "index.css", text: validRoot },
        { path: "nested/Production.css", text: css },
        {
          path: "nested/Production.tsx",
          text: `const style = { color: 'currentColor', background: 'none', '--n': 13 }`,
        },
        ...excluded.map((path) => ({
          path,
          text: ".x { color: #abcdef; border-color: var(--color-typo); }",
        })),
      ]),
    ).toEqual([]);
  });
});
