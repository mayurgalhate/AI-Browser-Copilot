import http from 'k6/http';
import { Counter } from 'k6/metrics';

const BASE = __ENV.BASE_URL || 'http://host.docker.internal:8080';

const allowedCount = new Counter('rate_limit_allowed');
const rejected429 = new Counter('rate_limit_rejected_429');
const otherErrors = new Counter('rate_limit_other_errors');

export const options = {
  vus: 1,
  iterations: 25,
};

export default function () {
  // Rotate session_id on every request to prove rate limiter cannot be bypassed by arbitrary session IDs
  const res = http.post(
    `${BASE}/remember`,
    JSON.stringify({
      session_id: `bypass_attempt_${__ITER}`,
      url: `https://example.com/rl-${__ITER}`,
      title: 'RL Test',
      content: 'Rate limit verification payload',
    }),
    { headers: { 'Content-Type': 'application/json' } }
  );

  if (res.status === 200) {
    allowedCount.add(1);
  } else if (res.status === 429) {
    rejected429.add(1);
  } else {
    otherErrors.add(1);
  }
}
