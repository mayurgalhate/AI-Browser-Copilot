import { useEffect, useRef, useState } from 'react';
import type { ApprovalRequest, ChatMessage } from '../types/messages';
import { applyStreamEvent, type StreamEventPayload } from './streamState';

declare const chrome: any;

export function useCopilotChat() {
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [wsStatus, setWsStatus] = useState<'connected' | 'disconnected' | 'connecting'>('connecting');
  const [pendingApproval, setPendingApproval] = useState<ApprovalRequest | null>(null);
  const [isSyncingTabs, setIsSyncingTabs] = useState(false);
  const [activeRequestID, setActiveRequestID] = useState<string | null>(null);
  const activeRequestRef = useRef<string | null>(null);

  useEffect(() => {
    try {
      chrome.runtime.sendMessage({ type: "GET_WS_STATUS" }, (response: any) => {
        if (chrome.runtime.lastError) {
          console.warn("Background script not ready yet", chrome.runtime.lastError);
          return;
        }
        if (response && response.status) {
          setWsStatus(response.status);
        }
      });
    } catch (e) {
      console.warn("Message sending failed", e);
    }

    const messageListener = (message: any) => {
      if (message.type === "WS_STATUS") {
        setWsStatus((prevStatus) => {
          if (message.status === 'connected' && prevStatus !== 'connected') {
            setMessages((prev) => [...prev, { id: `sys_conn_${Date.now()}`, sender: 'system', text: '⚡ Connected to AI Brain' }]);
          }
          return message.status;
        });
        if (message.status === 'disconnected') {
          activeRequestRef.current = null;
          setActiveRequestID(null);
        }
      } else if (message.type === "AI_MESSAGE") {
        setMessages((prev) => [...prev, { id: `ai_${Date.now()}`, sender: 'ai', text: message.text }]);
      } else if (message.type === "STREAM_EVENT") {
        const ev = message.event as StreamEventPayload;
        setMessages((prev) => applyStreamEvent(prev, ev));
        if (ev.type === 'stream_end' || ev.type === 'stream_cancelled' || ev.type === 'stream_error') {
          if (!ev.request_id || activeRequestRef.current === ev.request_id) {
            activeRequestRef.current = null;
            setActiveRequestID(null);
          }
        }
      } else if (message.type === "APPROVAL_REQUEST") {
        setPendingApproval(message.approval);
      }
    };

    chrome.runtime.onMessage.addListener(messageListener);
    return () => chrome.runtime.onMessage.removeListener(messageListener);
  }, []);

  const addMessage = (message: ChatMessage) => {
    setMessages((prev) => [...prev, message]);
  };

  const startStreamRequest = (requestID: string) => {
    activeRequestRef.current = requestID;
    setActiveRequestID(requestID);
  };

  const clearActiveRequest = (requestID: string) => {
    if (activeRequestRef.current === requestID) {
      activeRequestRef.current = null;
      setActiveRequestID(null);
    }
  };

  const cancelActiveStream = () => {
    const reqID = activeRequestRef.current;
    if (!reqID) return;
    chrome.runtime.sendMessage({ type: "CANCEL_STREAM", request_id: reqID });
  };

  const respondToApproval = (approved: boolean) => {
    if (!pendingApproval) return;
    const req = pendingApproval;
    setPendingApproval(null);

    chrome.runtime.sendMessage({
      type: "APPROVAL_RESPONSE",
      request_id: req.request_id,
      approved
    });

    setMessages((prev) => [
      ...prev,
      {
        id: `appr_${Date.now()}`,
        sender: 'system',
        text: `${approved ? '✅ Approved' : '❌ Rejected'} action: ${req.action}${req.target ? ` (${req.target})` : ''}`
      }
    ]);
  };

  const syncOpenTabs = () => {
    if (isSyncingTabs) return;
    setIsSyncingTabs(true);
    chrome.runtime.sendMessage({ type: "SYNC_TABS" }, (response: any) => {
      setIsSyncingTabs(false);
      if (chrome.runtime.lastError || !response || !response.success) {
        const err = chrome.runtime.lastError?.message || response?.error || 'Failed to sync tabs';
        setMessages((prev) => [...prev, { id: `sync_err_${Date.now()}`, sender: 'system', text: `⚠️ Tab Sync Error: ${err}` }]);
        return;
      }
      setMessages((prev) => [
        ...prev,
        {
          id: `sync_ok_${Date.now()}`,
          sender: 'system',
          text: `📚 Synced ${response.indexed} tab(s) into memory (${response.skipped} unchanged)`
        }
      ]);
    });
  };

  return {
    messages,
    wsStatus,
    pendingApproval,
    isSyncingTabs,
    activeRequestID,
    addMessage,
    startStreamRequest,
    clearActiveRequest,
    cancelActiveStream,
    respondToApproval,
    syncOpenTabs
  };
}
