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
