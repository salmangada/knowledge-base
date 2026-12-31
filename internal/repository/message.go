package repository

import (
	"context"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

type MessageRepository interface {
	Create(ctx context.Context, msg *models.Message) error
	// ReplaceTurn deletes the chat's last question and its answer and saves msg
	// in their place. It returns ErrNotFound when questionID is not the last
	// question of msg's session.
	ReplaceTurn(ctx context.Context, questionID string, msg *models.Message) error
	GetRecentBySession(ctx context.Context, sessionID string, limit int) ([]*models.Message, error)
	DeleteBySessionID(ctx context.Context, sessionID string) error
}

type messageRepository struct {
	db *sqlx.DB
}

func NewMessageRepository(db *sqlx.DB) MessageRepository {
	return &messageRepository{db: db}
}

func (r *messageRepository) Create(ctx context.Context, msg *models.Message) error {
	return insertMessage(ctx, r.db, msg)
}

func insertMessage(ctx context.Context, db sqlx.ExecerContext, msg *models.Message) error {
	msg.CreatedAt = time.Now()
	_, err := db.ExecContext(ctx, MessageInsert, msg.ID, msg.SessionID, msg.Role, msg.Content, msg.References, msg.Status, msg.CreatedAt, msg.ReplyTo, msg.ToolCalls)
	return err
}

func (r *messageRepository) ReplaceTurn(ctx context.Context, questionID string, msg *models.Message) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, MessageDeleteLastQuestion, questionID, msg.SessionID)
	if err := oneRow(res, err); err != nil {
		return err
	}
	if err := insertMessage(ctx, tx, msg); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *messageRepository) GetRecentBySession(ctx context.Context, sessionID string, limit int) ([]*models.Message, error) {
	var messages []*models.Message
	err := r.db.SelectContext(ctx, &messages, MessageSelectBySession, sessionID, limit)
	if err != nil {
		return nil, err
	}

	// Reverse to get chronological order
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
	return messages, nil
}

func (r *messageRepository) DeleteBySessionID(ctx context.Context, sessionID string) error {
	_, err := r.db.ExecContext(ctx, MessageDeleteBySessionID, sessionID)
	return err
}
