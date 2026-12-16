-- Add tsvector column for full-text search
ALTER TABLE chunks ADD COLUMN IF NOT EXISTS search_vector tsvector;

-- Populate from existing content
UPDATE chunks SET search_vector = to_tsvector('english', content);

-- Create GIN index for fast full-text search
CREATE INDEX IF NOT EXISTS idx_chunks_search_vector ON chunks USING GIN(search_vector);

-- Auto-update trigger on insert/update
CREATE OR REPLACE FUNCTION chunks_search_vector_update() RETURNS trigger AS $$
BEGIN
    NEW.search_vector := to_tsvector('english', NEW.content);
    RETURN NEW;
END
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS chunks_search_vector_trigger ON chunks;
CREATE TRIGGER chunks_search_vector_trigger
    BEFORE INSERT OR UPDATE OF content ON chunks
    FOR EACH ROW EXECUTE FUNCTION chunks_search_vector_update();
