package agent

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"strings"

	"browser-copilot-backend/internal/db"
	"github.com/pgvector/pgvector-go"
)

const embeddingDim = 768

// TabDocument represents an extracted browser tab payload for batch RAG indexing.
type TabDocument struct {
	URL     string `json:"url" binding:"required"`
	Title   string `json:"title"`
	Content string `json:"content" binding:"required"`
}

// ComputeContentHash returns a SHA-256 hex digest for deduplicating unchanged page content.
func ComputeContentHash(content string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(content)))
	return hex.EncodeToString(sum[:])
}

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
	chunks, _, err := RememberPageForSession(ctx, "default_session", url, title, content)
	return chunks, err
}

// RememberPageForSession indexes a webpage scoped to sessionID and skips re-embedding unchanged content.
func RememberPageForSession(ctx context.Context, sessionID, url, title, content string) (int, bool, error) {
	return rememberPageTx(ctx, db.PG, sessionID, url, title, content)
}

func rememberPageTx(ctx context.Context, pg *sql.DB, sessionID, url, title, content string) (int, bool, error) {
	if pg == nil {
		return 0, false, fmt.Errorf("postgres is not initialized")
	}
	if sessionID == "" {
		sessionID = "default_session"
	}

	hash := ComputeContentHash(content)
	chunks := ChunkText(content, 1000, 150)

	// Precompute embeddings before opening the DB transaction to avoid holding locks during network calls.
	vectors := make([]pgvector.Vector, len(chunks))
	for i, chunk := range chunks {
		if err := ctx.Err(); err != nil {
			return 0, false, err
		}
		vectors[i] = pgvector.NewVector(embedText(ctx, chunk))
	}

	tx, err := pg.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	// Ensure row exists without overwriting existing content_hash before row lock.
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO webpage_documents (session_id, url, title, content, content_hash)
		 VALUES ($1, $2, $3, '', '')
		 ON CONFLICT (session_id, url) DO NOTHING`,
		sessionID, url, title,
	); err != nil {
		return 0, false, fmt.Errorf("ensure webpage_documents row: %w", err)
	}

	var docID int
	var existingHash string
	if err := tx.QueryRowContext(
		ctx,
		`SELECT id, content_hash FROM webpage_documents WHERE session_id = $1 AND url = $2 FOR UPDATE`,
		sessionID, url,
	).Scan(&docID, &existingHash); err != nil {
		return 0, false, fmt.Errorf("lock webpage_documents row: %w", err)
	}

	// Recheck deduplication inside the transaction under row lock.
	if existingHash != "" && existingHash == hash {
		if err := tx.Commit(); err != nil {
			return 0, false, fmt.Errorf("commit deduplicated tx: %w", err)
		}
		return 0, true, nil
	}

	if _, err := tx.ExecContext(
		ctx,
		`UPDATE webpage_documents SET title = $1, content = $2, content_hash = $3 WHERE id = $4`,
		title, content, hash, docID,
	); err != nil {
		return 0, false, fmt.Errorf("update webpage_documents: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM embeddings WHERE document_id = $1`, docID); err != nil {
		return 0, false, fmt.Errorf("clear old embeddings: %w", err)
	}

	stmt, err := tx.PrepareContext(ctx, `INSERT INTO embeddings (document_id, chunk_text, embedding) VALUES ($1, $2, $3)`)
	if err != nil {
		return 0, false, fmt.Errorf("prepare embedding insert: %w", err)
	}
	defer stmt.Close()

	for i, chunk := range chunks {
		if _, err := stmt.ExecContext(ctx, docID, chunk, vectors[i]); err != nil {
			return 0, false, fmt.Errorf("insert embedding: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, false, fmt.Errorf("commit rag tx: %w", err)
	}
	return len(chunks), false, nil
}

// RememberTabsBatch indexes multiple open tabs for a session, skipping unchanged pages.
func RememberTabsBatch(ctx context.Context, sessionID string, docs []TabDocument) (indexed int, skipped int, err error) {
	return rememberTabsBatchDB(ctx, db.PG, sessionID, docs)
}

func rememberTabsBatchDB(ctx context.Context, pg *sql.DB, sessionID string, docs []TabDocument) (indexed int, skipped int, err error) {
	for _, doc := range docs {
		if err := ctx.Err(); err != nil {
			return indexed, skipped, err
		}
		if strings.TrimSpace(doc.Content) == "" || strings.TrimSpace(doc.URL) == "" {
			skipped++
			continue
		}
		_, wasSkipped, remErr := rememberPageTx(ctx, pg, sessionID, doc.URL, doc.Title, doc.Content)
		if remErr != nil {
			return indexed, skipped, remErr
		}
		if wasSkipped {
			skipped++
		} else {
			indexed++
		}
	}
	return indexed, skipped, nil
}

// SearchRelevantPages retrieves top-k semantically similar chunks from pgvector.
func SearchRelevantPages(ctx context.Context, query string, limit int) ([]string, error) {
	return SearchRelevantPagesForSession(ctx, "default_session", query, limit)
}

// SearchRelevantPagesForSession retrieves top-k chunks scoped to sessionID (plus shared defaults).
func SearchRelevantPagesForSession(ctx context.Context, sessionID, query string, limit int) ([]string, error) {
	return searchRelevantPagesDB(ctx, db.PG, sessionID, query, limit)
}

func searchRelevantPagesDB(ctx context.Context, pg *sql.DB, sessionID, query string, limit int) ([]string, error) {
	if pg == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 3
	}
	if sessionID == "" {
		sessionID = "default_session"
	}

	queryVec := pgvector.NewVector(embedText(ctx, query))
	rows, err := pg.QueryContext(
		ctx,
		`SELECT wd.url, COALESCE(wd.title, ''), e.chunk_text
		 FROM embeddings e
		 JOIN webpage_documents wd ON e.document_id = wd.id
		 WHERE wd.session_id = $1 OR wd.session_id = 'default_session'
		 ORDER BY e.embedding <-> $2
		 LIMIT $3`,
		sessionID, queryVec, limit,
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
