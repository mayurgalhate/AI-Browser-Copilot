import http from 'k6/http';
import { check } from 'k6';
import { Trend, Rate } from 'k6/metrics';

const BASE = __ENV.BASE_URL || 'http://host.docker.internal:18080';

const healthLatency = new Trend('health_latency_ms', true);
const readyLatency = new Trend('ready_latency_ms', true);
const rememberLatency = new Trend('remember_index_latency_ms', true);
const unexpectedErrors = new Rate('unexpected_errors');

export const options = {
  stages: [
    { duration: '5s', target: 10 },  // warm-up
    { duration: '20s', target: Number(__ENV.VUS || 25) },
    { duration: '3s', target: 0 },
  ],
  thresholds: {
    unexpected_errors: ['rate<0.01'],
    health_latency_ms: ['p(95)<50'],
    ready_latency_ms: ['p(95)<100'],
  },
};

export default function () {
  const h = http.get(`${BASE}/health`);
  healthLatency.add(h.timings.duration);
  const hOK = check(h, { 'health 200': (r) => r.status === 200 });

  const rd = http.get(`${BASE}/ready`);
  readyLatency.add(rd.timings.duration);
  const rOK = check(rd, { 'ready 200': (r) => r.status === 200 });

  const payload = JSON.stringify({
    session_id: `bench_rest_${__VU}`,
    url: `https://example.com/page-${__VU}-${__ITER % 5}`,
    title: 'Benchmark Page',
    content: `Benchmark document content for VU ${__VU} iteration ${__ITER} covering Go concurrency and pgvector.`,
  });
  const rem = http.post(`${BASE}/remember`, payload, {
    headers: { 'Content-Type': 'application/json' },
  });
  rememberLatency.add(rem.timings.duration);
  const remOK = check(rem, { 'remember 200': (r) => r.status === 200 });

  unexpectedErrors.add(!(hOK && rOK && remOK));
}
