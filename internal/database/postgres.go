package database

import (
	"fmt"
	"log"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/salman/knowledge-base/internal/config"
)

func InitDB(cfg *config.DBConfig) (*sqlx.DB, error) {
	dsn := fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=disable TimeZone=UTC",
		cfg.Host, cfg.Port, cfg.User, cfg.Password, cfg.Name,
	)

	db, err := sqlx.Connect("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	db.SetMaxIdleConns(10)
	db.SetMaxOpenConns(100)
	db.SetConnMaxLifetime(10 * time.Minute)

	// Run migrations
	if err := runMigrations(db); err != nil {
		return nil, fmt.Errorf("failed to run migrations: %w", err)
	}

	log.Println("Database connected and migrated successfully")
	return db, nil
}

func runMigrations(db *sqlx.DB) error {
	schema := `
	CREATE EXTENSION IF NOT EXISTS "uuid-ossp";

	CREATE TABLE IF NOT EXISTS users (
		id VARCHAR(36) PRIMARY KEY DEFAULT uuid_generate_v4()::text,
		email VARCHAR(255) NOT NULL UNIQUE,
		password VARCHAR(255) NOT NULL,
		name VARCHAR(255) NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		deleted_at TIMESTAMPTZ
	);

	CREATE INDEX IF NOT EXISTS idx_users_deleted_at ON users(deleted_at);

	CREATE TABLE IF NOT EXISTS knowledge_bases (
		id VARCHAR(36) PRIMARY KEY DEFAULT uuid_generate_v4()::text,
		user_id VARCHAR(36) NOT NULL,
		name VARCHAR(255) NOT NULL,
		description TEXT DEFAULT '',
		doc_count INT DEFAULT 0,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		deleted_at TIMESTAMPTZ
	);

	CREATE INDEX IF NOT EXISTS idx_knowledge_bases_user_id ON knowledge_bases(user_id);
	CREATE INDEX IF NOT EXISTS idx_knowledge_bases_deleted_at ON knowledge_bases(deleted_at);

	CREATE TABLE IF NOT EXISTS documents (
		id VARCHAR(36) PRIMARY KEY DEFAULT uuid_generate_v4()::text,
		knowledge_base_id VARCHAR(36) NOT NULL,
		user_id VARCHAR(36) NOT NULL,
		title VARCHAR(255) NOT NULL,
		file_name VARCHAR(255) NOT NULL,
		file_type VARCHAR(50) NOT NULL,
		file_size BIGINT NOT NULL,
		file_path VARCHAR(500),
		status VARCHAR(50) NOT NULL DEFAULT 'pending',
		error_message TEXT DEFAULT '',
		chunk_count INT DEFAULT 0,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		deleted_at TIMESTAMPTZ
	);

	CREATE INDEX IF NOT EXISTS idx_documents_knowledge_base_id ON documents(knowledge_base_id);
	CREATE INDEX IF NOT EXISTS idx_documents_user_id ON documents(user_id);
	CREATE INDEX IF NOT EXISTS idx_documents_deleted_at ON documents(deleted_at);

	CREATE TABLE IF NOT EXISTS chunks (
		id VARCHAR(36) PRIMARY KEY DEFAULT uuid_generate_v4()::text,
		document_id VARCHAR(36) NOT NULL,
		knowledge_base_id VARCHAR(36) NOT NULL,
		content TEXT NOT NULL,
		chunk_index INT NOT NULL,
		token_count INT DEFAULT 0,
		metadata JSONB DEFAULT '{}',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);

	CREATE INDEX IF NOT EXISTS idx_chunks_document_id ON chunks(document_id);
	CREATE INDEX IF NOT EXISTS idx_chunks_knowledge_base_id ON chunks(knowledge_base_id);

	CREATE TABLE IF NOT EXISTS sessions (
		id VARCHAR(36) PRIMARY KEY DEFAULT uuid_generate_v4()::text,
		user_id VARCHAR(36) NOT NULL,
		title VARCHAR(255) DEFAULT '',
		knowledge_base_id VARCHAR(36) DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		deleted_at TIMESTAMPTZ
	);

	CREATE INDEX IF NOT EXISTS idx_sessions_user_id ON sessions(user_id);
	CREATE INDEX IF NOT EXISTS idx_sessions_deleted_at ON sessions(deleted_at);

	CREATE TABLE IF NOT EXISTS messages (
		id VARCHAR(36) PRIMARY KEY DEFAULT uuid_generate_v4()::text,
		session_id VARCHAR(36) NOT NULL,
		role VARCHAR(20) NOT NULL,
		content TEXT NOT NULL,
		"references" JSONB DEFAULT '[]',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);

	CREATE INDEX IF NOT EXISTS idx_messages_session_id ON messages(session_id);
	`

	_, err := db.Exec(schema)
	return err
}
