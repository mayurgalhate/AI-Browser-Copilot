import ws from 'k6/ws';
import { check, sleep } from 'k6';
import { Trend, Rate } from 'k6/metrics';

const WS_BASE = __ENV.WS_URL || 'ws://host.docker.internal:8080';
const ORIGIN = __ENV.ORIGIN || 'http://localhost:5173';

const groqTTFT = new Trend('live_groq_ttft_ms', true);
const groqTotal = new Trend('live_groq_total_ms', true);
const groqErrors = new Rate('live_groq_errors');

export const options = {
  vus: 1,
  iterations: 5,
};

export default function () {
  const sessionID = `live_groq_bench_${__ITER}`;
  const reqID = `req_groq_${__ITER}`;
  let ok = false;

  const res = ws.connect(`${WS_BASE}/ws?session_id=${sessionID}`, { headers: { Origin: ORIGIN } }, function (socket) {
    let sendTs = 0;
    let gotFirstDelta = false;

    socket.on('open', function () {
      sendTs = Date.now();
      socket.send(JSON.stringify({
        type: 'chat',
        request_id: reqID,
        text: '[ASK MODE] Reply in 4 words: hello world.',
      }));
    });

    socket.on('message', function (raw) {
      const msg = JSON.parse(raw);
      if (msg.type === 'stream_delta' && !gotFirstDelta && sendTs > 0) {
        gotFirstDelta = true;
        groqTTFT.add(Date.now() - sendTs);
      } else if (msg.type === 'stream_end') {
        if (sendTs > 0) groqTotal.add(Date.now() - sendTs);
        ok = true;
        socket.close();
      } else if (msg.type === 'stream_error') {
        ok = false;
        socket.close();
      }
    });

    socket.setTimeout(function () {
      socket.close();
    }, 15000);
  });

  const connOK = check(res, { 'ws 101': (r) => r && r.status === 101 });
  groqErrors.add(!(connOK && ok));
  sleep(2); // Stay comfortably within Groq free-tier 8,000 TPM
}
