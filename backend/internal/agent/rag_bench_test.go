package agent

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"

	"browser-copilot-backend/internal/config"
	"browser-copilot-backend/internal/observability"
	_ "github.com/lib/pq"
)

func BenchmarkChunkText(b *testing.B) {
	sample := strings.Repeat("Browser copilot RAG indexing and semantic search benchmark text. ", 80)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ChunkText(sample, 1000, 150)
	}
}

func BenchmarkDeterministicEmbedding(b *testing.B) {
	sample := strings.Repeat("Semantic retrieval embedding generation benchmark payload. ", 20)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = deterministicEmbedding(sample)
	}
}

func BenchmarkSearchRelevantPages_Postgres(b *testing.B) {
	dsn := os.Getenv("POSTGRES_TEST_URL")
	if dsn == "" {
		b.Skip("Skipping Postgres RAG benchmark: set POSTGRES_TEST_URL")
	}
	pg, err := sql.Open("postgres", dsn)
	if err != nil {
		b.Fatal(err)
	}
	defer pg.Close()

	ctx := context.Background()
	svc := NewService(&config.Config{}, pg, nil, nil, observability.NewMetrics())
	sessionID := "bench_rag_session"
	defer func() {
		_, _ = pg.Exec(`DELETE FROM webpage_documents WHERE session_id = $1`, sessionID)
	}()

	for i := 0; i < 25; i++ {
		_, _, err := svc.RememberPage(ctx, sessionID, fmt.Sprintf("https://example.com/doc-%d", i), fmt.Sprintf("Doc %d", i), fmt.Sprintf("Document %d covers Go concurrency, pgvector HNSW indexing, Redis session caching, and WebSocket streaming.", i))
		if err != nil {
			b.Fatal(err)
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.SearchRelevantPages(ctx, sessionID, "pgvector HNSW indexing", 3); err != nil {
			b.Fatal(err)
		}
	}
}
