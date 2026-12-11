package learning

import (
	"context"
	"database/sql"

	"github.com/jmoiron/sqlx"
)

// These checks never install schemas, alter grants or execute publish/review
// functions. A successful Ping alone is not sufficient after reconnection.
func CheckLearningDatabase(ctx context.Context, db *sqlx.DB) error {
	return checkDatabase(ctx, db, false)
}
func CheckPublisherDatabase(ctx context.Context, db *sqlx.DB) error {
	return checkDatabase(ctx, db, true)
}

func checkDatabase(ctx context.Context, db *sqlx.DB, publisher bool) error {
	if err := db.PingContext(ctx); err != nil {
		return err
	}
	tx, err := db.BeginTxx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Only metadata/zero-row reads, even with the restricted publisher account.
	query := projection + " LIMIT 0"
	if publisher {
		query = `SELECT id,revision,topic,customer_question,human_answer,feedback_reason,retrieval_text,updated_at FROM public.learning_case_publisher_candidates_v11 LIMIT 0`
	}
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	err = rows.Err()
	closeErr := rows.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	var valid bool
	if err = tx.GetContext(ctx, &valid, learningGuardsReady); err != nil {
		return err
	}
	if !valid {
		return &AvailabilityError{InitializationError}
	}
	if publisher {
		if err = tx.GetContext(ctx, &valid, publisherSchemaReady); err != nil {
			return err
		}
		if !valid {
			return &AvailabilityError{InitializationError}
		}
		if err = tx.GetContext(ctx, &valid, publisherPrivilegesReady); err != nil {
			return err
		}
	} else {
		if err = tx.GetContext(ctx, &valid, learningPrivilegesReady); err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	if !valid {
		return &AvailabilityError{PermissionError}
	}
	// Rollback ends this read-only probe; no transaction is retained for requests.
	return tx.Rollback()
}

const learningGuardsReady = `SELECT NOT pg_is_in_recovery()
 AND current_setting('default_transaction_read_only')='off'
 AND current_setting('session_replication_role') IN ('origin','local')
 AND
 to_regtype('vector')=to_regtype('public.vector')
 AND NOT EXISTS (SELECT 1 FROM (VALUES ('rag_items'),('ai_feedback'),('mail_events'),
 ('learning_reviews'),('learning_manual_origins'),('learning_derived_origins'),('learning_review_audit')) names(relation)
 WHERE to_regclass(relation) IS DISTINCT FROM to_regclass('public.'||relation))
 AND
 COALESCE((SELECT format_type(atttypid,atttypmod)='vector(1536)' FROM pg_attribute
 WHERE attrelid='public.rag_items'::regclass AND attname='embedding' AND NOT attisdropped),false)
 AND NOT EXISTS (SELECT 1 FROM (VALUES
 ('public.learning_reviews','item_id,revision,decision,publication,original,reviewer,note,checks,attempts,retry_at,lease,started_at,last_error,updated_at'),
 ('public.learning_review_audit','id,item_id,revision,actor,action,reason,snapshot,created_at'),
 ('public.learning_manual_origins','feedback_id,source_type,item_id'),
 ('public.learning_derived_origins','parent_item_id,item_id'),
 ('public.learning_case_audit_v11','item_id,revision,action,actor,db_actor,created_at'),
 ('public.mail_events','message_uuid,clean_text,categories')) required(relation,columns)
 CROSS JOIN LATERAL unnest(string_to_array(columns,',')) AS names(column_name)
 WHERE NOT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid=to_regclass(required.relation)
 AND attname=column_name AND attnum>0 AND NOT attisdropped))
 AND NOT EXISTS (
 SELECT 1 FROM (VALUES
 ('public.rag_items','learning_review_activation_guard'),
 ('public.learning_reviews','learning_review_original_guard'),
 ('public.learning_review_audit','learning_review_audit_guard'),
 ('public.rag_items','learning_case_write_guard_v11'),
 ('public.ai_feedback','learning_case_feedback_guard_v11'),
 ('public.learning_reviews','learning_case_review_separation_v11'),
 ('public.learning_case_audit_v11','learning_case_audit_guard_v11')) required(relation,guard)
 WHERE NOT EXISTS (SELECT 1 FROM pg_trigger t WHERE t.tgrelid=to_regclass(required.relation)
 AND t.tgname=required.guard AND t.tgenabled IN ('O','A') AND NOT t.tgisinternal))
 AND EXISTS (SELECT 1 FROM pg_proc WHERE oid=to_regprocedure('public.learning_case_review_v11(uuid,bigint,text,text,boolean,boolean,boolean,jsonb)') AND prosecdef)
 AND EXISTS (SELECT 1 FROM pg_proc WHERE oid=to_regprocedure('public.learning_case_publish_v11(uuid,bigint,public.vector)') AND prosecdef)`

const learningPrivilegesReady = `SELECT has_schema_privilege(current_user,'public','USAGE')
 AND (SELECT bool_and(has_table_privilege(current_user,relation,privilege)) FROM
 (VALUES ('public.rag_items','SELECT,INSERT,UPDATE'),('public.ai_feedback','SELECT'),
 ('public.learning_reviews','SELECT,INSERT,UPDATE'),
 ('public.learning_manual_origins','SELECT,INSERT'),('public.learning_derived_origins','SELECT,INSERT'),
 ('public.learning_review_audit','SELECT,INSERT')) required(relation,privileges)
 CROSS JOIN LATERAL unnest(string_to_array(privileges,',')) AS permissions(privilege))
 AND has_column_privilege(current_user,'public.mail_events','message_uuid','SELECT')
 AND has_column_privilege(current_user,'public.mail_events','clean_text','SELECT')
 AND has_column_privilege(current_user,'public.mail_events','categories','SELECT')
 AND has_sequence_privilege(current_user,'public.learning_review_audit_id_seq','USAGE')
 AND has_sequence_privilege(current_user,'public.learning_review_audit_id_seq','SELECT')
 AND has_function_privilege(current_user,'public.learning_case_review_v11(uuid,bigint,text,text,boolean,boolean,boolean,jsonb)','EXECUTE')`

const publisherSchemaReady = `SELECT EXISTS (SELECT 1 FROM pg_class WHERE
 oid='public.learning_case_publisher_candidates_v11'::regclass AND relkind='v'
 AND 'security_barrier=true'=ANY(reloptions))`

const publisherPrivilegesReady = `SELECT has_schema_privilege(current_user,'public','USAGE')
 AND has_table_privilege(current_user,'public.learning_case_publisher_candidates_v11','SELECT')
 AND has_function_privilege(current_user,'public.learning_case_publish_v11(uuid,bigint,public.vector)','EXECUTE')
 AND NOT has_any_column_privilege(current_user,'public.rag_items','SELECT')
 AND NOT has_any_column_privilege(current_user,'public.ai_feedback','SELECT')
 AND NOT has_table_privilege(current_user,'public.rag_items','INSERT,UPDATE,DELETE')
 AND NOT has_table_privilege(current_user,'public.ai_feedback','INSERT,UPDATE,DELETE')
 AND NOT has_table_privilege(current_user,'public.learning_reviews','INSERT,UPDATE,DELETE')
 AND NOT has_function_privilege(current_user,'public.learning_case_review_v11(uuid,bigint,text,text,boolean,boolean,boolean,jsonb)','EXECUTE')`
