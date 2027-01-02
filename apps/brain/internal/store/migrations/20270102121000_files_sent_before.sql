-- The files of tools that were sent to their chat before sent_at was kept:
-- by a reply on a channel, and by the run's event on the dashboard, which has
-- no reply. Apart from the migration that adds the column, so its lock on
-- attachments is not held while they are found.

-- +goose Up
UPDATE attachments a SET sent_at = sent.at
FROM (
    SELECT id, min(at) AS at FROM (
        SELECT r.attachment_id AS id, r.created_at AS at FROM replies r WHERE r.attachment_id IS NOT NULL
      UNION ALL
        SELECT f.id, e.created_at FROM run_events e
        JOIN attachments f ON f.id::text = e.payload -> 'file' ->> 'id' AND f.run_id IS NOT NULL
        WHERE e.kind = 'file_sent'
    ) every GROUP BY id
) sent
WHERE sent.id = a.id AND a.message_id IS NULL AND a.sent_at IS NULL;

-- +goose Down
SELECT 1; -- The column goes with the migration that added it.
