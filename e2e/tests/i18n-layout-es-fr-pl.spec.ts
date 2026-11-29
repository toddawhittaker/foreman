import { test } from "./foreman.js";
import { checkLayoutPart, layoutTitle, matrixParts, oneProjectPerLanguage } from "./i18n-shared.js";

// SPEC 22.7, 17.2, 17.12: the 320 px matrix (see i18n-shared.ts) for es, fr and pl.
// The languages are split over three files by measured time so no one file
// fills a CI slice (docs/WORKFLOW.md, "Checks"); ru and zh-Hans are in
// i18n-rules-layout-ru-zh-hans.spec.ts.
test.describe("layout at 320 px in every language", () => {
  test.use({ fakeGameOn: true });
  oneProjectPerLanguage();

  for (const lang of ["es", "fr", "pl"] as const) {
    for (const part of matrixParts) {
      test(layoutTitle(lang, part), { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
        await checkLayoutPart(page, foreman, fakeGame!, lang, part);
      });
    }
  }
});
