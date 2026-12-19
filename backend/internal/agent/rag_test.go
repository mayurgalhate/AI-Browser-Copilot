package agent

import "testing"

func TestChunkText(t *testing.T) {
	if got := ChunkText("   ", 100, 10); got != nil {
		t.Fatalf("expected nil for empty input, got %v", got)
	}

	chunks := ChunkText("abcdefghij", 4, 1)
	expected := []string{"abcd", "defg", "ghij"}
	if len(chunks) != len(expected) {
		t.Fatalf("expected %d chunks, got %d (%v)", len(expected), len(chunks), chunks)
	}
	for i := range expected {
		if chunks[i] != expected[i] {
			t.Errorf("chunk %d: expected %q, got %q", i, expected[i], chunks[i])
		}
	}
}

func TestDeterministicEmbedding(t *testing.T) {
	vec := deterministicEmbedding("AI browser copilot test")
	if len(vec) != embeddingDim {
		t.Fatalf("expected %d dimensions, got %d", embeddingDim, len(vec))
	}
}

func TestComputeContentHash(t *testing.T) {
	h1 := ComputeContentHash("  hello world  ")
	h2 := ComputeContentHash("hello world")
	h3 := ComputeContentHash("different text")
	if h1 == "" || h1 != h2 {
		t.Fatalf("expected trimmed inputs to produce matching non-empty hashes: %q vs %q", h1, h2)
	}
	if h1 == h3 {
		t.Fatal("expected different inputs to produce different hashes")
	}
}
