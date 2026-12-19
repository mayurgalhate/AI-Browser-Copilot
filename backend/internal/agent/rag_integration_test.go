package agent

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync"
	"testing"

	"browser-copilot-backend/internal/config"
	"browser-copilot-backend/internal/observability"
	_ "github.com/lib/pq"
)

func TestRAG_PostgresAtomicityAndConcurrency(t *testing.T) {
	dsn := os.Getenv("POSTGRES_TEST_URL")
	if dsn == "" {
		t.Skip("Skipping Postgres integration test: set POSTGRES_TEST_URL to run")
	}

	pg, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("sql.Open failed: %v", err)
	}
	defer pg.Close()

	if err := pg.Ping(); err != nil {
		t.Fatalf("pg.Ping failed: %v", err)
	}

	ctx := context.Background()
	sessionID := "it_rag_session"
	testURL := "https://example.com/it-rag-test"
	defer func() {
		_, _ = pg.Exec(`DELETE FROM webpage_documents WHERE session_id = $1`, sessionID)
	}()

	svc := NewService(&config.Config{}, pg, nil, nil, observability.NewMetrics())

	// 1. Initial index
	chunks, skipped, err := svc.RememberPage(ctx, sessionID, testURL, "Initial", "alpha beta gamma delta")
	if err != nil || skipped || chunks != 1 {
		t.Fatalf("expected 1 chunk indexed, got chunks=%d skipped=%v err=%v", chunks, skipped, err)
	}

	// 2. Unchanged content skips via in-transaction content_hash recheck
	chunks, skipped, err = svc.RememberPage(ctx, sessionID, testURL, "Initial", "alpha beta gamma delta")
	if err != nil || !skipped || chunks != 0 {
		t.Fatalf("expected skipped=true on unchanged content, got chunks=%d skipped=%v err=%v", chunks, skipped, err)
	}

	// 3. Cancelled context rolls back and preserves previous valid embeddings + hash
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	_, _, err = svc.RememberPage(cancelCtx, sessionID, testURL, "Cancelled", "new text that should roll back")
	if err == nil {
		t.Fatal("expected error for cancelled context")
	}

	var savedTitle string
	var embCount int
	if err := pg.QueryRow(`SELECT title FROM webpage_documents WHERE session_id = $1 AND url = $2`, sessionID, testURL).Scan(&savedTitle); err != nil {
		t.Fatalf("query webpage_documents failed: %v", err)
	}
	if savedTitle != "Initial" {
		t.Fatalf("expected previous title 'Initial' preserved after rollback, got %q", savedTitle)
	}
	if err := pg.QueryRow(`SELECT COUNT(*) FROM embeddings e JOIN webpage_documents wd ON e.document_id = wd.id WHERE wd.session_id = $1 AND wd.url = $2`, sessionID, testURL).Scan(&embCount); err != nil {
		t.Fatalf("count embeddings failed: %v", err)
	}
	if embCount != 1 {
		t.Fatalf("expected 1 valid embedding preserved after rollback, got %d", embCount)
	}

	// 4. Concurrent updates to same (session_id, url) do not fail or corrupt embeddings
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _, e := svc.RememberPage(ctx, sessionID, testURL, fmt.Sprintf("Title-%d", idx), fmt.Sprintf("concurrent content %d", idx))
			if e != nil {
				errs <- e
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent RememberPage failed: %v", e)
	}

	if err := pg.QueryRow(`SELECT COUNT(*) FROM embeddings e JOIN webpage_documents wd ON e.document_id = wd.id WHERE wd.session_id = $1 AND wd.url = $2`, sessionID, testURL).Scan(&embCount); err != nil {
		t.Fatalf("count embeddings after concurrency failed: %v", err)
	}
	if embCount != 1 {
		t.Fatalf("expected exactly 1 embedding after concurrent updates, got %d", embCount)
	}

	// 5. Concurrent first-time indexing of a brand-new URL
	firstTimeURL := "https://example.com/it-rag-first-time"
	var wg2 sync.WaitGroup
	errs2 := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg2.Add(1)
		go func(idx int) {
			defer wg2.Done()
			_, _, e := svc.RememberPage(ctx, sessionID, firstTimeURL, "FirstTime", "shared identical first-time content")
			if e != nil {
				errs2 <- e
			}
		}(i)
	}
	wg2.Wait()
	close(errs2)
	for e := range errs2 {
		t.Fatalf("concurrent first-time RememberPage failed: %v", e)
	}

	if err := pg.QueryRow(`SELECT COUNT(*) FROM embeddings e JOIN webpage_documents wd ON e.document_id = wd.id WHERE wd.session_id = $1 AND wd.url = $2`, sessionID, firstTimeURL).Scan(&embCount); err != nil {
		t.Fatalf("count embeddings after concurrent first-time insert failed: %v", err)
	}
	if embCount != 1 {
		t.Fatalf("expected 1 embedding after concurrent first-time indexing, got %d", embCount)
	}
}
