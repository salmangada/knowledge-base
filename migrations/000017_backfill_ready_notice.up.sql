-- A ready document whose latest summary step failed shows a notice (the rule
-- CompleteIngest applies from now on), also for documents finished before it.
UPDATE documents d
SET error_message = 'Summary failed: ' || LEFT(COALESCE(NULLIF(TRIM(s.err), ''), 'unknown error'), 200)
    || ' Search and chat work without it; use Summarize again to retry.'
FROM (
    SELECT DISTINCT ON (doc.id) doc.id, t.step->>'status' AS status, t.step->>'error' AS err
    FROM documents doc, jsonb_array_elements(doc.ingest_trace) WITH ORDINALITY AS t(step, pos)
    WHERE doc.status = 'ready' AND doc.error_message = '' AND doc.deleted_at IS NULL
      AND t.step->>'stage' = 'summarize'
    ORDER BY doc.id, t.pos DESC
) s
WHERE d.id = s.id AND s.status = 'failed';
