# UI Workflow

This document defines the required workflow for meaningful UI work in Big 2 Online. It defines the process only. The design rules that the process checks against are in [principles.md](principles.md) and [game-feel.md](game-feel.md).

A workflow change requires an explicit update to this document.

## When the workflow applies

The workflow applies to meaningful UI work on any screen.

UI work is meaningful when it changes what a player sees or does on a screen. This includes changes to layout, visual state, interaction, or motion.

These changes are not meaningful UI work:

- Copy fixes.
- Refactors with no rendered difference.
- Non-visual code.

There is one threshold. All meaningful UI work requires every step below and the visual evidence defined in this document.

Automated checks alone do not complete meaningful UI work.

## Reference viewport

Use `390 × 844` CSS pixels as the main V0 portrait review size.

This size is the main visual review target. It is not a fixed layout size. The UI must still use responsive layout rules.

### Short review sizes

A phone browser keeps part of the screen for its own bars. The page then gets less height than the full screen. For game board work, also review at these sizes:

| Size        | Source                                                                      |
| ----------- | --------------------------------------------------------------------------- |
| `390 × 690` | A current iPhone in Chrome, measured in DEV-301.                            |
| `375 × 550` | An iPhone SE class phone in a browser. This is the smallest supported size. |

Each size is the page viewport in CSS pixels, with the app header included. The table preview (`/?table-preview`) renders the app header, so a preview viewport size equals the size in the app.

The `375 × 550` size is an estimate. Replace it when a real device session measures the viewport.

Later issues can add smaller or larger review sizes when needed.

## Steps

Follow the steps in this order:

1. Inspect.
2. Frame.
3. Implement.
4. Render.
5. Review.
6. Refine.
7. Verify.

### 1. Inspect

Read the design rules in [principles.md](principles.md) and [game-feel.md](game-feel.md), the game rules in [rules.md](../rules.md), and the relevant existing UI.

### 2. Frame

Write a short design brief before implementation. The design brief must include:

- User goal.
- Primary interaction.
- Important visual state.
- Constraints.
- Non-goals.
- Acceptance criteria.

Write the brief in the issue's working plan before implementation starts. Copy it into the pull request description so that reviewers can read it.

### 3. Implement

Build the smallest complete version of the required interaction.

### 4. Render

Run the app and view it in a browser at the reference viewport.

### 5. Review

Inspect the rendered result. The review must cover the parts of the screen that the issue changes.

Compare the result with:

- The issue acceptance criteria.
- [principles.md](principles.md).
- [game-feel.md](game-feel.md).

Record the visual evidence defined below.

### 6. Refine

Fix the problems found during the review. Render and review the fixes before final verification.

### 7. Verify

Run the required automated checks after the visual review. The required check is `make verify`.

## Visual evidence

Meaningful UI work must include visual review evidence. The evidence has two parts:

- Screenshots at the reference viewport of each changed region or state.
- A short written review. It maps each issue acceptance criterion, and each design rule in play, to what was observed.

Put the written review in the pull request description. Attach the screenshots to the pull request. If the tooling cannot attach them, list them in the description as pending manual upload.

Do not commit visual evidence to the repository.

## Use in later issues

- Game UI issues must use [principles.md](principles.md), [game-feel.md](game-feel.md), and this document as the shared design source of truth.
- An issue can add local requirements.
- An issue must not silently replace a shared design rule.
- If an issue needs a conflicting rule, update the shared rule first.
- Do not copy the full design rules into an issue. Reference these files instead.
