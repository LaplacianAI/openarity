/**
 * What a person does at the platform once a channel or a bot is made, and
 * what the brain said about it: shared by connecting a channel and adding or
 * re-tokening a bot, so both read the same.
 */
import { CircleCheck, ExternalLink, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";

import type { AddedBot, CreatedChannel } from "@/api/types";

import { CopyId } from "@/components/facts";
import { Field } from "@/components/registry-bits";
import { SecretLine } from "@/components/secret-reveal";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Mono } from "@/components/ui-bits";
import {
  hookAddress,
  hookPath,
  INTERACTIVITY,
  SLACK,
  setWebhookCommand,
  slackManifestURL,
  TELEGRAM,
} from "@/lib/channels";

/** One numbered step of a setup, its number in the trace's step circle. */
export function SetupStep({
  n,
  title,
  children,
}: {
  n: number;
  title: string;
  children: ReactNode;
}) {
  return (
    // minmax(0, 1fr): a long address stays inside the step rather than
    // widening the sheet past its edge.
    <li className="grid grid-cols-[1.5rem_minmax(0,1fr)] gap-x-3 gap-y-1.5">
      <span
        aria-hidden
        className="flex size-6 items-center justify-center rounded-full bg-card text-xs font-medium tabular-nums shadow-[inset_0_0_0_1px_var(--color-sheet-edge)]"
      >
        {n}
      </span>
      <p className="self-center text-sm font-medium">{title}</p>
      <div className="col-start-2 min-w-0 space-y-2">{children}</div>
    </li>
  );
}

/** A credential field: a password the browser never fills, sent once, never shown back. */
export function SecretField({
  id,
  label,
  hint,
  value,
  onChange,
}: {
  id: string;
  label: string;
  hint: string;
  value: string;
  onChange: (v: string) => void;
}) {
  return (
    <Field label={label} htmlFor={id} hint={hint}>
      {/* new-password, not off: browsers ignore off on a password field
          and would offer the sign-in password saved for this site. */}
      <Input
        id={id}
        type="password"
        autoComplete="new-password"
        spellCheck={false}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
    </Field>
  );
}

/**
 * A Slack bot is a Slack app of the team's own: made from a manifest on
 * Slack's page, named after the bot, installed, and its two values pasted
 * back here. Both are credentials, so both are password fields.
 */
export function SlackAppSteps({
  appName,
  token,
  secret,
  onToken,
  onSecret,
}: {
  appName: string;
  token: string;
  secret: string;
  onToken: (v: string) => void;
  onSecret: (v: string) => void;
}) {
  return (
    <ol className="space-y-4" aria-label="Making its Slack app">
      <SetupStep n={1} title="Create the app in Slack">
        <p className="text-xs text-muted-foreground">
          Opens Slack with everything filled in, the app named {appName.trim() || "Openarity"}. Pick
          this channel's workspace, then Create.
        </p>
        <Button asChild variant="outline" size="sm">
          <a href={slackManifestURL(appName)} target="_blank" rel="noopener noreferrer">
            Create the Slack app
            <ExternalLink aria-hidden className="size-3.5" />
          </a>
        </Button>
      </SetupStep>
      <SetupStep n={2} title="Install it, then copy two values">
        <p className="text-xs text-muted-foreground">
          Choose Install to Workspace. The bot token is under OAuth & Permissions, the signing
          secret under Basic Information.
        </p>
      </SetupStep>
      <SetupStep n={3} title="Paste them here">
        <SecretField
          id="bot-token"
          label="Bot token"
          hint="Starts with xoxb-. Kept by the brain, never shown again."
          value={token}
          onChange={onToken}
        />
        <SecretField
          id="bot-secret"
          label="Signing secret"
          hint="Kept by the brain, never shown again."
          value={secret}
          onChange={onSecret}
        />
      </SetupStep>
    </ol>
  );
}

/**
 * What the brain said about how the platform's account is set up, such as a
 * Telegram bot whose privacy mode hides group messages. The bot is made;
 * this is what will keep it from hearing everything until it is fixed.
 */
export function SetupWarnings({ warnings }: { warnings?: string[] }) {
  if (!warnings?.length) return null;
  return (
    <ul className="space-y-2">
      {warnings.map((w) => (
        <li key={w} role="alert" className="flex gap-2 text-sm">
          <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warning" />
          <span>{w}</span>
        </li>
      ))}
    </ul>
  );
}

/** What the brain answers a connect or a bot's add or change with: where it posts, and what is left. */
export type Made = CreatedChannel | AddedBot;

/** One of a Slack bot's addresses to paste; none where the brain has no public one. */
function SlackAddress({
  made,
  suffix = "",
  label,
}: {
  made: Made;
  suffix?: string;
  label: string;
}) {
  return made.hook_url ? <CopyId value={`${made.hook_url}${suffix}`} label={label} wrap /> : null;
}

/**
 * What Slack leaves to the person: the manifest's two placeholder addresses
 * replaced with this bot's. Events are checked at once, by the challenge the
 * brain echoes back; Interactivity is where an approval's buttons answer.
 */
export function SlackLastStep({ made }: { made: Made }) {
  const path = hookPath(made);
  // With no public address there is no URL under a step, only the paths.
  const events = made.hook_url ? "this one" : "an address that reaches the events path above";
  const buttons = made.hook_url
    ? "this one"
    : "an address that reaches the Interactivity path above";
  return (
    <>
      {made.hook_url ? null : (
        <p className="text-xs text-muted-foreground">
          This brain has no public address, so Slack cannot reach it. On its webhook listener the
          paths are <Mono className="break-all">{path}</Mono> for events and{" "}
          <Mono className="break-all">{`${path}${INTERACTIVITY}`}</Mono> for Interactivity.
        </p>
      )}
      <ol className="space-y-5 text-sm" aria-label="One step left in Slack">
        <SetupStep n={1} title="Point Event Subscriptions here">
          <p className="text-xs text-muted-foreground">
            In the app's settings, open Event Subscriptions under Features and replace the Request
            URL with {events}. Slack checks it straight away and shows Verified.
          </p>
          <SlackAddress made={made} label="Request URL" />
        </SetupStep>
        <SetupStep n={2} title="Point Interactivity here">
          <p className="text-xs text-muted-foreground">
            Open Interactivity &amp; Shortcuts, turn Interactivity on, and replace its Request URL
            with {buttons}. The buttons under an approval answer here; without it they do nothing.
            Slack does not check this one: try it with an approval.
          </p>
          <SlackAddress made={made} suffix={INTERACTIVITY} label="Interactivity Request URL" />
        </SetupStep>
        <SetupStep n={3} title="Save Changes, then try it">
          <p className="text-xs text-muted-foreground">
            Save on both pages. Then message the bot, or mention it in a channel it is in: someone
            writing for the first time waits under Sender approvals until you let them in.
          </p>
        </SetupStep>
      </ol>
    </>
  );
}

/**
 * Whether the answer shows a signing secret the person must store now: one
 * the brain made, for a platform it could not point at itself. Once it
 * points the platform, nothing is left to do with it.
 */
export function secretToStore(made: Made): boolean {
  return Boolean(made.signing_secret) && !made.connected;
}

/** The title a result is shown under: what was done, or the step it leaves. */
export function resultTitle(made: Made, done: "connected" | "added" | "changed"): string {
  if (!made.connected && made.provider === SLACK && done !== "changed")
    return "One step left in Slack";
  if (!made.connected && made.provider === TELEGRAM) return "One step left in Telegram";
  return done === "connected" ? `Connected ${made.name}` : `${made.name} is ${done}`;
}

/**
 * What is left to do once a channel or a bot is made, and what the brain
 * said about it. A generated secret is shown here and nowhere else: it lives
 * in this view's props until it closes.
 */
export function MadeResult({ made, kind }: { made: Made; kind: "channel" | "bot" }) {
  const whose = kind === "bot" ? `${made.name}'s` : "its";
  if (made.connected) {
    return (
      <div className="space-y-3">
        <p className="flex gap-2 text-sm">
          <CircleCheck aria-hidden className="mt-0.5 size-4 shrink-0 text-succeeded" />
          <span>
            The platform now sends {whose} messages here. Message it to try it: someone writing for
            the first time waits under Sender approvals until you let them in.
          </span>
        </p>
        <SetupWarnings warnings={made.warnings} />
      </div>
    );
  }
  if (made.provider === SLACK) {
    return (
      <div className="space-y-4">
        <p className="text-sm text-muted-foreground">
          {made.name} is made here. Slack sends its messages, and its approval buttons answer, once
          it has these two addresses.
        </p>
        <SetupWarnings warnings={made.warnings} />
        <SlackLastStep made={made} />
      </div>
    );
  }
  return (
    <div className="space-y-3 text-sm">
      <SetupWarnings warnings={made.warnings} />
      {made.provider === TELEGRAM ? null : (
        <div className="space-y-1">
          <p className="text-xs font-medium">{made.hook_url ? "Webhook URL" : "Webhook path"}</p>
          <Mono className="break-all">POST {hookAddress(made)}</Mono>
        </div>
      )}
      {made.signing_secret ? (
        <div className="space-y-1">
          <p className="text-xs font-medium">
            Shown this once. Store it now: the brain cannot show it again.
          </p>
          <SecretLine label="Signing secret" value={made.signing_secret} what="signing secret" />
        </div>
      ) : made.provider === TELEGRAM ? null : (
        <p className="text-xs text-muted-foreground">
          The secret you pasted is in the secret store. The provider signs with it already.
        </p>
      )}
      {made.provider === TELEGRAM ? (
        <div className="space-y-1">
          <p className="text-xs font-medium">Point the bot here</p>
          <p className="text-xs text-muted-foreground">
            The brain could not point it itself. Run this once, replacing {"<bot token>"} with the
            bot's token
            {made.signing_secret
              ? "."
              : " and <its signing secret> with the one shown when it was added."}{" "}
            Telegram then sends its messages here.
          </p>
          <SecretLine label="The command" value={setWebhookCommand(made)} what="command" pre />
        </div>
      ) : null}
    </div>
  );
}

/**
 * Said while a sheet's request is out, when it can't be closed: the answer
 * may hold a secret shown only once.
 */
export function SendingNote({ pending }: { pending: boolean }) {
  if (!pending) return null;
  return (
    <p role="status" className="text-sm text-muted-foreground">
      Waiting for the brain's answer. This stays open until it comes, so nothing it sends back is
      lost.
    </p>
  );
}

/** What closing the sheet now would lose, said once before it does. */
export function CloseWarning({ text }: { text: string | null }) {
  if (!text) return null;
  return (
    <p role="alert" className="flex gap-2 rounded-md bg-warning/8 px-3 py-2 text-sm">
      <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warning" />
      <span>{text}</span>
    </p>
  );
}
