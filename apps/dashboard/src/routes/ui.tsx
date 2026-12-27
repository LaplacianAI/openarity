import { useQuery } from "@tanstack/react-query";
import { createFileRoute, Link, Outlet, useNavigate, useRouterState } from "@tanstack/react-router";
import {
  Activity,
  ArchiveRestore,
  Bell,
  BellOff,
  BellRing,
  BookOpen,
  BookUser,
  Bot,
  CalendarClock,
  ChevronsUpDown,
  Contact,
  Ellipsis,
  FileCode2,
  Home,
  Inbox,
  Lightbulb,
  LogOut,
  MessagesSquare,
  Moon,
  Network,
  Radio,
  Server,
  Settings,
  ShieldQuestion,
  Sparkles,
  Sun,
  UserRound,
  Users,
  X,
} from "lucide-react";
import { Dialog as DialogPrimitive } from "radix-ui";
import { type RefObject, useCallback, useRef, useState } from "react";
import { listDeletedTeams, listImprovements, listToolApprovals } from "@/api";
import { CHANNEL_READ, usePermissions } from "@/api/permissions";
import { newsBadge, useScheduledNews } from "@/api/scheduled";
import { useCurrentTeam, useMe, useMemberTeams, useToken, useWhoami } from "@/api/session";
import { useTeamSummary } from "@/api/summary";
import { setToken } from "@/api/token";
import {
  CommandPalette,
  type Destination,
  SearchButton,
  useCommandKey,
} from "@/components/command-palette";
import { Mark } from "@/components/mark";
import { SignIn } from "@/components/sign-in";
import { Count } from "@/components/status";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { Mono } from "@/components/ui-bits";
import { WhatAgentsKnow } from "@/components/what-agents-know";
import { YourName } from "@/components/your-name";
import { useMediaQuery } from "@/lib/media";
import { isActive } from "@/lib/nav";
import {
  BADGE_POLL_MS,
  NOTIFY_POLL_MS,
  useApprovalNotices,
  useNotifySwitch,
  useWaitingTitle,
} from "@/lib/notify";
import { SETTINGS_PAGES } from "@/lib/settings-pages";
import { useTheme } from "@/lib/theme";
import { cn } from "@/lib/utils";

export const Route = createFileRoute("/ui")({
  component: UiLayout,
});

type NavItem = {
  to: string;
  label: string;
  icon: typeof Home;
  exact: boolean;
};

const HOME: NavItem = { to: "/ui", label: "Home", icon: Home, exact: true };
const RUNS: NavItem = { to: "/ui/runs", label: "Runs", icon: Activity, exact: false };
const SESSIONS: NavItem = {
  to: "/ui/sessions",
  label: "Sessions",
  icon: MessagesSquare,
  exact: false,
};
const APPROVALS: NavItem = {
  to: "/ui/approvals",
  label: "Sender approvals",
  icon: Inbox,
  exact: false,
};
const REQUESTS: NavItem = {
  to: "/ui/requests",
  label: "Tool approvals",
  icon: ShieldQuestion,
  exact: false,
};
const IMPROVEMENTS: NavItem = {
  to: "/ui/improvements",
  label: "Improvements",
  icon: Lightbulb,
  exact: false,
};
const SCHEDULES: NavItem = {
  to: "/ui/schedules",
  label: "Schedules",
  icon: CalendarClock,
  exact: false,
};
const SCHEDULED: NavItem = {
  to: "/ui/schedules/news",
  label: "Scheduled",
  icon: BellRing,
  exact: false,
};
const PEOPLE: NavItem = { to: "/ui/people", label: "People", icon: Contact, exact: false };
const TEAMS: NavItem = { to: "/ui/teams", label: "Teams", icon: Users, exact: false };
const DELETED_TEAMS: NavItem = {
  to: "/ui/teams/deleted",
  label: "Deleted teams",
  icon: ArchiveRestore,
  exact: false,
};

/** The count beside a navigation entry that has one, by its path. */
type Badges = Readonly<Record<string, string | null>>;

/** A group of the navigation; one with no label (Home) stands alone, with no heading. */
type NavGroup = { label?: string; items: readonly NavItem[] };

/**
 * The navigation, grouped by the job a screen is for rather than the noun it
 * lists, and in each group by how often it is used. Home stands alone, with no
 * label; what waits for a person comes next, then the work, then what the
 * team is built from, then the team itself. Deleted teams sits under Teams,
 * for super admins only; People only for those who may read the team's
 * accounts (channel:read), as the page itself refuses everyone else.
 */
export function navGroups({
  superAdmin,
  seesPeople,
}: {
  superAdmin: boolean;
  seesPeople: boolean;
}): readonly NavGroup[] {
  return [
    { items: [HOME] },
    { label: "Needs you", items: [APPROVALS, REQUESTS, IMPROVEMENTS, SCHEDULED] },
    { label: "Work", items: [RUNS, SESSIONS, SCHEDULES] },
    {
      label: "Build",
      items: [
        { to: "/ui/agents", label: "Agents", icon: Bot, exact: false },
        { to: "/ui/skills", label: "Skills", icon: BookOpen, exact: false },
        { to: "/ui/servers", label: "MCP servers", icon: Server, exact: false },
        { to: "/ui/channels", label: "Channels", icon: Radio, exact: false },
        { to: "/ui/build", label: "Builder", icon: Sparkles, exact: false },
        { to: "/ui/blueprint", label: "Blueprint", icon: FileCode2, exact: false },
        { to: "/ui/graph", label: "Graph", icon: Network, exact: false },
      ],
    },
    {
      label: "Team",
      items: [
        ...(seesPeople ? [PEOPLE] : []),
        { to: "/ui/settings", label: "Team settings", icon: Settings, exact: false },
        TEAMS,
        ...(superAdmin ? [DELETED_TEAMS] : []),
      ],
    },
  ];
}

/** Every entry, in the navigation's order, as a super admin who may read people sees it. */
export function navFor(superAdmin: boolean): readonly NavItem[] {
  return navGroups({ superAdmin, seesPeople: true }).flatMap((g) => g.items);
}

/**
 * Whether the sidebar offers Deleted teams. Super admin is read from the
 * current team's permissions, so once the last live team is deleted there is
 * no team to ask; then the deleted list itself answers, because the brain
 * gives deleted rows to a super admin and live ones to anyone else.
 */
export function useOffersDeletedTeams(): boolean {
  const { teamId, isPending } = useCurrentTeam();
  const { superAdmin } = usePermissions(teamId);
  const deleted = useQuery({
    queryKey: ["teams", "deleted", "any"],
    queryFn: () => listDeletedTeams(),
    enabled: !isPending && !teamId,
    staleTime: 60_000,
  });
  return superAdmin || Boolean(deleted.data?.items.some((t) => t.deleted_at));
}

/**
 * Senders waiting across every channel, from the team's summary. Null when
 * nobody is, and when the reader may not see the queue: the brain leaves the
 * count out for them rather than saying zero.
 */
function useWaiting(teamId: string | null, every: number, background: boolean): number | null {
  return useTeamSummary(teamId, every, background).data?.waiting_senders ?? null;
}

/**
 * What agents are waiting to ask a person, across the team: a count, or "50+"
 * when there is more than a page. Null for none, and for a reader who may not
 * see them: the brain refuses, and a badge that says zero would be a guess.
 */
function usePendingRequests(teamId: string | null, every: number, background: boolean) {
  const perms = usePermissions(teamId);
  const pending = useQuery({
    queryKey: ["approvals", teamId, "pending-count"],
    queryFn: ({ signal }) =>
      listToolApprovals(teamId as string, { status: ["pending"] }, null, signal),
    enabled: Boolean(teamId) && !perms.isPending && perms.can("approval:read"),
    staleTime: Math.min(every, 30_000),
    refetchInterval: every,
    refetchIntervalInBackground: background,
  });
  const n = pending.data?.items.length ?? 0;
  const more = Boolean(pending.data?.next_cursor);
  return { n, more, items: pending.data?.items };
}

/**
 * Changes the agents proposed that wait for a decision: a count, or "50+" past
 * one page. Null for none, and for a reader who may not decide on them: the
 * brain shows them waiting changes only to an approver.
 */
function usePendingImprovements(teamId: string | null, every: number, background: boolean) {
  const perms = usePermissions(teamId);
  const waiting = useQuery({
    queryKey: ["improvements", teamId, "waiting-count"],
    queryFn: ({ signal }) =>
      listImprovements(teamId as string, { status: ["waiting"], limit: 50 }, null, signal),
    enabled: Boolean(teamId) && !perms.isPending && perms.can("improvement:approve"),
    staleTime: Math.min(every, 30_000),
    refetchInterval: every,
    refetchIntervalInBackground: background,
  });
  const n = waiting.data?.items.length ?? 0;
  if (n === 0) return null;
  return `${n}${waiting.data?.next_cursor ? "+" : ""}`;
}

/** The entry a path belongs to: the longest that matches, so a nested page lights only itself. */
function activeOf(items: readonly NavItem[], pathname: string): string | undefined {
  return items.filter((i) => isActive(pathname, i)).sort((a, b) => b.to.length - a.to.length)[0]
    ?.to;
}

function UiLayout() {
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const token = useToken();

  // The callback is the one route that must render without a token, because
  // obtaining one is what it does. Gating it sends the browser back to the
  // sign-in screen holding an authorization code nothing will ever redeem —
  // and the loop looks exactly like a provider that refused the login.
  const completingLogin = pathname.startsWith("/ui/callback");
  // The states gallery is reviewed without a brain, so it has no shell to
  // fetch for. Outside a dev build its route renders a bare "Not found".
  // Linking a computer is one press on a page of its own, which the app opens
  // in a new tab: it asks for the sign-in itself, and says what it is for.
  const bare = completingLogin || pathname === "/ui/link" || pathname.startsWith("/ui/_gallery");

  // Everything else needs a token. Rendering the shell first and letting each
  // screen 401 on its own would show five simultaneous failures and none of
  // them would say what to do about it.
  if (!token && !bare) {
    return (
      <div className="min-h-screen bg-background font-sans text-foreground">
        <SignIn />
      </div>
    );
  }

  if (bare) {
    return (
      <div className="min-h-screen bg-background font-sans text-foreground">
        <Outlet />
      </div>
    );
  }

  return <Shell pathname={pathname} />;
}

type Layout = "phone" | "rail" | "full";

/**
 * The framed sheet. The navigation and the top bar share one ground, with no
 * rule between them, and the work sits on a sheet inset from the window's
 * right and bottom edges. A wide screen has the grouped sidebar, a tablet an
 * icon rail; a phone loses the frame, and its navigation is a bar at the
 * bottom with the rest under More.
 */
function Shell({ pathname }: { pathname: string }) {
  const tablet = useMediaQuery("(min-width: 48rem)");
  const wide = useMediaQuery("(min-width: 80rem)");
  const layout: Layout = wide ? "full" : tablet ? "rail" : "phone";
  const { teamId } = useCurrentTeam();
  const perms = usePermissions(teamId);
  // Until the permissions are read People stays out, rather than showing
  // and then leaving for a member who may not read it.
  const groups = navGroups({
    superAdmin: useOffersDeletedTeams(),
    seesPeople: !perms.isPending && perms.can(CHANNEL_READ),
  });
  // While notifications are on, the badges ask twice as often: the notices
  // are read from what they bring.
  // and in a hidden tab, which is where a notification is wanted.
  const notifying = useNotifySwitch().state === "on";
  const every = notifying ? NOTIFY_POLL_MS : BADGE_POLL_MS;
  const senders = useWaiting(teamId, every, notifying);
  const requests = usePendingRequests(teamId, every, notifying);
  const improvements = usePendingImprovements(teamId, every, notifying);
  const scheduled = useScheduledNews(teamId, every, notifying);
  const requestsBadge = requests.n === 0 ? null : `${requests.n}${requests.more ? "+" : ""}`;
  const waiting: Badges = {
    [APPROVALS.to]: senders ? String(senders) : null,
    [REQUESTS.to]: requestsBadge,
    [IMPROVEMENTS.to]: improvements,
    [SCHEDULED.to]: newsBadge(scheduled.data),
  };
  useApprovalNotices({
    teamId,
    can: perms.can,
    me: useMe(),
    pending: requests.items,
    waiting: senders,
    scheduled: scheduled.data?.items,
  });
  useWaitingTitle(titleCount(senders ?? 0, requests.n, requests.more));
  const [naming, setNaming] = useState(false);
  // The account menu's button, or a phone's More: whichever is on the screen.
  const account = useRef<HTMLButtonElement>(null);
  const setName = useCallback(() => setNaming(true), []);
  // What agents know of the reader in this team: any member's to see and
  // delete, so it is here and not on People, which not everyone may read.
  const inTeam = useMemberTeams().data?.some((t) => t.id === teamId) ?? false;
  const [seeing, setSeeing] = useState(false);
  const seeKnown = inTeam ? () => setSeeing(true) : null;
  const [finding, setFinding] = useState(false);
  const find = useCallback(() => setFinding(true), []);
  useCommandKey(find);
  const palette = (
    <CommandPalette
      open={finding}
      onOpenChange={setFinding}
      teamId={teamId}
      screens={[
        ...groups.flatMap((g) =>
          g.items.map(
            (i): Destination => ({ label: i.label, kind: "Screen", icon: i.icon, to: i.to }),
          ),
        ),
        // Each page of the team's settings is found by its own name too.
        ...SETTINGS_PAGES.map(
          (p): Destination => ({
            label: `Team settings: ${p.label}`,
            kind: "Screen",
            icon: Settings,
            to: p.to,
          }),
        ),
      ]}
    />
  );

  const phone = layout === "phone";

  // One tree for every layout, with the frame's parts switched in place:
  // the page sits at the same depth in the same elements whatever the width,
  // so turning a tablet or resizing a window never rebuilds it, and never
  // loses what was typed into it and not yet saved.
  return (
    <div
      className={cn(
        "font-sans text-foreground",
        phone
          ? "flex min-h-dvh flex-col bg-sheet"
          : "grid h-dvh grid-rows-[3rem_minmax(0,1fr)] bg-frame",
        layout === "full" && "grid-cols-[14.25rem_minmax(0,1fr)]",
        layout === "rail" && "grid-cols-[3.5rem_minmax(0,1fr)]",
      )}
    >
      {phone ? null : (
        <aside className="row-span-2 flex min-h-0 flex-col">
          <div
            className={cn(
              "flex h-12 shrink-0 items-center",
              layout === "full" ? "px-4" : "justify-center",
            )}
          >
            {layout === "full" ? (
              <span className="flex items-center gap-2">
                <Mark className="size-5" />
                <span className="text-sm font-semibold tracking-tight">openarity</span>
              </span>
            ) : (
              <Mark className="size-5" />
            )}
          </div>
          <div className="relative flex-1 overflow-y-auto px-2 pt-1 pb-3">
            <Nav groups={groups} pathname={pathname} waiting={waiting} rail={layout === "rail"} />
          </div>
          <div className="px-2 pb-3">
            <Account
              rail={layout === "rail"}
              button={account}
              onName={setName}
              onKnown={seeKnown}
            />
          </div>
        </aside>
      )}
      {phone ? (
        <header className="sticky top-0 z-40 flex h-12 shrink-0 items-center gap-2 bg-frame px-4">
          <Mark className="size-5 shrink-0" />
          <TeamSwitcher />
          <span className="ml-auto">
            <SearchButton onOpen={find} compact />
          </span>
        </header>
      ) : (
        <header className="col-start-2 grid h-12 min-w-0 grid-cols-[1fr_auto_1fr] items-center gap-2 pr-2">
          <TeamSwitcher />
          <SearchButton onOpen={find} />
          <span />
        </header>
      )}
      {/* From a tablet up the sheet scrolls, not the window, so the frame
          stays. A page that marks itself data-fills-sheet is given the
          sheet's height to split into panes of its own. */}
      <main
        data-scroll-restoration-id={phone ? undefined : "sheet"}
        data-scroller={phone ? undefined : ""}
        className={
          phone
            ? "min-w-0 flex-1"
            : "relative col-start-2 mr-2 mb-2 min-h-0 min-w-0 overflow-y-auto rounded-2xl border border-sheet-edge bg-sheet"
        }
      >
        <div className={phone ? "px-4 pt-5 pb-24" : "px-6 py-6 has-[[data-fills-sheet]]:h-full"}>
          <Outlet />
        </div>
      </main>
      {phone ? (
        <QuickBar
          groups={groups}
          pathname={pathname}
          waiting={waiting}
          button={account}
          onName={setName}
          onKnown={seeKnown}
        />
      ) : null}
      {/* Here, not in the menu it opens from: a window resized across the phone's
          width swaps the menu, and what was typed stays. */}
      <YourName open={naming} onOpenChange={setNaming} opener={account} />
      {teamId ? (
        <WhatAgentsKnow
          key={teamId}
          teamId={teamId}
          whom={seeing ? "me" : null}
          onClose={() => setSeeing(false)}
          opener={account}
        />
      ) : null}
      {palette}
    </div>
  );
}

function NavLink({
  item,
  current,
  waiting,
  rail,
  onPick,
}: {
  item: NavItem;
  current: boolean;
  waiting: Badges;
  rail?: boolean;
  onPick?: () => void;
}) {
  const Icon = item.icon;
  const count = waiting[item.to] ?? null;
  const link = (
    <Link
      to={item.to}
      onClick={onPick}
      aria-current={current ? "page" : undefined}
      aria-label={rail ? item.label : undefined}
      className={cn(
        "relative flex min-h-9 items-center gap-2.5 rounded-md text-sm transition-colors focus-visible:outline-2 focus-visible:outline-offset-[-2px]",
        rail ? "justify-center px-0" : "px-2.5",
        current
          ? "bg-sheet font-medium text-foreground shadow-[inset_0_0_0_1px_var(--color-sheet-edge)]"
          : "text-muted-foreground hover:bg-sheet/60 hover:text-foreground",
      )}
    >
      <Icon className={cn("size-4 shrink-0", current && "text-primary")} aria-hidden />
      {rail ? (
        count ? (
          <span aria-hidden className="absolute top-1.5 right-2 size-2 rounded-full bg-waiting" />
        ) : null
      ) : (
        <>
          <span className="flex-1">{item.label}</span>
          {count ? <Count n={count} /> : null}
        </>
      )}
    </Link>
  );
  if (!rail) return link;
  return (
    <Tooltip>
      <TooltipTrigger asChild>{link}</TooltipTrigger>
      <TooltipContent side="right">
        {item.label}
        {count ? ` · ${count} waiting` : ""}
      </TooltipContent>
    </Tooltip>
  );
}

function Nav({
  groups,
  pathname,
  waiting,
  rail = false,
  onPick,
}: {
  groups: readonly NavGroup[];
  pathname: string;
  waiting: Badges;
  rail?: boolean;
  onPick?: () => void;
}) {
  const active = activeOf(
    groups.flatMap((g) => g.items),
    pathname,
  );
  return (
    <nav aria-label="Main" className="flex flex-col gap-4">
      {groups.map((g) => (
        <div
          key={g.label ?? "start"}
          // A labelled group is named; Home, alone, is not a group at all.
          {...(g.label ? { role: "group", "aria-label": g.label } : {})}
          className="flex flex-col gap-0.5"
        >
          {rail ? (
            <span aria-hidden className="mx-auto mb-1 h-px w-5 bg-rule first:hidden" />
          ) : g.label ? (
            <span aria-hidden className="px-2.5 pb-1 text-xs text-muted-foreground">
              {g.label}
            </span>
          ) : null}
          {g.items.map((item) => (
            <NavLink
              key={item.to}
              item={item}
              current={item.to === active}
              waiting={waiting}
              rail={rail}
              onPick={onPick}
            />
          ))}
        </div>
      ))}
    </nav>
  );
}

/**
 * Screens about no one team: switching teams leaves them where they are.
 * Every other screen shows one team's things, which the new team does not
 * have, so switching from one goes Home.
 */
const ACROSS_TEAMS = ["/ui/teams"];

/** The team the dashboard is about, and the reader's role in it. */
function TeamSwitcher() {
  const { teamId, teams, choose: chooseTeam } = useCurrentTeam();
  const navigate = useNavigate();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const choose = (id: string) => {
    if (id === teamId) return;
    chooseTeam(id);
    if (!ACROSS_TEAMS.some((p) => pathname === p || pathname.startsWith(`${p}/`))) {
      void navigate({ to: "/ui" });
    }
  };
  const current = teams.find((t) => t.id === teamId);
  const role = current?.role ? (
    <span className="shrink-0 text-xs text-muted-foreground">{current.role}</span>
  ) : null;
  if (teams.length <= 1) {
    return current ? (
      <span className="flex min-w-0 items-center gap-2 px-2 text-sm font-medium">
        <span className="truncate">{current.name}</span>
        {role}
      </span>
    ) : null;
  }
  return (
    <Select value={teamId ?? undefined} onValueChange={choose}>
      <SelectTrigger
        className="h-8 w-auto max-w-64 min-w-0 justify-start gap-2 justify-self-start border-transparent bg-transparent text-sm font-medium shadow-none hover:bg-sheet/60 dark:bg-transparent dark:hover:bg-sheet/60"
        aria-label="Current team"
      >
        <SelectValue placeholder="Choose a team" />
        {role}
      </SelectTrigger>
      <SelectContent>
        {teams.map((t) => (
          <SelectItem key={t.id} value={t.id}>
            {t.name}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

/** What the reader is shown as: their name, else their account. */
function usePrincipal(): string {
  const me = useWhoami();
  return me.name ?? me.account ?? "…";
}

/**
 * Who is signed in, at the head of the account menu: the name over the email,
 * or the account over what having no name means.
 */
function Identity() {
  const me = useWhoami();
  if (me.account === null) return <p className="truncate text-muted-foreground">…</p>;
  return me.name ? (
    <>
      <p className="truncate font-medium text-foreground">{me.name}</p>
      {me.email ? (
        <p className="truncate text-xs text-muted-foreground">{me.email}</p>
      ) : (
        <Mono className="block truncate">{me.account}</Mono>
      )}
    </>
  ) : (
    <>
      <p className="truncate text-foreground">{me.account}</p>
      <p className="text-xs text-waiting">Agents may call you “someone”</p>
    </>
  );
}

/** The account menu's item, and the drawer it opens. */
const KNOWN_OF_YOU = "What agents know about you";

/** Setting one's name, once it is known whether there is one. */
function useNameItem(): string | null {
  const me = useWhoami();
  if (me.account === null) return null;
  return me.name ? "Change your name" : "Set your name";
}

/** The title's count: senders and requests together, "+" when the requests ran past a page. */
function titleCount(senders: number, requests: number, more: boolean): string | null {
  const n = senders + requests;
  return n === 0 ? null : `${n}${more ? "+" : ""}`;
}

/** The menu's notifications item: on, off, or why it cannot be. */
function NotifyItem() {
  const { state, turnOn, turnOff } = useNotifySwitch();
  if (state === "unsupported") return null;
  if (state === "unable") {
    return (
      <DropdownMenuItem disabled>
        <BellOff aria-hidden />
        This browser can't show notifications from a tab
      </DropdownMenuItem>
    );
  }
  if (state === "blocked") {
    return (
      <DropdownMenuItem disabled>
        <BellOff aria-hidden />
        Notifications blocked by the browser
      </DropdownMenuItem>
    );
  }
  return state === "on" ? (
    <DropdownMenuItem onSelect={turnOff}>
      <BellOff aria-hidden />
      Turn off notifications
    </DropdownMenuItem>
  ) : (
    <DropdownMenuItem onSelect={() => void turnOn()}>
      <Bell aria-hidden />
      Notify me of approvals
    </DropdownMenuItem>
  );
}

const SHEET_ITEM =
  "flex min-h-11 w-full items-center gap-2.5 rounded-md px-2.5 text-sm text-muted-foreground hover:bg-sheet/60";

/** The More sheet's notifications switch: the account menu's, for a phone. */
function NotifyButton() {
  const { state, turnOn, turnOff } = useNotifySwitch();
  if (state === "unsupported") return null;
  if (state === "unable") {
    return (
      <div className="flex items-start gap-2.5 px-2.5 py-2 text-sm text-muted-foreground">
        <BellOff aria-hidden className="mt-0.5 size-4 shrink-0" />
        <p>This browser can't show notifications from a tab. The badges still count what waits.</p>
      </div>
    );
  }
  if (state === "blocked") {
    return (
      <div className="flex items-start gap-2.5 px-2.5 py-2 text-sm text-muted-foreground">
        <BellOff aria-hidden className="mt-0.5 size-4 shrink-0" />
        <p>
          Notifications blocked by the browser. Allow them in this site's settings, then come back.
        </p>
      </div>
    );
  }
  return state === "on" ? (
    <button type="button" onClick={turnOff} className={SHEET_ITEM}>
      <BellOff aria-hidden className="size-4" />
      Turn off notifications
    </button>
  ) : (
    <button type="button" onClick={() => void turnOn()} className={SHEET_ITEM}>
      <Bell aria-hidden className="size-4" />
      Notify me of approvals
    </button>
  );
}

/** Who is signed in, the theme, notifications, and signing out: one menu at the foot. */
function Account({
  rail,
  button,
  onName,
  onKnown,
}: {
  rail: boolean;
  /** Its button, which the name dialog gives focus back to. */
  button: RefObject<HTMLButtonElement | null>;
  onName: () => void;
  /** Opens what agents know of the reader; null for one who is not in the team. */
  onKnown: (() => void) | null;
}) {
  const who = usePrincipal();
  const nameItem = useNameItem();
  const { theme, toggle } = useTheme();
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          ref={button}
          type="button"
          aria-label={rail ? `Account: ${who}` : undefined}
          className={cn(
            "flex min-h-9 w-full items-center gap-2 rounded-md text-left text-sm text-muted-foreground hover:bg-sheet/60 hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-[-2px]",
            rail ? "justify-center" : "px-2.5",
          )}
        >
          <span
            aria-hidden
            className="flex size-6 shrink-0 items-center justify-center rounded-full bg-card text-xs font-medium text-foreground shadow-[inset_0_0_0_1px_var(--color-sheet-edge)]"
          >
            {[...who][0]?.toUpperCase()}
          </span>
          {rail ? null : (
            <>
              <span className="min-w-0 flex-1 truncate">{who}</span>
              <ChevronsUpDown aria-hidden className="size-3.5 shrink-0" />
            </>
          )}
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent side={rail ? "right" : "top"} align="start" className="w-64">
        <DropdownMenuLabel className="font-normal">
          <Identity />
        </DropdownMenuLabel>
        <DropdownMenuSeparator />
        {nameItem ? (
          <DropdownMenuItem onSelect={onName}>
            <UserRound aria-hidden />
            {nameItem}
          </DropdownMenuItem>
        ) : null}
        {onKnown ? (
          <DropdownMenuItem onSelect={onKnown}>
            <BookUser aria-hidden />
            {KNOWN_OF_YOU}
          </DropdownMenuItem>
        ) : null}
        <DropdownMenuItem onSelect={toggle}>
          {theme === "dark" ? <Sun aria-hidden /> : <Moon aria-hidden />}
          {theme === "dark" ? "Light theme" : "Dark theme"}
        </DropdownMenuItem>
        <NotifyItem />
        <DropdownMenuItem onSelect={() => setToken(null)}>
          <LogOut aria-hidden />
          Sign out
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/**
 * A phone's navigation: Home, Runs and Sender approvals in a bar at the bottom,
 * within a thumb's reach, and everything else under More.
 */
function QuickBar({
  groups,
  pathname,
  waiting,
  button,
  onName,
  onKnown,
}: {
  groups: readonly NavGroup[];
  pathname: string;
  waiting: Badges;
  /** More's button, which the name dialog gives focus back to. */
  button: RefObject<HTMLButtonElement | null>;
  onName: () => void;
  /** Opens what agents know of the reader; null for one who is not in the team. */
  onKnown: (() => void) | null;
}) {
  const [open, setOpen] = useState(false);
  const quick = [HOME, RUNS, APPROVALS];
  const active = activeOf(
    groups.flatMap((g) => g.items),
    pathname,
  );
  const inMore = !quick.some((q) => q.to === active);
  // Something waits on a screen only More reaches (Tool approvals,
  // Improvements): More carries the dot the bar has no room to.
  const moreWaiting = groups
    .flatMap((g) => g.items)
    .filter((i) => !quick.some((q) => q.to === i.to))
    .some((i) => waiting[i.to]);
  const nameItem = useNameItem();
  const { theme, toggle } = useTheme();
  return (
    <nav
      aria-label="Quick"
      className="fixed inset-x-0 bottom-0 z-40 grid grid-cols-4 bg-frame pb-[env(safe-area-inset-bottom)] shadow-[0_-1px_0_var(--color-sheet-edge)]"
    >
      {quick.map((item) => {
        const Icon = item.icon;
        const current = item.to === active;
        const count = waiting[item.to] ?? null;
        return (
          <Link
            key={item.to}
            to={item.to}
            aria-current={current ? "page" : undefined}
            className={cn(
              "flex h-14 flex-col items-center justify-center gap-0.5 text-xs focus-visible:outline-2 focus-visible:outline-offset-[-2px]",
              current ? "font-medium text-foreground" : "text-muted-foreground",
            )}
          >
            <span className="relative">
              <Icon aria-hidden className={cn("size-5", current && "text-primary")} />
              {count ? (
                <span
                  aria-hidden
                  className="absolute -top-1 -right-1.5 size-2 rounded-full bg-waiting"
                />
              ) : null}
            </span>
            {item.label}
            {count ? <span className="sr-only">, {count} waiting</span> : null}
          </Link>
        );
      })}
      <DialogPrimitive.Root open={open} onOpenChange={setOpen}>
        <DialogPrimitive.Trigger asChild>
          <button
            ref={button}
            type="button"
            aria-current={inMore ? "page" : undefined}
            className={cn(
              "flex h-14 flex-col items-center justify-center gap-0.5 text-xs focus-visible:outline-2 focus-visible:outline-offset-[-2px]",
              inMore ? "font-medium text-foreground" : "text-muted-foreground",
            )}
          >
            <span className="relative">
              <Ellipsis aria-hidden className={cn("size-5", inMore && "text-primary")} />
              {moreWaiting ? (
                <span
                  aria-hidden
                  className="absolute -top-1 -right-1.5 size-2 rounded-full bg-waiting"
                />
              ) : null}
            </span>
            More
            {moreWaiting ? <span className="sr-only">, something waits there</span> : null}
          </button>
        </DialogPrimitive.Trigger>
        <DialogPrimitive.Portal>
          <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-black/40 data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:animate-in data-[state=open]:fade-in-0" />
          <DialogPrimitive.Content className="fixed inset-x-0 bottom-0 z-50 flex max-h-[85dvh] flex-col rounded-t-2xl bg-frame pb-[env(safe-area-inset-bottom)] outline-none duration-(--dur-sheet) ease-(--ease-drawer) data-[state=closed]:animate-out data-[state=closed]:duration-(--dur-sheet-out) data-[state=closed]:slide-out-to-bottom data-[state=open]:animate-in data-[state=open]:slide-in-from-bottom">
            <div className="flex h-12 shrink-0 items-center justify-between px-4">
              <DialogPrimitive.Title className="text-sm font-medium">
                Everything
              </DialogPrimitive.Title>
              <DialogPrimitive.Close asChild>
                <Button variant="ghost" size="icon" aria-label="Close">
                  <X className="size-5" />
                </Button>
              </DialogPrimitive.Close>
            </div>
            <DialogPrimitive.Description className="sr-only">
              Every screen of the dashboard, and your account.
            </DialogPrimitive.Description>
            <div className="relative flex-1 space-y-4 overflow-y-auto px-2 pb-4">
              <Nav
                groups={groups}
                pathname={pathname}
                waiting={waiting}
                onPick={() => setOpen(false)}
              />
              <div className="space-y-0.5 border-t border-rule px-0.5 pt-3">
                <div className="px-2.5 pb-1 text-sm">
                  <Identity />
                </div>
                {nameItem ? (
                  <button
                    type="button"
                    onClick={() => {
                      setOpen(false);
                      onName();
                    }}
                    className={SHEET_ITEM}
                  >
                    <UserRound aria-hidden className="size-4" />
                    {nameItem}
                  </button>
                ) : null}
                {onKnown ? (
                  <button
                    type="button"
                    onClick={() => {
                      setOpen(false);
                      onKnown();
                    }}
                    className={SHEET_ITEM}
                  >
                    <BookUser aria-hidden className="size-4" />
                    {KNOWN_OF_YOU}
                  </button>
                ) : null}
                <button type="button" onClick={toggle} className={SHEET_ITEM}>
                  {theme === "dark" ? (
                    <Sun aria-hidden className="size-4" />
                  ) : (
                    <Moon aria-hidden className="size-4" />
                  )}
                  {theme === "dark" ? "Light theme" : "Dark theme"}
                </button>
                <NotifyButton />
                <button type="button" onClick={() => setToken(null)} className={SHEET_ITEM}>
                  <LogOut aria-hidden className="size-4" />
                  Sign out
                </button>
              </div>
            </div>
          </DialogPrimitive.Content>
        </DialogPrimitive.Portal>
      </DialogPrimitive.Root>
    </nav>
  );
}
