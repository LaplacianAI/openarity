-- Hand-overs: an agent's post that tags another agent of the team, routed
-- inside the brain from the stored post (20261231094300_handovers.sql).

-- A bot a platform delivered a message of this conversation through: it is
-- in the chat. Written on every delivery, a repeat included, so the bots of
-- a thread are known from the first message each was sent.
-- name: SeeSessionBot :exec
INSERT INTO session_bots (session_id, bot_id)
VALUES (sqlc.arg('session_id')::uuid, sqlc.arg('bot_id')::uuid)
ON CONFLICT (session_id, bot_id) DO UPDATE SET last_seen = now();

-- What a run that tags needs to decide each name, in one read: its
-- conversation and channel, the team's switch and limit, the chain it is in
-- (its root's, which every run of a tree shares), and whether it is the
-- conversation's own run (a top-level one) rather than a delegate.
-- name: HandoverContext :one
SELECT root.id AS root_id, root.session_id AS session_id, s.kind AS session_kind, s.provider_ref AS conversation,
       s.channel_id AS channel_id, ch.provider AS provider, r.team_id AS team_id,
       r.agent_id AS agent_id, r.agent_name AS agent_name,
       root.bot_id AS bot_id,
       (r.parent_run_id IS NULL)::bool AS top_level,
       coalesce(ts.handovers, true)::bool AS handovers,
       coalesce(ts.max_handovers, sqlc.arg('default_max')::integer)::integer AS max_handovers,
       root.chain_id AS chain_id, coalesce(root.chain_hop, 0)::integer AS chain_hop,
       c.max_handovers AS chain_max, c.stopped_at AS chain_stopped_at,
       coalesce(c.token_budget, root.token_budget, sqlc.arg('default_budget')::bigint)::bigint AS chain_budget
FROM runs r
JOIN runs root ON root.id = r.root_run_id
JOIN sessions s ON s.id = root.session_id
LEFT JOIN channels ch ON ch.id = s.channel_id
LEFT JOIN team_settings ts ON ts.team_id = r.team_id
LEFT JOIN chains c ON c.id = root.chain_id
WHERE r.id = sqlc.arg('run_id')::uuid;

-- The agent a name in hand_to is: one of the team's, by its name in any case.
-- name: HandoverAgent :one
SELECT id, name FROM agents
WHERE team_id = sqlc.arg('team_id')::uuid AND lower(name) = lower(sqlc.arg('name')::text);

-- The team's agents, for a name that is none of theirs as written but may be
-- one as an agent is shown it (names.AgentName).
-- name: HandoverAgentNames :many
SELECT id, name FROM agents WHERE team_id = sqlc.arg('team_id')::uuid;

-- The bot an agent answers through in a channel, and whether a platform has
-- delivered this conversation's messages through it. No row: the agent has
-- no bot in this channel.
-- name: HandoverAgentBot :one
SELECT b.id, b.name, b.bot_ref, b.trigger_word,
       EXISTS (SELECT 1 FROM session_bots sb WHERE sb.session_id = sqlc.arg('session_id')::uuid AND sb.bot_id = b.id)::bool AS in_chat
FROM bots b
WHERE b.channel_id = sqlc.arg('channel_id')::uuid AND b.agent_id = sqlc.arg('agent_id')::uuid;

-- The agents that could take work in a conversation, but the one asking:
-- all the team's, or with_bot those with a bot on the channel. seen is
-- whether the platform has delivered this conversation's messages through
-- that bot; those come first, then by name. total is how many there are,
-- past max_rows too.
-- name: HandoverCandidates :many
SELECT a.id, a.name, a.description,
       EXISTS (SELECT 1 FROM session_bots sb WHERE sb.session_id = sqlc.arg('session_id')::uuid AND sb.bot_id = b.id)::bool AS seen,
       (count(*) OVER ())::bigint AS total
FROM agents a
LEFT JOIN bots b ON b.channel_id = sqlc.arg('channel_id')::uuid AND b.agent_id = a.id
WHERE a.team_id = sqlc.arg('team_id')::uuid AND a.id <> sqlc.arg('asking')::uuid
  AND (b.id IS NOT NULL OR NOT sqlc.arg('with_bot')::bool)
ORDER BY seen DESC, lower(a.name), a.id
LIMIT sqlc.arg('max_rows');

-- The ids of the same agents, all of them, for a search to be kept to.
-- name: HandoverCandidateIDs :many
SELECT a.id FROM agents a
WHERE a.team_id = sqlc.arg('team_id')::uuid AND a.id <> sqlc.arg('asking')::uuid
  AND (NOT sqlc.arg('with_bot')::bool
       OR EXISTS (SELECT 1 FROM bots b WHERE b.channel_id = sqlc.arg('channel_id')::uuid AND b.agent_id = a.id))
ORDER BY a.id;

-- A chain for a tree that hands over for the first time: begun by its root,
-- with the team's limit and the root's budget as they are now. The root
-- takes hop 0. Called with the conversation held (LockRunSession), so a
-- tree that hands over twice at once makes one chain; a root that has one
-- already is no row.
-- name: StartChain :one
WITH made AS (
    INSERT INTO chains (id, team_id, session_id, started_by_run, max_handovers, token_budget)
    VALUES (sqlc.arg('id')::uuid, sqlc.arg('team_id')::uuid, sqlc.arg('session_id')::uuid,
            sqlc.arg('root_id')::uuid, sqlc.arg('max_handovers')::integer, sqlc.arg('token_budget')::integer)
    RETURNING id
)
UPDATE runs SET chain_id = (SELECT id FROM made), chain_hop = 0
WHERE runs.id = sqlc.arg('root_id')::uuid AND runs.chain_id IS NULL
RETURNING chain_id;

-- That the chat was told the chain reached its limit: once a chain, whoever
-- was refused, so a second post past it says nothing more. 0: said already.
-- name: MarkLimitSaid :execrows
UPDATE chains SET limit_said_at = now() WHERE id = sqlc.arg('id')::uuid AND limit_said_at IS NULL;

-- How many hand-overs a chain has made, refused ones apart, which its limit
-- counts, and the lowest hop none of them holds, which the next takes. A
-- hand-over refused (a stop, a spent budget, a delivery that kept failing)
-- took no turn in the chain, so it gives its place back, wherever it was:
-- the limit is of hand-overs that were taken up, and no two of them share a
-- hop (handovers_chain_hop_key). With every hop to the chain's own limit
-- taken, the next is one past it, which the limit refuses before it is
-- written.
-- name: ChainHandovers :one
SELECT count(*)::integer AS made,
       (SELECT min(g.hop) FROM chains c, generate_series(1, c.max_handovers + 1) AS g(hop)
        WHERE c.id = sqlc.arg('chain_id')::uuid
          AND NOT EXISTS (SELECT 1 FROM handovers t WHERE t.chain_id = c.id
                                                     AND t.state <> 'refused' AND t.hop = g.hop))::integer AS next_hop
FROM handovers
WHERE chain_id = sqlc.arg('chain_id')::uuid AND state <> 'refused';

-- What a chain has spent so far: every run in it, delegates included,
-- counted as a run's budget counts (run_spent).
-- name: ChainSpent :one
SELECT coalesce(sum(run_spent(d.input_tokens, d.cached_input_tokens, d.output_tokens)), 0)::bigint
FROM runs top
JOIN runs d ON d.root_run_id = top.id
WHERE top.chain_id = sqlc.arg('chain_id')::uuid AND top.parent_run_id IS NULL;

-- A hand-over, pending: the gateway's job delivers it. One post hands each
-- agent over once, so a reply written again is one hand-over.
-- name: InsertHandover :execrows
INSERT INTO handovers (id, chain_id, team_id, session_id, from_run_id, event_seq, from_agent,
                       to_agent_id, to_bot_id, hop, text)
VALUES (sqlc.arg('id')::uuid, sqlc.arg('chain_id')::uuid, sqlc.arg('team_id')::uuid,
        sqlc.arg('session_id')::uuid, sqlc.arg('from_run_id')::uuid, sqlc.arg('event_seq')::integer,
        sqlc.arg('from_agent')::text, sqlc.arg('to_agent_id')::uuid, sqlc.narg('to_bot_id')::uuid,
        sqlc.arg('hop')::integer, sqlc.arg('text')::text)
ON CONFLICT (from_run_id, event_seq, to_agent_id) DO NOTHING;

-- The hand-over a post already made to an agent: a reply written again is
-- told what became of it, never decided again.
-- name: HandoverOfPost :one
SELECT id, hop, state, reason FROM handovers
WHERE from_run_id = sqlc.arg('from_run_id')::uuid AND event_seq = sqlc.arg('event_seq')::integer
  AND to_agent_id = sqlc.arg('to_agent_id')::uuid;

-- The next pending hand-over: the one tried least, then the oldest, taken by
-- one worker at a time. One that keeps failing sinks behind the rest.
-- name: ClaimPendingHandover :one
SELECT * FROM handovers
WHERE state = 'pending'
  -- skip: the ones this drain saw fail; none is an empty list, never NULL.
  AND id <> ALL(coalesce(sqlc.arg('skip')::uuid[], '{}'))
ORDER BY attempts, created_at, id
LIMIT 1
FOR UPDATE SKIP LOCKED;

-- A delivery that failed, counted in a transaction of its own once the
-- failed one rolled back: how many it has now. No row: settled meanwhile.
-- name: BumpHandoverAttempts :one
UPDATE handovers SET attempts = attempts + 1
WHERE id = sqlc.arg('id')::uuid AND state = 'pending'
RETURNING attempts;

-- What became of a hand-over: started, steered, woken, or refused with why.
-- name: SettleHandover :execrows
UPDATE handovers SET state = sqlc.arg('state')::text, run_id = sqlc.narg('run_id')::uuid,
                     reason = sqlc.narg('reason')::text, done_at = now()
WHERE id = sqlc.arg('id')::uuid AND state = 'pending';

-- What a run at work was handed and never read is the next run's, which begins
-- with it (startFollowUp). unread is when each steer it left was written: a
-- hand-over's is in the transaction that settles it, so at its done_at.
-- name: PassHandoversOn :exec
UPDATE handovers SET run_id = sqlc.arg('to_run')::uuid
WHERE run_id = sqlc.arg('from_run')::uuid AND done_at = ANY (sqlc.arg('unread')::timestamptz[]);

-- A run a hand-over starts: the handed agent's, in the conversation, through
-- its bot (null where replies carry the agent), in the chain one hop on, its
-- budget what the chain has left. The tagging run's person is its person,
-- and it answers where the tagging run's tree answers: on the channel, or
-- on the conversation's stream alone. The computer that run works is its to
-- work as well.
-- name: CreateHandoverRun :one
INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, user_id, input,
                  token_budget, hub, builder, reply_to_channel, transcript, bot_id, chain_id, chain_hop, device_id)
SELECT sqlc.arg('id')::uuid, s.team_id, s.id, sqlc.arg('id')::uuid, a.id, a.name, from_run.user_id,
       sqlc.arg('input')::text, sqlc.arg('token_budget')::bigint, false, false,
       coalesce(from_root.reply_to_channel, false),
       agent_transcript(s.id, a.id, false, false, from_run.user_id),
       sqlc.narg('bot_id')::uuid, sqlc.arg('chain_id')::uuid, sqlc.arg('hop')::integer, from_run.device_id
FROM sessions s
JOIN agents a ON a.id = sqlc.arg('agent_id')::uuid AND a.team_id = s.team_id
LEFT JOIN runs from_run ON from_run.id = sqlc.narg('from_run_id')::uuid
LEFT JOIN runs from_root ON from_root.id = from_run.root_run_id
WHERE s.id = sqlc.arg('session_id')::uuid
RETURNING *;

-- A chain stopped by a person: nothing more is handed on in it, and the
-- caller cancels what still runs. Stopped once; a second stop changes
-- nothing.
-- name: StopChain :one
UPDATE chains SET stopped_at = now(), stopped_by = sqlc.narg('by')::uuid
WHERE id = sqlc.arg('id')::uuid AND stopped_at IS NULL
RETURNING *;

-- The top-level runs of a chain still at work, for a stop to cancel.
-- name: ChainLiveRuns :many
SELECT id FROM runs
WHERE chain_id = sqlc.arg('chain_id')::uuid AND parent_run_id IS NULL
  AND status IN ('queued', 'running', 'waiting')
  -- One a stop of this chain asked already is winding down: a stop sent
  -- again asks only the rest. Before any stop, a run asked by a cancel of
  -- its own is still the chain's at work.
  AND (cancel_requested_at IS NULL
       OR EXISTS (SELECT 1 FROM chains c WHERE c.id = runs.chain_id AND c.stopped_at IS NULL))
-- Newest first: the stop's line goes as the run the chain is at, as
-- ChainLastRun's does.
ORDER BY created_at DESC, id;

-- A chain's pending hand-overs, refused when it is stopped. One a delivery
-- holds is skipped, not waited for: that delivery holds the conversation
-- next, once the stop commits, and finds the chain stopped.
-- name: RefuseChainHandovers :execrows
UPDATE handovers SET state = 'refused', reason = sqlc.arg('reason')::text, done_at = now()
WHERE id IN (SELECT p.id FROM handovers p
             WHERE p.chain_id = sqlc.arg('chain_id')::uuid AND p.state = 'pending'
             FOR UPDATE SKIP LOCKED);

-- How many hand-overs a chain still has to deliver, those being delivered
-- now included: a chain with one is still at work.
-- name: ChainPending :one
SELECT count(*)::integer FROM handovers
WHERE chain_id = sqlc.arg('chain_id')::uuid AND state = 'pending';

-- The chain a conversation has at work: its newest one with a run still
-- going or a hand-over still to deliver, for its chain line and a Stop in
-- the chat. A stopped chain counts while a run of it was never asked to
-- stop (a stop whose cancels failed part way): a stop sent again finishes
-- what the first began. Given that stop's message, it is the chain whoever
-- answers it on this delivery took it for (RecordTaken), and no other: one
-- begun since is newer, and not what the stop was for.
-- name: ActiveSessionChain :one
SELECT c.* FROM chains c
WHERE c.session_id = sqlc.arg('session_id')::uuid
  AND (sqlc.narg('taken')::uuid IS NULL OR EXISTS (
        SELECT 1 FROM message_asks a JOIN runs r ON r.id = a.consumed_by
        WHERE a.message_id = sqlc.narg('taken')::uuid AND r.chain_id = c.id
          AND a.transcript = agent_transcript(sqlc.arg('session_id')::uuid, sqlc.narg('agent_id')::uuid,
                                              false, sqlc.arg('builder')::bool,
                                              (SELECT m.user_id FROM messages m WHERE m.id = a.message_id))))
  AND ((c.stopped_at IS NULL
        AND (EXISTS (SELECT 1 FROM runs r WHERE r.chain_id = c.id AND r.parent_run_id IS NULL
                                            AND r.status IN ('queued', 'running', 'waiting'))
             OR EXISTS (SELECT 1 FROM handovers h WHERE h.chain_id = c.id AND h.state = 'pending')))
       OR (c.stopped_at IS NOT NULL
           AND EXISTS (SELECT 1 FROM runs r WHERE r.chain_id = c.id AND r.parent_run_id IS NULL
                                              AND r.status IN ('queued', 'running', 'waiting')
                                              AND r.cancel_requested_at IS NULL)))
ORDER BY c.created_at DESC
LIMIT 1;

-- A chain as the API shows it: its limit, budget and stop, what it has spent,
-- and the agents it went through in the order they began: a refused
-- hand-over's hop is given back, so a later run may hold a lower hop.
-- name: GetChainView :one
SELECT c.id, c.max_handovers, c.token_budget, c.stopped_at, c.stopped_by, c.created_at,
       (SELECT coalesce(sum(run_spent(d.input_tokens, d.cached_input_tokens, d.output_tokens)), 0)
        FROM runs top JOIN runs d ON d.root_run_id = top.id
        WHERE top.chain_id = c.id AND top.parent_run_id IS NULL)::bigint AS spent,
       (SELECT coalesce(array_agg(r.agent_name ORDER BY r.created_at, r.chain_hop), '{}')
        FROM runs r WHERE r.chain_id = c.id AND r.parent_run_id IS NULL)::text[] AS path
FROM chains c
WHERE c.id = sqlc.arg('id')::uuid;

-- A conversation's newest chains, and any older one still at work, as its
-- reader sees them, newest first: each with what it
-- has spent, the agents it went through (as GetChainView has both), its
-- newest run, by which a stop names it, whether anything of it is still
-- going, and whether a person has something left to stop: false once a
-- stopped chain's runs were all asked, which is a chain winding down. A
-- hand-over the stop skipped, as a delivery holds it, is not theirs to stop
-- again: the delivery finds the chain stopped and refuses it.
-- name: ListSessionChains :many
WITH picked AS (
    (SELECT n.id FROM chains n WHERE n.session_id = sqlc.arg('session_id')::uuid
     ORDER BY n.created_at DESC, n.id LIMIT sqlc.arg('newest')::integer)
    UNION
    SELECT r.chain_id FROM runs r
    WHERE r.session_id = sqlc.arg('session_id')::uuid AND r.chain_id IS NOT NULL
      AND r.parent_run_id IS NULL AND r.status IN ('queued', 'running', 'waiting')
    UNION
    SELECT h.chain_id FROM handovers h
    WHERE h.session_id = sqlc.arg('session_id')::uuid AND h.state = 'pending'
)
SELECT c.id, c.max_handovers, c.token_budget, c.stopped_at, c.stopped_by,
       (SELECT coalesce(sum(run_spent(d.input_tokens, d.cached_input_tokens, d.output_tokens)), 0)
        FROM runs top JOIN runs d ON d.root_run_id = top.id
        WHERE top.chain_id = c.id AND top.parent_run_id IS NULL)::bigint AS spent,
       (SELECT coalesce(array_agg(r.agent_name ORDER BY r.created_at, r.chain_hop), '{}')
        FROM runs r WHERE r.chain_id = c.id AND r.parent_run_id IS NULL)::text[] AS path,
       newest.id AS newest_run_id,
       (live.going OR live.pending)::bool AS at_work,
       (live.unasked OR (c.stopped_at IS NULL AND (live.going OR live.pending)))::bool AS stoppable
FROM picked
JOIN chains c ON c.id = picked.id
LEFT JOIN runs newest ON newest.id = (
    SELECT r.id FROM runs r WHERE r.chain_id = c.id AND r.parent_run_id IS NULL
    ORDER BY r.created_at DESC, r.id LIMIT 1)
CROSS JOIN LATERAL (
    SELECT EXISTS (SELECT 1 FROM runs r WHERE r.chain_id = c.id AND r.parent_run_id IS NULL
                                          AND r.status IN ('queued', 'running', 'waiting')) AS going,
           EXISTS (SELECT 1 FROM runs r WHERE r.chain_id = c.id AND r.parent_run_id IS NULL
                                          AND r.status IN ('queued', 'running', 'waiting')
                                          AND r.cancel_requested_at IS NULL) AS unasked,
           EXISTS (SELECT 1 FROM handovers h WHERE h.chain_id = c.id AND h.state = 'pending') AS pending
) live
ORDER BY c.created_at DESC, c.id;

-- The hand-overs of some chains, oldest first, each with the agent it went
-- to by the name it goes by now, and how the run it started or joined stands.
-- name: ListChainHandovers :many
SELECT h.id, h.chain_id, h.from_run_id, h.from_agent, a.name AS to_agent, h.hop, h.state, h.reason,
       h.run_id, r.status AS run_status
FROM handovers h
JOIN agents a ON a.id = h.to_agent_id
LEFT JOIN runs r ON r.id = h.run_id
WHERE h.chain_id = ANY(sqlc.arg('chain_ids')::uuid[])
ORDER BY h.created_at, h.hop, h.id;

-- Who handed a run over: the hand-over that started it, if one did.
-- name: HandoverOfRun :one
SELECT h.id, h.from_run_id, h.from_agent, h.event_seq, h.hop FROM handovers h
WHERE h.run_id = sqlc.arg('run_id')::uuid AND h.state = 'started';

-- The accounts on this channel whose name may be read as name: the same in
-- any case, spaces and the characters that show as nothing left out. The
-- caller compares them as they are shown (names.ReadName).
-- name: PeopleNamed :many
SELECT cs.sender_ref, u.name FROM channel_senders cs
JOIN users u ON u.id = cs.user_id
WHERE cs.channel_id = sqlc.arg('channel_id')::uuid 
  AND lower(regexp_replace(u.name, sqlc.arg('unread')::text, '', 'g')) = lower(regexp_replace(sqlc.arg('name')::text, sqlc.arg('unread')::text, '', 'g'))
LIMIT 50;

-- The brain's one line about a chain, posted to its chat as the run it is
-- about: once per run and line, so a stop asked twice says it once. A
-- dashboard run, a custom channel with no reply URL, or a run answering no
-- channel is sent nothing; its stream says it.
-- name: InsertChainLine :execrows
INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text)
SELECT r.team_id, r.id, r.session_id, s.channel_id, 'chain', sqlc.arg('text')::text
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN channels ch ON ch.id = s.channel_id
WHERE r.id = sqlc.arg('run_id')::uuid AND r.reply_to_channel
  AND (ch.provider <> 'custom' OR ch.reply_url IS NOT NULL)
  AND NOT EXISTS (SELECT 1 FROM replies x WHERE x.run_id = r.id AND x.kind = 'chain' AND x.text = sqlc.arg('text')::text);

-- Whether ref, a message's author, is one of this channel's bots: their own
-- posts come back through every other bot's hook (Slack sends a thread's
-- event to each app in it), and are dropped before they are stored.
-- name: IsChannelBot :one
SELECT EXISTS (SELECT 1 FROM bots WHERE channel_id = sqlc.arg('channel_id')::uuid AND bot_ref = sqlc.arg('ref')::text)::bool;

-- The chain a run is in: its root's, which every run of the tree shares.
-- name: RunChain :one
SELECT root.chain_id FROM runs r JOIN runs root ON root.id = r.root_run_id
WHERE r.id = sqlc.arg('run_id')::uuid;

-- The name a person goes by, for the chat line saying they stopped a chain:
-- the one the stop gives, else their account's, by the rule for who wrote a
-- message, so never an email, a number or an id. Empty: none.
-- name: StopperName :one
SELECT speaker_name(sqlc.arg('given')::text, name, issuer, subject)::text FROM users WHERE id = sqlc.arg('id')::uuid;

-- The newest top-level run of a chain, for its stop line when none is at
-- work (a stop that refused only what was still to be handed over).
-- name: ChainLastRun :one
SELECT id FROM runs WHERE chain_id = sqlc.arg('chain_id')::uuid AND parent_run_id IS NULL
ORDER BY created_at DESC, id LIMIT 1;

-- name: GetChain :one
SELECT * FROM chains WHERE id = sqlc.arg('id')::uuid;

-- Whether another agent's post was handed to a run while it was at work: its
-- words are in what the run reads, beside its person's.
-- name: RunWasHandedTo :one
SELECT EXISTS (SELECT 1 FROM handovers WHERE run_id = sqlc.arg('run_id')::uuid)::bool;
