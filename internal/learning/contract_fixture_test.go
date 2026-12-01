package learning

import (
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// Synthetic integration client: writes only the documented prepared-candidate
// database boundary. It is not a copy or implementation of an n8n workflow:
// candidate generation, routing, claiming and external publication are absent.
// Real schema guards, review APIs, publisher and retrieval views are under test.
func insertSyntheticPreparedDraft(db *sqlx.DB, payload []byte) error {
	var draft struct {
		FeedbackID string `json:"feedback_id"`
		Candidates []struct {
			Type      string          `json:"source_type"`
			Category  string          `json:"category"`
			Topic     string          `json:"topic"`
			Question  string          `json:"customer_question"`
			Retrieval string          `json:"retrieval_text"`
			Answer    string          `json:"human_answer"`
			Data      json.RawMessage `json:"learning_data"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(payload, &draft); err != nil {
		return err
	}
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status string
	if err := tx.Get(&status, `SELECT learning_status FROM ai_feedback WHERE id=$1 FOR UPDATE`, draft.FeedbackID); err != nil {
		return err
	}
	if status != "processing" {
		return tx.Commit()
	}
	for _, c := range draft.Candidates {
		if c.Type != "employee_fact" {
			return fmt.Errorf("fixture accepts prepared facts only")
		}
		id := uuid.NewString()
		if _, err := tx.Exec(`INSERT INTO rag_items(id,feedback_id,source_type,category,topic,customer_question,retrieval_text,human_answer,learning_data)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, draft.FeedbackID, c.Type, c.Category, c.Topic, c.Question, c.Retrieval, c.Answer, c.Data); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO learning_reviews(item_id,revision,original) SELECT id,0,to_jsonb(r)-'embedding' FROM rag_items r WHERE id=$1`, id); err != nil {
			return err
		}
	}
	next := "prepared"
	if len(draft.Candidates) == 0 {
		next = "skipped"
	}
	if _, err := tx.Exec(`UPDATE ai_feedback SET learning_status=$2 WHERE id=$1`, draft.FeedbackID, next); err != nil {
		return err
	}
	return tx.Commit()
}
