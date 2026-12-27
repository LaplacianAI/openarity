# Running the reaper on a schedule

Deleting a team, a channel or a person removes their rows. It cannot remove the
attachment bytes in the object store or the secrets in the vault, because
Postgres has no transaction that spans them. Each deletion records what it owes
instead — a tombstone written by a trigger, in the same transaction that
removed the row — and `brain reap` completes it.

A deployment that never runs it never erases anything outside Postgres. This
file is how to make sure something does.

## Two ways, and the default is the first

| | What runs | Owns the clock |
| --- | --- | --- |
| `brain worker` | a long-lived process, in every compose target and the k8s manifests | itself |
| `brain reap` | one sweep, then exits | your `cron`, systemd timer, or a Kubernetes `CronJob` |

`brain worker` is what the deployment files here run. It sweeps every fifteen
minutes, and **replays the ticks it missed while it was down** rather than
skipping them — the one thing a `CronJob` cannot do, because
`startingDeadlineSeconds` can only skip.

`brain reap` stays a standalone command that needs none of that. Erasure is a
legal obligation, so it should not be reachable only through the durable
runtime: if the worker is misconfigured or the library disappoints, the command
still works, by hand or from cron. Both run the same `reaper.SweepAll`, so the
fallback cannot drift from the thing it backs up.

```sh
docker compose -f docker-compose.yml run --rm --no-deps brain reap
```

`--no-deps` is not optional on a schedule: the `brain` service depends on
`migrate` completing, so without it every sweep re-runs migrations.

## What the worker actually does

It hosts **jobs**. A job registers its workflows before the durable runtime
launches — DBOS builds its registries in memory and reads them at `Launch` —
and returns the schedules it wants installed after, because installing one
needs a running scheduler. The reaper is the first job; agent runs will be the
second.

Three behaviours worth knowing before operating it:

- **It sweeps once at startup.** That proves every dependency the reaper needs
  — the secret store can delete, the object store exists — before the process
  calls itself healthy. It also means a fresh deployment does not sit idle for
  a full interval, since a schedule installed for the first time has no missed
  ticks to backfill.
- **An overdue erasure does not stop it starting.** Refusing would deadlock the
  only thing that can clear the backlog: the alarm would block its own cure. It
  logs at `ERROR` naming the oldest outstanding item and carries on.
- **Two replicas are safe and unnecessary.** The sweep claims with `FOR UPDATE
  SKIP LOCKED`, so a second divides the backlog rather than duplicating it, and
  no leader election is involved. There is nothing here to scale for.

## The interval

Fifteen minutes, as a constant in `internal/reaper/job.go` rather than
configuration — the same treatment `MaxAttachment` gets, with a test that
parses it. It is sized against the twenty-four hours at which an erasure is
called overdue: ninety-six attempts before the alarm. Not against load, because
an empty sweep is two queries per effect.

The cron expression carries **six fields**, not the familiar five. DBOS builds
its parser with seconds enabled, so `*/15 * * * *` is refused outright:

```text
"*/15 * * * *"     REJECTED: expected exactly 6 fields, found 5
"0 */15 * * * *"   ok, next two: 03:15:00  03:30:00
```

A test parses the constant with the same parser DBOS builds, so a well-meaning
"fix" to the five-field form fails in CI rather than at worker start.

## The second job, and what a tick costs

The worker's second job drains the graph outbox: every change to an agent, an
MCP server, a tool or a skill leaves a row there, and the drain copies it into
FalkorDB. It runs once a minute, and only when an embedding model is set.

Once a minute rather than more often, because a tick is not free. DBOS keeps a
row for every workflow it runs and another for every step, and nothing in the
library deletes them outside its hosted Conductor. Measured with a throwaway
schedule ticking once a second:

```text
98 ticks    98 rows in dbos.workflow_status      394 bytes each
            98 rows in dbos.operation_outputs    168 bytes each
```

About 560 bytes of row data a tick before indexes. At ten seconds that is
8,640 ticks a day for a job whose real state is already the outbox; at a
minute it is 1,440, and the reaper's fifteen minutes is 96. The library never
removes them, so the worker does: see [Retention](#retention).

Two ways this job differs from the reaper, both on purpose:

- **It does not replay missed ticks.** A drain takes whatever is in the outbox,
  so a missed tick has no work of its own, and replaying an hour of them after
  a restart would start sixty workflows of which fifty-nine find nothing.
- **Only one drain runs at a time, across every worker.** Deletes commute, so
  two reapers are a division of labour. Graph writes do not: two drains can
  finish with the graph behind and the outbox empty. A Postgres advisory lock
  makes the second one skip its turn, which is why a second worker replica is
  safe and adds no throughput here.

`brain graph rebuild` takes the same lock and waits for it, so it is safe to
run beside a worker.

## People's schedules

A schedule a person makes ("every weekday at 9, summarise the repo") is a row
in the brain's own `schedules` table, not a DBOS schedule. DBOS holds every
schedule it runs in each worker's memory and re-reads all of them every 30
seconds, and its backfill replays every missed time: right for the brain's
handful of sweeps, not for one row per person's schedule.

One DBOS tick a minute, `openarity.triggers.tick`, reads that table instead:

- It counts the schedules due through an index on `next_fire_at`, and hands
  out one batch per hundred, at most eight, onto the `openarity-triggers`
  queue (two at a time per worker). Its cost follows what is due, not how many
  schedules exist.
- Each batch claims due rows one at a time with `FOR UPDATE SKIP LOCKED`, so
  every worker fires and no two fire one schedule. A fire is a row keyed on
  the schedule and the time it was due, written before its run: a time fires
  once, whatever retries or restarts.
- A batch's id is the tick's minute and its place, so a tick run again starts
  nothing twice. It does not backfill: a fire missed while every worker was
  down runs late, within half its period, or once as a catch-up for all of
  them.
- A fire starts an ordinary run on `openarity-runs`. A rush at 09:00 delays
  when the runs start, never whether they fire.

The same tick counts the watched pages and feeds that are due and hands out
one batch per fifty, at most eight, onto the `openarity-watch` queue (two at a
time per worker). A batch fetches each address once however many watchers
share it, one host at a time and eight hosts at once, and leaves a host that
answered 429 or 503 alone for as long as it asked (five minutes if it did not
say, six hours at most). An address that cannot be read is tried again after
1, 5, 15 and then 60 minutes; one failing for a day pauses its watchers. The
worker logs `A watched address could not be read` for each failure and `A
watcher paused` when one stops.

A webhook watcher is called at `/hooks/watchers/<hook>` on the webhook
listener, so its URL is on `WEBHOOK_PUBLIC_URL`; with none set, the brain
shows no URL. Its signing secret is kept in OpenBao at
`teams/<team>/watchers/<id>`, a path `policy-brain.hcl` grants from this
release: a server set up before it needs the policy written again (`make
bao-policy`, which the staging deploy does by itself). A delivery that cannot
start a run yet is held, and the same tick gives what is held to a run once
the watcher's cooldown passes; the worker logs `Held deliveries were not
released` when that fails.

An hourly sweep, `openarity.triggers.sweep`, lapses proposals nobody confirmed,
keeps each schedule's newest 200 fires and each watcher's newest 200 checks,
deletes the addresses no watcher watches any more, and forgets webhook
deliveries a day old that are not held.

A fire that fails with an error, rather than a refusal, waits a minute and is
tried again for the time it was due, so one broken schedule never holds up
the rest of a batch. The worker logs `A schedule could not fire` each time.
An error of the schedule's own counts as a failed run, and five in a row
pause it as `failing`. The database's passing trouble (a lost connection, a
deadlock, a lock or statement timeout, the server short of resources) is
retried without counting, until one schedule has been stuck on it for an
hour; then its retries count too, so it pauses rather than retry silently.

A schedule's rule is read in its zone, on the wall clock. When the clocks go
back, a time that names its hour (01:30 each day) fires once, though the wall
reads it twice; a rule over every hour fires in each real hour. When they go
forward, a time in the hour that is skipped (02:30 in New York on 8 March
2026) does not happen that day: nothing fires and nothing is recorded as
missed, and the next day fires as usual.

A schedule runs as its maker, so only its maker changes what it does or runs
it now; whoever holds `schedule:manage` sees, pauses, resumes, deletes and
takes over everyone's. A schedule whose agent is deleted records
`skipped_target` and pauses as `no_agent` until another agent is chosen.
Upgrading past `20261231096300` gives each schedule and watcher the hub ran
to its team's hub agent; in a team that chose none, the active ones pause the
same way. Stop the old processes before migrating: see
[Upgrading across 20261231096300](README.md#upgrading-across-20261231096300).
A run cancelled, by a person or the API, is recorded as `cancelled`: not a
failure, and not news.

## Retention

Once a day, at 03:40, `openarity.retention` deletes DBOS's record of
background work that finished more than seven days ago: every scheduled
sweep's ticks, whatever job registered them, and the fire batches. A run's
own workflow is kept; the `runs` table is its record, and pruning those is a
separate decision. Up to 20,000 are deleted a day, 500 at a time.

## If you would rather the platform owned the clock

Delete `k8s/worker.yaml`, run `brain reap` from a `CronJob`, and change four
defaults:

- **`backoffLimit: 0`.** The default is 6. `reap` exits non-zero when an
  erasure has been outstanding for a day, which no retry can fix — and the
  claim leases for five minutes, so a retry inside that window claims nothing.
  The next schedule is the retry.
- **`concurrencyPolicy: Forbid`.** Overlap is safe; this stops runs piling up
  when the object store is hanging.
- **`startingDeadlineSeconds`.** Unset, a controller outage past 100 missed
  schedules stops the `CronJob` scheduling permanently.
- **`failedJobsHistoryLimit`** above its default of 1, so a failure is still
  readable the next morning.

You lose backfill and gain a failed Job, which is a louder signal than a log
line. That is the real trade between the two routes.

Either way, migrations stay in the brain Deployment's init container. Two
things owning the schema means a rollback can leave a schedule or a worker
running against a version the server no longer expects.

## The alarm

The age of the oldest tombstone, never the count. Nine hundred a minute old is
a busy delete; one a day old is a sweep failing every run.

How that surfaces depends on which route you took:

```text
brain reap    non-zero exit, and a failed Job if a CronJob ran it
brain worker  an ERROR log naming the oldest item, and the restart count
```

The worker's signal is weaker, and closing that gap means giving it a `/readyz`
that goes unhealthy on an overdue backlog. Not built yet.

## Why DBOS, and not Temporal

The full comparison with its measurements is `Tech Design/HLD-V1/Background-Work.md`
in the ideation repository. The short version, measured on one machine:

```text
                      binary cost    extra process    extra database
DBOS                    +1.88 MB          none             none
Temporal               +18.26 MB      4 services         2 databases
```

```text
temporal server start-dev   idle 110.0 MB   peak 258.4 MB
DBOS (whole application)    idle  12.5 MB   peak  25.6 MB
```

Temporal is a good engine whose floor is too high for a deployment we want to
keep possible: authentik alone is 1,122 MB across three containers, and Airbyte
— which ships Temporal built in — asks for 8 GB minimum. DBOS is a library. It
runs inside the process that already exists, against the Postgres that already
exists, and adds eleven tables in a schema of its own.

That last point is worth stating plainly: **`brain migrate up` is no longer the
only thing that changes the database.** DBOS creates and migrates its own
schema at `Launch`.

Held against it, and recorded rather than buried: the Go SDK is v1.2.0, the
project is backed by one vendor, and no project in the survey uses it yet —
Airbyte and AutoKitteh ship Temporal, while Grafana, Gitea, Mattermost and
Sourcegraph hand-roll a periodic runner. If it disappoints, the fallback is
`brain reap` from a `CronJob`, which is why that path is kept working.

## The tombstones are an outbox, not a queue

Worth stating, because it decides what can be built on top.

A broker's row means "this happened, whoever cares should look." A queue's row
means "run this job with these arguments." A tombstone means "Postgres has
already committed a change another system has not caught up to yet."

`deleted_objects` holds an object key, a team id, a timestamp and an attempt
count. No payload, no job type, no dead-letter table, no routing — the row *is*
the instruction, and it has exactly one consumer forever. That is what makes
deletes commute, `SKIP LOCKED` safe without a leader, and a replay free.

So an agent runtime cannot be built on it. When one arrives it becomes a second
job on this worker, with its own durable workflow, and two requirements that
are already knowable: it must enqueue inside the transaction that writes the
message, and a crash mid-run must not re-pay the tokens.
