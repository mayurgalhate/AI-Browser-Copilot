import ws from 'k6/ws';
import { check } from 'k6';
import { Trend, Rate } from 'k6/metrics';

const WS_BASE = __ENV.WS_URL || 'ws://host.docker.internal:18080';
const ORIGIN = __ENV.ORIGIN || 'http://localhost:5173';

const connectLatency = new Trend('ws_connect_ms', true);
const connectErrors = new Rate('ws_connect_errors');

export const options = {
  vus: Number(__ENV.VUS || 100),
  duration: __ENV.DURATION || '15s',
  thresholds: {
    ws_connect_errors: ['rate<0.05'],
  },
};

export default function () {
  const sessionID = `idle_${__VU}_${__ITER}`;
  const url = `${WS_BASE}/ws?session_id=${sessionID}`;
  const t0 = Date.now();

  const res = ws.connect(url, { headers: { Origin: ORIGIN } }, function (socket) {
    connectLatency.add(Date.now() - t0);
    socket.setTimeout(function () {
      socket.close();
    }, 8000);
  });

  const ok = check(res, { 'status 101': (r) => r && r.status === 101 });
  connectErrors.add(!ok);
}
