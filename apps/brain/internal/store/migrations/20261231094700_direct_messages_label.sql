-- +goose Up
-- Takes the "Your" off the label of a schedule or watcher answering in a
-- direct conversation: it is saved as its maker picked it and shown to
-- everyone, so it read as each viewer's own. New ones save "Direct messages".
-- Left alone: a label cut short inside those words, and one an older brain
-- saves while this rolls out.
SET LOCAL lock_timeout = '3s';
UPDATE schedules SET target_label = regexp_replace(target_label, ' · Your direct messages$', ' · Direct messages')
WHERE target IN ('chat', 'direct') AND target_label LIKE '% · Your direct messages';
UPDATE watchers SET target_label = regexp_replace(target_label, ' · Your direct messages$', ' · Direct messages')
WHERE target IN ('chat', 'direct') AND target_label LIKE '% · Your direct messages';

-- +goose Down
-- "Your" is five characters more with its space, and a label holds 200: one
-- without the room keeps "Direct messages".
SET LOCAL lock_timeout = '3s';
UPDATE schedules SET target_label = regexp_replace(target_label, ' · Direct messages$', ' · Your direct messages')
WHERE target IN ('chat', 'direct') AND target_label LIKE '% · Direct messages' AND length(target_label) <= 195;
UPDATE watchers SET target_label = regexp_replace(target_label, ' · Direct messages$', ' · Your direct messages')
WHERE target IN ('chat', 'direct') AND target_label LIKE '% · Direct messages' AND length(target_label) <= 195;
