package learning

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
)

func TestPostgresV10PreparedDraftContract(t *testing.T) {
	m := isolated(t)
	ctx := context.Background()
	// Minimal synthetic payloads cross the same database boundary as any
	// integration client. No n8n workflow or workflow SQL is needed.
	fid := uuid.NewString()
	m.DB.MustExec(`INSERT INTO ai_feedback(id,human_answer,learning_status) VALUES($1,'Das Büro ist samstags geschlossen.','processing')`, fid)
	c := validContent()
	draft := map[string]any{"feedback_id": fid, "candidates": []any{map[string]any{
		"source_type": "employee_fact", "category": c.Category, "topic": c.Topic, "customer_question": c.Question, "retrieval_text": c.Retrieval,
		"learning_data": map[string]any{"proposal_version": 2, "pipeline_version": 10, "review_required": true, "managed_by_review": true, "fact_statement": c.Rule, "evidence_quote": c.Evidence, "evidence_source": "human_answer", "limitations": c.Limits, "rationale": "Belegte allgemeine Firmeninformation unabhängig prüfen.", "review_reason": "Allgemeine Gültigkeit prüfen.", "target_agent": "company_knowledge", "verification_status": "unverified", "factual_use_approved": false, "publish_state": "unpublished"},
	}}}
	payload, e := json.Marshal(draft)
	if e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e := insertSyntheticPreparedDraft(m.DB, payload); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	var n int
	m.DB.Get(&n, `SELECT count(*) FROM rag_items WHERE feedback_id=$1`, fid)
	if n != 1 {
		t.Fatal("duplicate draft", n)
	}
	var id string
	m.DB.Get(&id, `SELECT id FROM rag_items WHERE feedback_id=$1`, fid)
	var status string
	m.DB.Get(&status, `SELECT learning_status FROM ai_feedback WHERE id=$1`, fid)
	if status != "prepared" {
		t.Fatal(status)
	}
	if e = m.PublishOne(ctx); e != nil {
		t.Fatal(e)
	}
	var active bool
	if e = m.DB.Get(&active, `SELECT active FROM rag_items WHERE id=$1`, id); e != nil || active {
		t.Fatal("unapproved fact was published", e, active)
	}
	if _, e = m.DB.Exec(`UPDATE rag_items SET topic='Unreviewed replacement' WHERE id=$1`, id); e == nil {
		t.Fatal("prepared proposal changed without revision")
	}
	item, e := m.Get(ctx, id)
	if e != nil || !item.ReviewReady || item.Active {
		t.Fatal("proposal", e, item)
	}
	if _, e = m.Decide(ctx, id, "42", Decision{Action: "learn"}); e != nil {
		t.Fatal(e)
	}
	m.Embed = func(context.Context, string) ([]float64, error) { return make([]float64, 1536), nil }
	if e = m.PublishOne(ctx); !errors.Is(e, ErrInput) {
		t.Fatal("zero embedding accepted", e)
	}
	if e = m.DB.Get(&active, `SELECT active FROM rag_items WHERE id=$1`, id); e != nil || active {
		t.Fatal("failed publication activated fact", e, active)
	}
	m.Embed = func(context.Context, string) ([]float64, error) { v := make([]float64, 1536); v[0] = 1; return v, nil }
	m.DB.MustExec(`UPDATE learning_reviews SET retry_at=now() WHERE item_id=$1`, id)
	if e = m.PublishOne(ctx); e != nil {
		t.Fatal(e)
	}
	views, e := os.ReadFile("artifacts/002_style_view.sql")
	if e != nil {
		t.Fatal(e)
	}
	m.DB.MustExec(string(views))
	m.DB.Get(&n, `SELECT count(*) FROM rag_verified_fact_view WHERE id=$1`, id)
	if n != 1 {
		t.Fatal("published fact not retrieved", n)
	}
	// Same payload after timeout/restart cannot create a second candidate or reset publication.
	if e = insertSyntheticPreparedDraft(m.DB, payload); e != nil {
		t.Fatal(e)
	}
	m.DB.Get(&n, `SELECT count(*) FROM rag_items WHERE feedback_id=$1 AND active`, fid)
	if n != 1 {
		t.Fatal("retry changed result", n)
	}
	// A genuinely unlearnable feedback records skipped without a review row.
	skipped := uuid.NewString()
	m.DB.MustExec(`INSERT INTO ai_feedback(id,learning_status) VALUES($1,'processing')`, skipped)
	p, _ := json.Marshal(map[string]any{"feedback_id": skipped, "candidates": []any{}, "skip_reason": "no_complete_grounded_learning_candidate"})
	if e = insertSyntheticPreparedDraft(m.DB, p); e != nil {
		t.Fatal(e)
	}
	m.DB.Get(&status, `SELECT learning_status FROM ai_feedback WHERE id=$1`, skipped)
	if status != "skipped" {
		t.Fatal(status)
	}
	m.DB.Get(&n, `SELECT count(*) FROM rag_items WHERE feedback_id=$1`, skipped)
	if n != 0 {
		t.Fatal("skip produced review task")
	}

	// A pipeline role needs only the new column INSERT grant, never original/audit reads.
	m.DB.MustExec(`DO $$ BEGIN IF NOT EXISTS(SELECT 1 FROM pg_roles WHERE rolname='learning_v10_pipeline') THEN CREATE ROLE learning_v10_pipeline NOLOGIN; END IF; END $$;
 GRANT USAGE ON SCHEMA public TO learning_v10_pipeline;
 GRANT SELECT,INSERT,UPDATE ON rag_items TO learning_v10_pipeline;
 GRANT SELECT,UPDATE ON ai_feedback TO learning_v10_pipeline;
 GRANT SELECT(item_id) ON learning_reviews TO learning_v10_pipeline;`)
	grants, e := os.ReadFile("artifacts/004_v10_permissions.sql")
	if e != nil {
		t.Fatal(e)
	}
	m.DB.MustExec(strings.ReplaceAll(string(grants), `:"publisher_role"`, `"learning_v10_pipeline"`))
	restricted := uuid.NewString()
	m.DB.MustExec(`INSERT INTO ai_feedback(id,learning_status) VALUES($1,'processing')`, restricted)
	draft["feedback_id"] = restricted
	p, _ = json.Marshal(draft)
	m.DB.SetMaxOpenConns(1)
	m.DB.MustExec(`SET ROLE learning_v10_pipeline`)
	e = insertSyntheticPreparedDraft(m.DB, p)
	m.DB.MustExec(`RESET ROLE`)
	if e != nil {
		t.Fatal("narrow publisher INSERT permission", e)
	}
	var canReadOriginal, canUpdateReview bool
	if e = m.DB.QueryRow(`SELECT has_column_privilege('learning_v10_pipeline','learning_reviews','original','SELECT'),has_table_privilege('learning_v10_pipeline','learning_reviews','UPDATE')`).Scan(&canReadOriginal, &canUpdateReview); e != nil || canReadOriginal || canUpdateReview {
		t.Fatal("excessive pipeline rights", e)
	}

	// Native database/retrieval compatibility for an independent unmanaged style.
	// External workflow candidate validation/claiming remains an opt-in check.
	styleID := uuid.NewString()
	vector := make([]float64, 1536)
	vector[0] = 1
	m.DB.MustExec(`INSERT INTO rag_items(id,source_type,category,topic,retrieval_text,human_answer,learning_data)
 VALUES($1,'response_example','firmenfragen','Freundlicher Ton','Wie kann ich mich freundlich bedanken?','Vielen Dank für Ihre Nachricht. Gerne helfen wir Ihnen weiter.','{"pipeline_version":10,"target_agent":"final_answer","example_role":"style_only","factual_authority":false}')`, styleID)
	m.DB.MustExec(`UPDATE rag_items SET embedding=$2::vector,approved=true,active=true,quality_status='approved' WHERE id=$1`, styleID, vectorLiteral(vector))
	if e = m.DB.Get(&n, `SELECT count(*) FROM rag_final_style_view WHERE id=$1`, styleID); e != nil || n != 1 {
		t.Fatal("automatic style retrieval contract", n, e)
	}
	if e = m.DB.Get(&n, `SELECT count(*) FROM learning_reviews WHERE item_id=$1`, styleID); e != nil || n != 0 {
		t.Fatal("independent style unexpectedly managed", n, e)
	}
}
