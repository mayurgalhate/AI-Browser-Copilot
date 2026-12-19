import type { ChatMessage } from '../types/messages';
import { formatFriendlyError } from '../utils/formatError';

export interface StreamEventPayload {
  type: 'stream_start' | 'stream_delta' | 'stream_end' | 'stream_cancelled' | 'stream_error';
  request_id: string;
  delta?: string;
  text?: string;
  error?: string;
}

export function applyStreamEvent(prev: ChatMessage[], ev: StreamEventPayload): ChatMessage[] {
  const id = ev.request_id || `stream_${Date.now()}`;
  const idx = prev.findIndex((m) => m.id === id);

  switch (ev.type) {
    case 'stream_start': {
      if (idx !== -1) return prev;
      return [...prev, { id, sender: 'ai', text: '' }];
    }
    case 'stream_delta': {
      if (!ev.delta) return prev;
      if (idx === -1) {
        return [...prev, { id, sender: 'ai', text: ev.delta }];
      }
      const next = [...prev];
      next[idx] = { ...next[idx], text: next[idx].text + ev.delta };
      return next;
    }
    case 'stream_end': {
      const finalText = ev.text ?? '';
      if (idx === -1) {
        return [...prev, { id, sender: 'ai', text: finalText || 'Done.' }];
      }
      const next = [...prev];
      next[idx] = { ...next[idx], text: finalText || next[idx].text || 'Done.' };
      return next;
    }
    case 'stream_cancelled': {
      if (idx === -1) {
        return [...prev, { id, sender: 'system', text: '⏹️ Generation cancelled.' }];
      }
      const existing = prev[idx].text;
      const next = [...prev];
      next[idx] = {
        ...next[idx],
        sender: existing ? 'ai' : 'system',
        text: existing ? `${existing}\n\n_(cancelled)_` : '⏹️ Generation cancelled.',
      };
      return next;
    }
    case 'stream_error': {
      const errText = formatFriendlyError(ev.error);
      if (idx === -1) {
        return [...prev, { id, sender: 'system', text: errText }];
      }
      const next = [...prev];
      next[idx] = { ...next[idx], sender: 'system', text: errText };
      return next;
    }
    default:
      return prev;
  }
}
