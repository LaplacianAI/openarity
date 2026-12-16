/**
 * The host's side of MCP Apps (`io.modelcontextprotocol/ui`, 2026-01-26):
 * JSON-RPC 2.0 over postMessage between the dashboard and an app's page,
 * which runs in a frame on the apps origin, through the brain's proxy page.
 *
 * Pure: it is handed each message already taken from the right frame and
 * origin, and posts through a function it is given. Everything that arrives
 * is the app's, the proxy's sandbox notifications included (the proxy shares
 * the app's origin, and the app can script it), so nothing here believes a
 * message about who sent it: it only answers, and every act an answer leads
 * to is the dashboard's own, through the handlers.
 */
import type { CallToolResult } from "@/api/types";

export const PROTOCOL_VERSION = "2026-01-26";

/**
 * The most domains of each kind the brain's proxy keeps, and the longest
 * (internal/api/appsproxy/csp.go): past them its address could be refused.
 */
export const MAX_DOMAINS = 32;
export const MAX_DOMAIN_LENGTH = 260;

/** The most of a `ui/message` the dashboard sends as the person's words. */
export const MAX_MESSAGE = 8000;

export type DisplayMode = "inline" | "fullscreen";

/** What the host tells the app about where it is drawn. */
export type HostContext = {
  theme: "light" | "dark";
  displayMode: DisplayMode;
  availableDisplayModes: DisplayMode[];
  containerDimensions: { maxHeight: number; width: number };
  locale: string;
  timeZone: string;
  platform: "web";
  toolInfo: { id: string; tool: { name: string; inputSchema: { type: "object" } } };
};

/** What the dashboard does when the app asks; each answer goes back to the app. */
export type Handlers = {
  /** The page to write into the proxy's frame. */
  page: () => string;
  /** The run's call, handed to the app once it says it is ready. */
  toolInput: () => Record<string, unknown> | null;
  toolResult: () => CallToolResult | null;
  /** A tool of its server; a refusal comes back as an error result, with why. */
  callTool: (name: string, args: Record<string, unknown>) => Promise<CallToolResult>;
  /** Words to send as the person's own message; resolves false when not sent. */
  message: (text: string) => Promise<boolean>;
  /** A link to open; resolves false when not opened. */
  openLink: (url: string) => Promise<boolean>;
  /** The height the app's content wants. */
  resize: (height: number) => void;
  /** The mode the dashboard put it in. */
  displayMode: (mode: DisplayMode) => DisplayMode;
  /** The app's own name for itself, once it has said it. */
  named?: (name: string) => void;
};

type Id = string | number;

/** JSON-RPC's own error codes. */
const METHOD_NOT_FOUND = -32601;
const INVALID_PARAMS = -32602;

export class AppHost {
  private readonly post: (message: unknown) => void;
  private readonly handlers: Handlers;
  private context: HostContext;
  private pageSent = false;
  private initialized = false;
  private next = 1;

  constructor(post: (message: unknown) => void, handlers: Handlers, context: HostContext) {
    this.post = post;
    this.handlers = handlers;
    this.context = context;
  }

  /** Whether the app has said it is ready, and has been handed its call. */
  get ready(): boolean {
    return this.initialized;
  }

  /** One message from the app's frame. Anything that is not JSON-RPC 2.0 is dropped. */
  receive(m: unknown): void {
    if (!isObject(m) || m.jsonrpc !== "2.0") return;
    if (typeof m.method !== "string") return; // an answer to the teardown request: nothing waits on it
    const params = isObject(m.params) ? m.params : {};
    if (m.id === undefined) {
      this.notified(m.method, params);
      return;
    }
    if (typeof m.id !== "string" && typeof m.id !== "number") return;
    void this.answer(m.id, m.method, params);
  }

  /** Tells the app it is being taken down. Answered or not, the frame goes. */
  teardown(): void {
    this.post({
      jsonrpc: "2.0",
      id: `teardown-${this.next++}`,
      method: "ui/resource-teardown",
      params: {},
    });
  }

  /** Tells an app that has started what changed about where it is drawn. */
  contextChanged(context: HostContext): void {
    this.context = context;
    if (this.initialized) {
      this.post({
        jsonrpc: "2.0",
        method: "ui/notifications/host-context-changed",
        params: context,
      });
    }
  }

  private notified(method: string, params: Record<string, unknown>): void {
    switch (method) {
      case "ui/notifications/sandbox-proxy-ready":
        // The proxy is ready for the page: sent once, so an app that sends
        // this itself is only handed its own page again, never twice.
        if (this.pageSent) return;
        this.pageSent = true;
        this.post({
          jsonrpc: "2.0",
          method: "ui/notifications/sandbox-resource-ready",
          params: { html: this.handlers.page() },
        });
        return;
      case "ui/notifications/initialized": {
        if (this.initialized) return;
        this.initialized = true;
        const input = this.handlers.toolInput();
        this.post({
          jsonrpc: "2.0",
          method: "ui/notifications/tool-input",
          params: { arguments: input ?? {} },
        });
        const result = this.handlers.toolResult();
        if (result !== null) {
          this.post({ jsonrpc: "2.0", method: "ui/notifications/tool-result", params: result });
        }
        return;
      }
      case "ui/notifications/size-changed": {
        const h = params.height;
        if (typeof h === "number" && Number.isFinite(h) && h >= 0) this.handlers.resize(h);
        return;
      }
      default:
        // Logging, a request to be closed, anything newer: nothing to do.
        return;
    }
  }

  private async answer(id: Id, method: string, params: Record<string, unknown>): Promise<void> {
    try {
      this.reply(id, await this.handle(method, params));
    } catch (err) {
      if (err instanceof RpcError) {
        this.post({ jsonrpc: "2.0", id, error: { code: err.code, message: err.message } });
        return;
      }
      // A handler that failed: the app hears it as a result it can show.
      this.reply(id, errorResult(err instanceof Error ? err.message : String(err)));
    }
  }

  private reply(id: Id, result: unknown): void {
    this.post({ jsonrpc: "2.0", id, result });
  }

  private async handle(method: string, params: Record<string, unknown>): Promise<unknown> {
    switch (method) {
      case "ui/initialize": {
        if (isObject(params.appInfo) && typeof params.appInfo.name === "string") {
          this.handlers.named?.(params.appInfo.name);
        }
        return {
          protocolVersion: PROTOCOL_VERSION,
          hostInfo: { name: "openarity", version: "1" },
          hostCapabilities: {
            openLinks: {},
            serverTools: {},
            message: { text: {} },
          },
          hostContext: this.context,
        };
      }
      case "ping":
        return {};
      case "tools/call": {
        const name = params.name;
        const args = params.arguments ?? {};
        if (typeof name !== "string" || name === "" || !isObject(args)) {
          throw new RpcError(INVALID_PARAMS, "tools/call takes a name and an arguments object");
        }
        return this.handlers.callTool(name, args);
      }
      case "ui/message": {
        if (params.role !== "user" || !Array.isArray(params.content)) {
          throw new RpcError(INVALID_PARAMS, "ui/message takes the user role and content");
        }
        const text = textOf(params.content);
        if (text === "" || text.length > MAX_MESSAGE) return { isError: true };
        return (await this.handlers.message(text)) ? {} : { isError: true };
      }
      case "ui/open-link": {
        const url = typeof params.url === "string" ? webURL(params.url) : null;
        if (url === null) return { isError: true };
        return (await this.handlers.openLink(url)) ? {} : { isError: true };
      }
      case "ui/request-display-mode": {
        const asked = params.mode === "fullscreen" ? "fullscreen" : "inline";
        return { mode: this.handlers.displayMode(asked) };
      }
      default:
        // resources/read, model context, downloads, sampling: not offered.
        throw new RpcError(METHOD_NOT_FOUND, `${method} is not offered by this host`);
    }
  }
}

class RpcError extends Error {
  readonly code: number;
  constructor(code: number, message: string) {
    super(message);
    this.code = code;
  }
}

/** A tool's error, as a result the app is handed: the call failed, and why. */
export function errorResult(reason: string): CallToolResult {
  return { content: [{ type: "text", text: reason }], isError: true };
}

/** The text of content blocks; anything but text is not sent. */
export function textOf(content: unknown[]): string {
  return content
    .map((b) => (isObject(b) && b.type === "text" && typeof b.text === "string" ? b.text : ""))
    .filter((t) => t !== "")
    .join("\n\n")
    .trim();
}

/** An http or https address, as written; anything else is not opened. */
export function webURL(v: string): string | null {
  try {
    const u = new URL(v);
    return u.protocol === "https:" || u.protocol === "http:" ? u.href : null;
  } catch {
    return null;
  }
}

/** The words a tool answered with: what stands in when its page cannot be shown. */
export function wordsOf(result: CallToolResult | null): string {
  if (result === null || !Array.isArray(result.content)) return "";
  return textOf(result.content);
}

/**
 * The proxy's address for a page, with the domains it asked to reach as the
 * proxy reads them: the brain builds the page's CSP from these, and drops
 * any that is not an origin.
 */
export function proxyURL(
  origin: string,
  csp: {
    connectDomains?: string[];
    resourceDomains?: string[];
    frameDomains?: string[];
    baseUriDomains?: string[];
  } | null,
): string {
  const q = new URLSearchParams();
  // As many of each kind as the brain keeps, so the address stays under its cap.
  const add = (key: string, vs: unknown) => {
    if (!Array.isArray(vs)) return;
    let n = 0;
    for (const v of vs) {
      if (n === MAX_DOMAINS) return;
      if (typeof v !== "string" || v === "" || v.length > MAX_DOMAIN_LENGTH) continue;
      q.append(key, v);
      n++;
    }
  };
  add("connect", csp?.connectDomains);
  add("resource", csp?.resourceDomains);
  add("frame", csp?.frameDomains);
  add("base", csp?.baseUriDomains);
  const s = q.toString();
  return `${origin.replace(/\/+$/, "")}/proxy${s === "" ? "" : `?${s}`}`;
}

/** Every domain a page asked to reach, each once, for the person to read. */
export function domainsOf(
  csp: {
    connectDomains?: string[];
    resourceDomains?: string[];
    frameDomains?: string[];
    baseUriDomains?: string[];
  } | null,
): string[] {
  if (csp === null) return [];
  const all = [
    ...(csp.connectDomains ?? []),
    ...(csp.resourceDomains ?? []),
    ...(csp.frameDomains ?? []),
    ...(csp.baseUriDomains ?? []),
  ];
  return [...new Set(all.filter((d): d is string => typeof d === "string" && d !== ""))];
}

function isObject(v: unknown): v is Record<string, unknown> {
  return v !== null && typeof v === "object" && !Array.isArray(v);
}
