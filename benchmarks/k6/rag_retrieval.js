import http from 'k6/http';
import { check } from 'k6';
import { Trend, Rate } from 'k6/metrics';

const BASE = __ENV.BASE_URL || 'http://host.docker.internal:18080';

const ragChatLatency = new Trend('rag_ask_chat_ms', true);
const unexpectedErrors = new Rate('unexpected_errors');

export const options = {
  stages: [
    { duration: '5s', target: 5 },
    { duration: '20s', target: Number(__ENV.VUS || 20) },
    { duration: '3s', target: 0 },
  ],
  thresholds: {
    unexpected_errors: ['rate<0.02'],
    rag_ask_chat_ms: ['p(95)<500'],
  },
};

export function setup() {
  for (let i = 0; i < 20; i++) {
    http.post(
      `${BASE}/remember`,
      JSON.stringify({
        session_id: 'default_session',
        url: `https://example.com/kb-${i}`,
        title: `KB Article ${i}`,
        content: `Article ${i}: AI Browser Copilot uses Go, pgvector HNSW indexing, Redis session memory, and WebSockets.`,
      }),
      { headers: { 'Content-Type': 'application/json' } }
    );
  }
}

export default function () {
  const res = http.post(
    `${BASE}/chat`,
    JSON.stringify({
      session_id: `bench_rag_${__VU}_${__ITER}`,
      message: '[ASK MODE] How does AI Browser Copilot store vector embeddings?',
      mode: 'ask',
    }),
    { headers: { 'Content-Type': 'application/json' } }
  );
  ragChatLatency.add(res.timings.duration);
  const ok = check(res, { 'chat 200': (r) => r.status === 200 });
  unexpectedErrors.add(!ok);
}
