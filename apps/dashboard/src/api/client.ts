/**
 * The one place this app performs HTTP.
 *
 * Relative URLs throughout: the bundle is served by the brain itself, so the
 * page and its API share an origin whether that origin is 127.0.0.1, a LAN
 * address or a port forward. An absolute host here would work on the machine
 * it was written on and nowhere else.
 */
import { getToken, setSession } from "./token";
import type { Page } from "./types";

/**
 * How the client renews a session. Injected rather than imported so this
 * module keeps knowing nothing about OIDC — a development token has no
 * provider behind it, and the brain is reached the same way either way.
 */
type Renewer = () => Promise<boolean>;

let renew: Renewer | null = null;

export function onSessionExpired(renewer: Renewer | null): void {
  renew = renewer;
}

/**
 * One renewal at a time. Several requests failing together is the normal case
 * — a screen makes three calls and an expired token fails all of them — and
 * without this they would each spend the refresh token, of which only the
 * first would succeed.
 */
let inFlight: Promise<boolean> | null = null;

function renewOnce(): Promise<boolean> {
  if (!renew) return Promise.resolve(false);
  if (!inFlight) {
    inFlight = renew().finally(() => {
      inFlight = null;
    });
  }
  return inFlight;
}

/** Thrown for any non-2xx answer, carrying the status so callers can branch. */
export class ApiError extends Error {
  readonly status: number;
  /** Seconds to wait, as a 429's or 503's `Retry-After` says; null when it says nothing. */
  readonly retryAfter: number | null;

  constructor(status: number, message: string, retryAfter: number | null = null) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.retryAfter = retryAfter;
  }

  /** The one status with a specific remedy: the token is missing or stale. */
  get unauthenticated(): boolean {
    return this.status === 401;
  }
}

/** Whether the brain said no, or that there is nothing here for them: asking again says the same. */
export function isRefusal(e: unknown): boolean {
  return e instanceof ApiError && (e.status === 403 || e.status === 404);
}

type RequestOptions = {
  method?: string;
  body?: unknown;
  /**
   * Sent as it is: a FormData for a folder upload, a File for a zip. The
   * browser sets a FormData's Content-Type itself, boundary included, so
   * nothing here may set one for it.
   */
  upload?: FormData | Blob;
  signal?: AbortSignal;
  /**
   * Told how much of the body has gone, for an upload worth watching. fetch
   * cannot report this, so a request that asks is sent with XMLHttpRequest;
   * everything after the answer arrives is the same either way.
   */
  onProgress?: (sent: number, total: number) => void;
  /** For /auth/config, which answers before anyone has a token. */
  anonymous?: boolean;
  /** The body as bytes rather than JSON: an attachment. */
  blob?: boolean;
  /**
   * The body unread, for a server-sent event stream. EventSource cannot send
   * an Authorization header, so streams come through here like everything
   * else and the token is attached in one place.
   */
  stream?: boolean;
};

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  try {
    return await send<T>(path, options);
  } catch (err) {
    // One retry, and only for an expired session with something to renew it
    // with. There is no loop to guard against: the retry calls send() rather
    // than request(), so a brain that refuses even a freshly minted token
    // fails on the second attempt instead of renewing again.
    if (!(err instanceof ApiError) || !err.unauthenticated) throw err;
    if (!(await renewOnce())) {
      setSession(null);
      throw err;
    }
    return send<T>(path, options);
  }
}

async function send<T>(path: string, options: RequestOptions): Promise<T> {
  const headers = new Headers({
    Accept: options.stream ? "text/event-stream" : options.blob ? "*/*" : "application/json",
  });

  if (!options.anonymous) {
    const token = getToken();
    if (token) headers.set("Authorization", `Bearer ${token}`);
  }
  let body: BodyInit | undefined;
  if (options.upload !== undefined) {
    body = options.upload;
    if (!(options.upload instanceof FormData)) {
      headers.set("Content-Type", options.upload.type || "application/octet-stream");
    }
  } else if (options.body !== undefined) {
    headers.set("Content-Type", "application/json");
    body = JSON.stringify(options.body);
  }

  const init = {
    method: options.method ?? "GET",
    headers,
    body,
    ...(options.signal ? { signal: options.signal } : {}),
  };
  const res = options.onProgress
    ? await sendWatched(path, init, options.onProgress)
    : await fetch(path, init);

  if (res.status === 401) {
    // Not cleared here: the caller decides, because a session with a refresh
    // token has somewhere to go and one without does not. Clearing at this
    // depth would sign the operator out before the renewal was even tried.
    throw new ApiError(401, "the brain refused this token");
  }

  if (!res.ok) {
    throw new ApiError(res.status, await describe(res), retryAfterOf(res.headers));
  }

  if (options.blob) return (await res.blob()) as T;
  if (options.stream) {
    if (!res.body) throw new ApiError(res.status, "the brain answered with no stream");
    return res.body as T;
  }

  // 204, and any other body-less success.
  if (res.status === 204 || res.headers.get("Content-Length") === "0") {
    return undefined as T;
  }

  return (await res.json()) as T;
}

/** A `Retry-After` in seconds; its HTTP-date form, which the brain never sends, reads as nothing. */
function retryAfterOf(headers: Headers): number | null {
  const v = headers.get("Retry-After");
  if (v === null || !/^\d+$/.test(v.trim())) return null;
  return Number(v.trim());
}

/**
 * fetch, by XMLHttpRequest, reporting the body's progress. The answer is made
 * a Response, so status, errors and the body are read exactly as fetch's are.
 * A request that never got an answer rejects with a TypeError, as fetch does.
 */
function sendWatched(
  path: string,
  init: { method: string; headers: Headers; body?: BodyInit; signal?: AbortSignal },
  onProgress: (sent: number, total: number) => void,
): Promise<Response> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open(init.method, path);
    xhr.responseType = "arraybuffer";
    init.headers.forEach((value, name) => {
      xhr.setRequestHeader(name, value);
    });
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress(e.loaded, e.total);
    };
    xhr.onload = () => {
      const headers = new Headers();
      for (const line of xhr
        .getAllResponseHeaders()
        .trim()
        .split(/[\r\n]+/)) {
        const at = line.indexOf(":");
        if (at > 0) headers.append(line.slice(0, at).trim(), line.slice(at + 1).trim());
      }
      // A Response may not carry a body with these statuses.
      const empty = xhr.status === 204 || xhr.status === 205 || xhr.status === 304;
      resolve(
        new Response(empty ? null : xhr.response, {
          status: xhr.status,
          statusText: xhr.statusText,
          headers,
        }),
      );
    };
    xhr.onerror = () => reject(new TypeError("the request could not reach the brain"));
    xhr.onabort = () => reject(new DOMException("the request was cancelled", "AbortError"));
    init.signal?.addEventListener("abort", () => xhr.abort(), { once: true });
    xhr.send((init.body ?? null) as XMLHttpRequestBodyInit | null);
  });
}

/**
 * The brain answers errors as text, not JSON — `http.Error` writes a plain
 * sentence. Reading it as JSON would swallow the only useful thing in it.
 */
async function describe(res: Response): Promise<string> {
  try {
    const text = (await res.text()).trim();
    if (text) return text;
  } catch {
    // Body already consumed or unreadable; the status still says something.
  }
  return `${res.status} ${res.statusText}`;
}

/**
 * A cursor page. `cursor` is opaque and comes from the previous page — the
 * only thing a caller may do with it is send it back.
 */
export function pageQuery(cursor?: string | null, limit?: number, q?: string): string {
  const params = new URLSearchParams();
  if (cursor) params.set("cursor", cursor);
  if (limit) params.set("limit", String(limit));
  if (q?.trim()) params.set("q", q.trim());
  const query = params.toString();
  return query ? `?${query}` : "";
}

/** Normalises the absent-vs-null difference so callers see one shape. */
export function nextCursorOf<T>(page: Page<T>): string | null {
  return page.next_cursor ?? null;
}
