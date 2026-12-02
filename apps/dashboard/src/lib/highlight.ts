/**
 * A script coloured as an editor colours it: shiki with VS Code's JavaScript
 * grammar and a light and a dark theme, both written into the HTML as CSS
 * variables so the dashboard's theme picks one (styles.css, `.shiki`).
 *
 * Loaded by import() the first time a script is opened, so the dashboard's
 * first load carries none of it, and the regular-expression engine is
 * shiki's JavaScript one rather than its WebAssembly one.
 */
import type { HighlighterCore } from "shiki/core";

const LIGHT = "github-light-default";
const DARK = "github-dark-default";

let loading: Promise<HighlighterCore> | null = null;

function highlighter(): Promise<HighlighterCore> {
  if (!loading) {
    loading = (async () => {
      const [{ createHighlighterCore }, { createJavaScriptRegexEngine }] = await Promise.all([
        import("shiki/core"),
        import("shiki/engine/javascript"),
      ]);
      return createHighlighterCore({
        themes: [
          import("shiki/themes/github-light-default.mjs"),
          import("shiki/themes/github-dark-default.mjs"),
        ],
        langs: [import("shiki/langs/javascript.mjs")],
        engine: createJavaScriptRegexEngine(),
      });
    })();
    // A load that failed is tried again the next time a script is opened.
    loading.catch(() => {
      loading = null;
    });
  }
  return loading;
}

/**
 * The script as shiki's HTML: a `<pre class="shiki">` of escaped text in
 * coloured spans. Rejects when shiki could not be loaded; the caller then
 * shows the script plain.
 */
export async function highlight(source: string): Promise<string> {
  const h = await highlighter();
  return h.codeToHtml(source, {
    lang: "javascript",
    themes: { light: LIGHT, dark: DARK },
    defaultColor: false,
  });
}
