/**
 * A file as one small chip: what kind it is (or, for a picture, the picture),
 * its name with the extension kept when the name is cut, and its size. In the
 * composer it can be removed and shows how much of it has been sent; under a
 * message that was sent it downloads, a picture shows as a tile, and a sound
 * or a video plays once pressed.
 */
import { useQuery } from "@tanstack/react-query";
import {
  CircleX,
  Download,
  FileArchive,
  FileAudio,
  File as FileIcon,
  FileImage,
  FileText,
  FileVideo,
  LoaderCircle,
  Play,
  X,
} from "lucide-react";
import { type ReactNode, type Ref, useEffect, useMemo, useRef, useState } from "react";

import { isPicture, playable, splitName } from "@/lib/attach";
import { fileSize } from "@/lib/format";
import { cn } from "@/lib/utils";

function KindIcon({ mediaType, className }: { mediaType: string; className?: string }) {
  const t = mediaType.toLowerCase();
  const Icon = t.startsWith("image/")
    ? FileImage
    : t.startsWith("audio/")
      ? FileAudio
      : t.startsWith("video/")
        ? FileVideo
        : t.includes("zip")
          ? FileArchive
          : t === "application/pdf" || t.startsWith("text/") || t === ""
            ? FileText
            : FileIcon;
  return <Icon aria-hidden className={cn("size-3.5 shrink-0", className)} />;
}

function Name({ name }: { name: string }) {
  const [base, ext] = splitName(name);
  return (
    <span className="flex min-w-0" title={name}>
      <span className="truncate">{base}</span>
      <span className="shrink-0">{ext}</span>
    </span>
  );
}

/**
 * An object URL for bytes this page holds, revoked when the component that
 * drew them goes. Typed as a raster picture, a sound or a video, so the
 * browser draws or plays it as one and never as a page.
 */
function useObjectURL(bytes: Blob | null | undefined, mediaType: string): string | null {
  const [url, setURL] = useState<string | null>(null);
  useEffect(() => {
    if (!bytes || !(isPicture(mediaType) || playable(mediaType))) return;
    const made = URL.createObjectURL(bytes.slice(0, bytes.size, mediaType.toLowerCase()));
    setURL(made);
    return () => {
      URL.revokeObjectURL(made);
      setURL(null);
    };
  }, [bytes, mediaType]);
  return url;
}

const chip =
  "inline-flex h-7 max-w-80 min-w-0 items-center gap-1.5 rounded-lg bg-background text-xs ring-1 ring-sheet-edge ring-inset";

/** A file waiting in the composer, refused there, or going up. */
export function AttachedChip({
  file,
  refused,
  sending,
  progress,
  onRemove,
}: {
  file: File;
  refused: boolean;
  sending: boolean;
  /** How much of it has gone, 0 to 1, while it is being sent. */
  progress?: number;
  onRemove: () => void;
}) {
  // Only a picture previews here: a sound or a video is its icon until it is sent.
  const preview = useObjectURL(refused || !isPicture(file.type) ? null : file, file.type);
  const going = sending && progress !== undefined;
  return (
    <li
      data-file={file.name}
      data-refused={refused || undefined}
      className={cn(
        chip,
        "relative overflow-hidden pr-0.5 pl-2 transition-[opacity,scale] duration-(--dur-press) ease-(--ease-out) starting:scale-96 starting:opacity-0 motion-reduce:starting:scale-100",
        refused && "bg-destructive/8 text-destructive ring-destructive/30",
      )}
    >
      {refused ? (
        <CircleX aria-hidden className="size-3.5 shrink-0" />
      ) : preview ? (
        <img
          src={preview}
          alt=""
          className="size-5 shrink-0 rounded-sm object-cover ring-1 ring-sheet-edge"
        />
      ) : (
        <KindIcon mediaType={file.type} className="text-muted-foreground" />
      )}
      <Name name={file.name} />
      {refused ? null : (
        <span className="shrink-0 text-muted-foreground tabular-nums">{fileSize(file.size)}</span>
      )}
      <button
        type="button"
        aria-label={`Remove ${file.name}`}
        disabled={sending}
        onClick={onRemove}
        className="grid size-6 shrink-0 place-items-center rounded-md text-muted-foreground transition-[background-color,color,scale,opacity] duration-(--dur-press) ease-(--ease-out) hover:bg-foreground/6 hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring active:scale-[0.97] disabled:pointer-events-none disabled:opacity-40 motion-reduce:active:scale-100"
      >
        <X aria-hidden className="size-3.5" />
      </button>
      {going ? (
        <span
          role="progressbar"
          aria-label={`Sending ${file.name}`}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={Math.round(progress * 100)}
          className="absolute inset-x-0 bottom-0 h-0.5 bg-rule"
        >
          {/* Constant motion, so linear; scaleX keeps it off layout. */}
          <span
            className="block h-full origin-left bg-primary transition-transform duration-(--dur-press) ease-linear motion-reduce:transition-none"
            style={{ transform: `scaleX(${progress})` }}
          />
        </span>
      ) : null}
    </li>
  );
}

/** A file sent with a message: pressing it downloads it. */
export function SentChip({
  name,
  size,
  mediaType,
  onOpen,
  ref,
}: {
  name: string;
  size: number;
  mediaType: string;
  onOpen?: () => void;
  /** The button that downloads, when there is one. */
  ref?: Ref<HTMLButtonElement>;
}) {
  const body = (
    <>
      <KindIcon mediaType={mediaType} className="text-muted-foreground" />
      <Name name={name} />
      <span className="shrink-0 text-muted-foreground tabular-nums">{fileSize(size)}</span>
    </>
  );
  if (!onOpen) return <span className={cn(chip, "px-2")}>{body}</span>;
  return (
    <button
      ref={ref}
      type="button"
      aria-label={`Download ${name}`}
      onClick={onOpen}
      className={cn(
        chip,
        "px-2 text-left transition-[background-color,scale] duration-(--dur-press) ease-(--ease-out) hover:bg-muted focus-visible:outline-2 focus-visible:outline-ring active:scale-[0.97] motion-reduce:active:scale-100",
      )}
    >
      {body}
    </button>
  );
}

/**
 * A picture sent with a message, drawn as a tile. Its bytes are fetched with
 * the token, as a link could not be, and drawn from memory; pressing it
 * downloads it. Until the bytes arrive, or if they never do, it is a chip.
 */
export function SentPicture({
  id,
  name,
  size,
  mediaType,
  load,
  onOpen,
}: {
  id: string;
  name: string;
  size: number;
  mediaType: string;
  load: (signal?: AbortSignal) => Promise<Blob>;
  onOpen: () => void;
}) {
  const bytes = useAttachmentBytes(id, load);
  const url = useObjectURL(bytes.data, mediaType);
  if (bytes.isError)
    return <SentChip name={name} size={size} mediaType={mediaType} onOpen={onOpen} />;
  return (
    <button
      type="button"
      aria-label={`Download ${name}`}
      title={name}
      onClick={onOpen}
      className="group block h-24 w-32 overflow-hidden rounded-lg bg-muted ring-1 ring-sheet-edge ring-inset transition-[scale] duration-(--dur-press) ease-(--ease-out) focus-visible:outline-2 focus-visible:outline-ring active:scale-[0.97] motion-reduce:active:scale-100"
    >
      {url ? (
        <img
          src={url}
          alt=""
          className="size-full object-cover transition-opacity duration-(--dur-press) ease-(--ease-out) starting:opacity-0 group-hover:opacity-90"
        />
      ) : (
        <span
          role="status"
          aria-label={`Loading ${name}`}
          className="grid size-full place-items-center"
        >
          <FileImage aria-hidden className="size-4 text-muted-foreground" />
        </span>
      )}
    </button>
  );
}

/**
 * A sent file's bytes, fetched with the token, as a link could not be. A
 * picture's are kept while the page lives, as it is drawn again on every
 * visit; a clip's only while it is on screen, and not fetched until asked
 * for. Leaving mid-fetch cancels it.
 */
function useAttachmentBytes(
  id: string,
  load: (signal?: AbortSignal) => Promise<Blob>,
  clip?: { asked: boolean },
) {
  return useQuery({
    queryKey: ["attachment-bytes", id],
    queryFn: ({ signal }) => load(signal),
    staleTime: Number.POSITIVE_INFINITY,
    ...(clip ? { enabled: clip.asked, gcTime: 0 } : {}),
  });
}

const pressable =
  "transition-[background-color,scale] duration-(--dur-press) ease-(--ease-out) focus-visible:outline-2 focus-visible:outline-ring active:scale-[0.97] motion-reduce:active:scale-100";

/** Play, or a spinner while the bytes come; the status beside it says the loading aloud. */
function PlayButton({
  name,
  loading,
  onPlay,
  className,
  children,
}: {
  name: string;
  loading: boolean;
  onPlay: () => void;
  className: string;
  children?: ReactNode;
}) {
  return (
    <button
      type="button"
      aria-label={`Play ${name}`}
      aria-busy={loading || undefined}
      disabled={loading}
      onClick={onPlay}
      className={cn(className, "disabled:cursor-progress", pressable)}
    >
      {children ?? null}
      {loading ? (
        <LoaderCircle aria-hidden className="size-4 animate-spin motion-reduce:animate-none" />
      ) : (
        <Play aria-hidden className="size-4 translate-x-px fill-current" />
      )}
    </button>
  );
}

/** Whether nothing holds the focus: a button that held it has gone, and nothing else took it. */
function focusIsLost(): boolean {
  const a = document.activeElement;
  return a === null || a === document.body;
}

/**
 * The focus play had, owed to whatever takes play's place. It is owed from
 * the press until the person clicks anywhere while `waiting`, even where a
 * click takes no focus (a button in Safari); a touch that scrolls counts too,
 * which only leaves the focus where it is. It is paid once, and only if the
 * focus is still lost: focus the person moved elsewhere stays there.
 */
function useFocusHandover(waiting: boolean) {
  const owed = useRef(false);
  useEffect(() => {
    if (!waiting) return;
    const moved = () => {
      owed.current = false;
    };
    document.addEventListener("pointerdown", moved, true);
    return () => {
      document.removeEventListener("pointerdown", moved, true);
    };
  }, [waiting]);
  return useMemo(
    () => ({
      /** Play was pressed: its focus is owed. */
      owe: () => {
        owed.current = true;
      },
      /** `el` is going while it holds the focus it was paid, so that focus is owed again. */
      oweIfHeldBy: (el: Element | null) => {
        owed.current ||= el !== null && document.activeElement === el;
      },
      /** Pays what is owed to `to`, once. */
      payTo: (to: HTMLElement | null) => {
        if (owed.current && focusIsLost()) to?.focus();
        owed.current = false;
      },
    }),
    [],
  );
}

/**
 * A sound or a video sent with a message. Nothing is fetched until play is
 * pressed, so a conversation of large clips costs nothing to open; then its
 * bytes are fetched with the token and the browser's own player plays them
 * from memory, where seeking needs nothing of the brain, and takes the
 * focus play had. Download stays beside it, from the bytes already here once
 * played. If the bytes never come, or the browser cannot play them, it is a
 * chip that downloads.
 */
export function SentMedia({
  id,
  name,
  size,
  mediaType,
  kind,
  load,
  onOpen,
}: {
  id: string;
  name: string;
  size: number;
  mediaType: string;
  kind: "audio" | "video";
  load: (signal?: AbortSignal) => Promise<Blob>;
  onOpen: () => void;
}) {
  const [asked, setAsked] = useState(false);
  const [unplayable, setUnplayable] = useState(false);
  const bytes = useAttachmentBytes(id, load, { asked });
  // The same file shown twice shares its bytes; each plays, and makes a URL
  // for them, only where pressed.
  const url = useObjectURL(asked ? bytes.data : null, mediaType);
  const failed = bytes.isError || unplayable;
  const loading = asked && !url && !failed;
  const fallback = useRef<HTMLButtonElement | null>(null);
  const player = useRef<HTMLMediaElement | null>(null);
  const focus = useFocusHandover(loading);
  // Pressed, it plays as soon as it can; a browser that holds autoplay back
  // leaves the player's own button.
  useEffect(() => {
    if (!url) return;
    focus.payTo(player.current);
    Promise.resolve()
      .then(() => player.current?.play())
      .catch(() => {});
  }, [url, focus]);
  // A failure after play was pressed hands the focus to the chip that
  // downloads instead.
  useEffect(() => {
    if (failed) focus.payTo(fallback.current);
  }, [failed, focus]);

  let said = "";
  if (loading) said = `Loading ${name}`;
  else if (failed && asked) said = `${name} could not be played. Download it instead.`;
  // One status, there from the start, so a change of its text is announced.
  const withStatus = (body: ReactNode) => (
    <span className="contents">
      <span role="status" className="sr-only">
        {said}
      </span>
      {body}
    </span>
  );
  if (failed)
    return withStatus(
      <SentChip ref={fallback} name={name} size={size} mediaType={mediaType} onOpen={onOpen} />,
    );
  const download = (
    <button
      type="button"
      aria-label={`Download ${name}`}
      // While the bytes come, here or for the same file shown again, a second
      // fetch of them would only race the first.
      disabled={loading || bytes.isFetching}
      onClick={() => (bytes.data ? saveDownload(bytes.data, name) : onOpen())}
      className={cn(
        "grid size-7 shrink-0 place-items-center rounded-lg text-muted-foreground hover:bg-muted hover:text-foreground disabled:pointer-events-none disabled:opacity-40",
        pressable,
      )}
    >
      <Download aria-hidden className="size-3.5" />
    </button>
  );
  const caption = (
    <span className="flex min-w-0 items-center gap-1.5 text-xs">
      <Name name={name} />
      <span className="shrink-0 text-muted-foreground tabular-nums">{fileSize(size)}</span>
    </span>
  );
  const media = {
    ref: (el: HTMLMediaElement | null) => {
      player.current = el;
    },
    src: url ?? undefined,
    controls: true,
    // Focusable from code in every browser, so play hands its focus over.
    tabIndex: -1,
    "aria-label": name,
    onError: () => {
      // The player was paid the focus play had; as it goes, that focus is
      // owed to the chip that downloads.
      focus.oweIfHeldBy(player.current);
      setUnplayable(true);
    },
  };
  const play = () => {
    focus.owe();
    setAsked(true);
  };

  if (kind === "video") {
    return withStatus(
      <figure className="w-80 max-w-full space-y-1">
        {url ? (
          // No captions track: a tool's clip comes with none to give.
          <video
            {...media}
            playsInline
            className="aspect-video w-full rounded-lg bg-muted ring-1 ring-sheet-edge transition-opacity duration-(--dur-press) ease-(--ease-out) starting:opacity-0"
          />
        ) : (
          <PlayButton
            name={name}
            loading={loading}
            onPlay={play}
            className="grid aspect-video w-full place-items-center rounded-lg bg-muted ring-1 ring-sheet-edge ring-inset hover:bg-foreground/8 [&>svg]:box-content [&>svg]:rounded-full [&>svg]:bg-background [&>svg]:p-3 [&>svg]:ring-1 [&>svg]:ring-sheet-edge"
          />
        )}
        <figcaption className="flex items-center justify-between gap-2">
          {caption}
          {download}
        </figcaption>
      </figure>,
    );
  }

  return withStatus(
    <div className="flex w-80 max-w-full flex-col gap-1">
      <div className={cn(chip, "h-9 w-full gap-1 pr-0.5 pl-0.5")}>
        {url ? null : (
          <PlayButton
            name={name}
            loading={loading}
            onPlay={play}
            className="grid size-8 shrink-0 place-items-center rounded-md hover:bg-muted [&>svg]:size-3.5"
          />
        )}
        <span className="min-w-0 flex-1 pl-1">{caption}</span>
        {download}
      </div>
      {url ? (
        <audio
          {...media}
          className="h-9 w-full transition-opacity duration-(--dur-press) ease-(--ease-out) starting:opacity-0"
        />
      ) : null}
    </div>,
  );
}

/**
 * Saves what a stranger may have sent. Retyped as plain bytes and handed over
 * as a download, so the browser never renders it on this origin, whatever
 * type it claims.
 */
export function saveDownload(bytes: Blob, filename: string): void {
  const url = URL.createObjectURL(bytes.slice(0, bytes.size, "application/octet-stream"));
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.rel = "noopener";
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 0);
}
