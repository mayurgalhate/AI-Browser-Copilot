import ws from 'k6/ws';
import { check } from 'k6';
import { Trend, Rate, Counter } from 'k6/metrics';

const WS_BASE = __ENV.WS_URL || 'ws://host.docker.internal:18080';
const ORIGIN = __ENV.ORIGIN || 'http://localhost:5173';

const clientTTFT = new Trend('client_ttft_from_send_ms', true);
const streamTotal = new Trend('ws_stream_total_ms', true);
const cancelLatency = new Trend('ws_cancel_ms', true);
const completedStreams = new Counter('completed_streams');
const cancelledStreams = new Counter('cancelled_streams');
const handshakeErrors = new Rate('ws_handshake_errors');
const streamErrors = new Rate('stream_errors');
const unexpectedErrors = new Rate('unexpected_errors');

export const options = {
  stages: [
    { duration: '5s', target: Math.max(2, Math.floor(Number(__ENV.VUS || 10) / 2)) },
    { duration: __ENV.DURATION || '20s', target: Number(__ENV.VUS || 10) },
    { duration: '3s', target: 0 },
  ],
  thresholds: {
    unexpected_errors: ['rate<0.02'],
    client_ttft_from_send_ms: ['p(95)<500'],
  },
};

export default function () {
  const sessionID = `active_${__VU}_${__ITER}`;
  const reqID = `req_${__VU}_${__ITER}`;
  const doCancel = __ITER % 5 === 4; // 20% cancellation test
  const url = `${WS_BASE}/ws?session_id=${sessionID}`;

  let ok = false;
  const res = ws.connect(url, { headers: { Origin: ORIGIN } }, function (socket) {
    let sendTs = 0;
    let startTs = 0;
    let cancelTs = 0;
    let gotFirstDelta = false;

    socket.on('open', function () {
      sendTs = Date.now();
      socket.send(JSON.stringify({
        type: 'chat',
        request_id: reqID,
        text: '[ASK MODE] Summarize this page briefly.',
      }));
    });

    socket.on('message', function (raw) {
      const msg = JSON.parse(raw);
      if (msg.type === 'stream_start') {
        startTs = Date.now();
        if (doCancel) {
          cancelTs = Date.now();
          socket.send(JSON.stringify({ type: 'cancel_request', request_id: reqID }));
        }
      } else if (msg.type === 'stream_delta') {
        if (!gotFirstDelta && sendTs > 0) {
          gotFirstDelta = true;
          clientTTFT.add(Date.now() - sendTs);
        }
      } else if (msg.type === 'stream_end') {
        if (startTs > 0) streamTotal.add(Date.now() - startTs);
        completedStreams.add(1);
        ok = true;
        socket.close();
      } else if (msg.type === 'stream_cancelled') {
        if (cancelTs > 0) cancelLatency.add(Date.now() - cancelTs);
        cancelledStreams.add(1);
        ok = true;
        socket.close();
      } else if (msg.type === 'stream_error') {
        ok = false;
        socket.close();
      }
    });

    socket.setTimeout(function () {
      socket.close();
    }, 10000);
  });

  const connOK = check(res, { 'ws 101': (r) => r && r.status === 101 });
  handshakeErrors.add(!connOK);
  if (connOK) {
    streamErrors.add(!ok);
  }
  unexpectedErrors.add(!(connOK && ok));
}
