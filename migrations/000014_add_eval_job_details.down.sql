ALTER TABLE eval_jobs
    DROP COLUMN IF EXISTS kb_names,
    DROP COLUMN IF EXISTS query_count,
    DROP COLUMN IF EXISTS dataset_name;
