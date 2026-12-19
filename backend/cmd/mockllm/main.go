package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type chatCompletionReq struct {
	Model  string `json:"model"`
	Stream bool   `json:"stream"`
}

func envInt(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return fallback
}

func main() {
	port := os.Getenv("MOCK_PORT")
	if port == "" {
		port = "18081"
	}
	ttft := time.Duration(envInt("MOCK_TTFT_MS", 20)) * time.Millisecond
	chunkDelay := time.Duration(envInt("MOCK_CHUNK_MS", 5)) * time.Millisecond
	chunks := []string{"Mock ", "copilot ", "streaming ", "benchmark ", "response."}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req chatCompletionReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		model := req.Model
		if model == "" {
			model = "mock-gpt"
		}

		select {
		case <-time.After(ttft):
		case <-r.Context().Done():
			return
		}

		if !req.Stream {
			select {
			case <-time.After(time.Duration(len(chunks)) * chunkDelay):
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "application/json")
			resp := map[string]any{
				"id":      "chatcmpl-mock",
				"object":  "chat.completion",
				"created": time.Now().Unix(),
				"model":   model,
				"choices": []map[string]any{
					{
						"index": 0,
						"message": map[string]any{
							"role":    "assistant",
							"content": strings.Join(chunks, ""),
						},
						"finish_reason": "stop",
					},
				},
				"usage": map[string]any{
					"prompt_tokens":     25,
					"completion_tokens": 10,
					"total_tokens":      35,
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		for i, c := range chunks {
			if i > 0 {
				select {
				case <-time.After(chunkDelay):
				case <-r.Context().Done():
					return
				}
			}
			payload, _ := json.Marshal(map[string]any{
				"id":      "chatcmpl-mock",
				"object":  "chat.completion.chunk",
				"created": time.Now().Unix(),
				"model":   model,
				"choices": []map[string]any{
					{
						"index": 0,
						"delta": map[string]any{
							"content": c,
						},
						"finish_reason": nil,
					},
				},
			})
			fmt.Fprintf(w, "data: %s\n\n", payload)
			flusher.Flush()
		}

		finalPayload, _ := json.Marshal(map[string]any{
			"id":      "chatcmpl-mock",
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   model,
			"choices": []map[string]any{
				{
					"index":         0,
					"delta":         map[string]any{},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]any{
				"prompt_tokens":     25,
				"completion_tokens": 10,
				"total_tokens":      35,
			},
		})
		fmt.Fprintf(w, "data: %s\n\n", finalPayload)
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	})

	log.Printf("mockllm listening on :%s (ttft=%v, chunkDelay=%v)", port, ttft, chunkDelay)
	log.Fatal(http.ListenAndServe(":"+port, mux))
}
