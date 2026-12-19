import { describe, it, expect } from 'vitest';
import { applyStreamEvent } from '../src/hooks/streamState';
import type { ChatMessage } from '../src/types/messages';

describe('applyStreamEvent', () => {
  it('streams deltas into a single message and finalizes without duplicating', () => {
    let msgs: ChatMessage[] = [];
    msgs = applyStreamEvent(msgs, { type: 'stream_start', request_id: 'req_1' });
    msgs = applyStreamEvent(msgs, { type: 'stream_start', request_id: 'req_1' }); // idempotent
    msgs = applyStreamEvent(msgs, { type: 'stream_delta', request_id: 'req_1', delta: 'Hello ' });
    msgs = applyStreamEvent(msgs, { type: 'stream_delta', request_id: 'req_1', delta: 'world' });
    msgs = applyStreamEvent(msgs, { type: 'stream_end', request_id: 'req_1', text: 'Hello world!' });

    expect(msgs).toHaveLength(1);
    expect(msgs[0]).toEqual({ id: 'req_1', sender: 'ai', text: 'Hello world!' });
  });

  it('handles cancellation and error events cleanly', () => {
    let msgs: ChatMessage[] = [];
    msgs = applyStreamEvent(msgs, { type: 'stream_start', request_id: 'req_2' });
    msgs = applyStreamEvent(msgs, { type: 'stream_delta', request_id: 'req_2', delta: 'Partial' });
    msgs = applyStreamEvent(msgs, { type: 'stream_cancelled', request_id: 'req_2' });

    expect(msgs).toHaveLength(1);
    expect(msgs[0].text).toContain('Partial');
    expect(msgs[0].text).toContain('cancelled');

    const errMsgs = applyStreamEvent([], { type: 'stream_error', request_id: 'req_3', error: 'rate limit' });
    expect(errMsgs).toHaveLength(1);
    expect(errMsgs[0].sender).toBe('system');
    expect(errMsgs[0].text).toContain('Rate limit reached');
  });
});
