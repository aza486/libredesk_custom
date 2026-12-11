package main

import (
	"context"
	"strings"

	"github.com/abhinavxd/libredesk/internal/learning"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/zerodha/logf"
)

func validateCasePublisherConfig(enabled bool, dsn string, embed learning.Embedder) error {
	if enabled && (strings.TrimSpace(dsn) == "" || embed == nil) {
		return learning.ErrUnavailable
	}
	return nil
}

// Build one independent pool/worker; no connection attempt or goroutine here.
func initLearningCasePublisher(lo *logf.Logger, embed learning.Embedder, openPool func(string, int) (*sqlx.DB, error)) (*learning.CasePublisher, *sqlx.DB, error) {
	if !ko.Bool("ai_learning.case_publisher_enabled") {
		reportLearningAvailability(lo, "publisher", learning.NotConfigured)
		return nil, nil, nil
	}
	db, err := openPool(ko.String("ai_learning.case_publisher_database_dsn"), 2)
	if err != nil {
		return nil, nil, err
	}
	publisher := learning.NewCasePublisher(db, embed, true)
	publisher.Availability = learning.NewAvailability(func(ctx context.Context) error {
		return learning.CheckPublisherDatabase(ctx, db)
	}, func(state learning.AvailabilityState) { reportLearningAvailability(lo, "publisher", state) })
	publisher.ReportFailure = func(err *learning.CasePublishError) { reportCasePublisherFailure(lo, err) }
	return publisher, db, nil
}

func reportCasePublisherFailure(lo *logf.Logger, failure *learning.CasePublishError) {
	if lo == nil {
		return
	}
	code := "case_internal_failure"
	switch failure.Code {
	case "case_configuration_invalid", "case_database_failed", "case_revision_conflict", "case_validation_failed", "case_embedding_failed", "case_vector_invalid":
		code = failure.Code
	}
	fields := []any{"stage", "case_publish", "cause", code}
	// Only UUIDs can enter logs, even if a caller supplies a malformed diagnostic.
	if _, err := uuid.Parse(failure.ID); err == nil {
		fields = append(fields, "item_id", failure.ID)
	}
	lo.Error("AI case publication failed", fields...)
}
