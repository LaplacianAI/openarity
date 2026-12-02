import { afterEach, describe, expect, it, vi } from "vitest";

afterEach(() => {
  vi.doUnmock("shiki/core");
  vi.resetModules();
});

describe("highlight", () => {
  it("colours a script with both themes, its text escaped", async () => {
    const { highlight } = await import("./highlight");
    const html = await highlight('const s = "</pre><script>alert(1)</script>";');
    expect(html.startsWith('<pre class="shiki')).toBe(true);
    expect(html).toContain("--shiki-light:");
    expect(html).toContain("--shiki-dark:");
    expect(html).not.toContain("<script>");
    expect(html).toContain("&#x3C;/pre>&#x3C;script>");
    // What the reader sees is the script, character for character.
    const text = new DOMParser().parseFromString(html, "text/html").body.textContent;
    expect(text).toBe('const s = "</pre><script>alert(1)</script>";');
  });

  // About 0.6 s alone here; the bound only catches a grammar that runs away,
  // as tests in parallel slow it several times over.
  it("colours a 32 KiB script in seconds, not minutes", async () => {
    const { highlight } = await import("./highlight");
    await highlight("1"); // the load is not what is timed
    // biome-ignore lint/suspicious/noTemplateCurlyInString: a template string in the script being coloured
    const line = "const row = await tools.crm__search({ q: `id ${i}`, re: /a+b/g }); // ok\n";
    const source = line.repeat(Math.ceil(32768 / line.length)).slice(0, 32768);
    const began = performance.now();
    await highlight(source);
    expect(performance.now() - began).toBeLessThan(5000);
  });

  it("rejects when shiki cannot load, and loads again next time", async () => {
    vi.doMock("shiki/core", () => {
      throw new Error("offline");
    });
    const { highlight } = await import("./highlight");
    await expect(highlight("1")).rejects.toThrow();
    vi.doUnmock("shiki/core");
    await expect(highlight("1")).resolves.toContain("shiki");
  });
});
