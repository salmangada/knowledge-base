-- Keyword search also covers a chunk's section path and generated questions
-- (weight B) and its document's title (C), next to its text (D).
CREATE OR REPLACE FUNCTION chunk_search_vector(content TEXT, metadata JSONB, title TEXT) RETURNS tsvector AS $$
    SELECT setweight(to_tsvector('english', COALESCE(content, '')), 'D')
        || setweight(to_tsvector('english', COALESCE(metadata->>'section_path', metadata->>'section', '')), 'B')
        || setweight(to_tsvector('english', COALESCE(
            CASE WHEN jsonb_typeof(metadata->'questions') = 'array' THEN metadata->>'questions' END, '')), 'B')
        || setweight(to_tsvector('english', regexp_replace(COALESCE(title, ''), '[._/-]+', ' ', 'g')), 'C')
$$ LANGUAGE sql STABLE;

CREATE OR REPLACE FUNCTION chunks_search_vector_update() RETURNS trigger AS $$
BEGIN
    NEW.search_vector := chunk_search_vector(NEW.content, NEW.metadata,
        (SELECT title FROM documents WHERE id = NEW.document_id));
    RETURN NEW;
END
$$ LANGUAGE plpgsql;

-- Questions are saved after the text, so metadata changes count too.
DROP TRIGGER IF EXISTS chunks_search_vector_trigger ON chunks;
CREATE TRIGGER chunks_search_vector_trigger
    BEFORE INSERT OR UPDATE OF content, metadata ON chunks
    FOR EACH ROW EXECUTE FUNCTION chunks_search_vector_update();

UPDATE chunks c SET search_vector = chunk_search_vector(c.content, c.metadata, d.title)
FROM documents d WHERE d.id = c.document_id;
