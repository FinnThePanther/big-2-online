// Vite's generated module does not exist in Vitest. Startup tests replace only
// this browser boundary; accidentally using it as real worker evidence fails.
export function registerSW(): never {
  throw new Error(
    "Real service-worker registration requires production browser QA",
  );
}
