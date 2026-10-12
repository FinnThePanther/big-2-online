import ts from "../../frontend/node_modules/typescript/lib/typescript.js";

// Hand-copied approved values, independent of production declarations.
const defaults: Record<string, string> = {
  "--color-page-bg": "#f5f5f5",
  "--color-surface-bg": "#ffffff",
  "--color-text": "#171717",
  "--color-text-muted": "#525252",
  "--color-border": "#737373",
  "--color-accent": "#333333",
  "--color-on-accent": "#ffffff",
  "--color-error": "#a4262c",
  "--color-warning": "#7a4a00",
  "--color-focus-ring": "#111111",
  "--color-table-bg": "#e5e5e5",
  "--color-table-border": "#d4d4d4",
  "--color-card-selection": "#333333",
  "--color-game-turn": "#333333",
  "--color-game-ready": "#333333",
  "--color-game-result": "#333333",
  "--color-game-placeholder-border": "rgb(23 23 23 / 0.25)",
};
const variants = [
  ["green", "light", "#f4f6f1", "#dfe9e1", "#0b4f49", "#0b4f49"],
  ["blue", "light", "#f3f6fc", "#e0e9f8", "#174ea6", "#174ea6"],
  ["purple", "light", "#f8f4fc", "#eee3f8", "#6b21a8", "#6b21a8"],
  ["red", "light", "#fcf4f4", "#f7e2e2", "#991b1b", "#991b1b"],
  ["orange", "light", "#fcf6ef", "#f7e7d4", "#9a3412", "#9a3412"],
  ["monochrome", "light", "#f5f5f5", "#e5e5e5", "#333333", "#333333"],
  ["green", "dark", "#101917", "#20352c", "#86efac", "#0b4f49"],
  ["blue", "dark", "#111827", "#20334f", "#93c5fd", "#174ea6"],
  ["purple", "dark", "#191222", "#352449", "#d8b4fe", "#6b21a8"],
  ["red", "dark", "#201313", "#402727", "#fca5a5", "#991b1b"],
  ["orange", "dark", "#20170f", "#402f20", "#fdba74", "#9a3412"],
  ["monochrome", "dark", "#171717", "#333333", "#d4d4d4", "#333333"],
].map(([palette, appearance, page, table, accent, selection]) => {
  const dark = appearance === "dark";
  const mono = palette === "monochrome";
  const surface = mono
    ? dark
      ? "#262626"
      : "#ffffff"
    : dark
      ? (
          {
            green: "#192823",
            blue: "#1b293d",
            purple: "#281d36",
            red: "#301e1e",
            orange: "#302318",
          } as Record<string, string>
        )[palette]
      : "#ffffff";
  return {
    name: `${palette} ${appearance}`,
    selector:
      mono && !dark
        ? ":root"
        : `:root[data-palette='${palette}'][data-resolved-appearance='${appearance}']`,
    path: mono && !dark ? "index.css" : "appearance/palettes.css",
    values: {
      "--color-page-bg": page,
      "--color-surface-bg": surface,
      "--color-table-bg": table,
      "--color-accent": accent,
      "--color-card-selection": selection,
      "--color-game-turn": accent,
      "--color-game-ready": accent,
      "--color-game-result": accent,
      "--color-text": mono
        ? dark
          ? "#f5f5f5"
          : "#171717"
        : dark
          ? "#f1f5f9"
          : "#172a27",
      "--color-text-muted": mono
        ? dark
          ? "#d4d4d4"
          : "#525252"
        : dark
          ? "#cbd5e1"
          : "#4a5f5b",
      "--color-border": mono
        ? dark
          ? "#a3a3a3"
          : "#737373"
        : dark
          ? "#94a3b8"
          : "#5d716d",
      "--color-on-accent": mono
        ? dark
          ? "#171717"
          : "#ffffff"
        : dark
          ? "#0f172a"
          : "#ffffff",
      "--color-error": dark ? "#fca5a5" : "#a4262c",
      "--color-warning": dark ? "#fcd34d" : "#7a4a00",
      "--color-focus-ring": mono
        ? dark
          ? "#e5e5e5"
          : "#111111"
        : dark
          ? "#93c5fd"
          : "#1d5fd1",
      "--color-table-border": mono
        ? dark
          ? "#525252"
          : "#d4d4d4"
        : dark
          ? "#475569"
          : palette === "green"
            ? "#c3d4c8"
            : "#cbd5e1",
      "--color-game-placeholder-border": mono
        ? dark
          ? "rgb(245 245 245 / 0.25)"
          : "rgb(23 23 23 / 0.25)"
        : dark
          ? "rgb(241 245 249 / 0.25)"
          : "rgb(23 42 39 / 0.25)",
    } as Record<string, string>,
  };
});

type Source = { path: string; text: string };
const startupFallback = {
  name: "dark startup fallback",
  path: "appearance/palettes.css",
  selector: ":root:not([data-resolved-appearance])",
  context: ["@media (prefers-color-scheme: dark)"],
  values: variants.find((variant) => variant.name === "monochrome dark")!
    .values,
};
const tokenScopes = [
  ...variants.map((variant) => ({ ...variant, context: [] as string[] })),
  startupFallback,
];
const previewFiles = new Set([
  "cards/CardsPreview.css",
  "cards/CardsPreview.tsx",
  "hand/HandPreview.tsx",
  "table/TablePreview.tsx",
  "table/previewClient.ts",
]);
function inScope(path: string): boolean {
  return (
    /\.(css|tsx?)$/.test(path) &&
    !/^(assets|icons)\//.test(path) &&
    !previewFiles.has(path)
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
  const unquoted = value
    .replace(/url\([^)]*\)/gi, "")
    .replace(/(['"])(?:\\.|(?!\1).)*\1/g, "");
  if (
    /#[\da-f]{3,8}\b|\b(?:rgba?|hsla?|hwb|lab|lch|oklab|oklch|color|color-mix|light-dark)\(/i.test(
      unquoted,
    )
  )
    return true;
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

// Bounded source guard: ordinary CSS blocks and literal TS/TSX properties,
// including conditional literals. No computed strings or full CSS grammar.
// Track brace context only so a nested fallback cannot be whitelisted outside
// its sole approved dark media query. Strings containing braces are not parsed.
function* declarationBlocks(css: string) {
  const stack: { header: string; start: number; nested: boolean }[] = [];
  for (const match of css.matchAll(/([^{}]*)([{}])/g)) {
    if (match[2] === "{") {
      if (stack.length) stack[stack.length - 1].nested = true;
      stack.push({
        header: match[1].trim(),
        start: match.index! + match[0].length,
        nested: false,
      });
    } else {
      const block = stack.pop();
      if (block && !block.nested)
        yield {
          selector: block.header,
          context: stack.map(({ header }) => header),
          body: css.slice(block.start, match.index! + match[1].length),
        };
    }
  }
}
function inspect(sources: Source[]) {
  const problems: string[] = [];
  const definitions = new Map<string, Map<string, string>>();
  const blocks = new Map<string, number>();
  const declarations: {
    path: string;
    property: string;
    value: string;
    definition: boolean;
  }[] = [];
  for (const { path, text } of sources.filter(({ path }) => inScope(path))) {
    if (path.endsWith(".css")) {
      for (const { selector, body, context } of declarationBlocks(
        text.replace(/\/\*[\s\S]*?\*\//g, ""),
      )) {
        const variant = tokenScopes.find(
          (v) =>
            v.path === path &&
            v.selector === selector &&
            v.context.length === context.length &&
            v.context.every((header, index) => header === context[index]),
        );
        if (variant) {
          blocks.set(variant.name, (blocks.get(variant.name) ?? 0) + 1);
          definitions.set(variant.name, new Map());
        }
        for (const [, property, value] of body.matchAll(
          /([\w-]+)\s*:\s*([^;]*)(?:;|$)/g,
        )) {
          const definition =
            !!variant && Object.hasOwn(variant.values, property);
          if (definition) {
            const roles = definitions.get(variant!.name)!;
            if (roles.has(property))
              problems.push(`${variant!.name}: duplicate ${property}`);
            roles.set(property, value.trim());
          }
          declarations.push({
            path,
            property,
            value: value.trim(),
            definition,
          });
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
          if (colorProperty(property)) {
            function literals(value: ts.Node) {
              if (ts.isStringLiteralLike(value))
                declarations.push({
                  path,
                  property,
                  value: value.text,
                  definition: false,
                });
              else if (!ts.isObjectLiteralExpression(value))
                ts.forEachChild(value, literals);
            }
            literals(node.initializer);
          }
        }
        ts.forEachChild(node, visit);
      }
      visit(file);
    }
  }
  for (const variant of tokenScopes) {
    if (blocks.get(variant.name) !== 1)
      problems.push(
        `${variant.name}: expected exactly one complete token block`,
      );
    for (const [name, value] of Object.entries(variant.values)) {
      if (definitions.get(variant.name)?.get(name) !== value)
        problems.push(
          `${variant.name}: ${name}: missing, empty, or changed value`,
        );
    }
  }
  for (const { path, property, value, definition } of declarations) {
    for (const [, name] of value.matchAll(/var\(\s*(--[\w-]+)/g)) {
      if (
        (colorProperty(property) || name.startsWith("--color-")) &&
        variants.some((v) => !definitions.get(v.name)?.get(name))
      )
        problems.push(`${path}: undefined ${name}`);
    }
    if (!definition && hasLiteralColor(property, value))
      problems.push(`${path}: literal color in ${property}: ${value}`);
  }
  return { problems, definitions };
}
function fixture(): Source[] {
  return ["index.css", "appearance/palettes.css"].map((path) => ({
    path,
    text: tokenScopes
      .filter((v) => v.path === path)
      .map((v) => {
        const block = `${v.selector} {${Object.entries(v.values)
          .map(([name, value]) => `${name}: ${value};`)
          .join("\n")}}`;
        return v.context.length ? `${v.context[0]} {${block}}` : block;
      })
      .join("\n"),
  }));
}
function productionSources(): Source[] {
  const root = decodeURIComponent(
    new URL("../../frontend/src/", import.meta.url).pathname,
  );
  return ts.sys.readDirectory(root, [".css", ".ts", ".tsx"]).map((path) => ({
    path: path.slice(root.length),
    text: ts.sys.readFile(path) ?? "",
  }));
}

describe("semantic interface color contract", () => {
  it("requires twelve complete approved variants plus conditional pre-JavaScript dark fallback without production literals", () => {
    expect(
      variants.find((variant) => variant.name === "monochrome light")!.values,
    ).toEqual(defaults);
    expect(inspect(productionSources()).problems).toEqual([]);
  });
  it("connects the inline card back to the selected accent and border tokens", () => {
    // Node cannot resolve CSS custom properties. The existing variant tests
    // prove their values; this checks the rendered SVG class's CSS connection.
    const css = productionSources().find(
      (source) => source.path === "index.css",
    )!.text;
    const backStyle = css.match(/\.playing-card-back\s*\{([^}]*)\}/)?.[1];
    expect(backStyle).toBeDefined();
    expect(backStyle).toMatch(/\bfill:\s*var\(--color-accent\)\s*;/);
    expect(backStyle).toMatch(/\bstroke:\s*var\(--color-border\)\s*;/);
  });
  it("detects wrong startup fallback values while leaving the twelve resolved variants intact", () => {
    const sources = fixture();
    sources[1].text = sources[1].text.replace(
      `${startupFallback.selector} {--color-page-bg: #171717;`,
      `${startupFallback.selector} {--color-page-bg: #f5f5f5;`,
    );
    const problems = inspect(sources).problems;
    expect(problems).toEqual([
      "dark startup fallback: --color-page-bg: missing, empty, or changed value",
    ]);
  });
  it.each([
    ["outside media", "", startupFallback.selector],
    [
      "broader dark condition",
      "@media (prefers-color-scheme: dark), (min-width: 1px)",
      startupFallback.selector,
    ],
    ["already resolved appearance", startupFallback.context[0], ":root"],
  ])(
    "cannot whitelist pre-JavaScript fallback with %s",
    (_name, media, selector) => {
      const sources = fixture();
      const fallbackStart = sources[1].text.indexOf(startupFallback.context[0]);
      const block = `${selector} {${Object.entries(startupFallback.values)
        .map(([name, value]) => `${name}: ${value};`)
        .join("\n")}}`;
      sources[1].text =
        sources[1].text.slice(0, fallbackStart) +
        (media ? `${media} {${block}}` : block);
      expect(inspect(sources).problems.join("\n")).toMatch(
        /literal color in --color-page-bg/,
      );
      expect(inspect(sources).problems.join("\n")).toMatch(
        /dark startup fallback: expected exactly one/,
      );
    },
  );
  it.each([
    [
      "deleted base role",
      "index.css",
      "--color-text: #171717;",
      "",
      /monochrome light: --color-text: missing/,
    ],
    [
      "empty base role",
      "index.css",
      "--color-text: #171717;",
      "--color-text: ;",
      /monochrome light: --color-text: missing/,
    ],
    [
      "wrong base value",
      "index.css",
      "#171717",
      "#000000",
      /monochrome light: --color-text: missing/,
    ],
    [
      "deleted override role",
      "appearance/palettes.css",
      "--color-text: #172a27;",
      "",
      /green light: --color-text: missing/,
    ],
    [
      "empty override role",
      "appearance/palettes.css",
      "--color-text: #172a27;",
      "--color-text: ;",
      /green light: --color-text: missing/,
    ],
    [
      "wrong override value",
      "appearance/palettes.css",
      "#174ea6",
      "#000000",
      /blue light: --color-accent: missing/,
    ],
    [
      "undefined override fallback",
      "appearance/palettes.css",
      "--color-text: #172a27;",
      "--color-text: var(--color-typo, #172a27);",
      /undefined --color-typo/,
    ],
  ])("detects %s", (_name, path, from, to, failure) => {
    const sources = fixture();
    sources.find((s) => s.path === path)!.text = sources
      .find((s) => s.path === path)!
      .text.replace(from as string, to as string);
    expect(inspect(sources).problems.join("\n")).toMatch(failure as RegExp);
  });
  it.each([
    ["missing resolved attribute", ":root[data-palette='blue']"],
    [
      "unsupported palette",
      ":root[data-palette='cyan'][data-resolved-appearance='light']",
    ],
    [
      "unresolved System",
      ":root[data-palette='blue'][data-resolved-appearance='system']",
    ],
    [
      "descendant instead of root",
      ".x[data-palette='blue'][data-resolved-appearance='light']",
    ],
    [
      "selector list",
      ":root[data-palette='blue'][data-resolved-appearance='light'], .x",
    ],
  ])("cannot whitelist token literals with %s", (_name, selector) => {
    const sources = fixture();
    sources[1].text = sources[1].text.replace(variants[1].selector, selector);
    expect(inspect(sources).problems.join("\n")).toMatch(
      /literal color in --color-page-bg/,
    );
  });
  it.each([
    [
      "undefined reference",
      ".x { color: var(--color-typo); }",
      /undefined --color-typo/,
    ],
    [
      "undefined fallback",
      ".x { color: var(--color-typo, var(--color-text)); }",
      /undefined --color-typo/,
    ],
    [
      "wrong-prefix fallback",
      ".x { color: var(--colour-text, currentColor); }",
      /undefined --colour-text/,
    ],
    ["hex", ".x { border: 1px solid #123456; }", /literal color/],
    ["function", ".x { background: rgb(1 2 3 / 0.5); }", /literal color/],
    [
      "named fallback",
      ".x { color: var(--color-text, red); }",
      /literal color/,
    ],
    [
      "token in ordinary scope",
      ".x { --color-text: #172a27; }",
      /literal color/,
    ],
  ])("detects %s in ordinary production CSS", (_name, text, failure) => {
    expect(
      inspect([
        ...fixture(),
        { path: "nested/New.css", text: text as string },
      ]).problems.join("\n"),
    ).toMatch(failure as RegExp);
  });
  it.each([
    ["ordinary property", "color: #172a27;", /literal color in color/],
    [
      "unapproved role",
      "--color-extra: #172a27;",
      /literal color in --color-extra/,
    ],
  ])(
    "does not whitelist %s inside a valid palette block",
    (_name, declaration, failure) => {
      const sources = fixture();
      sources[1].text = sources[1].text.replace(
        `${variants[1].selector} {`,
        `${variants[1].selector} {${declaration}`,
      );
      expect(inspect(sources).problems.join("\n")).toMatch(failure as RegExp);
    },
  );
  it("does not allow complete token blocks in the wrong file or duplicate overrides", () => {
    const sources = fixture();
    const block = `${variants[1].selector} {${Object.entries(variants[1].values)
      .map(([name, value]) => `${name}: ${value};`)
      .join("\n")}}`;
    expect(
      inspect([
        ...sources,
        { path: "nested/Other.css", text: block },
      ]).problems.join("\n"),
    ).toMatch(/literal color in --color-text/);
    sources[1].text += block;
    expect(inspect(sources).problems.join("\n")).toMatch(
      /blue light: expected exactly one/,
    );
  });
  it("detects literal and undefined inline colors without confusing layout values", () => {
    const text = `const style = { border: '1px solid white', color: 'var(--color-typo, currentColor)', width: '1rem' }
      const view = <div style={{ backgroundColor: active ? '#123456' : 'transparent' }} />`;
    expect(
      inspect([...fixture(), { path: "nested/New.tsx", text }]).problems,
    ).toEqual([
      "nested/New.tsx: literal color in border: 1px solid white",
      "nested/New.tsx: undefined --color-typo",
      "nested/New.tsx: literal color in backgroundColor: #123456",
    ]);
  });
  it("permits neutral/layout values and only the approved artwork and preview exclusions", () => {
    const text =
      ".x { color: inherit; fill: currentColor; background: transparent; outline: none; border: 0; width: var(--card-w); --card-w: 6rem; border-color: var(--color-border, var(--color-text)); }";
    expect(
      inspect([
        ...fixture(),
        { path: "nested/Production.css", text },
        {
          path: "nested/Production.tsx",
          text: `const style = { color: 'currentColor', background: 'none', '--n': 13 }`,
        },
        ...["assets/Card.css", "icons/Mark.tsx", ...previewFiles].map(
          (path) => ({
            path,
            text: ".x { color: #abcdef; border-color: var(--color-typo); }",
          }),
        ),
      ]).problems,
    ).toEqual([]);
    for (const path of [
      "app/ProductionPreview.css",
      "nested/cards/CardsPreview.css",
      "app/assets.css",
      "table/previewClientExtra.ts",
    ]) {
      expect(
        inspect([
          ...fixture(),
          {
            path,
            text: path.endsWith(".ts")
              ? `const style = { color: '#abcdef' }`
              : ".x { color: #abcdef; }",
          },
        ]).problems.join("\n"),
      ).toMatch(/literal color/);
    }
  });
});

function luminance(hex: string): number {
  expect(hex).toMatch(/^#[\da-f]{6}$/i);
  const channels = [1, 3, 5]
    .map((start) => parseInt(hex.slice(start, start + 2), 16) / 255)
    .map((value) =>
      value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4,
    );
  return 0.2126 * channels[0] + 0.7152 * channels[1] + 0.0722 * channels[2];
}
function contrast(a: string, b: string): number {
  const [lighter, darker] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (lighter + 0.05) / (darker + 0.05);
}
// Actual authored uses: page/forms/notices and table text; filled buttons/turn
// badges; shared boundaries, keyboard focus, seat rings and ready/result cues.
// Decorative table/placeholder borders and genuinely inactive controls exempt.
const textPairs = [
  ...["text", "text-muted", "accent", "error", "warning"].flatMap((fg) =>
    ["page-bg", "surface-bg"].map((bg) => [fg, bg]),
  ),
  ...["text", "text-muted", "game-ready", "game-result"].map((fg) => [
    fg,
    "table-bg",
  ]),
  ["on-accent", "accent"],
  ["on-accent", "game-turn"],
];
const indicatorPairs = [
  ...["border", "focus-ring", "accent", "warning", "error"].flatMap((fg) =>
    ["page-bg", "surface-bg"].map((bg) => [fg, bg]),
  ),
  ...["game-turn", "game-result", "game-ready", "focus-ring"].map((fg) => [
    fg,
    "table-bg",
  ]),
];
describe("authored interface contrast", () => {
  it.each(variants)(
    "$name keeps used text, boundaries, focus and selection readable",
    ({ name }) => {
      const roles = inspect(productionSources()).definitions.get(name);
      expect(roles, `${name} missing`).toBeDefined();
      for (const [fg, bg] of textPairs)
        expect(
          contrast(roles!.get(`--color-${fg}`)!, roles!.get(`--color-${bg}`)!),
          `${name}: ${fg} on ${bg}`,
        ).toBeGreaterThanOrEqual(4.5);
      for (const [fg, bg] of indicatorPairs)
        expect(
          contrast(roles!.get(`--color-${fg}`)!, roles!.get(`--color-${bg}`)!),
          `${name}: ${fg} against ${bg}`,
        ).toBeGreaterThanOrEqual(3);
      // Inset selection touches unchanged white card art, even in Dark.
      expect(
        contrast(roles!.get("--color-card-selection")!, "#ffffff"),
        `${name}: card selection`,
      ).toBeGreaterThanOrEqual(3);
    },
  );
});
