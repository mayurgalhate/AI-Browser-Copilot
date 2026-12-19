import ws from 'k6/ws';
import { check } from 'k6';
import { Trend, Rate, Counter } from 'k6/metrics';

const WS_BASE = __ENV.WS_URL || 'ws://backend_bench:8080';
const ORIGIN = __ENV.ORIGIN || 'http://localhost:5173';
const MSGS_PER_CONN = Number(__ENV.MSGS_PER_CONN || 20);

const clientTTFT = new Trend('client_ttft_from_send_ms', true);
const streamTotal = new Trend('ws_stream_total_ms', true);
const cancelLatency = new Trend('ws_cancel_ms', true);
const completedStreams = new Counter('completed_streams');
const cancelledStreams = new Counter('cancelled_streams');
const handshakeErrors = new Rate('ws_handshake_errors');
const streamErrors = new Rate('stream_errors');

export const options = {
  vus: Number(__ENV.VUS || 50),
  iterations: Number(__ENV.VUS || 50),
  thresholds: {
    ws_handshake_errors: ['rate<0.02'],
    stream_errors: ['rate<0.02'],
    client_ttft_from_send_ms: ['p(95)<500'],
  },
};

export default function () {
  const sessionID = `persist_${__VU}_${__ITER}`;
  const url = `${WS_BASE}/ws?session_id=${sessionID}`;

  const res = ws.connect(url, { headers: { Origin: ORIGIN } }, function (socket) {
    let msgIdx = 0;
    let sendTs = 0;
    let startTs = 0;
    let cancelTs = 0;
    let gotFirstDelta = false;
    let currentReqID = '';
    let doCancel = false;

    function sendNext() {
      if (msgIdx >= MSGS_PER_CONN) {
        socket.close();
        return;
      }
      currentReqID = `req_p_${__VU}_${msgIdx}`;
      doCancel = msgIdx % 5 === 4; // 20% cancellation
      msgIdx++;
      sendTs = Date.now();
      startTs = 0;
      cancelTs = 0;
      gotFirstDelta = false;
      socket.send(JSON.stringify({
        type: 'chat',
        request_id: currentReqID,
        text: '[ASK MODE] Summarize this page briefly.',
      }));
    }

    socket.on('open', function () {
      sendNext();
    });

    socket.on('message', function (raw) {
      const msg = JSON.parse(raw);
      if (msg.type === 'stream_start') {
        startTs = Date.now();
        if (doCancel) {
          cancelTs = Date.now();
          socket.send(JSON.stringify({ type: 'cancel_request', request_id: currentReqID }));
        }
      } else if (msg.type === 'stream_delta') {
        if (!gotFirstDelta && sendTs > 0) {
          gotFirstDelta = true;
          clientTTFT.add(Date.now() - sendTs);
        }
      } else if (msg.type === 'stream_end') {
        if (startTs > 0) streamTotal.add(Date.now() - startTs);
        completedStreams.add(1);
        streamErrors.add(false);
        sendNext();
      } else if (msg.type === 'stream_cancelled') {
        if (cancelTs > 0) cancelLatency.add(Date.now() - cancelTs);
        cancelledStreams.add(1);
        streamErrors.add(false);
        sendNext();
      } else if (msg.type === 'stream_error' || msg.type === 'error') {
        streamErrors.add(true);
        sendNext();
      }
    });

    socket.setTimeout(function () {
      socket.close();
    }, 60000);
  });

  const connOK = check(res, { 'ws 101': (r) => r && r.status === 101 });
  handshakeErrors.add(!connOK);
}
