-- The name the user chose when merging; '' shows the one most files use.
ALTER TABLE graph_entities ADD COLUMN IF NOT EXISTS chosen_name TEXT NOT NULL DEFAULT '';
