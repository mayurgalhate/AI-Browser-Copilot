package agent

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"strings"

	"browser-copilot-backend/internal/db"
	"github.com/pgvector/pgvector-go"
)

const embeddingDim = 768

// ChunkText splits text into overlapping character chunks for vector indexing.
func ChunkText(text string, chunkSize, overlap int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if chunkSize <= 0 {
		chunkSize = 1000
	}
	if overlap < 0 || overlap >= chunkSize {
		overlap = 0
	}

	var chunks []string
	step := chunkSize - overlap
	for start := 0; start < len(text); start += step {
		end := start + chunkSize
		if end > len(text) {
			end = len(text)
		}
		chunks = append(chunks, text[start:end])
		if end == len(text) {
			break
		}
	}
	return chunks
}

// embedText generates a 768-dimensional embedding using Ollama when available,
// falling back to a deterministic normalized projection so RAG works without a local GPU.
func embedText(ctx context.Context, text string) []float32 {
	if embedder, err := NewOllamaEmbedder(""); err == nil {
		if vecs, err := embedder.EmbedDocuments(ctx, []string{text}); err == nil && len(vecs) > 0 && len(vecs[0]) == embeddingDim {
			return vecs[0]
		}
	}
	return deterministicEmbedding(text)
}

func deterministicEmbedding(text string) []float32 {
	vec := make([]float32, embeddingDim)
	words := strings.Fields(strings.ToLower(text))
	if len(words) == 0 {
		return vec
	}

	for _, w := range words {
		h := sha256.Sum256([]byte(w))
		idx := int(binary.BigEndian.Uint32(h[:4])) % embeddingDim
		sign := float32(1.0)
		if h[4]&1 == 1 {
			sign = -1.0
		}
		vec[idx] += sign
	}

	var norm float64
	for _, v := range vec {
		norm += float64(v * v)
	}
	if norm > 0 {
		scale := float32(1.0 / math.Sqrt(norm))
		for i := range vec {
			vec[i] *= scale
		}
	}
	return vec
}

// RememberPage stores a webpage and its chunked embeddings in PostgreSQL (pgvector).
func RememberPage(ctx context.Context, url, title, content string) (int, error) {
	if db.PG == nil {
		return 0, fmt.Errorf("postgres is not initialized")
	}

	var docID int
	err := db.PG.QueryRowContext(
		ctx,
		`INSERT INTO webpage_documents (url, title, content)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (url) DO UPDATE SET title = EXCLUDED.title, content = EXCLUDED.content
		 RETURNING id`,
		url, title, content,
	).Scan(&docID)
	if err != nil {
		return 0, fmt.Errorf("upsert webpage_documents: %w", err)
	}

	// Replace old embeddings when a URL is re-indexed.
	if _, err := db.PG.ExecContext(ctx, `DELETE FROM embeddings WHERE document_id = $1`, docID); err != nil {
		return 0, fmt.Errorf("clear old embeddings: %w", err)
	}

	chunks := ChunkText(content, 1000, 150)
	for _, chunk := range chunks {
		vec := pgvector.NewVector(embedText(ctx, chunk))
		if _, err := db.PG.ExecContext(
			ctx,
			`INSERT INTO embeddings (document_id, chunk_text, embedding) VALUES ($1, $2, $3)`,
			docID, chunk, vec,
		); err != nil {
			return 0, fmt.Errorf("insert embedding: %w", err)
		}
	}

	return len(chunks), nil
}

// SearchRelevantPages retrieves top-k semantically similar chunks from pgvector.
func SearchRelevantPages(ctx context.Context, query string, limit int) ([]string, error) {
	if db.PG == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 3
	}

	queryVec := pgvector.NewVector(embedText(ctx, query))
	rows, err := db.PG.QueryContext(
		ctx,
		`SELECT wd.url, COALESCE(wd.title, ''), e.chunk_text
		 FROM embeddings e
		 JOIN webpage_documents wd ON e.document_id = wd.id
		 ORDER BY e.embedding <-> $1
		 LIMIT $2`,
		queryVec, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []string
	for rows.Next() {
		var url, title, chunk string
		if err := rows.Scan(&url, &title, &chunk); err != nil {
			continue
		}
		results = append(results, fmt.Sprintf("[%s (%s)]: %s", title, url, chunk))
	}
	return results, nil
}
