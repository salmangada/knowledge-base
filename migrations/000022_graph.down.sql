-- Graph sections and their files become normal knowledge bases. The candidate
-- cards of resume knowledge bases are not restored.
DROP TABLE IF EXISTS graph_corrections;
DROP TABLE IF EXISTS graph_match_reviews;
DROP TABLE IF EXISTS graph_windows;
DROP TABLE IF EXISTS graph_documents;
DROP TABLE IF EXISTS graph_facts;
DROP TABLE IF EXISTS graph_mentions;
DROP TABLE IF EXISTS graph_entity_keys;
DROP TABLE IF EXISTS graph_entities;
DROP TABLE IF EXISTS graph_sections;
UPDATE knowledge_bases SET type = 'general' WHERE type = 'graph';
