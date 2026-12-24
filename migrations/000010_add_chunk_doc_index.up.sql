-- Neighbour lookups read a window of chunks by position in their document
-- (document_id = ? AND chunk_index BETWEEN ? AND ?). This index serves them
-- directly instead of reading every chunk of the document and filtering.
CREATE INDEX IF NOT EXISTS idx_chunks_doc_chunk_index ON chunks (document_id, chunk_index);
